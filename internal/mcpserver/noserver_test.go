package mcpserver_test

import (
	"path/filepath"
	"testing"

	"github.com/ericfitz/agentmesh/internal/bus"
)

// TestMCPStartsWithoutServer: after agentmesh install nothing listens on the
// server the profile names. The stdio server still starts, serves its tools and
// answers each call with a bus.Error whose code is unavailable (retryable),
// never a crash or a hang. newTestEnv's default profile is a server at
// http://127.0.0.1:1, where nothing listens.
func TestMCPStartsWithoutServer(t *testing.T) {
	e := newTestEnv(t)
	e.saveCredential(t, "pat")
	r, stderr := helperSession(t, e, "AGENTMESH_MCP_HELPER_LOGFILE="+filepath.Join(e.DataDir, "logs", "mcp-test.log"))
	tools, err := r.CS.ListTools(t.Context(), nil)
	if err != nil || len(tools.Tools) != toolCount {
		t.Fatalf("tools: %d, %v", len(tools.Tools), err)
	}
	for _, tool := range []string{"register", "list_channels", "health"} {
		_, be := r.call(t, tool, nil)
		if be == nil || be.Code != bus.CodeUnavailable {
			t.Errorf("%s: %v, want an unavailable bus.Error", tool, be)
		}
	}
	if stderr.Len() != 0 {
		t.Errorf("the server wrote to stderr: %q", stderr.String())
	}
}
