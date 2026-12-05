package cli

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
)

func TestRotateSignsIn(t *testing.T) {
	e := newTestEnv(t)
	hs := startHumanServer(t, e, "lab")
	ctx := context.Background()
	for _, args := range [][]string{
		{"admins", "add", "-issuer", "corp", "-email", "eric@corp.example"},
		{"admins", "add", "-identity", "sam"},
	} {
		if code, out := hs.srv.admin(ctx, []string{"-set", hs.set}, args...); code != 0 {
			t.Fatalf("%v: %d %s", args, code, out)
		}
	}
	run := runner(e, RunSigningKeys)
	code, out, er := run("rotate", "-profile", "lab")
	if code != 0 {
		t.Fatalf("rotate: %d %s", code, er)
	}
	if n := hs.browser.opened.Load(); n != 1 {
		t.Fatalf("%d browser opens, want 1", n)
	}
	var rot struct {
		Current struct{ Thumbprint, State string } `json:"current"`
	}
	if err := json.Unmarshal([]byte(out), &rot); err != nil || rot.Current.Thumbprint == "" || rot.Current.State != "current" {
		t.Fatalf("rotate out %q: %v", out, err)
	}
	// The session is cached: a second rotate signs in without the browser.
	if code, _, er := run("rotate", "-profile", "lab"); code != 0 || hs.browser.opened.Load() != 1 {
		t.Fatalf("second rotate: %d %s (opens %d)", code, er, hs.browser.opened.Load())
	}
	// list keeps the agent's credential.
	code, out, er = run("list", "-profile", "lab", "-identity", "sam")
	if code != 0 || !strings.Contains(out, `"keys"`) {
		t.Fatalf("list: %d %q %s", code, out, er)
	}
}
