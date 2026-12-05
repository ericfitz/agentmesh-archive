package mcpserver_test

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/ericfitz/agentmesh/internal/client"
	"github.com/ericfitz/agentmesh/internal/mcpserver"
	"github.com/ericfitz/agentmesh/internal/procs"
)

// errTable is a procs.Table whose every lookup fails with something other
// than procs.ErrGone.
type errTable struct{}

func (errTable) Parent(int) (int, error)      { return 0, errors.New("process table unsupported") }
func (errTable) Comm(int) (string, error)     { return "", errors.New("process table unsupported") }
func (errTable) StartTime(int) (int64, error) { return 0, errors.New("process table unsupported") }

// runTests runs the tests; a Linux build replaces it with pgtest.Run
// (serverenv_linux_test.go).
var runTests = func(m *testing.M) int { return m.Run() }

// helperLocal opens a local profile in the helper process; only the tests that
// assert a local-mode behavior set it (storelog_test.go).
var helperLocal client.LocalOpener

// TestMain turns the test binary into the stdio MCP server when
// AGENTMESH_MCP_HELPER is set (v1 integration_test.go's pattern).
func TestMain(m *testing.M) {
	if os.Getenv("AGENTMESH_MCP_HELPER") == "1" {
		o := mcpserver.Options{Client: client.Options{Environ: os.Environ(), Local: helperLocal}, Edition: mcpserver.EditionFull}
		switch os.Getenv("AGENTMESH_MCP_HELPER_TABLE") {
		case "error":
			o.Table = errTable{}
		case "sweep":
			o.Table = sweepTable{}
		}
		o.LogFile = os.Getenv("AGENTMESH_MCP_HELPER_LOGFILE")
		if err := mcpserver.Run(context.Background(), o); err != nil {
			os.Exit(1)
		}
		os.Exit(0)
	}
	// Run from an empty directory: the server finds the nearest
	// .local/agentmesh.json from the working directory (the helper inherits
	// it), so a checkout where `agentmesh config` has run would otherwise select
	// its profile.
	dir, err := os.MkdirTemp("", "agentmesh-mcpserver-test-")
	if err == nil {
		err = os.Chdir(dir)
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "TestMain:", err)
		os.Exit(1)
	}
	code := runTests(m)
	_ = os.RemoveAll(dir)
	os.Exit(code)
}

// helperSession starts the helper process over e and connects an SDK client
// named claude-code 2.0.0 through the stdio command transport.
func helperSession(t *testing.T, e *testEnv, extraEnv ...string) (*running, *syncBuf) {
	t.Helper()
	cmd := exec.Command(os.Args[0], "-test.run=^$")
	cmd.Env = append(append([]string{"AGENTMESH_MCP_HELPER=1"}, e.Environ...), extraEnv...)
	stderr := &syncBuf{}
	cmd.Stderr = stderr
	c := mcp.NewClient(&mcp.Implementation{Name: "claude-code", Version: "2.0.0"}, nil)
	cs, err := c.Connect(context.Background(), &mcp.CommandTransport{Command: cmd}, nil)
	if err != nil {
		t.Fatalf("connect: %v (stderr %q)", err, stderr.String())
	}
	r := &running{CS: cs}
	t.Cleanup(func() { _ = cs.Close() })
	return r, stderr
}

func logFiles(t *testing.T, e *testEnv) []string {
	t.Helper()
	m, err := filepath.Glob(filepath.Join(e.DataDir, "logs", "mcp-*.log"))
	if err != nil {
		t.Fatal(err)
	}
	return m
}

func waitFor(t *testing.T, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		if cond() {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for %s", what)
}

// sweepTable answers procs.ErrGone for pid 2147483000 and a non-ErrGone error
// for every other pid.
type sweepTable struct{}

func (sweepTable) Parent(int) (int, error)  { return 0, errors.New("unsupported") }
func (sweepTable) Comm(int) (string, error) { return "", errors.New("unsupported") }
func (sweepTable) StartTime(pid int) (int64, error) {
	if pid == 2147483000 {
		return 0, procs.ErrGone
	}
	return 0, errors.New("process table unsupported")
}

// syncBuf is a bytes.Buffer safe for the exec copier goroutine and the test.
// It stays local: testkit.LockedBuffer has no Len (one type needs it).
type syncBuf struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (s *syncBuf) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.Write(p)
}

func (s *syncBuf) Len() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.Len()
}

func (s *syncBuf) String() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.String()
}
