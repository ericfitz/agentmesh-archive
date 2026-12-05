package cli

import (
	"testing"

	"github.com/ericfitz/agentmesh/internal/bus"
)

func TestStatusUsageLine(t *testing.T) {
	for _, tc := range []struct {
		u    bus.Usage
		want string
	}{
		{bus.Usage{Bytes: 3 << 19, BudgetBytes: 512 << 20, Evictable: true, DiskBytes: 3 << 20, DiskRatio: 2, Tier: bus.PressureNormal}, "usage: 1.5 MiB of 512 MiB budget (disk 3.0 MiB, 2.00x, normal)"},
		{bus.Usage{Bytes: 3 << 19, BudgetBytes: 512 << 20, DiskBytes: 3 << 20, DiskRatio: 2, Tier: bus.PressureNormal}, "usage: 1.5 MiB (disk 3.0 MiB, 2.00x, normal)"},
	} {
		if got := usageLine(tc.u); got != tc.want {
			t.Errorf("usageLine(%+v) = %q, want %q", tc.u, got, tc.want)
		}
	}
}
