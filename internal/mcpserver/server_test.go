package mcpserver_test

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/ericfitz/agentmesh/internal/auth/keys"
	"github.com/ericfitz/agentmesh/internal/bus"
	"github.com/ericfitz/agentmesh/internal/client"
	"github.com/ericfitz/agentmesh/internal/credential"
	"github.com/ericfitz/agentmesh/internal/mcpserver"
	"github.com/ericfitz/agentmesh/internal/procs"
	"github.com/ericfitz/agentmesh/internal/profile"
)

// testEnv is a temp HOME, config dir and data dir with a server profile
// `default` at http://127.0.0.1:1, a port nothing listens on, whose identity is
// pat: a native test that dials by mistake fails at once and never reaches a
// developer's deployment on port 8420. The tests that need a server use
// serverEnv (serverenv_linux_test.go), which points the profile at a real one.
type testEnv struct {
	Home, ConfigDir, DataDir string
	Environ                  []string
	Config                   profile.Config
	Now                      func() time.Time // the clients' clock; nil: time.Now
}

func newTestEnv(t *testing.T) *testEnv {
	t.Helper()
	root := t.TempDir()
	e := &testEnv{Home: root + "/home", ConfigDir: root + "/config", DataDir: root + "/data"}
	for _, d := range []string{e.Home, e.ConfigDir, e.DataDir} {
		if err := os.MkdirAll(d, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	e.Environ = []string{"HOME=" + e.Home, "AGENTMESH_CONFIG_DIR=" + e.ConfigDir, "AGENTMESH_DATA_DIR=" + e.DataDir, "PATH=" + os.Getenv("PATH")}
	e.Config = profile.Config{Path: e.ConfigDir + "/config.json", Profiles: map[string]profile.Profile{
		"default": {Name: "default", Mode: profile.ModeServer, Server: "http://127.0.0.1:1", Identity: "pat"},
	}}
	if err := e.Config.Save(); err != nil {
		t.Fatal(err)
	}
	return e
}

// clientOptions are the client.Options every server and conn in a test use.
func (e *testEnv) clientOptions() client.Options {
	return client.Options{Environ: e.Environ, Cwd: e.Home, Now: e.Now}
}

// saveCredential writes a generated key for identity under the default
// profile: the credential a registered client holds, which lets client.Open
// build its Bus without a server to register with.
func (e *testEnv) saveCredential(t *testing.T, identity string) {
	t.Helper()
	k, err := keys.Generate(keys.EdDSA)
	if err != nil {
		t.Fatal(err)
	}
	if err := (credential.Store{Dir: profile.CredentialDir(e.ConfigDir, "default")}).Save(identity, k); err != nil {
		t.Fatal(err)
	}
}

type fakeProc struct {
	ppid  int
	start int64
	comm  string
}

// fakeTable is a procs.Table over a map; an unknown pid answers procs.ErrGone.
type fakeTable struct {
	mu     sync.Mutex
	procs  map[int]fakeProc
	errAll error
}

func newFakeTable() *fakeTable {
	t := &fakeTable{procs: map[int]fakeProc{}}
	t.set(10, 1, 5, "claude")
	t.set(42, 10, 7, "agentmesh")
	t.set(43, 10, 8, "agentmesh")
	t.set(44, 10, 9, "agentmesh")
	return t
}

func (f *fakeTable) set(pid, ppid int, start int64, comm string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.procs[pid] = fakeProc{ppid, start, comm}
}

func (f *fakeTable) get(pid int) (fakeProc, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.errAll != nil {
		return fakeProc{}, f.errAll
	}
	p, ok := f.procs[pid]
	if !ok {
		return fakeProc{}, procs.ErrGone
	}
	return p, nil
}

func (f *fakeTable) Parent(pid int) (int, error)  { p, err := f.get(pid); return p.ppid, err }
func (f *fakeTable) Comm(pid int) (string, error) { p, err := f.get(pid); return p.comm, err }
func (f *fakeTable) StartTime(pid int) (int64, error) {
	p, err := f.get(pid)
	return p.start, err
}

// running is one in-process MCP server with a connected SDK client.
type running struct {
	Opts  mcpserver.Options
	Close func() error
	CS    *mcp.ClientSession
}

// startServer builds a server for env (Self 42 under the fake harness 10 unless
// tune changes it) and connects an in-memory SDK client named clientName.
func startServer(t *testing.T, e *testEnv, tbl *fakeTable, clientName string, tune ...func(*mcpserver.Options)) *running {
	t.Helper()
	o := mcpserver.Options{Client: e.clientOptions(), Table: tbl, Self: 42, Edition: mcpserver.EditionFull}
	for _, f := range tune {
		f(&o)
	}
	ctx := context.Background()
	srv, closeFn, err := mcpserver.NewServer(ctx, o)
	if err != nil {
		t.Fatalf("NewServer: %v", err)
	}
	st, ct := mcp.NewInMemoryTransports()
	ss, err := srv.Connect(ctx, st, nil)
	if err != nil {
		t.Fatal(err)
	}
	cs, err := mcp.NewClient(&mcp.Implementation{Name: clientName, Version: "0.1"}, nil).Connect(ctx, ct, nil)
	if err != nil {
		t.Fatal(err)
	}
	r := &running{Opts: o, Close: closeFn, CS: cs}
	// closeFn closes the server's Conn and its SQLite file, which Windows
	// would otherwise keep t.TempDir's RemoveAll from deleting; closing a
	// server the test already closed is a no-op.
	t.Cleanup(func() { _ = cs.Close(); _ = ss.Close(); _ = closeFn() })
	return r
}

// call invokes a tool and returns the decoded JSON object on success, or the
// decoded bus.Error on a tool failure.
func (r *running) call(t *testing.T, name string, args map[string]any) (map[string]any, *bus.Error) {
	t.Helper()
	res, err := r.CS.CallTool(context.Background(), &mcp.CallToolParams{Name: name, Arguments: args})
	if err != nil {
		t.Fatalf("%s: transport error %v", name, err)
	}
	if len(res.Content) != 1 {
		t.Fatalf("%s: %d content items", name, len(res.Content))
	}
	text := res.Content[0].(*mcp.TextContent).Text
	if res.IsError {
		var be bus.Error
		if err := json.Unmarshal([]byte(text), &be); err != nil || be.Code == "" {
			t.Fatalf("%s: failure is not a bus.Error envelope: %q", name, text)
		}
		return nil, &be
	}
	var out map[string]any
	if err := json.Unmarshal([]byte(text), &out); err != nil {
		t.Fatalf("%s: result is not a JSON object: %q", name, text)
	}
	return out, nil
}

func (r *running) must(t *testing.T, name string, args map[string]any) map[string]any {
	t.Helper()
	out, be := r.call(t, name, args)
	if be != nil {
		t.Fatalf("%s: %v", name, be)
	}
	return out
}

func str(m map[string]any, k string) string { s, _ := m[k].(string); return s }

func arr(m map[string]any, k string) []any { a, _ := m[k].([]any); return a }

// toolCount is the number of tools both editions serve; TestToolListIsExact
// pins the names and the other tests compare the count to it.
const toolCount = 26

// TestInstructionsByEdition: the initialize result carries the edition's
// instructions, which embed that edition's register steps (Eric, 2026-10-24),
// and the config prompt is the full edition's ConfigPrompt (it runs agentmesh
// config, then registers) and the MCP-only edition's register steps. Both editions serve the same 26
// tools with the same schemas.
// open note: mcp-only-client 7 (the schemas are shared: wait_seconds keeps its
// sentence on agentmesh wait, set_status keeps its sentence on agentmesh park;
// both say what a tool replaces, not what to run; only Instructions and the
// config prompt differ by edition).
func TestInstructionsByEdition(t *testing.T) {
	banned := []string{"agentmesh wait", "agentmesh watch", "agentmesh park", "run_in_background", "agentmesh install", "agentmesh uninstall", "agentmesh config", "agentmesh mcp", "stop-hook", "Bash", "Codex", "using-agentmesh"}
	for _, tc := range []struct {
		name         string
		edition      mcpserver.Edition
		instructions string
		steps        string
		prompt       string
		mcpOnly      bool
	}{
		{"full", mcpserver.EditionFull, mcpserver.Instructions, mcpserver.RegisterSteps, mcpserver.ConfigPrompt, false},
		{"mcp-only", mcpserver.EditionMCPOnly, mcpserver.MCPOnlyInstructions, mcpserver.MCPOnlyRegisterSteps, mcpserver.MCPOnlyRegisterSteps, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			e := newTestEnv(t)
			r := startServer(t, e, newFakeTable(), "test-client", func(o *mcpserver.Options) { o.Edition = tc.edition })
			got := r.CS.InitializeResult().Instructions
			if got != tc.instructions || !strings.Contains(got, tc.steps) || !strings.Contains(got, "without waiting to be asked") {
				t.Fatalf("instructions = %q", got)
			}
			p, err := r.CS.GetPrompt(context.Background(), &mcp.GetPromptParams{Name: "config"})
			if err != nil {
				t.Fatal(err)
			}
			if len(p.Messages) != 1 || p.Messages[0].Content.(*mcp.TextContent).Text != tc.prompt {
				t.Fatalf("config prompt = %+v, want %q", p.Messages, tc.prompt)
			}
			prompts, err := r.CS.ListPrompts(context.Background(), nil)
			if err != nil {
				t.Fatal(err)
			}
			if len(prompts.Prompts) != 1 || prompts.Prompts[0].Name != "config" {
				t.Fatalf("prompts = %+v, want only config (no init)", prompts.Prompts)
			}
			tools, err := r.CS.ListTools(context.Background(), nil)
			if err != nil {
				t.Fatal(err)
			}
			if len(tools.Tools) != toolCount {
				t.Fatalf("%d tools, want %d", len(tools.Tools), toolCount)
			}
			if tc.mcpOnly {
				for _, w := range banned {
					if strings.Contains(got, w) { // got embeds the steps (asserted above)
						t.Errorf("MCP-only text contains %q", w)
					}
				}
				for _, w := range []string{"wait_seconds", "agentmesh-mcponly help protocol", "set_status", "idle"} {
					if !strings.Contains(got, w) {
						t.Errorf("MCP-only instructions lack %q", w)
					}
				}
				return
			}
			if !strings.Contains(mcpserver.RegisterSteps, "set_status") || !strings.Contains(mcpserver.RegisterSteps, "idle before agentmesh park") {
				t.Fatalf("RegisterSteps lacks the status sentence: %q", mcpserver.RegisterSteps)
			}
		})
	}
}

func TestNewServerRejectsUnknownEdition(t *testing.T) {
	for _, ed := range []mcpserver.Edition{0, 3, -1} {
		_, _, err := mcpserver.NewServer(context.Background(), mcpserver.Options{Edition: ed})
		if err == nil || !strings.Contains(err.Error(), fmt.Sprintf("unknown edition %d", ed)) {
			t.Errorf("edition %d: err = %v", ed, err)
		}
	}
}

func TestToolListIsExact(t *testing.T) {
	e := newTestEnv(t)
	r := startServer(t, e, newFakeTable(), "test-client")
	res, err := r.CS.ListTools(context.Background(), nil)
	if err != nil {
		t.Fatal(err)
	}
	want := []string{
		"register", "close_session", "create_channel", "list_channels", "delete_channel", "rename_channel",
		"get_acl", "set_acl", "subscribe", "unsubscribe", "send", "receive", "history", "search",
		"get_memory", "edit_memory", "delete_memory", "discover", "set_status", "health",
		"task_create", "task_claim", "task_release", "task_update", "task_get", "task_list",
	}
	got := map[string]bool{}
	for _, tl := range res.Tools {
		if got[tl.Name] {
			t.Errorf("tool %s listed twice", tl.Name)
		}
		got[tl.Name] = true
		for _, bad := range []string{"dm/", "persistent", "tasks/"} {
			if strings.Contains(tl.Description, bad) {
				t.Errorf("tool %s description mentions %q", tl.Name, bad)
			}
		}
		if tl.Description == "" {
			t.Errorf("tool %s has no description", tl.Name)
		}
	}
	if len(want) != toolCount {
		t.Fatalf("test table has %d names", len(want))
	}
	for _, n := range want {
		if !got[n] {
			t.Errorf("missing tool %s", n)
		}
		delete(got, n)
	}
	for n := range got {
		t.Errorf("unexpected tool %s", n)
	}
}

var snake = regexp.MustCompile(`^[a-z][a-z0-9_]*$`)

// walkSchema checks every property of schema (recursively through properties,
// items and additionalProperties) and records the names found at the top level.
func walkSchema(t *testing.T, where string, s map[string]any) {
	t.Helper()
	if props, ok := s["properties"].(map[string]any); ok {
		for name, p := range props {
			pm, _ := p.(map[string]any)
			if !snake.MatchString(name) {
				t.Errorf("%s: property %q is not snake_case", where, name)
			}
			if d, _ := pm["description"].(string); d == "" {
				t.Errorf("%s: property %q has no description", where, name)
			}
			walkSchema(t, where+"."+name, pm)
		}
	}
	if items, ok := s["items"].(map[string]any); ok {
		walkSchema(t, where+"[]", items)
	}
	if ap, ok := s["additionalProperties"].(map[string]any); ok {
		walkSchema(t, where+"{}", ap)
	}
	for _, k := range []string{"anyOf", "oneOf", "allOf"} {
		if list, ok := s[k].([]any); ok {
			for _, v := range list {
				if vm, ok := v.(map[string]any); ok {
					walkSchema(t, where, vm)
				}
			}
		}
	}
}

func TestToolSchemasAreSnakeCase(t *testing.T) {
	e := newTestEnv(t)
	r := startServer(t, e, newFakeTable(), "test-client")
	res, err := r.CS.ListTools(context.Background(), nil)
	if err != nil {
		t.Fatal(err)
	}
	top := map[string]map[string]bool{}
	for _, tl := range res.Tools {
		raw, err := json.Marshal(tl.InputSchema)
		if err != nil {
			t.Fatal(err)
		}
		var s map[string]any
		if err := json.Unmarshal(raw, &s); err != nil {
			t.Fatal(err)
		}
		walkSchema(t, tl.Name, s)
		top[tl.Name] = map[string]bool{}
		if props, ok := s["properties"].(map[string]any); ok {
			for n := range props {
				top[tl.Name][n] = true
			}
		}
	}
	for tool, members := range map[string][]string{
		"send":           {"reply_to", "idempotency_key", "channel", "content"},
		"receive":        {"channels", "wait_seconds", "include_own", "session", "ack"},
		"register":       {"cursors", "hint", "resume_token"},
		"task_update":    {"task_id", "add_blocked_by", "leased_until"},
		"set_acl":        {"entries", "channel"},
		"create_channel": {"acl", "kind", "idempotency_key"},
	} {
		for _, m := range members {
			if !top[tool][m] {
				t.Errorf("%s has no %s member (have %v)", tool, m, top[tool])
			}
		}
	}
}
