// Package pgtest gives a test a Postgres store in a schema of its own. The
// server is dbtest's (AGENTMESH_TEST_POSTGRES_DSN or a testcontainers
// container); each store lives in a schema p_<unix seconds>_<8 hex> that is
// dropped when the test ends. Nothing here skips: an unreachable Postgres
// fails the test. Imported by test code only.
package pgtest

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"regexp"
	"strconv"
	"sync"
	"testing"
	"time"

	"github.com/ericfitz/agentmesh/internal/dbtest"
	"github.com/ericfitz/agentmesh/internal/store"
	"github.com/ericfitz/agentmesh/internal/store/postgres"
)

// schemaRE matches the schemas this package creates; the prefix p_ keeps
// them apart from the Store suite's t_ and the Bus suite's b_ schemas, so no
// sweep drops another's.
var schemaRE = regexp.MustCompile(`^p_([0-9]+)_[0-9a-f]{8}$`)

// staleAfter is how old a schema must be before the sweep drops it.
const staleAfter = time.Hour

const adminTimeout = 30 * time.Second

var sweepOnce sync.Once

// The one administrative handle of the process (schema creation, drops and the sweep), opened on first use and
// never closed: it ends with the test binary. A failed first use is kept and fails every later call.
var (
	adminOnce sync.Once
	adminDSN  string
	sharedDB  *sql.DB
	adminErr  error
)

func admin() (string, *sql.DB, error) {
	adminOnce.Do(func() {
		adminDSN, sharedDB, adminErr = dbtest.PostgresDB()
		if adminErr == nil {
			sharedDB.SetMaxOpenConns(8)
		}
	})
	return adminDSN, sharedDB, adminErr
}

// Run is for TestMain: dbtest.Run, which stops the container if one started.
func Run(m *testing.M) int { return dbtest.Run(m) }

// Schema creates a schema and returns the DSN scoped to it and the function
// that drops it, for a TestMain fixture; the caller runs drop. When
// AGENTMESH_TEST_POSTGRES_DSN is set it first sweeps (once per process) the
// p_ schemas older than one hour that a killed run left.
func Schema() (dsn string, drop func(), err error) {
	base, db, err := admin()
	if err != nil {
		return "", nil, err
	}
	ctx, cancel := context.WithTimeout(context.Background(), adminTimeout)
	defer cancel()
	if os.Getenv(dbtest.PostgresDSNEnv) != "" {
		sweepOnce.Do(func() {
			if _, err := sweepStale(ctx, db, time.Now()); err != nil {
				fmt.Fprintf(os.Stderr, "pgtest: sweeping stale schemas: %v\n", err)
			}
		})
	}
	var rnd [4]byte
	if _, err := rand.Read(rnd[:]); err != nil {
		return "", nil, err
	}
	name := fmt.Sprintf("p_%d_%s", time.Now().Unix(), hex.EncodeToString(rnd[:]))
	if !schemaRE.MatchString(name) {
		return "", nil, fmt.Errorf("pgtest: generated schema name %q does not match %s", name, schemaRE)
	}
	if _, err := db.ExecContext(ctx, "CREATE SCHEMA "+name); err != nil {
		return "", nil, fmt.Errorf("pgtest: create schema: %w", err)
	}
	dsn, err = postgres.WithSearchPath(base, name)
	if err != nil {
		_, _ = db.ExecContext(ctx, "DROP SCHEMA IF EXISTS "+name+" CASCADE")
		return "", nil, err
	}
	var once sync.Once
	drop = func() {
		once.Do(func() {
			dctx, dcancel := context.WithTimeout(context.Background(), adminTimeout)
			defer dcancel()
			if _, err := db.ExecContext(dctx, "DROP SCHEMA IF EXISTS "+name+" CASCADE"); err != nil {
				fmt.Fprintf(os.Stderr, "pgtest: drop schema %s: %v\n", name, err)
			}
		})
	}
	return dsn, drop, nil
}

// DSN creates a schema for t, returns the DSN scoped to it and drops the
// schema in t.Cleanup (after every store opened later has closed: cleanups
// run last in, first out).
func DSN(t testing.TB) string {
	t.Helper()
	dsn, drop, err := Schema()
	if err != nil {
		t.Fatalf("%v", err)
	}
	t.Cleanup(drop)
	return dsn
}

// Open is OpenDSN over a schema of its own.
func Open(t testing.TB) store.Store {
	t.Helper()
	return OpenDSN(t, DSN(t), postgres.Options{})
}

// OpenDSN opens a store on dsn, fails the test on an error and closes the
// store in t.Cleanup.
func OpenDSN(t testing.TB, dsn string, o postgres.Options) store.Store {
	t.Helper()
	st, err := postgres.Open(context.Background(), dsn, o)
	if err != nil {
		t.Fatalf("pgtest: open: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })
	return st
}

// sweepStale drops every p_ schema on db older than staleAfter at now;
// younger schemas (an overlapping run's) are never touched. It returns how
// many it dropped.
func sweepStale(ctx context.Context, db *sql.DB, now time.Time) (int, error) {
	rows, err := db.QueryContext(ctx, "SELECT nspname FROM pg_namespace WHERE nspname ~ '^p_[0-9]+_[0-9a-f]{8}$'")
	if err != nil {
		return 0, err
	}
	var stale []string
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			_ = rows.Close()
			return 0, err
		}
		m := schemaRE.FindStringSubmatch(name)
		if m == nil {
			continue // the server-side regexp is looser than ours; never interpolate an unvalidated name
		}
		secs, err := strconv.ParseInt(m[1], 10, 64)
		if err != nil {
			continue
		}
		if now.Sub(time.Unix(secs, 0)) > staleAfter {
			stale = append(stale, name)
		}
	}
	if err := rows.Err(); err != nil {
		_ = rows.Close()
		return 0, err
	}
	_ = rows.Close()
	dropped := 0
	var errs []error
	for _, name := range stale {
		// IF EXISTS: an overlapping run's sweep may drop it first. A failed drop does not stop the rest.
		if _, err := db.ExecContext(ctx, "DROP SCHEMA IF EXISTS "+name+" CASCADE"); err != nil {
			errs = append(errs, fmt.Errorf("drop %s: %w", name, err))
			continue
		}
		dropped++
	}
	return dropped, errors.Join(errs...)
}
