//go:build e2eimage

package e2eimage_test

// TestRequestExamples (issue #35, plan Task 8) sends every request example
// whose row targets the image to the deployment and checks the answer against
// the documented response, so the examples cannot rot. The table and the engine
// are internal/e2ekit's (examples.go); the seam rows are internal/e2e's.
//
// The file name sorts last in the package (tests run in file-name order): the
// adminReset row wipes the bus data of the deployment and the rotateSigningKey
// row, the last, revokes the key that signed the replay's bearer. The test runs
// once per process: the deployment is process-wide, so -count=2 fails at
// register.

import (
	"testing"

	"github.com/ericfitz/agentmesh/internal/e2ekit"
)

func TestRequestExamples(t *testing.T) {
	e2ekit.ReplayExamples(t, e2ekit.ExampleRows(), map[string]*e2ekit.Target{"image": fx.target()})
}
