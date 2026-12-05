package cli

import (
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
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

// openWarnEnv returns an env whose SQLite file exists with mode 0644.
func openWarnEnv(t *testing.T) *testEnv {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("Windows has no Unix mode bits, so sqlite never warns about the database file's permissions")
	}
	e := newTestEnv(t)
	if _, code := tuiLocalUpAndQuit(t, e, "-identity", "eric", "-log-file", filepath.Join(t.TempDir(), "first.log")); code != 0 {
		t.Fatalf("first run exit %d", code)
	}
	db := filepath.Join(e.DataDir, "agentmesh.sqlite")
	if err := os.Chmod(db, 0o644); err != nil {
		t.Fatal(err)
	}
	return e
}

const openWarning = "readable or writable by other accounts"

func TestTUIOpenWarningOnStderrAndInLog(t *testing.T) {
	pinTUI(t, 80, 24)
	e := openWarnEnv(t)
	path := filepath.Join(t.TempDir(), "w.log")
	r, code := tuiLocalUpAndQuit(t, e, "-identity", "eric", "-log-file", path)
	if code != 0 {
		t.Fatalf("exit %d", code)
	}
	if !strings.Contains(r.stderr.String(), openWarning) {
		t.Errorf("stderr lacks the open warning: %q", r.stderr.String())
	}
	if b, _ := os.ReadFile(path); !strings.Contains(string(b), openWarning) {
		t.Errorf("log lacks the open warning: %q", b)
	}
}

func TestTUIOpenWarningWithUnwritableLog(t *testing.T) {
	pinTUI(t, 80, 24)
	e := openWarnEnv(t)
	blocker := filepath.Join(t.TempDir(), "file")
	if err := os.WriteFile(blocker, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	r, code := tuiLocalUpAndQuit(t, e, "-identity", "eric", "-log-file", filepath.Join(blocker, "x.log"))
	if code != 0 {
		t.Fatalf("exit %d", code)
	}
	if !strings.Contains(r.stderr.String(), openWarning) {
		t.Errorf("stderr lacks the open warning: %q", r.stderr.String())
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

// tuiLocalUpAndQuit starts the TUI on the local default profile as eric (the
// open-warning tests are local-mode only: they are about the SQLite file),
// waits for its session, quits and returns the exit code.
func tuiLocalUpAndQuit(t *testing.T, e *testEnv, args ...string) (*runningTUI, int) {
	t.Helper()
	sam := e.conn(t, "sam")
	r := startTUI(t, e, args...)
	tuiSessionUp(t, sam.Bus, "eric/macmini")
	return r, r.quit(t)
}
