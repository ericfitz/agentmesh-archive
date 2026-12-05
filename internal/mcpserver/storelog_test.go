package mcpserver_test

import (
	"os"
	"strings"
	"testing"

	"github.com/ericfitz/agentmesh/internal/profile"
	"github.com/ericfitz/agentmesh/internal/storetest"
)

func init() { helperLocal = localOpener() }

// TestRunStoreLogsToMCPLog (issue #20): in agentmesh mcp the Store's
// read-normalization error goes to <data dir>/logs/mcp-<pid>.log, never to
// stderr. It stays on local mode (ADR 0030 plan 3 ruling 4): the Store is in
// the client's process only there; a server's Store logs in the server.
func TestRunStoreLogsToMCPLog(t *testing.T) {
	e := newTestEnv(t)
	// pat (the profile's identity) is an administrator holding a scope: every
	// call loads the principal.
	storetest.ScopedAdminRaw(t, profile.SQLitePath(e.Config.Profiles["default"], e.DataDir), "pat", "acme")

	r, stderr := helperSession(t, e)
	r.must(t, "register", nil)
	r.must(t, "list_channels", nil)

	files := logFiles(t, e)
	if len(files) != 1 {
		t.Fatalf("log files while running: %v", files)
	}
	var text string
	waitFor(t, "the normalization error in the MCP log", func() bool {
		b, err := os.ReadFile(files[0])
		text = string(b)
		return err == nil && strings.Contains(text, storetest.NormalizationError)
	})
	if !strings.Contains(text, `"identity":"pat"`) {
		t.Errorf("the MCP log's normalization error does not name pat: %s", text)
	}
	if err := r.CS.Close(); err != nil {
		t.Logf("close: %v", err)
	}
	if stderr.Len() != 0 {
		t.Errorf("the server wrote to stderr: %q", stderr.String())
	}
}
