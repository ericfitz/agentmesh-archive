//go:build e2eimage

package e2eimage_test

import (
	"context"
	"encoding/json"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"github.com/ericfitz/agentmesh/internal/e2ekit"
	"github.com/ericfitz/agentmesh/internal/testkit"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// --- background processes ------------------------------------------------

// proc is a command that is still running (e2ekit.Proc).
type proc = e2ekit.Proc

// startProc starts the agentmesh binary under home. It is killed when t ends, so a long
// running process belongs to the t of the test that outlives its steps.
func startProc(t *testing.T, home string, args ...string) *proc {
	t.Helper()
	return e2ekit.StartProc(t, binPath, home, args...)
}

// --- helpers over the commands -------------------------------------------

type sessionInfo struct {
	Session     string `json:"session"`
	DisplayName string `json:"display_name"`
	ResumeToken string `json:"resume_token"`
}

func decode(t testing.TB, s string, v any) {
	t.Helper()
	if err := json.Unmarshal([]byte(s), v); err != nil {
		t.Fatalf("not JSON (%v): %q", err, s)
	}
}

func openSession(t testing.TB, home, identity string) sessionInfo {
	t.Helper()
	r := mustRun(t, home, "session", "open", "-profile", "lab", "-identity", identity)
	var s sessionInfo
	decode(t, r.Stdout, &s)
	if s.Session == "" || s.DisplayName == "" {
		t.Fatalf("session open printed %q", r.Stdout)
	}
	return s
}

// sendAs sends from identity on general and returns the seq. Flags precede the
// positional channel and content.
func sendAs(t testing.TB, home, identity, content string, flags ...string) int64 {
	t.Helper()
	args := append([]string{"send", "-profile", "lab", "-identity", identity}, flags...)
	r := mustRun(t, home, append(args, "general", content)...)
	var res struct {
		Seq int64 `json:"seq"`
	}
	decode(t, r.Stdout, &res)
	if res.Seq == 0 {
		t.Fatalf("send printed %q", r.Stdout)
	}
	return res.Seq
}

type receipt struct {
	Messages []struct {
		Seq     int64  `json:"seq"`
		Subject string `json:"subject"`
		Sender  string `json:"sender"`
	} `json:"messages"`
	Batch      string `json:"batch"`
	AckIgnored bool   `json:"ack_ignored"`
}

func receiveOn(t testing.TB, home, session, ack string) receipt {
	t.Helper()
	args := []string{"receive", "-profile", "lab", "-identity", "pat", "-session", session}
	if ack != "" {
		args = append(args, "-ack", ack)
	}
	r := mustRun(t, home, args...)
	var rc receipt
	decode(t, r.Stdout, &rc)
	return rc
}

// drain receives and acknowledges everything pending on session, so a message
// sent by a cell cannot wake a later cell's session.
func drain(t testing.TB, home, session string) {
	t.Helper()
	ack := ""
	for range 10 {
		r := receiveOn(t, home, session, ack)
		if r.Batch == "" {
			return
		}
		ack = r.Batch
	}
	t.Fatalf("session %s: still receiving after 10 batches", session)
}

func dataDir(home string) string { return filepath.Join(home, ".local", "share", "agentmesh") }
func configDir(home string) string {
	return filepath.Join(home, ".config", "agentmesh")
}

// --- TestSection24Sequence -----------------------------------------------

type mcpProc struct {
	cs     *mcp.ClientSession
	cmd    *exec.Cmd
	stderr *testkit.LockedBuffer
}

func spawnMCP(t *testing.T, home string) *mcpProc {
	t.Helper()
	cmd := exec.Command(binPath, "mcp", "-profile", "lab", "-identity", "pat")
	cmd.Env = e2ekit.Environ(home)
	p := &mcpProc{cmd: cmd, stderr: &testkit.LockedBuffer{}}
	cmd.Stderr = p.stderr
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	cs, err := mcp.NewClient(&mcp.Implementation{Name: "claude-code", Version: "e2e"}, nil).Connect(ctx, &mcp.CommandTransport{Command: cmd}, nil)
	if err != nil {
		t.Fatalf("connect to agentmesh mcp: %v (stderr %q)", err, p.stderr.String())
	}
	p.cs = cs
	return p
}

// call invokes a tool and decodes the text content into v.
func (p *mcpProc) call(t testing.TB, name string, args map[string]any, v any) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	res, err := p.cs.CallTool(ctx, &mcp.CallToolParams{Name: name, Arguments: args})
	if err != nil {
		t.Fatalf("%s: %v", name, err)
	}
	if len(res.Content) == 0 {
		t.Fatalf("%s: no content", name)
	}
	tc, ok := res.Content[0].(*mcp.TextContent)
	if !ok {
		t.Fatalf("%s: content is %T", name, res.Content[0])
	}
	if res.IsError {
		t.Fatalf("%s: tool error %s", name, tc.Text)
	}
	if err := json.Unmarshal([]byte(tc.Text), v); err != nil {
		t.Fatalf("%s: not JSON (%v): %q", name, err, tc.Text)
	}
}

type registered struct {
	Session     string `json:"session"`
	DisplayName string `json:"display_name"`
	Resumed     bool   `json:"resumed"`
}
