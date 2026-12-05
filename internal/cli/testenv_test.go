package cli

// This file holds the shared test fixture of package cli; a helper only one
// test file uses lives in that file.
//
// newTestEnv sets package-level variables (testClientOptions, processTable,
// selfPID, procs.HarnessPollInterval) and restores them in t.Cleanup, so no
// test in package cli calls t.Parallel().

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/ericfitz/agentmesh/internal/auth/keys"
	"github.com/ericfitz/agentmesh/internal/bus"
	"github.com/ericfitz/agentmesh/internal/client"
	"github.com/ericfitz/agentmesh/internal/credential"
	"github.com/ericfitz/agentmesh/internal/procs"
	"github.com/ericfitz/agentmesh/internal/profile"
	"github.com/ericfitz/agentmesh/internal/sessionstate"
)

// testHarness is the fake harness ref every state file in this package uses.
var testHarness = procs.Ref{Pid: 10, Start: 5}

type testEnv struct {
	Home, ConfigDir, DataDir string
	Environ                  []string // HOME, AGENTMESH_CONFIG_DIR, AGENTMESH_DATA_DIR, PATH
	Config                   profile.Config
}

// newTestEnv is a temp HOME, config dir and data dir whose profile `default` is
// a server profile at http://127.0.0.1:1, a port nothing listens on, with
// identity pat and a credential for it. A native test that dials by mistake
// fails at once and never reaches a developer's deployment on port 8420; a
// stub Bus goes in front of the opened one through testConn (the Conn is
// built without a server: Open dials nothing until the first call). The tests
// that need a server use newServerEnv (serverenv_linux_test.go).
func newTestEnv(t *testing.T) *testEnv {
	t.Helper()
	root := t.TempDir()
	e := &testEnv{Home: filepath.Join(root, "home"), ConfigDir: filepath.Join(root, "config"), DataDir: filepath.Join(root, "data")}
	for _, d := range []string{e.Home, e.ConfigDir, e.DataDir} {
		if err := os.MkdirAll(d, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	e.Environ = []string{"HOME=" + e.Home, "AGENTMESH_CONFIG_DIR=" + e.ConfigDir, "AGENTMESH_DATA_DIR=" + e.DataDir, "PATH=" + os.Getenv("PATH")}
	e.Config = profile.Config{Path: filepath.Join(e.ConfigDir, "config.json"), Profiles: map[string]profile.Profile{
		"default": {Name: "default", Mode: profile.ModeServer, Server: "http://127.0.0.1:1", Identity: "pat"},
	}}
	if err := e.Config.Save(); err != nil {
		t.Fatal(err)
	}
	k, err := keys.Generate(keys.EdDSA)
	if err != nil {
		t.Fatal(err)
	}
	if err := (credential.Store{Dir: profile.CredentialDir(e.ConfigDir, "default")}).Save("pat", k); err != nil {
		t.Fatal(err)
	}

	prevOpts, prevPoll, prevTable, prevSelf := testClientOptions, procs.HarnessPollInterval, processTable, selfPID
	testClientOptions = nil
	procs.HarnessPollInterval = 10 * time.Millisecond
	tbl := newFakeTable()
	tbl.set(10, 1, 5, "claude")
	tbl.set(42, 10, 7, "agentmesh")
	processTable = tbl
	selfPID = func() int { return 42 }
	t.Cleanup(func() {
		testClientOptions, procs.HarnessPollInterval, processTable, selfPID = prevOpts, prevPoll, prevTable, prevSelf
	})
	return e
}

// stubConn is the seam of the tests that put a stub Bus in front of the opened
// one: every Conn a command opens goes through f (testConn), and Open makes no
// discover call (NoDiscover) and, for a human sign-in, obtains no bearer
// (HumanDeferSignIn), so neither the default profile's server nor an oidc
// provider need exist. Both are restored in t.Cleanup.
func stubConn(t *testing.T, f func(*client.Conn)) {
	t.Helper()
	prevConn, prevOpts := testConn, testClientOptions
	testConn = f
	testClientOptions = func(o *client.Options) { o.NoDiscover, o.HumanDeferSignIn = true, true }
	t.Cleanup(func() { testConn, testClientOptions = prevConn, prevOpts })
}

// conn opens the default profile as identity, plus tune; it is closed in
// t.Cleanup. A test that names another profile (tune sets o.Profile) opens a
// server profile it wrote itself.
func (e *testEnv) conn(t *testing.T, identity string, tune ...func(*client.Options)) *client.Conn {
	t.Helper()
	o := client.Options{Environ: e.Environ, Cwd: e.Home, Identity: identity}
	for _, f := range tune {
		f(&o)
	}
	c, err := client.Open(context.Background(), o)
	if err != nil {
		t.Fatalf("open as %s: %v", identity, err)
	}
	t.Cleanup(func() { _ = c.Close() })
	return c
}

// writeProfile adds or replaces a profile in config.json.
func (e *testEnv) writeProfile(t *testing.T, p profile.Profile) {
	t.Helper()
	cfg, err := profile.Load(e.Config.Path)
	if err != nil {
		t.Fatal(err)
	}
	cfg.Profiles[p.Name] = p
	if err := cfg.Save(); err != nil {
		t.Fatal(err)
	}
	e.Config = cfg
}

// serverDefault gives config.json a default server profile, the one `agentmesh
// config` copies the server from (plan 3 ruling 7).
func (e *testEnv) serverDefault(t *testing.T) {
	t.Helper()
	e.writeProfile(t, profile.Profile{Name: "default", Mode: profile.ModeServer, Server: "http://localhost:8420"})
}

// writeState writes a session state file under DataDir.
func (e *testEnv) writeState(t *testing.T, f sessionstate.File) {
	t.Helper()
	if err := sessionstate.Write(e.DataDir, f); err != nil {
		t.Fatal(err)
	}
}

type fakeProc struct {
	ppid  int
	start int64
	comm  string
}

// fakeTable is a procs.Table over a map. An unknown pid answers procs.ErrGone.
type fakeTable struct {
	mu    sync.Mutex
	procs map[int]fakeProc
	gone  map[int]bool
	errs  map[int]error
}

func newFakeTable() *fakeTable {
	return &fakeTable{procs: map[int]fakeProc{}, gone: map[int]bool{}, errs: map[int]error{}}
}

func (f *fakeTable) set(pid, ppid int, start int64, comm string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.procs[pid] = fakeProc{ppid, start, comm}
}

// setGone makes every method answer procs.ErrGone for pid.
func (f *fakeTable) setGone(pid int) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.gone[pid] = true
}

// setError makes every method answer err for pid (a non-ErrGone lookup error,
// the "unsupported platform" case).
func (f *fakeTable) setError(pid int, err error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.errs[pid] = err
}

func (f *fakeTable) get(pid int) (fakeProc, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if err := f.errs[pid]; err != nil {
		return fakeProc{}, err
	}
	p, ok := f.procs[pid]
	if !ok || f.gone[pid] {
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

// stubSessions is a bus.Sessions double for the watchLoop seam: Watch calls
// watch; the embedded nil interface makes any other method panic.
type stubSessions struct {
	bus.Sessions
	watch func(context.Context, bus.WatchInput) (bus.WatchResult, error)
}

func (s stubSessions) Watch(ctx context.Context, in bus.WatchInput) (bus.WatchResult, error) {
	return s.watch(ctx, in)
}

// adminEnv is newTestEnv for the commands that need an administrator's Bus:
// the tests put a stub in front of it (stubConn), so pat's flag is not read.
// The default profile gets an oidc setting, which signing-keys rotate (a human
// sign-in) requires; stubConn defers the sign-in, so no provider is dialed.
func adminEnv(t *testing.T) *testEnv {
	t.Helper()
	e := newTestEnv(t)
	e.writeProfile(t, profile.Profile{Name: "default", Mode: profile.ModeServer, Server: "http://127.0.0.1:1", Identity: "pat",
		OIDC: &profile.OIDC{Issuer: "https://idp.example", ClientID: "cid", RedirectPort: 8765, Scopes: []string{"openid"}}})
	return e
}

type cliRun func(args ...string) (int, string, string)

func runner(e *testEnv, f runFunc) cliRun {
	return func(args ...string) (int, string, string) {
		var o, er bytes.Buffer
		code := f(context.Background(), args, e.Environ, strings.NewReader(""), &o, &er)
		return code, o.String(), er.String()
	}
}
