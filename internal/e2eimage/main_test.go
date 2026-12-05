//go:build e2eimage

// Package e2eimage_test is the black-box suite of ADR 0030 plan 3 Task 28: the
// three client binaries (agentmesh, agentmesh-mcponly and agentmesh-deploy,
// built from the working tree) driven against the server in the container
// image, which agentmesh-deploy starts with its own Postgres (and Dex, for the
// human administrator). It is client-clean: it links no server package, reads
// api/openapi.yaml from the tree for response validation, and reaches the
// server only over its published port and through `agentmesh-deploy admin`. It
// is not part of make verify and not a pre-push check (Eric's decision 2): the
// release preflight (`make e2e-image`) and a hand run are its only runs.
//
// The deployment is enrollment mode, so no client step can register without a
// token: that is the "another host" condition. Hosts A and B are two HOME
// directories; host C is a third with no session state file.
//
// TestSection24Sequence is declared first in the first file that holds a test
// of the package (the files sort by name: helper_test.go holds only the helper
// process), and the tests run in file order (-shuffle is not used), so its
// display-name assertions hold: nothing has opened a session for pat before it.
// With Docker unreachable TestMain exits 1: a skip is not a pass.
package e2eimage_test

import (
	"fmt"
	"os"
	"strings"
	"testing"

	"github.com/ericfitz/agentmesh/internal/e2ekit"
)

// helperEnv marks the child process of startHelper (helper_test.go).
const helperEnv = "AGENTMESH_E2E_HELPER"

var (
	binPath    string // the built agentmesh
	mcpOnlyBin string // the built agentmesh-mcponly
	deployBin  string // the built agentmesh-deploy
	fx         *fixture
)

func TestMain(m *testing.M) {
	if os.Getenv(helperEnv) == "1" {
		os.Exit(m.Run()) // the child of startHelper: no build, no deployment
	}
	os.Exit(runMain(m))
}

func runMain(m *testing.M) int {
	if err := dockerReachable(); err != nil {
		fmt.Fprintln(os.Stderr, "e2eimage:", err)
		return 1
	}
	sweepDead()
	root, err := os.MkdirTemp("", fmt.Sprintf("agentmesh-e2eimage-%d-", os.Getpid()))
	if err != nil {
		fmt.Fprintln(os.Stderr, "e2eimage:", err)
		return 1
	}
	defer func() { _ = os.RemoveAll(root) }() // after the purge below: the deployments' state lives under it
	bins, err := e2ekit.BuildBinaries(root, map[string]string{
		"agentmesh":         ".",
		"agentmesh-mcponly": "./cmd/agentmesh-mcponly",
		"agentmesh-deploy":  "./cmd/agentmesh-deploy",
	})
	if err != nil {
		fmt.Fprintln(os.Stderr, "e2eimage:", err)
		return 1
	}
	binPath, mcpOnlyBin, deployBin = bins["agentmesh"], bins["agentmesh-mcponly"], bins["agentmesh-deploy"]
	var code int
	fx, err = startFixture(root)
	if err != nil {
		fmt.Fprintln(os.Stderr, "e2eimage: fixture:", err)
		code = 1
	} else {
		code = m.Run()
	}
	return teardown(code)
}

// teardown stops the fixture, removes every deployment and returns the exit code: 1 when a deployment is still
// listed afterwards, when a response failed validation or when one matched no operation.
func teardown(code int) int {
	if fx != nil {
		fx.Close()
		if fx.closeProxy != nil {
			fx.closeProxy() // every response is validated before the checks below
		}
	}
	if problems := purgeAll(); len(problems) != 0 {
		fmt.Fprintf(os.Stderr, "e2eimage: removing the deployments:\n  %s\n", strings.Join(problems, "\n  "))
		code = 1
	}
	if fx == nil {
		return code
	}
	if v := fx.violations.all(); len(v) != 0 {
		fmt.Fprintf(os.Stderr, "e2eimage: %d response validation failures:\n", len(v))
		for _, e := range v {
			fmt.Fprintln(os.Stderr, "  "+e)
		}
		code = 1
	}
	// No step sends a request outside the document, so an unrouted one is a mistyped path that the checker
	// counted and never reported.
	if fx.check != nil {
		if n := fx.check.Skipped(); n != 0 {
			fmt.Fprintf(os.Stderr, "e2eimage: %d responses matched no operation of the document, want 0\n", n)
			code = 1
		}
	}
	return code
}
