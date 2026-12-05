package cmd

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// The server has one engine, Postgres (ADR 0030, issue #84). A leftover
// -sqlite flag or sqlite setting is simply unknown: no compatibility message.

func adminOnceNoStore(args []string, environ []string) (int, string) {
	var o, e bytes.Buffer
	code := RunAdmin(context.Background(), args, environ, &o, &e)
	return code, e.String()
}

func TestSQLiteFlagIsUnknown(t *testing.T) {
	code, _, errs := runOnce(nil, "-listen", "127.0.0.1:0", "-sqlite", filepath.Join(t.TempDir(), "x.db"))
	if code != 2 || !strings.Contains(errs, "flag provided but not defined: -sqlite") {
		t.Fatalf("server: exit %d, stderr %q; want 2 naming -sqlite", code, errs)
	}
	code, errs = adminOnceNoStore([]string{"-sqlite", filepath.Join(t.TempDir(), "x.db"), "users", "list"}, nil)
	if code != 2 || !strings.Contains(errs, "flag provided but not defined: -sqlite") {
		t.Fatalf("admin: exit %d, stderr %q; want 2 naming -sqlite", code, errs)
	}
}

func TestSQLiteSettingIsUnknown(t *testing.T) {
	file := filepath.Join(t.TempDir(), "c.json")
	if err := os.WriteFile(file, []byte(`{"sqlite":"/x.db"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	const dsn = "postgres://nobody@127.0.0.1:1/none"
	cases := []struct {
		name    string
		environ []string
		args    []string
		want    string
	}{
		{"-set sqlite", nil, []string{"-postgres", dsn, "-set", "sqlite=/x.db"}, `"sqlite"`},
		{"environment sqlite", []string{"AGENTMESH_SERVER_SQLITE=/x.db"}, []string{"-postgres", dsn}, `"sqlite"`},
		{"file sqlite", nil, []string{"-config", file, "-postgres", dsn}, `"sqlite"`},
		{"-set sqlite_budget_mib", nil, []string{"-postgres", dsn, "-set", "sqlite_budget_mib=100"}, `"sqlite_budget_mib"`},
	}
	for _, tc := range cases {
		code, _, errs := runOnce(tc.environ, append([]string{"-listen", "127.0.0.1:0"}, tc.args...)...)
		if code != 2 || !strings.Contains(errs, "unknown") || !strings.Contains(errs, tc.want) {
			t.Errorf("%s: exit %d, stderr %q; want 2 naming an unknown %s", tc.name, code, errs, tc.want)
		}
	}
}

func TestStartRequiresPostgres(t *testing.T) {
	code, _, errs := runOnce(nil, "-listen", "127.0.0.1:0")
	if code != 2 || !strings.Contains(errs, "postgres is required") || strings.Contains(errs, "sqlite") {
		t.Fatalf("server: exit %d, stderr %q; want 2: postgres is required, no word sqlite", code, errs)
	}
	code, errs = adminOnceNoStore([]string{"users", "list"}, nil)
	if code != 2 || !strings.Contains(errs, "postgres is required") || strings.Contains(errs, "sqlite") {
		t.Fatalf("admin: exit %d, stderr %q; want 2: postgres is required, no word sqlite", code, errs)
	}
}
