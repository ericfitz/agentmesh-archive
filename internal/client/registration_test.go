package client

import (
	"context"
	"errors"
	"os"
	"strings"
	"testing"

	"github.com/ericfitz/agentmesh/internal/auth/keys"
	"github.com/ericfitz/agentmesh/internal/profile"
	"github.com/ericfitz/agentmesh/internal/testkit"
)

// TestRegisterHasNoLocalRefusal: register has no local-profile branch (ADR 0030
// Proposal 8): on a defined profile it goes on to the server, and the refusal
// text of the old branch is gone from the package (rg over the tree is the
// task's check; a test that walks the module would need a testInputs row).
func TestRegisterHasNoLocalRefusal(t *testing.T) {
	e := testkit.NewProfileEnv(t)
	e.Save(t, profile.Profile{Name: "default", Server: "http://127.0.0.1:1"})
	_, err := RegisterIdentity(context.Background(), RegisterRequest{Options: Options{Profile: "default", Identity: "pat", Environ: e.Environ, Cwd: t.TempDir()}, Algorithm: keys.EdDSA})
	if err == nil {
		t.Fatal("register against a closed port succeeded")
	}
	var re *ResolveError
	if errors.As(err, &re) {
		t.Fatalf("a defined profile is refused before the server: %v", err)
	}
	body, err := os.ReadFile("registration.go")
	if err != nil {
		t.Fatal(err)
	}
	if needle := "a local profile needs " + "no registration"; strings.Contains(string(body), needle) {
		t.Errorf("registration.go still holds %q", needle)
	}
}

// TestRegisterIdentityUsageErrors: every usage error is a *ResolveError with
// today's text.
func TestRegisterIdentityUsageErrors(t *testing.T) {
	e := testkit.NewProfileEnv(t)
	e.Save(t, profile.Profile{Name: "default", Server: "http://127.0.0.1:1"}, profile.Profile{Name: "lab", Server: "http://127.0.0.1:1"})
	cases := []struct {
		name string
		o    Options
		want string
	}{
		{"undefined without server", Options{Profile: "nope", Identity: "pat"}, `profile "nope" is not defined in `},
		{"server disagrees", Options{Profile: "lab", Identity: "pat", Server: "http://127.0.0.1:2"}, `profile "lab" uses server http://127.0.0.1:1; -server http://127.0.0.1:2 disagrees`},
		{"no identity", Options{Profile: "lab"}, "identity is required"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			c.o.Environ, c.o.Cwd = e.Environ, t.TempDir()
			_, err := RegisterIdentity(context.Background(), RegisterRequest{Options: c.o, Algorithm: keys.EdDSA})
			var re *ResolveError
			if !errors.As(err, &re) || !strings.Contains(err.Error(), c.want) {
				t.Fatalf("err %v (%T), want a ResolveError containing %q", err, err, c.want)
			}
		})
	}
	t.Run("unknown algorithm", func(t *testing.T) {
		_, err := RegisterIdentity(context.Background(), RegisterRequest{Options: Options{Environ: e.Environ, Cwd: t.TempDir(), Profile: "lab", Identity: "pat"}, Algorithm: "RS256"})
		var re *ResolveError
		if !errors.As(err, &re) || !strings.Contains(err.Error(), "EdDSA or ES256") {
			t.Fatalf("err %v", err)
		}
	})
}
