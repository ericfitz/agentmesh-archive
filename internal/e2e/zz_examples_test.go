//go:build !windows

package e2e_test

// TestRequestExamples (issue #35, plan Task 8) sends every request example of
// api/openapi.yaml to the e2e servers and checks the answer against the
// documented response, so the examples cannot rot. The table and the engine
// are internal/e2ekit's (examples.go); this file only names the targets.
//
// The file name sorts last in the package (tests run in file-name order, the
// package doc): the adminReset row wipes the bus data of fixture 1 and the
// rotateSigningKey row, the last, revokes the key that signed the replay's
// bearer. The test runs once per process: the fixtures are process-wide, so
// -count=2 fails at register.

import (
	"testing"

	"github.com/ericfitz/agentmesh/internal/e2ekit"
)

func TestRequestExamples(t *testing.T) {
	e2ekit.ReplayExamples(t, e2ekit.ExampleRows(), fixtureTargets())
}
