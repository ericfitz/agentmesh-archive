package cli

import (
	"context"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/ericfitz/agentmesh/internal/bus"
	"github.com/ericfitz/agentmesh/internal/client"
	"github.com/ericfitz/agentmesh/internal/profile"
	"github.com/ericfitz/agentmesh/internal/testkit"
	"github.com/ericfitz/agentmesh/internal/tui"
)

// TestRunTUIServerProfile: on a server profile the TUI is a human who signs in
// through the profile's corporate provider (Decision 11, spec 5.3). The sign-in
// URL is announced on stderr before the TUI starts and never again; the
// identity is the email the server bound; an agent with a key (sam) sees the
// TUI's message as a human's.
func TestRunTUIServerProfile(t *testing.T) {
	pinTUI(t, 80, 24)
	var pin atomic.Value
	prev := testTUIOptions
	testTUIOptions = func(o *tui.Options) { prev(o); pin.Store(o.RootThumbprint) }
	t.Cleanup(func() { testTUIOptions = prev })
	ctx := context.Background()
	e := newTestEnv(t)
	hs := startHumanServer(t, e, "lab")

	sam, err := client.Open(ctx, client.Options{Environ: e.Environ, Cwd: e.Home, Profile: "lab", Identity: "sam"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = sam.Close() })

	r := startTUI(t, e, "-profile", "lab")
	driveSendAs(t, r, sam, "eric@corp.example", bus.IdentityHuman, func() string { return "agentmesh tui: sign in at " + hs.lastURL() + "\n" })
	if hs.browser.opened.Load() != 1 {
		t.Errorf("%d browser opens, want 1", hs.browser.opened.Load())
	}
	if got, _ := pin.Load().(string); len(got) != 43 {
		t.Errorf("tui.Options.RootThumbprint = %q, want the pinned root's 43-character thumbprint", got)
	}
	cache := filepath.Join(e.DataDir, "tokens", "lab", "human", "session.json")
	if _, err := os.Stat(cache); err != nil {
		t.Fatalf("no human session cache: %v", err)
	}
	assertNoTokenOnStderr(t, e, "lab", r.stderr.String())
	// The next TUI reuses the session: no browser, nothing on stderr.
	r2 := startTUI(t, e, "-profile", "lab")
	driveSendAs(t, r2, sam, "eric@corp.example", bus.IdentityHuman, nil)
	if hs.browser.opened.Load() != 1 {
		t.Errorf("%d browser opens after the second TUI, want 1", hs.browser.opened.Load())
	}
}

// TestRunTUIRailWidthSaved: dragging the rail saves rail_width into
// config.json and keeps the profiles. The TUI is the signed-in human of a
// server profile.
func TestRunTUIRailWidthSaved(t *testing.T) {
	pinTUI(t, 100, 32)
	e := newTestEnv(t)
	startHumanServer(t, e, "lab")
	sam, err := client.Open(context.Background(), client.Options{Environ: e.Environ, Cwd: e.Home, Profile: "lab", Identity: "sam"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = sam.Close() })
	r := startTUI(t, e, "-profile", "lab")
	tuiSessionUp(t, sam.Bus, "eric@corp.example/macmini")
	waitUntil(t, "the first frame to list general", 5*time.Second, func() bool { return strings.Contains(r.out.String(), "general") })
	waitUntil(t, "rail_width saved", 5*time.Second, func() bool {
		go func() { _, _ = r.in.Write([]byte(">")) }()
		time.Sleep(50 * time.Millisecond)
		cfg, err := profile.Load(e.Config.Path)
		return err == nil && cfg.TUI != nil && cfg.TUI.RailWidth > 0
	})
	cfg, err := profile.Load(e.Config.Path)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := cfg.Profiles["default"]; !ok {
		t.Fatalf("profiles not kept: %+v", cfg.Profiles)
	}
	if code := r.quit(t); code != 0 {
		t.Fatalf("exit %d, stderr %q", code, r.stderr.String())
	}
}

// humanTUIEnv starts the fake-provider server and an agent sam to watch it.
func humanTUIEnv(t *testing.T) (*testEnv, *client.Conn) {
	t.Helper()
	e := newTestEnv(t)
	startHumanServer(t, e, "lab")
	sam, err := client.Open(context.Background(), client.Options{Environ: e.Environ, Cwd: e.Home, Profile: "lab", Identity: "sam"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = sam.Close() })
	return e, sam
}

// TestRunTUIWarnsOnSharedIdentityServer: a second TUI of the same signed-in
// human warns about the first, without the local-only "(pass -identity ...)"
// hint (replaces the local-mode TestRunTUIWarnsOnSharedIdentity).
func TestRunTUIWarnsOnSharedIdentityServer(t *testing.T) {
	pinTUI(t, 80, 24)
	e, sam := humanTUIEnv(t)
	first := startTUI(t, e, "-profile", "lab")
	tuiSessionUp(t, sam.Bus, "eric@corp.example/macmini")
	second := startTUI(t, e, "-profile", "lab")
	want := "agentmesh tui: identity eric@corp.example has 1 other live session(s); subscriptions and acks are shared with them\n"
	waitUntil(t, "the shared-identity warning", 5*time.Second, func() bool { return strings.Contains(second.stderr.String(), want) })
	if strings.Contains(second.stderr.String(), "pass -identity") {
		t.Fatalf("stderr %q carries the local-only hint", second.stderr.String())
	}
	if code := second.quit(t); code != 0 {
		t.Fatalf("second exit %d, stderr %q", code, second.stderr.String())
	}
	if code := first.quit(t); code != 0 {
		t.Fatalf("first exit %d, stderr %q", code, first.stderr.String())
	}
}

// TestRunTUIHostnameFallbackServer: a host name that fails the name rule makes
// the session <human identity>/tui (replaces the local-mode
// TestRunTUIHostnameFallback).
func TestRunTUIHostnameFallbackServer(t *testing.T) {
	pinTUI(t, 80, 24)
	osHostname = func() (string, error) { return "a/b", nil }
	e, sam := humanTUIEnv(t)
	r := startTUI(t, e, "-profile", "lab")
	tuiSessionUp(t, sam.Bus, "eric@corp.example/tui")
	if code := r.quit(t); code != 0 {
		t.Fatalf("exit %d, stderr %q", code, r.stderr.String())
	}
}

// runningTUI is a RunTUI in a goroutine fed through a pipe.
type runningTUI struct {
	in     *io.PipeWriter
	out    *testkit.LockedBuffer
	stderr *testkit.LockedBuffer
	done   chan int
	cancel context.CancelFunc
}

func startTUI(t *testing.T, e *testEnv, args ...string) *runningTUI {
	t.Helper()
	pr, pw := io.Pipe()
	ctx, cancel := context.WithCancel(context.Background())
	r := &runningTUI{in: pw, out: &testkit.LockedBuffer{}, stderr: &testkit.LockedBuffer{}, done: make(chan int, 1), cancel: cancel}
	go func() { r.done <- RunTUI(ctx, args, e.Environ, pr, r.out, r.stderr) }()
	t.Cleanup(func() {
		cancel()
		_ = pw.Close()
		select {
		case <-r.done:
		case <-time.After(15 * time.Second):
			t.Error("RunTUI did not return")
		}
	})
	return r
}

// quit sends ctrl+c and returns RunTUI's exit code.
func (r *runningTUI) quit(t *testing.T) int {
	t.Helper()
	go func() { _, _ = r.in.Write([]byte("\x03")) }()
	select {
	case code := <-r.done:
		r.done <- code // the cleanup also waits for it
		return code
	case <-time.After(10 * time.Second):
		t.Fatalf("RunTUI did not exit on ctrl+c (stderr %q)", r.stderr.String())
		return -1
	}
}

// waitUntil polls cond until it holds or the deadline passes.
func waitUntil(t *testing.T, what string, d time.Duration, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(d)
	for !cond() {
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s", what)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

// tuiSessionUp waits until the identities list shows a session named want.
func tuiSessionUp(t *testing.T, b bus.Bus, want string) {
	t.Helper()
	waitUntil(t, "session "+want, 5*time.Second, func() bool {
		ids, err := b.Identities(context.Background())
		if err != nil {
			return false
		}
		for _, id := range ids {
			for _, s := range id.Sessions {
				if s.DisplayName == want {
					return true
				}
			}
		}
		return false
	})
}

// driveSendAs runs the shared script for a TUI whose identity is identity: wait for
// its session and its first frame, type a message into general, expect sam to
// receive it from identity/macmini, then quit. wantKind, when
// set, is the SenderKind sam must see; wantStderr is the exact stderr the TUI
// must leave behind (nil: none), computed once the TUI has quit.
func driveSendAs(t *testing.T, r *runningTUI, sam *client.Conn, identity string, wantKind bus.IdentityKind, wantStderr func() string) {
	t.Helper()
	ctx := context.Background()
	sess, err := sam.Bus.Open(ctx, bus.OpenSessionInput{Hint: "probe"})
	if err != nil {
		t.Fatal(err)
	}
	tuiSessionUp(t, sam.Bus, identity+"/macmini")
	waitUntil(t, "the first frame to list general", 5*time.Second, func() bool { return strings.Contains(r.out.String(), "general") })
	if _, err := r.in.Write([]byte("i")); err != nil {
		t.Fatal(err)
	}
	if _, err := r.in.Write([]byte("from the tui\r")); err != nil {
		t.Fatal(err)
	}
	var got *bus.Message
	prev := ""
	already := 0 // history keeps what an earlier TUI of the same test sent
	if wantKind == bus.IdentityHuman {
		h, err := sam.Bus.History(ctx, bus.HistoryInput{Channel: "general", Count: 20})
		if err != nil {
			t.Fatal(err)
		}
		for _, m := range h {
			if m.Content == "from the tui" {
				already++
			}
		}
	}
	waitUntil(t, "sam to receive the TUI's message", 2*time.Second, func() bool {
		msgs := []bus.Message(nil)
		if wantKind == bus.IdentityHuman {
			// A session with no state file takes no human message (Decision 44):
			// sam reads the human's message through history, which applies no
			// session rule.
			h, err := sam.Bus.History(ctx, bus.HistoryInput{Channel: "general", Count: 20})
			if err != nil {
				t.Fatal(err)
			}
			msgs = h
		} else {
			res, err := sam.Bus.Receive(ctx, bus.ReceiveInput{Session: sess.ID, Ack: prev, IncludeOwn: true})
			if err != nil {
				t.Fatal(err)
			}
			prev = res.Batch
			msgs = res.Messages
		}
		n := 0
		for i := range msgs {
			if msgs[i].Content == "from the tui" {
				got, n = &msgs[i], n+1
			}
		}
		return n > already
	})
	if got.Display != identity+"/macmini" || got.Sender != identity || got.Channel != "general" {
		t.Fatalf("message %+v, want sender %s, display %s/macmini on general", *got, identity, identity)
	}
	if wantKind != "" && got.SenderKind != wantKind {
		t.Fatalf("message sender kind %q, want %q", got.SenderKind, wantKind)
	}
	if code := r.quit(t); code != 0 {
		t.Fatalf("exit %d, stderr %q", code, r.stderr.String())
	}
	want := ""
	if wantStderr != nil {
		want = wantStderr()
	}
	if s := r.stderr.String(); s != want {
		t.Fatalf("stderr %q, want %q", s, want)
	}
}

// -identity names an agent's key; on a server profile the identity comes from
// sign-in, so the flag is refused before anything is dialed.
