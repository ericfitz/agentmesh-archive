package e2ekit

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"github.com/getkin/kin-openapi/openapi3"
)

// RepoRoot is the module root: the nearest directory at or above the working
// directory that holds go.mod.
func RepoRoot() (string, error) {
	dir, err := os.Getwd()
	if err != nil {
		return "", err
	}
	for {
		if _, err := os.Stat(filepath.Join(dir, "go.mod")); err == nil {
			return dir, nil
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return "", errors.New("e2ekit: no go.mod above the working directory")
		}
		dir = parent
	}
}

// LoadSpec reads api/openapi.yaml from the tree at repoRoot and clears Servers,
// as server.Spec does for the embedded copy (internal/e2e's
// TestLoadSpecEqualsEmbedded asserts they agree).
func LoadSpec(repoRoot string) (*openapi3.T, error) {
	doc, err := openapi3.NewLoader().LoadFromFile(filepath.Join(repoRoot, "api", "openapi.yaml"))
	if err != nil {
		return nil, fmt.Errorf("e2ekit: load api/openapi.yaml: %w", err)
	}
	doc.Servers = nil
	return doc, nil
}
