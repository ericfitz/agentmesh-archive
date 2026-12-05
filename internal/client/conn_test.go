package client

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/ericfitz/agentmesh/internal/testkit"
)

// TestOpenRefusesOldLocalConfig: a config.json an earlier build wrote (a
// profile with a mode member) fails Open with a ResolveError that names the file
// and the member, and nothing is created (the strict loader refuses it; ADR 0030
// plan 3 ruling 6).
func TestOpenRefusesOldLocalConfig(t *testing.T) {
	e := testkit.NewProfileEnv(t)
	path := filepath.Join(e.Config, "config.json")
	if err := os.WriteFile(path, []byte(`{"profiles":{"lab":{"mode":"local"}}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	_, err := Open(context.Background(), Options{Environ: e.Environ, Cwd: t.TempDir(), Profile: "lab", Identity: "pat"})
	var re *ResolveError
	if !errors.As(err, &re) || !strings.Contains(err.Error(), path) || !strings.Contains(err.Error(), "mode") {
		t.Fatalf("Open = %v (%T), want a ResolveError naming %s and mode", err, err, path)
	}
	matches, _ := filepath.Glob(filepath.Join(e.Data, "*"))
	if len(matches) != 0 {
		t.Fatalf("the data directory holds %v", matches)
	}
}
