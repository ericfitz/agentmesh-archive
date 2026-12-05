//go:build e2eimage

package e2eimage_test

import (
	"regexp"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/ericfitz/agentmesh/internal/e2ekit"
)

// --- TestExitCodeTable ---------------------------------------------------

// cell opens a fresh hintless session for pat, drained and closed when the
// subtest ends (after the processes it started are killed): a fresh session's
// cursor starts at the identity's acked mark, so an unacked message would wake
// every later cell's session.
func cell(t *testing.T) sessionInfo {
	t.Helper()
	s := openSession(t, fx.homeA, "pat")
	t.Cleanup(func() {
		drain(t, fx.homeA, s.Session)
		if r := run(fx.homeA, "session", "close", "-profile", "lab", "-identity", "pat", s.Session); r.Code != 0 {
			t.Errorf("closing cell session %s: exit %d, stderr %q", s.Session, r.Code, r.Stderr)
		}
	})
	return s
}

var (
	wakeLineRE = regexp.MustCompile(`^agentmesh: 1 new message\(s\) for pat(-\d+)? on general; call receive$`)
	wakeJSONRE = regexp.MustCompile(`^\{"seq":\d+,"count":1,"channels":\["general"\]\}\n$`)
)

func waitArgs(session string, extra ...string) []string {
	return append([]string{"wait", "-profile", "lab", "-identity", "pat", "-session", session}, extra...)
}

func watchArgs(session string) []string {
	return []string{"watch", "-profile", "lab", "-identity", "pat", "-session", session}
}

// expectExit fails unless p ends with code within d.
func expectExit(t *testing.T, what string, p *proc, want int, d time.Duration) {
	t.Helper()
	code, ok := p.Exited(d)
	if !ok || code != want {
		t.Fatalf("%s: exited %v with code %d, want %d within %v; stdout %q, stderr %q", what, ok, code, want, d, p.Out.String(), p.Errb.String())
	}
}

// settle gives a started command time to arm its watch before the test acts on
// it (a signal before the handler is installed would kill it outright).
func settle() { time.Sleep(1500 * time.Millisecond) }

// harnessGone runs `agentmesh args` under a helper harness and, once ready
// returns (the command is running), closes the helper. It returns the helper
// after the command recorded its exit code.
func harnessGone(t *testing.T, args []string, ready func(h *helper)) *helper {
	t.Helper()
	h := startHelper(t, fx.homeA, args...)
	ready(h)
	if code, ok := h.exitCode(); ok {
		t.Fatalf("the command ended (%s) before its harness did; output %q", code, h.out())
	}
	h.closeStdin()
	deadline := time.Now().Add(8 * time.Second)
	for time.Now().Before(deadline) {
		if _, ok := h.exitCode(); ok {
			return h
		}
		time.Sleep(50 * time.Millisecond)
	}
	t.Fatalf("the command did not end within 8 s of its harness: output %q", h.out())
	return nil
}

func TestExitCodeTable(t *testing.T) {
	home := fx.homeA

	t.Run("wait-0-woke", func(t *testing.T) {
		s := cell(t)
		p := startProc(t, home, waitArgs(s.Session, "-timeout", "30s")...)
		time.Sleep(300 * time.Millisecond)
		sendAs(t, fx.homeB, "sam", "wake", "-subject", "cell")
		expectExit(t, "wait", p, 0, 5*time.Second)
		if !wakeJSONRE.MatchString(p.Out.String()) {
			t.Fatalf("wait printed %q", p.Out.String())
		}
	})

	t.Run("wait-1-timeout", func(t *testing.T) {
		s := cell(t)
		p := startProc(t, home, waitArgs(s.Session, "-timeout", "1s")...)
		expectExit(t, "wait -timeout 1s", p, 1, 10*time.Second)
		if p.Out.String() != "" {
			t.Fatalf("stdout %q, want empty", p.Out.String())
		}
	})

	t.Run("wait-2-error", func(t *testing.T) {
		s := cell(t)
		p := startProc(t, home, waitArgs(s.Session, "-timeout", "5s", "-profile", "nosuch")...)
		expectExit(t, "wait -profile nosuch", p, 2, 10*time.Second)
		if !strings.Contains(p.Errb.String(), "agentmesh:") || p.Out.String() != "" {
			t.Fatalf("stdout %q, stderr %q", p.Out.String(), p.Errb.String())
		}
		// No -session and no state file for this harness (host C has none).
		r := run(fx.homeC, "wait", "-profile", "lab", "-identity", "kim", "-timeout", "5s")
		if r.Code != 2 || !strings.Contains(r.Stderr, "-session") || r.Stdout != "" {
			t.Fatalf("wait without -session: exit %d, stdout %q, stderr %q", r.Code, r.Stdout, r.Stderr)
		}
	})

	t.Run("wait-3-replaced", func(t *testing.T) {
		s := cell(t)
		first := startProc(t, home, waitArgs(s.Session, "-timeout", "30s")...)
		settle()
		second := startProc(t, home, waitArgs(s.Session, "-timeout", "30s")...)
		expectExit(t, "the replaced wait", first, 3, 2*time.Second)
		if first.Out.String() != "" || first.Errb.String() != "" {
			t.Fatalf("the replaced wait wrote stdout %q, stderr %q", first.Out.String(), first.Errb.String())
		}
		if !second.Running() {
			t.Fatalf("the replacing wait ended: %d, %q", second.Code, second.Errb.String())
		}
	})

	t.Run("wait-3-signal", func(t *testing.T) {
		s := cell(t)
		p := startProc(t, home, waitArgs(s.Session, "-timeout", "30s")...)
		settle()
		p.Signal(syscall.SIGINT)
		expectExit(t, "wait after SIGINT", p, 3, 5*time.Second)
		if p.Out.String() != "" {
			t.Fatalf("stdout %q, want empty", p.Out.String())
		}
	})

	t.Run("wait-4-harness-gone", func(t *testing.T) {
		s := cell(t)
		// The pre-watcher is replaced once the helper's wait has registered its
		// watch: its exit 3 proves the helper's command is running under the
		// helper before the helper is closed.
		pre := startProc(t, home, waitArgs(s.Session, "-timeout", "30s")...)
		settle()
		h := harnessGone(t, waitArgs(s.Session, "-timeout", "60s"), func(h *helper) {
			expectExit(t, "the pre-watcher", pre, 3, 10*time.Second)
		})
		if code, _ := h.exitCode(); code != "4" || h.out() != "" {
			t.Fatalf("wait after its harness: exit %q, stdout %q, want 4 and empty", code, h.out())
		}
	})

	t.Run("watch-2-error", func(t *testing.T) {
		s := cell(t)
		p := startProc(t, home, append(watchArgs(s.Session), "-profile", "nosuch")...)
		expectExit(t, "watch -profile nosuch", p, 2, 10*time.Second)
		if !strings.Contains(p.Errb.String(), "agentmesh:") || p.Out.String() != "" {
			t.Fatalf("stdout %q, stderr %q", p.Out.String(), p.Errb.String())
		}
	})

	t.Run("watch-3-replaced", func(t *testing.T) {
		s := cell(t)
		first := startProc(t, home, watchArgs(s.Session)...)
		settle()
		second := startProc(t, home, watchArgs(s.Session)...)
		expectExit(t, "the replaced watch", first, 3, 2*time.Second)
		if first.Out.String() != "" || first.Errb.String() != "" {
			t.Fatalf("the replaced watch wrote stdout %q, stderr %q", first.Out.String(), first.Errb.String())
		}
		if !second.Running() {
			t.Fatalf("the replacing watch ended: %d, %q", second.Code, second.Errb.String())
		}
	})

	t.Run("watch-3-signal", func(t *testing.T) {
		s := cell(t)
		p := startProc(t, home, watchArgs(s.Session)...)
		settle()
		p.Signal(syscall.SIGHUP)
		expectExit(t, "watch after SIGHUP", p, 3, 5*time.Second)
		if p.Out.String() != "" {
			t.Fatalf("stdout %q, want empty", p.Out.String())
		}
	})

	t.Run("watch-4-harness-gone", func(t *testing.T) {
		s := cell(t)
		// Readiness: a message waits before the watch is armed, so its first
		// wake line proves the command found its harness and is looping.
		sendAs(t, fx.homeB, "sam", "ready", "-subject", "cell")
		h := harnessGone(t, watchArgs(s.Session), func(h *helper) {
			deadline := time.Now().Add(10 * time.Second)
			for !strings.HasSuffix(h.out(), "\n") {
				if time.Now().After(deadline) {
					t.Fatal("the watch printed no wake line within 10 s")
				}
				time.Sleep(50 * time.Millisecond)
			}
		})
		code, _ := h.exitCode()
		lines := e2ekit.CompleteLines(h.out())
		if code != "4" || len(lines) != 1 || !wakeLineRE.MatchString(lines[0]) {
			t.Fatalf("watch after its harness: exit %q, stdout %q, want 4 and the one wake line", code, h.out())
		}
	})

	t.Run("watch-never-0-or-1", func(t *testing.T) {
		s := cell(t)
		sendAs(t, fx.homeB, "sam", "wake", "-subject", "cell")
		p := startProc(t, home, watchArgs(s.Session)...)
		lines := p.WaitLines(1, 10*time.Second)
		if len(lines) != 1 || !wakeLineRE.MatchString(lines[0]) {
			t.Fatalf("watch printed %q, want one wake line", p.Out.String())
		}
		time.Sleep(6 * time.Second) // watchMinGap (5 s) plus 1 s
		if !p.Running() {
			t.Fatalf("watch ended on its own with %d: stderr %q", p.Code, p.Errb.String())
		}
		p.Signal(syscall.SIGTERM)
		expectExit(t, "watch after SIGTERM", p, 3, 5*time.Second)
	})
}
