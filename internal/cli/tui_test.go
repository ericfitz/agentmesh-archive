package cli

import (
	"context"
	"io"
	"strings"
	"testing"

	"github.com/ericfitz/agentmesh/internal/testkit"

	"github.com/ericfitz/agentmesh/internal/profile"
	"github.com/ericfitz/agentmesh/internal/tui"
)

// pinTUI pins the TUI's window size and the host name (macmini) for the test
// and restores them.
func pinTUI(t *testing.T, w, h int) {
	t.Helper()
	prevHost := osHostname
	osHostname = func() (string, error) { return "MacMini.local", nil }
	t.Cleanup(func() { osHostname = prevHost })
	prev := testTUIOptions
	testTUIOptions = func(o *tui.Options) { o.Width, o.Height = w, h }
	t.Cleanup(func() { testTUIOptions = prev })
}

func TestRunTUIServerIdentityFlagRefused(t *testing.T) {
	pinTUI(t, 80, 24)
	e := newTestEnv(t)
	e.writeProfile(t, profile.Profile{Name: "lab", Server: "http://127.0.0.1:1", OIDC: &profile.OIDC{Issuer: "https://idp.example", ClientID: "cid", RedirectPort: 8765, Scopes: []string{"openid"}}})
	var errb testkit.LockedBuffer
	code := RunTUI(context.Background(), []string{"-profile", "lab", "-identity", "eric"}, e.Environ, strings.NewReader(""), io.Discard, &errb)
	if code != 2 || !strings.Contains(errb.String(), "-identity does not apply: the identity comes from sign-in") {
		t.Fatalf("exit %d stderr %q", code, errb.String())
	}
}

func TestRunTUINoOIDCNamesDeployHuman(t *testing.T) {
	pinTUI(t, 80, 24)
	e := newTestEnv(t)
	e.writeProfile(t, profile.Profile{Name: "lab", Server: "http://127.0.0.1:1"})
	var errb testkit.LockedBuffer
	code := RunTUI(context.Background(), []string{"-profile", "lab"}, e.Environ, strings.NewReader(""), io.Discard, &errb)
	if code != 2 || !strings.Contains(errb.String(), "no oidc setting") || !strings.Contains(errb.String(), `"lab"`) || !strings.Contains(errb.String(), "agentmesh-deploy up -human EMAIL") {
		t.Fatalf("exit %d stderr %q", code, errb.String())
	}
}

func TestRunTUIUsageErrors(t *testing.T) {
	pinTUI(t, 80, 24)
	e := newTestEnv(t)
	cases := []struct {
		name string
		args []string
		code int
		want string // substring of stderr
	}{
		{"unknown profile", []string{"-profile", "nosuch"}, 2, "nosuch"},
		{"help", []string{"-h"}, 0, "-profile"},
		{"v1 -as", []string{"-as", "eric"}, 2, "-as"},
		{"v1 -config", []string{"-config", "x"}, 2, "-config"},
		{"positional", []string{"extra"}, 2, `"extra"`},
	}
	for _, c := range cases {
		var stderr testkit.LockedBuffer
		code := RunTUI(context.Background(), c.args, e.Environ, strings.NewReader(""), io.Discard, &stderr)
		if code != c.code || !strings.Contains(stderr.String(), c.want) {
			t.Errorf("%s: exit %d stderr %q, want exit %d naming %q", c.name, code, stderr.String(), c.code, c.want)
		}
	}
}
