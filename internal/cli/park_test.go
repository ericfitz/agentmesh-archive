package cli

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/ericfitz/agentmesh/internal/testkit"

	"github.com/ericfitz/agentmesh/internal/sessionstate"
)

func TestParkWithoutSessionExits2(t *testing.T) {
	e := newTestEnv(t)
	var so, se testkit.LockedBuffer
	if code := RunPark(context.Background(), nil, e.Environ, strings.NewReader(""), &so, &se); code != 2 || se.String() == "" {
		t.Fatalf("no state file: exit %d stderr %q", code, se.String())
	}
	var so2, se2 testkit.LockedBuffer
	if code := RunPark(context.Background(), []string{"-session", "nope"}, e.Environ, strings.NewReader(""), &so2, &se2); code != 2 || se2.String() == "" {
		t.Fatalf("-session nope: exit %d stderr %q", code, se2.String())
	}
	if code := RunPark(context.Background(), []string{"extra"}, e.Environ, strings.NewReader(""), &so2, &se2); code != 2 {
		t.Fatalf("extra argument: exit %d", code)
	}
}

func TestUnparkIsSilentAndExits0Always(t *testing.T) {
	e := newTestEnv(t)
	run := func(label string, args ...string) {
		t.Helper()
		var so, se testkit.LockedBuffer
		if code := RunUnpark(context.Background(), args, e.Environ, strings.NewReader("not json"), &so, &se); code != 0 || so.String() != "" || se.String() != "" {
			t.Fatalf("%s: exit %d stdout %q stderr %q", label, code, so.String(), se.String())
		}
	}
	logLines := func() string {
		b, _ := os.ReadFile(hookLogPath(e.DataDir))
		return string(b)
	}
	run("no state file")
	if l := logLines(); l != "" {
		t.Fatalf("no session for the harness is not a failure, but hook log has %q", l)
	}
	run("-session without a file", "-session", "nope")
	run("a bad flag", "-nope")
	if err := os.MkdirAll(sessionstate.Dir(e.DataDir), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(sessionstate.Dir(e.DataDir), "bad.json"), []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	run("an unreadable file", "-session", "bad")
	if logLines() == "" {
		t.Fatal("a real failure left no line in hook log")
	}
	if err := os.Remove(hookLogPath(e.DataDir)); err != nil {
		t.Fatal(err)
	}
	processTable = newFakeTable() // no harness found: errHarnessGone
	run("no harness")
	if l := logLines(); l != "" {
		t.Fatalf("a gone harness is not a failure, but hook log has %q", l)
	}
}

func TestInstallListsUnparkHookForEveryHarness(t *testing.T) {
	for _, h := range []string{"claude", "codex", "grok"} {
		e := newTestEnv(t)
		var out bytes.Buffer
		o := InstallOptions{Harness: h, DryRun: true, Home: e.Home, Environ: e.Environ, OS: "linux",
			LookPath: func(n string) (string, error) { return "/fake/" + n, nil }}
		if err := Install(o, &out); err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(out.String(), "UserPromptSubmit hook: agentmesh unpark") {
			t.Errorf("%s dry run lacks the UserPromptSubmit hook:\n%s", h, out.String())
		}
	}
}
