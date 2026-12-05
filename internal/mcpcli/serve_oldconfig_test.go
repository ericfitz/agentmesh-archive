package mcpcli

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestServeRefusesOldConfig: a config.json that does not load (an earlier
// build's mode member) is exit 2 before the protocol starts, naming the file
// and the member, with nothing on stdout; `agentmesh mcp` does the same. Every
// other resolution failure still starts the server (choice 11).
func TestServeRefusesOldConfig(t *testing.T) {
	environ, cfgDir := testEnviron(t)
	t.Chdir(t.TempDir())
	if err := os.MkdirAll(cfgDir, 0o700); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(cfgDir, "config.json")
	if err := os.WriteFile(path, []byte(`{"profiles":{"default":{"mode":"local"}}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	code, out, errs := run([]string{"serve", "-identity", "quinn"}, environ)
	if code != 2 || out != "" || !strings.Contains(errs, path) || !strings.Contains(errs, "mode") {
		t.Fatalf("code %d, stdout %q, stderr %q", code, out, errs)
	}
}
