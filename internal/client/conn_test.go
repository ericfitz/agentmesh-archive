package client

import (
	"context"
	"errors"
	"path/filepath"
	"testing"

	"github.com/ericfitz/agentmesh/internal/profile"
	"github.com/ericfitz/agentmesh/internal/testkit"
)

// TestOpenRefusesLocalMode: a profile of mode local is a ResolveError with the
// message that names the way to a local server, and nothing is created (Task 19
// removes the mode with the branch).
func TestOpenRefusesLocalMode(t *testing.T) {
	e := testkit.NewProfileEnv(t)
	e.Save(t, profile.Profile{Name: "lab", Mode: profile.ModeLocal})
	_, err := Open(context.Background(), Options{Environ: e.Environ, Cwd: t.TempDir(), Profile: "lab", Identity: "pat"})
	const want = `profile "lab": mode "local" is not supported: every profile is a server profile (agentmesh-deploy up starts a local server)`
	var re *ResolveError
	if !errors.As(err, &re) || err.Error() != want {
		t.Fatalf("Open = %v, want a ResolveError %q", err, want)
	}
	matches, _ := filepath.Glob(filepath.Join(e.Data, "*"))
	if len(matches) != 0 {
		t.Fatalf("the data directory holds %v", matches)
	}
}
