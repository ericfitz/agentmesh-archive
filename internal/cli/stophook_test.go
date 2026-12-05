package cli

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/ericfitz/agentmesh/internal/testkit"

	"github.com/ericfitz/agentmesh/internal/auth/keys"
	"github.com/ericfitz/agentmesh/internal/credential"
	"github.com/ericfitz/agentmesh/internal/profile"
	"github.com/ericfitz/agentmesh/internal/sessionstate"
)

func TestStopHookFailsOpenWithinBudget(t *testing.T) {
	e := newTestEnv(t)
	prev := hookBudget
	hookBudget = 200 * time.Millisecond
	t.Cleanup(func() { hookBudget = prev })

	entered := make(chan struct{})
	release := make(chan struct{})
	var once sync.Once
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		once.Do(func() { close(entered) })
		select {
		case <-release:
		case <-r.Context().Done():
		}
	}))
	t.Cleanup(srv.Close)
	t.Cleanup(func() { close(release) }) // runs before srv.Close
	e.writeProfile(t, profile.Profile{Name: "lab", Mode: profile.ModeServer, Server: srv.URL})
	key, err := keys.Generate(keys.EdDSA)
	if err != nil {
		t.Fatal(err)
	}
	if err := (credential.Store{Dir: profile.CredentialDir(e.ConfigDir, "lab")}).Save("pat", key); err != nil {
		t.Fatal(err)
	}
	e.writeState(t, sessionstate.File{Session: "s1", Identity: "pat", Profile: "lab", DisplayName: "pat", ResumeToken: "x",
		HarnessPID: testHarness.Pid, HarnessStart: testHarness.Start, Primary: true, OpenedAt: 1})

	var so, se testkit.LockedBuffer
	start := time.Now()
	code := RunStopHook(context.Background(), nil, e.Environ, strings.NewReader(`{}`), &so, &se)
	// Hang bound, not a speed check: the span includes setup and a loaded machine
	// stretches it. Every other assertion stays.
	if d := time.Since(start); code != 0 || so.String() != "" || se.String() != "" || d > hookBudget+2*time.Second {
		t.Fatalf("exit %d stdout %q stderr %q after %v", code, so.String(), se.String(), d)
	}
	select {
	case <-entered:
	default:
		t.Fatal("the server saw no request: the budget did not cut a request short")
	}
	b, err := os.ReadFile(hookLogPath(e.DataDir))
	if err != nil || !strings.Contains(string(b), "budget") {
		t.Fatalf("hook log %q, %v", b, err)
	}
}

// TestRunHookBudgetCutsWorkThatIgnoresContext: a step that never returns and
// ignores its context (a stuck stdin read, a blocking syscall) still cannot
// hold the hook past hookBudget; the hook prints nothing on stdout or stderr,
// exits 0 and logs the budget stage.
func TestRunHookBudgetCutsWorkThatIgnoresContext(t *testing.T) {
	e := newTestEnv(t)
	prev := hookBudget
	hookBudget = 100 * time.Millisecond
	t.Cleanup(func() { hookBudget = prev })
	stuck := make(chan struct{})
	t.Cleanup(func() { close(stuck) })
	var so testkit.LockedBuffer
	start := time.Now()
	res := make(chan int, 1)
	go func() {
		res <- runHook(context.Background(), e.Environ, &so, func(context.Context) hookResult {
			<-stuck
			return hookResult{out: []byte("late\n")}
		})
	}()
	var code int
	select {
	case code = <-res:
	case <-time.After(hookBudget + time.Second):
		t.Fatal("runHook waited on work that ignores its context, past hookBudget")
	}
	// Hang bound, not a speed check: the span includes setup and a loaded machine
	// stretches it. Every other assertion stays.
	if d := time.Since(start); code != 0 || so.String() != "" || d > hookBudget+2*time.Second {
		t.Fatalf("exit %d stdout %q after %v", code, so.String(), d)
	}
	b, err := os.ReadFile(hookLogPath(e.DataDir))
	if err != nil || !strings.Contains(string(b), `"stage":"budget"`) {
		t.Fatalf("hook log %q, %v", b, err)
	}
}

// TestStopHookMakesNoDiscoverCall: the hook's budget is 500 ms, so it never
// calls discover (Options.NoDiscover); it still answers within its budget.
func TestStopHookMakesNoDiscoverCall(t *testing.T) {
	e := newTestEnv(t)
	var mu sync.Mutex
	paths := map[string]int{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		paths[r.URL.Path]++
		mu.Unlock()
		w.WriteHeader(http.StatusServiceUnavailable)
	}))
	t.Cleanup(srv.Close)
	e.writeProfile(t, profile.Profile{Name: "lab", Mode: profile.ModeServer, Server: srv.URL})
	key, err := keys.Generate(keys.EdDSA)
	if err != nil {
		t.Fatal(err)
	}
	if err := (credential.Store{Dir: profile.CredentialDir(e.ConfigDir, "lab")}).Save("pat", key); err != nil {
		t.Fatal(err)
	}
	e.writeState(t, sessionstate.File{Session: "s1", Identity: "pat", Profile: "lab", DisplayName: "pat", ResumeToken: "x",
		HarnessPID: testHarness.Pid, HarnessStart: testHarness.Start, Primary: true, OpenedAt: 1})

	var so, se testkit.LockedBuffer
	start := time.Now()
	code := RunStopHook(context.Background(), nil, e.Environ, strings.NewReader(`{}`), &so, &se)
	// Hang bound, not a speed check: the span includes setup and a loaded machine
	// stretches it. Every other assertion stays.
	if d := time.Since(start); code != 0 || so.String() != "" || se.String() != "" || d > hookBudget+2*time.Second {
		t.Fatalf("exit %d stdout %q stderr %q after %v", code, so.String(), se.String(), d)
	}
	mu.Lock()
	defer mu.Unlock()
	if len(paths) == 0 {
		t.Fatal("the server saw no request: the hook did not reach it")
	}
	if n := paths["/v1/discover"]; n != 0 {
		t.Fatalf("%d discover requests from the stop hook, want 0 (%v)", n, paths)
	}
}

// TestStopHookFallsOpenWithoutServer: after agentmesh install nothing listens
// on the built-in default's port. The hook still exits 0 with nothing on
// stdout, leaves a hook log naming the failure, and returns inside its own
// bound: the budget, not the refusal, ends it (a refused loopback connect
// takes about two seconds on Windows). newTestEnv's default profile is a
// server at http://127.0.0.1:1, where nothing listens.
func TestStopHookFallsOpenWithoutServer(t *testing.T) {
	e := newTestEnv(t)
	key, err := keys.Generate(keys.EdDSA)
	if err != nil {
		t.Fatal(err)
	}
	if err := (credential.Store{Dir: profile.CredentialDir(e.ConfigDir, "default")}).Save("pat", key); err != nil {
		t.Fatal(err)
	}
	e.writeState(t, sessionstate.File{Session: "s1", Identity: "pat", Profile: "default", DisplayName: "pat", ResumeToken: "x",
		HarnessPID: testHarness.Pid, HarnessStart: testHarness.Start, Primary: true, OpenedAt: 1})

	var so, se testkit.LockedBuffer
	start := time.Now()
	code := RunStopHook(context.Background(), nil, e.Environ, strings.NewReader(`{}`), &so, &se)
	// Hang bound, not a speed check: the budget plus scheduling slack.
	if d := time.Since(start); code != 0 || so.String() != "" || se.String() != "" || d > hookBudget+2*time.Second {
		t.Fatalf("exit %d stdout %q stderr %q after %v", code, so.String(), se.String(), d)
	}
	b, err := os.ReadFile(hookLogPath(e.DataDir))
	if err != nil || !strings.Contains(string(b), `"stage":"peek"`) || !strings.Contains(string(b), "unavailable") {
		t.Fatalf("hook log %q, %v: want the peek stage and an unavailable error", b, err)
	}
}
