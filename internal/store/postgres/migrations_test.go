package postgres_test

import (
	"testing"

	"github.com/ericfitz/agentmesh/internal/store/postgres"
)

// TestMigrationsAreNumberedFromOne: the migration set is numbered 1, 2, 3 and
// so on with no gap (Decisions 34 and 53); Postgres is the only engine.
func TestMigrationsAreNumberedFromOne(t *testing.T) {
	ms := postgres.Migrations()
	if len(ms) == 0 {
		t.Fatal("no migrations")
	}
	for i, m := range ms {
		if m.Version != i+1 {
			t.Fatalf("migration %d has version %d, want %d", i, m.Version, i+1)
		}
	}
}
