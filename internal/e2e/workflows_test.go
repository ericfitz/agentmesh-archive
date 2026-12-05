//go:build !windows

package e2e_test

import (
	"testing"

	"github.com/ericfitz/agentmesh/internal/e2ekit"
)

// The file name sorts after mcponly_test.go and slack_test.go: the package
// runs its tests in file-name order and TestSection24Sequence must run before
// anything has opened a session (the package doc).

// TestArazzoWorkflows runs the workflows of api/arazzo.yaml (the journeys of
// docs/journeys.md as fifteen workflows, internal/e2ekit) against both e2e
// fixtures: the agentmesh-server binary (no Slack, target image) and the
// in-process server with the Slack fake (target seam). Every request crosses
// the validating proxy, so runMain's violation and Skipped checks cover these
// responses too.
func TestArazzoWorkflows(t *testing.T) {
	e2ekit.RunWorkflows(t, e2ekit.Workflows(), fixtureTargets())
}
