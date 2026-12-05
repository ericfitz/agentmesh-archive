package postgres

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"errors"
	"fmt"
	"log/slog"
	"math/rand/v2"
	"net"
	"strings"
	"sync"
	"time"

	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jmoiron/sqlx"

	"github.com/ericfitz/agentmesh/internal/store"
)

// Store is the one implementation of store.Store.
type Store struct {
	db       *sqlx.DB
	attempts int
	log      *slog.Logger

	mu    sync.Mutex
	held  map[string]string    // lock name -> owner this Store holds
	conns map[string]*sql.Conn // the pinned connection per name
}

var _ store.Store = (*Store)(nil)

// Engine reports the engine: always Postgres.
func (s *Store) Engine() store.Engine { return store.EnginePostgres }

// Attempts is the effective TxAttempts (tests).
func (s *Store) Attempts() int { return s.attempts }

// Close releases every lock this Store holds, then closes the database.
func (s *Store) Close() error {
	s.releaseAll()
	return s.db.Close()
}

type kind int

const (
	kindTx kind = iota
	kindAppend
	kindRead
)

// Tx runs fn in a serializable transaction (Decision 26).
func (s *Store) Tx(ctx context.Context, fn func(context.Context, store.Tx) error) error {
	return s.run(ctx, kindTx, fn)
}

// Append is as Tx, and the only kind in which NextSeq and AppendMessage work.
func (s *Store) Append(ctx context.Context, fn func(context.Context, store.Tx) error) error {
	return s.run(ctx, kindAppend, fn)
}

// Read runs fn in a read-only snapshot; it is never retried.
func (s *Store) Read(ctx context.Context, fn func(context.Context, store.Tx) error) error {
	return s.run(ctx, kindRead, fn)
}

func (s *Store) run(ctx context.Context, k kind, fn func(context.Context, store.Tx) error) error {
	attempts := s.attempts
	if k == kindRead {
		attempts = 1
	}
	var err error
	for attempt := 1; attempt <= attempts; attempt++ {
		err = s.once(ctx, k, fn)
		if err == nil {
			return nil
		}
		if ctx.Err() != nil {
			return err
		}
		if !s.retryable(err) {
			if isOutage(err) {
				return fmt.Errorf("%w: %v", store.ErrRetryable, err)
			}
			return err
		}
		if attempt < attempts {
			if err := sleep(ctx, backoff(attempt)); err != nil {
				return err
			}
		}
	}
	return fmt.Errorf("%w: %v", store.ErrRetryable, err)
}

// retryable reports whether err is a retryable driver error, including one
// the core converted to an application error inside fn (bus.Error keeps the
// driver error as its cause and exposes it through Underlying): the retry must
// not depend on how fn chose to return the failure.
func (s *Store) retryable(err error) bool { return viaCause(err, isRetryable) }

// viaCause reports whether is holds for err or for the cause an application
// error in its chain kept (see retryable).
func viaCause(err error, is func(error) bool) bool {
	if is(err) {
		return true
	}
	var u interface{ Underlying() error }
	return errors.As(err, &u) && u.Underlying() != nil && is(u.Underlying())
}

// isOutage reports a failure of the connection or the handle itself (the
// database is closed or unreachable), as opposed to a failure of a statement.
// It is a store outage, not a bug: store.ErrRetryable (503 unavailable), never
// the 500 of an unclassified error (issue #30 Task 8.8, the no-500 rule).
func isOutage(err error) bool { return viaCause(err, isOutageErr) }

func isOutageErr(err error) bool {
	var ne net.Error
	return errors.Is(err, sql.ErrConnDone) || errors.Is(err, driver.ErrBadConn) ||
		errors.As(err, &ne) || strings.Contains(err.Error(), "sql: database is closed")
}

// once runs one attempt. Every stage's error is returned unclassified: the
// caller decides on retry (BeginTx, LockAppend, fn and Commit alike).
func (s *Store) once(ctx context.Context, k kind, fn func(context.Context, store.Tx) error) error {
	opts := &sql.TxOptions{Isolation: sql.LevelSerializable}
	if k == kindRead {
		opts = &sql.TxOptions{Isolation: sql.LevelRepeatableRead, ReadOnly: true}
	}
	sx, err := s.db.BeginTxx(ctx, opts)
	if err != nil {
		return err
	}
	defer func() { _ = sx.Rollback() }()
	if k == kindAppend {
		if err := lockAppend(ctx, sx); err != nil {
			return err
		}
	}
	t := &tx{tx: sx, log: s.log, append: k == kindAppend, readOnly: k == kindRead}
	if err := fn(ctx, t); err != nil {
		if k == kindRead && isReadOnlyViolation(err) {
			return fmt.Errorf("%w: %v", store.ErrReadOnly, err)
		}
		return err
	}
	return sx.Commit()
}

// sleep waits d or until ctx is done, returning the context error.
func sleep(ctx context.Context, d time.Duration) error {
	if d <= 0 {
		return ctx.Err()
	}
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-t.C:
		return nil
	}
}

const (
	backoffBase = 10 * time.Millisecond
	backoffCap  = 200 * time.Millisecond
)

func pgCode(err error) string {
	var e *pgconn.PgError
	if errors.As(err, &e) {
		return e.Code
	}
	return ""
}

// isRetryable: SQLSTATE 40001 (serialization_failure, Decision 69) and 40P01
// (deadlock_detected; Decision (Eric, 2026-10-21): Gate 0 item 2).
func isRetryable(err error) bool {
	switch pgCode(err) {
	case "40001", "40P01":
		return true
	}
	return false
}

// isReadOnlyViolation: SQLSTATE 25006, a write reached the READ ONLY
// transaction of Store.Read.
func isReadOnlyViolation(err error) bool { return pgCode(err) == "25006" }

// backoff is the jittered wait before retry attempt+1 (Decision 69): uniform
// in [0, 10ms * 2^(attempt-1)), capped at 200 ms.
func backoff(attempt int) time.Duration {
	limit := backoffCap
	if attempt < 1 {
		attempt = 1
	}
	if attempt <= 6 { // 10ms << 5 = 320ms already exceeds the cap
		limit = min(backoffBase<<(attempt-1), backoffCap)
	}
	return time.Duration(rand.Int64N(int64(limit)))
}

// lockAppend makes concurrent appends queue behind the counter instead of
// aborting with 40001 (choice 4).
func lockAppend(ctx context.Context, tx *sqlx.Tx) error {
	_, err := tx.ExecContext(ctx, "LOCK TABLE seq_counter IN EXCLUSIVE MODE")
	return err
}
