package tui

import (
	"os"
	"testing"

	"github.com/ericfitz/agentmesh/internal/pgtest"
)

// TestMain runs the package's tests through pgtest.Run: the fixture's core
// opens a Postgres schema per test (Linux builds only).
func TestMain(m *testing.M) { os.Exit(pgtest.Run(m)) }
