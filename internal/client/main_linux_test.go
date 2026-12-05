package client

import (
	"os"
	"testing"

	"github.com/ericfitz/agentmesh/internal/pgtest"
)

// TestMain runs the tests through pgtest.Run: the server tests of this
// package use a schema of the test Postgres each.
func TestMain(m *testing.M) { os.Exit(pgtest.Run(m)) }
