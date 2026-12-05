//go:build !windows

package e2e_test

import (
	"testing"

	"github.com/ericfitz/agentmesh/internal/e2ekit"
)

// The file name sorts after slack_test.go and human_test.go: the package runs
// its tests in file-name order.

// TestArazzoWorkflows runs the workflows of api/arazzo.yaml whose target is the
// seam (the in-process server with the Slack fake: the bridges, the human
// journeys, and register-and-login and admin-bootstrap, which run on both
// servers) through internal/e2ekit. The image's workflows are
// internal/e2eimage's. Every request crosses the validating proxy, so
// runMain's violation and Skipped checks cover these responses too.
func TestArazzoWorkflows(t *testing.T) {
	e2ekit.RunWorkflows(t, e2ekit.Workflows(), fixtureTargets())
}
