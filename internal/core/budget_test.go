package core

import (
	"reflect"
	"testing"

	"github.com/ericfitz/agentmesh/internal/bus"
	"github.com/ericfitz/agentmesh/internal/store"
)

func TestTargetBytes(t *testing.T) {
	if got := TargetBytes(1000, 25); got != 750 {
		t.Errorf("TargetBytes = %d, want 750", got)
	}
}

func TestEvictionCutoffs(t *testing.T) {
	const h = 3_600_000
	now := int64(1_000 * h)
	got := EvictionCutoffs(Defaults(), now)
	want := store.EvictionCutoffs{
		TombstoneBefore:    now - 72*h,
		TokenExpiredBefore: now,
		IdleBefore:         now - 168*h,
		MessageBefore:      now - 1*h,
	}
	if got != want {
		t.Errorf("EvictionCutoffs = %+v, want %+v", got, want)
	}
}

// TestBudgetSettingIsPostgres: the budget has one case, postgres_budget_mib;
// there is no sqlite_budget_mib member or bound (ADR 0030).
func TestBudgetSettingIsPostgres(t *testing.T) {
	c := Defaults()
	c.PostgresBudgetMiB = 200
	b, s, err := Budget(c, store.EnginePostgres)
	if err != nil || b != 200<<20 || s != "postgres_budget_mib" {
		t.Fatalf("Budget(postgres) = %d, %q, %v", b, s, err)
	}
	for _, e := range []store.Engine{"sqlite", "mysql"} {
		_, _, err := Budget(c, e)
		if be, ok := err.(*bus.Error); !ok || be.Code != bus.CodeInternal {
			t.Errorf("Budget(%s): %v, want an internal error", e, err)
		}
	}
	if _, ok := reflect.TypeOf(c).FieldByName("SQLiteBudgetMiB"); ok {
		t.Error("core.Config still has SQLiteBudgetMiB")
	}
}
