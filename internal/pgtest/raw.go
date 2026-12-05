package pgtest

import (
	"context"
	"database/sql"
	"testing"

	"github.com/ericfitz/agentmesh/internal/store"
)

// SubscribeRaw writes a subscription for identity to the named channel
// straight through the Store, from the current high-water mark. The Bus
// refuses an agent's subscription to a memory channel (accesscheck spec
// 3.9); a row written before that rule, or by another path, is what the
// delivery tests exercise.
func SubscribeRaw(t testing.TB, st store.Store, identity, channel string) {
	t.Helper()
	ctx := context.Background()
	err := st.Tx(ctx, func(ctx context.Context, tx store.Tx) error {
		ch, err := tx.ChannelByName(ctx, channel)
		if err != nil {
			return err
		}
		seq, err := tx.MaxSeq(ctx)
		if err != nil {
			return err
		}
		return tx.Subscribe(ctx, identity, ch.ID, seq, 1)
	})
	if err != nil {
		t.Fatalf("SubscribeRaw %s %s: %v", identity, channel, err)
	}
}

// NormalizationError is the start of the error the Store logs when a read
// finds an administrator or a human holding a scope (spec 4.3, 4.5).
const NormalizationError = "identity holds a scope it cannot hold"

// ScopedAdminRaw writes identity as a scoped agent of scope (creating the
// scope) through st, then sets its administrator flag with raw SQL on dsn
// (the schema-scoped DSN st was opened on): the row the Store's read
// normalization logs and reads as unscoped. No Store path writes it
// (SetAdmin clears the scope).
func ScopedAdminRaw(t testing.TB, st store.Store, dsn, identity, scope string) {
	t.Helper()
	ctx := context.Background()
	err := st.Tx(ctx, func(ctx context.Context, tx store.Tx) error {
		if err := tx.CreateScope(ctx, scope, 1); err != nil {
			return err
		}
		return tx.CreateScopedIdentity(ctx, identity, scope, 1)
	})
	if err != nil {
		t.Fatalf("ScopedAdminRaw %s %s: %v", identity, scope, err)
	}
	db, err := sql.Open("pgx", dsn)
	if err != nil {
		t.Fatalf("ScopedAdminRaw open: %v", err)
	}
	defer func() { _ = db.Close() }()
	if _, err := db.ExecContext(ctx, "UPDATE identities SET is_admin = TRUE WHERE name = $1", identity); err != nil {
		t.Fatalf("ScopedAdminRaw set the flag: %v", err)
	}
}
