//go:build !windows

package e2e_test

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"

	"github.com/ericfitz/agentmesh/internal/e2ekit"
	"github.com/ericfitz/agentmesh/internal/server"
)

// TestLoadSpecEqualsEmbedded: e2ekit.LoadSpec (which reads api/openapi.yaml
// from the tree, so a client-clean package needs no internal/gen/spec) gives
// the same document as the copy embedded in the server, server.Spec.
func TestLoadSpecEqualsEmbedded(t *testing.T) {
	root, err := e2ekit.RepoRoot()
	if err != nil {
		t.Fatal(err)
	}
	loaded, err := e2ekit.LoadSpec(root)
	if err != nil {
		t.Fatal(err)
	}
	a, err := json.Marshal(loaded)
	if err != nil {
		t.Fatal(err)
	}
	b, err := json.Marshal(server.Spec())
	if err != nil {
		t.Fatal(err)
	}
	var da, db any
	if err := json.Unmarshal(a, &da); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(b, &db); err != nil {
		t.Fatal(err)
	}
	lowerOperationIDs(db) // the one known difference (see lowerOperationIDs)
	if !reflect.DeepEqual(da, db) {
		t.Fatalf("LoadSpec and server.Spec differ (%d and %d bytes as JSON)", len(a), len(b))
	}
	if len(loaded.Servers) != 0 {
		t.Fatalf("LoadSpec left Servers %v", loaded.Servers)
	}
}

// lowerOperationIDs lower-cases the first letter of every operationId of a
// decoded document: the embedded copy's start upper case (the generator's
// transform) and the file's own start lower case, which the replay handles
// (e2ekit's specOps) and this test normalizes.
func lowerOperationIDs(doc any) {
	paths, _ := doc.(map[string]any)["paths"].(map[string]any)
	for _, item := range paths {
		ops, _ := item.(map[string]any)
		for _, o := range ops {
			op, _ := o.(map[string]any)
			if id, ok := op["operationId"].(string); ok && id != "" {
				op["operationId"] = strings.ToLower(id[:1]) + id[1:]
			}
		}
	}
}
