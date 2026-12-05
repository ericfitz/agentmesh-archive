//go:build e2eimage

package e2eimage_test

import (
	"testing"

	"github.com/ericfitz/agentmesh/internal/e2ekit"
)

// TestArazzoWorkflows runs the workflows of api/arazzo.yaml whose target is the
// image (internal/e2ekit) against the deployment; the seam workflows (the
// bridges and the human journeys) are internal/e2e's. Every request crosses
// the validating proxy, so TestMain's violation and Skipped checks cover these
// responses too. The file name sorts after mcponly_test.go: the package runs
// its tests in file-name order and TestSection24Sequence must run before
// anything has opened a session.
func TestArazzoWorkflows(t *testing.T) {
	e2ekit.RunWorkflows(t, e2ekit.Workflows(), map[string]*e2ekit.Target{"image": fx.target()})
}
