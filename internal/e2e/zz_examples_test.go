//go:build !windows

package e2e_test

// TestRequestExamples (issue #35, plan Task 8) sends the request examples whose
// row targets the seam (the bridges rows, and the createChannel and createTask
// rows, which also run here so a routine package detects a changed example)
// to the in-process server and checks the answer against the documented
// response. The table and the engine are internal/e2ekit's (examples.go); the
// image rows are internal/e2eimage's, and the coverage of the table over the
// document is internal/e2ekit's TestExampleRowsCoverage.
//
// The file name sorts last in the package. The test runs once per process: the
// fixture is process-wide, so -count=2 fails at register.

import (
	"testing"

	"github.com/ericfitz/agentmesh/internal/e2ekit"
)

func TestRequestExamples(t *testing.T) {
	e2ekit.ReplayExamples(t, e2ekit.ExampleRows(), fixtureTargets())
}
