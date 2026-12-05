package cmd

import (
	"context"
	"strings"
	"testing"

	"github.com/ericfitz/agentmesh/internal/testkit"

	"github.com/ericfitz/agentmesh/internal/pgtest"
	"github.com/ericfitz/agentmesh/internal/server/config"
	"github.com/ericfitz/agentmesh/internal/store"
	"github.com/ericfitz/agentmesh/internal/store/postgres"
)

// scopedAdminDSN seeds a Postgres schema with the row the Store's read
// normalization logs and returns its DSN.
func scopedAdminDSN(t *testing.T) string {
	t.Helper()
	dsn := pgtest.DSN(t)
	seed := pgtest.OpenDSN(t, dsn, postgres.Options{})
	pgtest.ScopedAdminRaw(t, seed, dsn, "rogue", "acme")
	if err := seed.Close(); err != nil {
		t.Fatal(err)
	}
	return dsn
}

// TestStoreLogsToConfiguredLogger (issue #20): the Store's read-normalization
// error reaches the server's configured logger, both as Run composes it
// (newLogger, then openStore) and through the host commands' openFromConfig.
func TestStoreLogsToConfiguredLogger(t *testing.T) {
	ctx := context.Background()

	t.Run("serve", func(t *testing.T) {
		dsn := scopedAdminDSN(t)
		cfg := config.Config{Postgres: dsn}
		var logs testkit.LockedBuffer
		logger, closeLog, err := newLogger(cfg, &logs)
		if err != nil {
			t.Fatal(err)
		}
		defer closeLog()
		st, err := openStore(ctx, cfg, logger)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = st.Close() }()
		var got store.Identity
		if err := st.Tx(ctx, func(ctx context.Context, tx store.Tx) error {
			got, err = tx.Identity(ctx, "rogue")
			return err
		}); err != nil {
			t.Fatal(err)
		}
		if got.Scope != "" || !got.Admin {
			t.Fatalf("read %+v, want an unscoped administrator", got)
		}
		if s := logs.String(); !strings.Contains(s, pgtest.NormalizationError) || !strings.Contains(s, `"identity":"rogue"`) {
			t.Fatalf("the configured logger has %q, want the normalization error naming rogue", s)
		}
	})

	t.Run("admin", func(t *testing.T) {
		dsn := scopedAdminDSN(t)
		var o, e testkit.LockedBuffer
		RunAdmin(ctx, []string{"-postgres", dsn, "reset-credential", "rogue"}, nil, &o, &e)
		if s := e.String(); !strings.Contains(s, pgtest.NormalizationError) || !strings.Contains(s, "identity=rogue") {
			t.Fatalf("stderr %q (stdout %q), want the normalization error naming rogue", s, o.String())
		}
	})
}
