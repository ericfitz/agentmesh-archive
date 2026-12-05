package pgtest

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/ericfitz/agentmesh/internal/dbtest"
	"github.com/ericfitz/agentmesh/internal/store"
)

func TestMain(m *testing.M) { os.Exit(Run(m)) }

func mkChannel(t testing.TB, st store.Store, name string) {
	t.Helper()
	err := st.Tx(context.Background(), func(ctx context.Context, tx store.Tx) error {
		if err := tx.CreateIdentity(ctx, "alice", 1); err != nil && !errors.Is(err, store.ErrConflict) {
			return err
		}
		_, err := tx.CreateChannel(ctx, store.ChannelCreate{Name: name, Kind: store.KindOrdinary, Creator: "alice", CreatedAt: 1})
		return err
	})
	if err != nil {
		t.Fatalf("create channel: %v", err)
	}
}

func hasChannel(t testing.TB, st store.Store, name string) error {
	t.Helper()
	return st.Read(context.Background(), func(ctx context.Context, tx store.Tx) error {
		_, err := tx.ChannelByName(ctx, name)
		return err
	})
}

func TestOpenIsIsolated(t *testing.T) {
	a, b := Open(t), Open(t)
	mkChannel(t, a, "only-in-a")
	if err := hasChannel(t, a, "only-in-a"); err != nil {
		t.Fatalf("first store: %v", err)
	}
	if err := hasChannel(t, b, "only-in-a"); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("second store: got %v, want store.ErrNotFound", err)
	}
}

func schemaOf(t testing.TB, dsn string) string {
	t.Helper()
	i := strings.Index(dsn, "search_path")
	if i < 0 {
		t.Fatalf("DSN has no search_path")
	}
	s := dsn[i:]
	j := strings.Index(s, "p_")
	if j < 0 || len(s) < j+2+10+1+8 {
		t.Fatalf("no p_ schema in the search path")
	}
	end := j
	for end < len(s) && (s[end] == '_' || s[end] >= '0' && s[end] <= '9' || s[end] >= 'a' && s[end] <= 'f' || s[end] == 'p') {
		end++
	}
	return s[j:end]
}

func adminDB(t testing.TB) *sql.DB {
	t.Helper()
	base, err := dbtest.PostgresDSN()
	if err != nil {
		t.Fatal(err)
	}
	db, err := sql.Open("pgx", base)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	return db
}

func TestSchemaDroppedAtCleanup(t *testing.T) {
	var name string
	t.Run("sub", func(t *testing.T) {
		dsn := DSN(t)
		name = schemaOf(t, dsn)
		if !schemaRE.MatchString(name) {
			t.Fatalf("schema %q does not match %s", name, schemaRE)
		}
		var n int
		if err := adminDB(t).QueryRow("SELECT count(*) FROM pg_namespace WHERE nspname = $1", name).Scan(&n); err != nil || n != 1 {
			t.Fatalf("schema %s during the test: count %d, err %v", name, n, err)
		}
	})
	var n int
	if err := adminDB(t).QueryRow("SELECT count(*) FROM pg_namespace WHERE nspname = $1", name).Scan(&n); err != nil {
		t.Fatal(err)
	}
	if n != 0 {
		t.Fatalf("schema %s still exists after its subtest ended", name)
	}
}

func randHex(t testing.TB) string {
	t.Helper()
	var b [4]byte
	if _, err := rand.Read(b[:]); err != nil {
		t.Fatal(err)
	}
	return hex.EncodeToString(b[:])
}

func TestSweepLeavesYoungSchemas(t *testing.T) {
	db := adminDB(t)
	ctx := context.Background()
	now := time.Now()
	old := fmt.Sprintf("p_%d_%s", now.Add(-3*time.Hour).Unix(), randHex(t))
	young := fmt.Sprintf("p_%d_%s", now.Add(-5*time.Minute).Unix(), randHex(t))
	other := fmt.Sprintf("b_%d_%s", now.Add(-3*time.Hour).Unix(), randHex(t)) // another suite's prefix, old
	for _, s := range []string{old, young, other} {
		if _, err := db.ExecContext(ctx, "CREATE SCHEMA "+s); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _, _ = db.ExecContext(context.Background(), "DROP SCHEMA IF EXISTS "+s+" CASCADE") })
	}
	// Another process's sweep may have dropped schemas of ours first (old ones); the sweep itself must not fail on it.
	if _, err := sweepStale(ctx, db, now); err != nil {
		t.Fatal(err)
	}
	exists := func(s string) bool {
		var n int
		if err := db.QueryRow("SELECT count(*) FROM pg_namespace WHERE nspname = $1", s).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n == 1
	}
	if exists(old) {
		t.Errorf("old schema %s survived the sweep", old)
	}
	if !exists(young) {
		t.Errorf("young schema %s was dropped", young)
	}
	if !exists(other) {
		t.Errorf("another suite's schema %s was dropped", other)
	}
}

func TestSubscribeRawAndScopedAdminRaw(t *testing.T) {
	dsn := DSN(t)
	st := OpenDSN(t, dsn, postgresOptions())
	mkChannel(t, st, "room")
	if err := st.Tx(context.Background(), func(ctx context.Context, tx store.Tx) error { return tx.CreateIdentity(ctx, "bob", 1) }); err != nil {
		t.Fatal(err)
	}
	SubscribeRaw(t, st, "bob", "room")
	err := st.Read(context.Background(), func(ctx context.Context, tx store.Tx) error {
		subs, err := tx.Subscriptions(ctx, "bob")
		if err != nil {
			return err
		}
		if len(subs) != 1 {
			return fmt.Errorf("got %d subscriptions, want 1", len(subs))
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}

	ScopedAdminRaw(t, st, dsn, "carol", "team")
	db, err := sql.Open("pgx", dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	var admin bool
	var scope sql.NullString
	if err := db.QueryRow("SELECT is_admin, scope FROM identities WHERE name = 'carol'").Scan(&admin, &scope); err != nil {
		t.Fatal(err)
	}
	if !admin || scope.String != "team" {
		t.Fatalf("raw row: admin=%v scope=%q, want true and team", admin, scope.String)
	}
}

// TestParallelStores needs a Postgres with max_connections of at least 400 (an external server named by
// AGENTMESH_TEST_POSTGRES_DSN: start it with -c max_connections=400; ci.yml and scripts/ci-sim.sh do).
func TestParallelStores(t *testing.T) {
	const n = 64
	var wg sync.WaitGroup
	errs := make(chan error, n)
	for i := range n {
		wg.Add(1)
		go func() {
			defer wg.Done()
			dsn, drop, err := Schema()
			if err != nil {
				errs <- err
				return
			}
			defer drop()
			st, err := openPlain(dsn)
			if err != nil {
				errs <- err
				return
			}
			defer func() { _ = st.Close() }()
			err = st.Append(context.Background(), func(ctx context.Context, tx store.Tx) error {
				if err := tx.CreateIdentity(ctx, "alice", 1); err != nil {
					return err
				}
				ch, err := tx.CreateChannel(ctx, store.ChannelCreate{Name: "c", Kind: store.KindOrdinary, Creator: "alice", CreatedAt: 1})
				if err != nil {
					return err
				}
				_, err = tx.AppendMessage(ctx, store.NewMessage{ChannelID: ch.ID, Sender: "alice", CreatedAt: 1, Content: fmt.Sprintf("m%d", i)})
				return err
			})
			if err != nil {
				errs <- err
			}
		}()
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		if strings.Contains(err.Error(), "too many clients") {
			t.Errorf("the test Postgres needs max_connections of at least 400 (dbtest's container and verify-linux's sibling set it; start an external server named by AGENTMESH_TEST_POSTGRES_DSN with -c max_connections=400): %v", err)
		} else {
			t.Errorf("unexpected: %v", err)
		}
	}
}
