package cli

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// oldLocalConfig is the config.json an earlier build wrote for a local
// profile: the strict loader refuses its mode member (plan 3 ruling 6).
const oldLocalConfig = `{"profiles":{"default":{"mode":"local","identity":"pat"}}}`

func writeOldConfig(t *testing.T, e *testEnv) string {
	t.Helper()
	path := filepath.Join(e.ConfigDir, "config.json")
	if err := os.WriteFile(path, []byte(oldLocalConfig), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

// TestHooksFallOpenOnOldConfig: a hook never fails the harness, so an old
// config.json leaves stdout empty and exit 0.
func TestHooksFallOpenOnOldConfig(t *testing.T) {
	for name, run := range map[string]runFunc{
		"stop-hook":          RunStopHook,
		"subagent-hook":      RunSubagentHook,
		"session-start-hook": RunSessionStartHook,
		"unpark":             RunUnpark,
	} {
		t.Run(name, func(t *testing.T) {
			e := newTestEnv(t)
			writeOldConfig(t, e)
			var out, errb bytes.Buffer
			code := run(t.Context(), nil, e.Environ, strings.NewReader(`{"session_id":"s1","hook_event_name":"x"}`), &out, &errb)
			if code != 0 || out.Len() != 0 {
				t.Fatalf("exit %d, stdout %q, stderr %q", code, out.String(), errb.String())
			}
		})
	}
}

// TestCommandsExitTwoOnOldConfig: the commands that resolve a profile refuse an
// old config.json as a usage error and name the file.
func TestCommandsExitTwoOnOldConfig(t *testing.T) {
	for name, tc := range map[string]struct {
		run  runFunc
		args []string
	}{
		"send":   {RunSend, []string{"general", "hello"}},
		"status": {RunStatus, nil},
		"mcp":    {runMCP, nil},
	} {
		t.Run(name, func(t *testing.T) {
			e := newTestEnv(t)
			path := writeOldConfig(t, e)
			var out, errb bytes.Buffer
			code := tc.run(t.Context(), tc.args, e.Environ, strings.NewReader(""), &out, &errb)
			if code != 2 || !strings.Contains(errb.String(), path) || !strings.Contains(errb.String(), "mode") {
				t.Fatalf("exit %d, stdout %q, stderr %q", code, out.String(), errb.String())
			}
		})
	}
}

// TestUninstallWithOldConfig: without -purge uninstall removes the harness
// entries and exits 0; with -purge it exits 2 naming the file and deletes
// nothing.
func TestUninstallWithOldConfig(t *testing.T) {
	t.Run("without purge", func(t *testing.T) {
		f := newUninstFixture(t)
		f.install(t)
		path := writeOldConfig(t, f.e)
		out, err := f.uninstall(t, false, false)
		if err != nil {
			t.Fatalf("uninstall: %v\n%s", err, out)
		}
		if _, err := os.Stat(path); err != nil {
			t.Fatalf("config.json was removed without -purge: %v", err)
		}
		if _, err := os.Stat(filepath.Join(f.e.Home, ".claude", "skills", "using-agentmesh")); err == nil {
			t.Fatal("the skill was not removed")
		}
	})
	t.Run("with purge", func(t *testing.T) {
		f := newUninstFixture(t)
		f.install(t)
		path := writeOldConfig(t, f.e)
		before := uninstSnapshot(t, f.e.Home, f.e.ConfigDir, f.e.DataDir)
		var out, errb bytes.Buffer
		code := RunUninstall(t.Context(), []string{"-purge", "-harness", "claude"}, f.e.Environ, strings.NewReader("yes\n"), &out, &errb)
		if code != 2 || !strings.Contains(errb.String(), path) {
			t.Fatalf("exit %d, stderr %q\n%s", code, errb.String(), out.String())
		}
		after := uninstSnapshot(t, f.e.Home, f.e.ConfigDir, f.e.DataDir)
		if len(before) != len(after) {
			t.Fatalf("a refused purge changed the tree: %d entries before, %d after", len(before), len(after))
		}
		for k, v := range before {
			if after[k] != v {
				t.Fatalf("%s changed", k)
			}
		}
	})
}
