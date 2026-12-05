package sqlstore

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"errors"
	"testing"
	"time"

	"github.com/jmoiron/sqlx"
)

// stubConnector hands out connections that run nothing: the test pins one and
// the hanging Locker never touches it.
type stubConnector struct{}

func (stubConnector) Connect(context.Context) (driver.Conn, error) { return stubConn{}, nil }
func (stubConnector) Driver() driver.Driver                        { return nil }

type stubConn struct{}

func (stubConn) Prepare(string) (driver.Stmt, error) { return nil, errors.New("stub") }
func (stubConn) Close() error                        { return nil }
func (stubConn) Begin() (driver.Tx, error)           { return nil, errors.New("stub") }

// hangingLocker is a Locker whose Unlock never answers until its context
// ends: a Postgres server that became unreachable while the lock was held.
type hangingLocker struct{ Dialect }

func (hangingLocker) TryLock(context.Context, *sql.Conn, string) (bool, error) { return true, nil }

func (hangingLocker) Unlock(ctx context.Context, _ *sql.Conn) error {
	<-ctx.Done()
	return ctx.Err()
}

func TestCloseReleasesLocksWithinADeadline(t *testing.T) {
	old := releaseTimeout
	releaseTimeout = 100 * time.Millisecond
	t.Cleanup(func() { releaseTimeout = old })
	db := sqlx.NewDb(sql.OpenDB(stubConnector{}), "pgx")
	s := &Store{db: db, d: hangingLocker{}, held: map[string]string{}, conns: map[string]*sql.Conn{}}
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
