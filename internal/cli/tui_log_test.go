package cli

import (
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/ericfitz/agentmesh/internal/profile"
	"github.com/ericfitz/agentmesh/internal/testkit"
)

func TestTUILogFlagUsage(t *testing.T) {
	e := newTestEnv(t)
	var stderr testkit.LockedBuffer
	code := RunTUI(context.Background(), []string{"-log-file"}, e.Environ, strings.NewReader(""), io.Discard, &stderr)
	if code != 2 {
		t.Errorf("missing -log-file value: exit %d", code)
	}
}

// TestTUIFailedStartRemovesItsLog (issue #76 item 10): a start that fails
// before the screen leaves no tui-<pid>.log in the logs directory; a file named
// with -log-file stays.
func TestTUIFailedStartRemovesItsLog(t *testing.T) {
	pinTUI(t, 80, 24)
	e := newTestEnv(t)
	e.writeProfile(t, profile.Profile{Name: "lab", Mode: profile.ModeServer, Server: "http://127.0.0.1:1"}) // no oidc: the open fails
	def := filepath.Join(e.DataDir, "logs", fmt.Sprintf("tui-%d.log", os.Getpid()))
	var errb testkit.LockedBuffer
	if code := RunTUI(context.Background(), []string{"-profile", "lab"}, e.Environ, strings.NewReader(""), io.Discard, &errb); code != 2 {
		t.Fatalf("exit %d, stderr %q", code, errb.String())
	}
	if _, err := os.Stat(def); !os.IsNotExist(err) {
		t.Errorf("the failed start left %s: %v", def, err)
	}

	named := filepath.Join(t.TempDir(), "mine.log")
	errb = testkit.LockedBuffer{}
	if code := RunTUI(context.Background(), []string{"-profile", "lab", "-log-file", named}, e.Environ, strings.NewReader(""), io.Discard, &errb); code != 2 {
		t.Fatalf("exit %d, stderr %q", code, errb.String())
	}
	if _, err := os.Stat(named); err != nil {
		t.Errorf("a named log file was removed: %v", err)
	}
}
