package cmd

import (
	"database/sql"
	"fmt"
	"os"
	"testing"

	"github.com/ericfitz/agentmesh/internal/pgtest"
	"github.com/ericfitz/agentmesh/internal/respcheck"
)

// TestMain fails the run when a response violation arrived after its test had
// finished (a goroutine outliving it): respcheck.Report sends those to Late.
func TestMain(m *testing.M) {
	code := pgtest.Run(m)
	if late := respcheck.Late(); code == 0 && len(late) != 0 {
		fmt.Fprintf(os.Stderr, "response validation: %d violations after their test finished, first: %v\n", len(late), late[0])
		code = 1
	}
	os.Exit(code)
}

// unreachableDSN names a Postgres server nothing listens on: a store that
// cannot open.
const unreachableDSN = "postgres://nobody@127.0.0.1:1/none?connect_timeout=1"

// storeArgs is the store an agentmesh-server start or admin command runs over:
// a fresh Postgres schema of this test.
func storeArgs(t testing.TB) []string { return []string{"-postgres", pgtest.DSN(t)} }

// rawDB is a plain SQL handle on the schema dsn names, for the statements no
// Store method makes (reading the schema version, counting rows, killing a
// backend). It closes with the test.
func rawDB(t testing.TB, dsn string) *sql.DB {
	t.Helper()
	db, err := sql.Open("pgx", dsn)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	return db
}
