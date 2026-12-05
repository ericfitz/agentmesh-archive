package cli

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/ericfitz/agentmesh/internal/testkit"

	"github.com/ericfitz/agentmesh/internal/auth/keys"
	"github.com/ericfitz/agentmesh/internal/bus"
	"github.com/ericfitz/agentmesh/internal/credential"
	"github.com/ericfitz/agentmesh/internal/profile"
	"github.com/ericfitz/agentmesh/internal/sessionstate"
)

func TestWatchFlags(t *testing.T) {
	e := newTestEnv(t)
	for _, args := range [][]string{{"-channel", "x"}, {"-filter", "x"}, {"-timeout", "1s"}, {"extra"}} {
		var so, se testkit.LockedBuffer
		if code := RunWatch(context.Background(), args, e.Environ, strings.NewReader(""), &so, &se); code != 2 {
			t.Errorf("%v: exit %d, want 2 (stderr %q)", args, code, se.String())
		}
	}
	var so, se testkit.LockedBuffer
	if code := RunWatch(context.Background(), []string{"-h"}, e.Environ, strings.NewReader(""), &so, &se); code != 0 {
		t.Errorf("-h: exit %d, want 0", code)
	}
	if !strings.Contains(se.String(), "deprecated") || !strings.Contains(se.String(), "background") {
		t.Errorf("-h stderr %q: want it to say watch is deprecated in favor of a background wait", se.String())
	}
}

func TestWatchErrorExits2(t *testing.T) {
	e := newTestEnv(t)
	ctx := context.Background()
	e.writeProfile(t, profile.Profile{Name: "lab", Mode: profile.ModeServer, Server: "http://127.0.0.1:1", Identity: "pat"})
	key, err := keys.Generate(keys.EdDSA)
	if err != nil {
		t.Fatal(err)
	}
	if err := (credential.Store{Dir: profile.CredentialDir(e.ConfigDir, "lab")}).Save("pat", key); err != nil {
		t.Fatal(err)
	}
	var so, se testkit.LockedBuffer
	if code := RunWatch(ctx, []string{"-profile", "lab", "-session", "s9"}, e.Environ, strings.NewReader(""), &so, &se); code != 2 ||
		!strings.HasPrefix(se.String(), "agentmesh:") || so.String() != "" {
		t.Fatalf("exit %d stdout %q stderr %q", code, so.String(), se.String())
	}

	// No session for the harness and no -session.
	var so2, se2 testkit.LockedBuffer
	if code := RunWatch(ctx, nil, e.Environ, strings.NewReader(""), &so2, &se2); code != 2 || !strings.Contains(se2.String(), "-session") {
		t.Fatalf("exit %d stderr %q", code, se2.String())
	}

	// A malformed session id never reaches the bus.
	var so3, se3 testkit.LockedBuffer
	if code := RunWatch(ctx, []string{"-session", "../x"}, e.Environ, strings.NewReader(""), &so3, &se3); code != 2 {
		t.Fatalf("bad session id: exit %d", code)
	}
}

func TestWatchUsesStateFileProfile(t *testing.T) {
	e := newTestEnv(t)
	ctx := context.Background()
	var hits atomic.Int64
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		http.Error(w, "boom", http.StatusInternalServerError)
	}))
	defer srv.Close()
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

	run := func(env []string, args ...string) (int, string) {
		var so, se testkit.LockedBuffer
		code := RunWatch(ctx, args, env, strings.NewReader(""), &so, &se)
		return code, se.String()
	}
	if code, stderr := run(e.Environ); code != 2 || hits.Load() < 1 || !strings.Contains(stderr, srv.URL) {
		t.Fatalf("no flags: exit %d hits %d stderr %q", code, hits.Load(), stderr)
	}
	hits.Store(0)
	code, stderr := run(e.Environ, "-profile", "default")
	if code != 2 || !strings.Contains(stderr, "lab") || !strings.Contains(stderr, "default") || hits.Load() != 0 {
		t.Fatalf("-profile default: exit %d hits %d stderr %q", code, hits.Load(), stderr)
	}
	code, stderr = run(e.Environ, "-identity", "sam")
	if code != 2 || !strings.Contains(stderr, "-identity") || hits.Load() != 0 {
		t.Fatalf("-identity sam: exit %d hits %d stderr %q", code, hits.Load(), stderr)
	}
	if code, stderr := run(e.Environ, "-profile", "lab"); code != 2 || hits.Load() < 1 || !strings.Contains(stderr, srv.URL) {
		t.Fatalf("-profile lab: exit %d hits %d stderr %q", code, hits.Load(), stderr)
	}
	hits.Store(0)
	env := append(append([]string{}, e.Environ...), "AGENTMESH_PROFILE=default")
	if code, stderr := run(env); code != 2 || hits.Load() < 1 || !strings.Contains(stderr, srv.URL) {
		t.Fatalf("AGENTMESH_PROFILE=default: exit %d hits %d stderr %q", code, hits.Load(), stderr)
	}
}

func TestWatchNeverExits0Or1(t *testing.T) {
	prev := watchMinGap
	watchMinGap = 40 * time.Millisecond
	t.Cleanup(func() { watchMinGap = prev })

	for _, woke := range []bool{true, false} {
		var n atomic.Int64
		var calls atomic.Int64
		s := stubSessions{watch: func(ctx context.Context, in bus.WatchInput) (bus.WatchResult, error) {
			calls.Add(1)
			if !woke {
				select { // a timeout at the server's cap, here 5 ms
				case <-ctx.Done():
				case <-time.After(5 * time.Millisecond):
				}
				return bus.WatchResult{}, nil
			}
			return bus.WatchResult{Woke: true, Seq: n.Add(1), Count: 1, Channels: []string{"general"}}, nil
		}}
		ctx, cancel := context.WithCancel(context.Background())
		var so testkit.LockedBuffer
		type res struct {
			floor int64
			err   error
		}
		done := make(chan res, 1)
		go func() {
			f, err := watchLoop(ctx, s, nil, "s1", "pat", 0, false, &so)
			done <- res{f, err}
		}()
		time.Sleep(200 * time.Millisecond)
		select {
		case r := <-done:
			t.Fatalf("woke=%v: watchLoop returned (%d, %v) on its own", woke, r.floor, r.err)
		default:
		}
		lines := strings.Count(so.String(), "\n")
		if woke && lines < 3 {
			t.Errorf("only %d lines within 200 ms", lines)
		}
		if !woke && lines != 0 {
			t.Errorf("timeouts printed %q", so.String())
		}
		cancel()
		r := <-done
		err := cancelCause(ctx, r.err)
		if !errors.Is(err, errReplaced) || exitCode(err) != 3 {
			t.Errorf("woke=%v: err %v exit %d, want errReplaced and 3", woke, err, exitCode(err))
		}
		if woke && r.floor < 1 {
			t.Errorf("floor %d", r.floor)
		}
	}
}

func TestWatchLine(t *testing.T) {
	got := watchLine("pat", bus.WatchResult{Count: 3, Channels: []string{"b", "a", "b"}})
	if want := "agentmesh: 3 new message(s) for pat on a, b; call receive"; got != want {
		t.Fatalf("%q, want %q", got, want)
	}
}

func TestExitCodeTable(t *testing.T) {
	for _, c := range []struct {
		err  error
		want int
	}{
		{nil, 0},
		{errTimeout, 1},
		{errors.New("boom"), 2},
		{&bus.Error{Code: bus.CodeSessionLapsed}, 2},
		{errReplaced, 3},
		{&bus.Error{Code: bus.CodeReplaced}, 3},
		{errHarnessGone, 4},
	} {
		if got := exitCode(c.err); got != c.want {
			t.Errorf("exitCode(%v) = %d, want %d", c.err, got, c.want)
		}
	}
	// cancelCause: a live context leaves the error alone; a canceled one reads
	// the cause, ignoring the (wrapped transport) error.
	live := context.Background()
	boom := errors.New("boom")
	if cancelCause(live, boom) != boom {
		t.Error("live context changed the error")
	}
	ctx, cancel := context.WithCancelCause(context.Background())
	cancel(errHarnessGone)
	if cancelCause(ctx, boom) != errHarnessGone {
		t.Error("harness cause not mapped")
	}
	ctx2, cancel2 := context.WithCancelCause(context.Background())
	cancel2(nil)
	if cancelCause(ctx2, boom) != errReplaced {
		t.Error("nil cause not mapped to replaced")
	}
}

// lapsingSessions answers every Watch with the scripted results in order (the
// last one repeating) and counts the resumes; any other method panics.
type lapsingSessions struct {
	bus.Sessions
	mu      sync.Mutex
	script  []error // nil: a successful Woke-false Watch
	watches int
	opens   []string
}

func (s *lapsingSessions) Watch(ctx context.Context, in bus.WatchInput) (bus.WatchResult, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	i := min(s.watches, len(s.script)-1)
	s.watches++
	if s.watches > 1000 {
		return bus.WatchResult{}, errors.New("runaway re-arm")
	}
	return bus.WatchResult{}, s.script[i]
}

func (s *lapsingSessions) Open(ctx context.Context, in bus.OpenSessionInput) (bus.Session, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.opens = append(s.opens, in.ResumeToken)
	return bus.Session{}, nil
}

// TestResumeOncePerLapse: a session that answers session_lapsed again right
// after a successful resume is resumed once, not in a loop, and the command
// ends with session_lapsed (exit 2); a successful Watch between two lapses
// allows the second resume.
func TestResumeOncePerLapse(t *testing.T) {
	lapsed := &bus.Error{Code: bus.CodeSessionLapsed}
	l := located{Session: "s1", ResumeToken: "tok", FromFile: true}
	runs := map[string]func(s bus.Sessions) error{
		"watch": func(s bus.Sessions) error {
			return watchResuming(context.Background(), s, nil, l, "pat", false, io.Discard)
		},
		"wait": func(s bus.Sessions) error {
			return waitResuming(context.Background(), s, nil, l, false, 0, io.Discard)
		},
	}
	for name, run := range runs {
		s := &lapsingSessions{script: []error{lapsed}}
		err := run(s)
		if bus.CodeOf(err) != bus.CodeSessionLapsed || exitCode(err) != 2 || len(s.opens) != 1 || s.opens[0] != "tok" {
			t.Errorf("%s, lapsed forever: err %v, %d opens, want one resume and session_lapsed", name, err, len(s.opens))
		}
		s = &lapsingSessions{script: []error{lapsed, nil, lapsed}}
		err = run(s)
		if bus.CodeOf(err) != bus.CodeSessionLapsed || len(s.opens) != 2 {
			t.Errorf("%s, lapse, success, lapse: err %v, %d opens, want two resumes", name, err, len(s.opens))
		}
		// No resume token: no resume at all.
		s = &lapsingSessions{script: []error{lapsed}}
		var err2 error
		if name == "watch" {
			err2 = watchResuming(context.Background(), s, nil, located{Session: "s1"}, "pat", false, io.Discard)
		} else {
			err2 = waitResuming(context.Background(), s, nil, located{Session: "s1"}, false, 0, io.Discard)
		}
		if bus.CodeOf(err2) != bus.CodeSessionLapsed || len(s.opens) != 0 {
			t.Errorf("%s, no token: err %v, %d opens", name, err2, len(s.opens))
		}
	}
}

// A trust wake (Woke, Seq 0, Count 0) must not lower the floor: the next
// Watch would announce the old pending messages again (issue #44, M1).
func TestWatchTrustWakeKeepsFloor(t *testing.T) {
	prev := watchMinGap
	watchMinGap = time.Millisecond
	t.Cleanup(func() { watchMinGap = prev })
	var afters []int64
	var mu sync.Mutex
	s := stubSessions{watch: func(ctx context.Context, in bus.WatchInput) (bus.WatchResult, error) {
		mu.Lock()
		afters = append(afters, in.After)
		n := len(afters)
		mu.Unlock()
		switch n {
		case 1:
			return bus.WatchResult{Woke: true, Seq: 5, Count: 1, Channels: []string{"general"}}, nil
		case 2:
			return bus.WatchResult{Woke: true}, nil // trust wake
		}
		<-ctx.Done()
		return bus.WatchResult{}, ctx.Err()
	}}
	ctx, cancel := context.WithTimeout(context.Background(), 300*time.Millisecond)
	defer cancel()
	var so testkit.LockedBuffer
	floor, _ := watchLoop(ctx, s, nil, "s1", "pat", 0, false, &so)
	mu.Lock()
	defer mu.Unlock()
	if len(afters) < 3 || afters[2] != 5 || floor != 5 {
		t.Fatalf("After values %v, floor %d; want the third Watch after 5", afters, floor)
	}
}
