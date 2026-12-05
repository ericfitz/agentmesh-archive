package postgres

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"errors"
	"io"
	"testing"
	"time"

	"github.com/jmoiron/sqlx"
)

// stubConnector hands out connections that stand in for a Postgres session:
// the advisory-lock query answers true, and the unlock never answers until its
// context ends (a server that became unreachable while the lock was held).
type stubConnector struct{}

func (stubConnector) Connect(context.Context) (driver.Conn, error) { return stubConn{}, nil }
func (stubConnector) Driver() driver.Driver                        { return nil }

type stubConn struct{}

func (stubConn) Prepare(string) (driver.Stmt, error) { return nil, errors.New("stub") }
func (stubConn) Close() error                        { return nil }
func (stubConn) Begin() (driver.Tx, error)           { return nil, errors.New("stub") }

// QueryContext answers pg_try_advisory_lock with true.
func (stubConn) QueryContext(_ context.Context, q string, _ []driver.NamedValue) (driver.Rows, error) {
	if q != tryLockSQL {
		return nil, errors.New("stub: unexpected query " + q)
	}
	return &boolRows{}, nil
}

// ExecContext blocks pg_advisory_unlock_all until the context ends.
func (stubConn) ExecContext(ctx context.Context, q string, _ []driver.NamedValue) (driver.Result, error) {
	if q != "SELECT pg_advisory_unlock_all()" {
		return nil, errors.New("stub: unexpected statement " + q)
	}
	<-ctx.Done()
	return nil, ctx.Err()
}

// boolRows is one row holding true.
type boolRows struct{ done bool }

func (*boolRows) Columns() []string { return []string{"pg_try_advisory_lock"} }
func (*boolRows) Close() error      { return nil }
func (r *boolRows) Next(dest []driver.Value) error {
	if r.done {
		return io.EOF
	}
	r.done = true
	dest[0] = true
	return nil
}

func TestCloseReleasesLocksWithinADeadline(t *testing.T) {
	old := releaseTimeout
	releaseTimeout = 100 * time.Millisecond
	t.Cleanup(func() { releaseTimeout = old })
	db := sqlx.NewDb(sql.OpenDB(stubConnector{}), "pgx")
	s := &Store{db: db, held: map[string]string{}, conns: map[string]*sql.Conn{}}
	if held, err := s.TryLock(context.Background(), "maintenance", "a", 1, 2); err != nil || !held {
		t.Fatalf("TryLock = %v, %v; want true", held, err)
	}
	done := make(chan error, 1)
	go func() { done <- s.Close() }()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("Close still waiting on Unlock after 5 s")
	}
	if len(s.held) != 0 || len(s.conns) != 0 {
		t.Fatalf("after Close held = %v, conns = %d; want both empty", s.held, len(s.conns))
	}
}
