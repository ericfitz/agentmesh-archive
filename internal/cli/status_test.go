package cli

import (
	"bytes"
	"context"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/ericfitz/agentmesh/internal/bus"
	"github.com/ericfitz/agentmesh/internal/client/localmode"
	"github.com/ericfitz/agentmesh/internal/core/identities"
)

// TestStatusReport asserts the SQLite path of a local profile and the evictable
// budget line (rule 2: it stays on local mode; ADR 0030 plan 3 Task 17 deletes
// it, TestStatusReportServer is its server-mode counterpart).
func TestStatusReport(t *testing.T) {
	e := newTestEnv(t)
	ctx := context.Background()
	pat := e.conn(t, "pat")
	s, err := pat.Bus.Open(ctx, bus.OpenSessionInput{})
	if err != nil {
		t.Fatal(err)
	}
	run := func(args ...string) (int, string, string) {
		var out, errb bytes.Buffer
		code := RunStatus(ctx, args, e.Environ, strings.NewReader(""), &out, &errb)
		return code, out.String(), errb.String()
	}

	code, out, errs := run("-identity", "pat")
	if code != 0 {
		t.Fatalf("status: %d %q", code, errs)
	}
	for _, want := range []string{"profile: default (local, " + filepath.Join(e.DataDir, "agentmesh.sqlite") + ")", "identity: pat", "  " + s.DisplayName + " (pat) since ", "  general [ordinary]"} {
		if !strings.Contains(out, want) {
			t.Errorf("report lacks %q:\n%s", want, out)
		}
	}
	if strings.Contains(out, "embedding") || strings.Contains(out, "usage:") {
		t.Errorf("a non-administrator sees the administrator lines:\n%s", out)
	}

	if err := (identities.Service{Core: localmode.Core(pat)}).MakeAdmin(ctx, "pat", true); err != nil {
		t.Fatal(err)
	}
	code, out, errs = run("-identity", "pat")
	if code != 0 {
		t.Fatalf("admin status: %d %q", code, errs)
	}
	// SQLite is evictable, so the budget is shown.
	if !regexp.MustCompile(`(?m)^usage: \d+\.\d MiB of \d+ MiB budget \(disk \d+\.\d MiB, \d+\.\d\dx, normal\)$`).MatchString(out) {
		t.Errorf("admin report lacks the usage line:\n%s", out)
	}
	for _, want := range []string{"embedding backlog: ", "general [ordinary] created by "} {
		if !strings.Contains(out, want) {
			t.Errorf("admin report lacks %q:\n%s", want, out)
		}
	}
}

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
