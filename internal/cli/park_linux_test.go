package cli

import (
	"context"
	"io"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/ericfitz/agentmesh/internal/testkit"

	"github.com/ericfitz/agentmesh/internal/bus"
	"github.com/ericfitz/agentmesh/internal/sessionstate"
)

// parkSession opens a session for pat on general and writes its state file.
func parkSession(t *testing.T, e *serverEnv) bus.Session {
	t.Helper()
	sess, err := e.conn(t, "pat").Bus.Open(context.Background(), bus.OpenSessionInput{})
	if err != nil {
		t.Fatal(err)
	}
	e.writeState(t, sessionstate.File{Session: sess.ID, Identity: "pat", Profile: "default", DisplayName: sess.DisplayName, ResumeToken: sess.ResumeToken,
		HarnessPID: testHarness.Pid, HarnessStart: testHarness.Start, HarnessClient: "claude-code", Primary: true, OpenedAt: 1})
	return sess
}

func runStop(t *testing.T, e *serverEnv) string {
	t.Helper()
	var so, se testkit.LockedBuffer
	if code := RunStopHook(context.Background(), nil, e.Environ, strings.NewReader(`{"cwd":""}`), &so, &se); code != 0 || se.String() != "" {
		t.Fatalf("stop hook: exit %d stderr %q", code, se.String())
	}
	return so.String()
}

func TestParkSilencesStopHookAndUnparkRestores(t *testing.T) {
	e := newServerEnv(t)
	ctx := context.Background()
	sess := parkSession(t, e)
	if _, err := e.conn(t, "sam").Bus.Send(ctx, bus.SendInput{Channel: "general", Content: "hi"}); err != nil {
		t.Fatal(err)
	}
	if out := runStop(t, e); !strings.Contains(out, `"block"`) {
		t.Fatalf("before park: %q", out)
	}
	for i := 0; i < 2; i++ { // twice: a no-op that succeeds
		var so, se testkit.LockedBuffer
		if code := RunPark(ctx, nil, e.Environ, strings.NewReader(""), &so, &se); code != 0 {
			t.Fatalf("park: exit %d stderr %q", code, se.String())
		}
	}
	if f, _ := sessionstate.Read(e.DataDir, sess.ID); !f.Parked {
		t.Fatal("the state file is not parked")
	}
	if out := runStop(t, e); out != "" {
		t.Fatalf("parked, messages pending: stop hook printed %q", out)
	}
	for i := 0; i < 2; i++ {
		var so, se testkit.LockedBuffer
		if code := RunUnpark(ctx, nil, e.Environ, strings.NewReader(`{"prompt":"hi"}`), &so, &se); code != 0 || so.String() != "" || se.String() != "" {
			t.Fatalf("unpark: exit %d stdout %q stderr %q", code, so.String(), se.String())
		}
	}
	if out := runStop(t, e); !strings.Contains(out, `"block"`) {
		t.Fatalf("after unpark: %q", out)
	}
}

func TestWaitStartedBeforeParkDoesNotWake(t *testing.T) {
	e := newServerEnv(t)
	ctx := context.Background()
	parkSession(t, e)
	var so, se testkit.LockedBuffer
	done := make(chan int, 1)
	go func() {
		done <- RunWait(ctx, []string{"-timeout", "3s"}, e.Environ, strings.NewReader(""), &so, &se)
	}()
	time.Sleep(300 * time.Millisecond)
	var pso, pse testkit.LockedBuffer
	if code := RunPark(ctx, nil, e.Environ, strings.NewReader(""), &pso, &pse); code != 0 {
		t.Fatalf("park: %d %q", code, pse.String())
	}
	if _, err := e.conn(t, "sam").Bus.Send(ctx, bus.SendInput{Channel: "general", Content: "hi"}); err != nil {
		t.Fatal(err)
	}
	select {
	case code := <-done:
		if code != 1 || so.String() != "" {
			t.Fatalf("exit %d stdout %q stderr %q, want 1 and nothing", code, so.String(), se.String())
		}
	case <-time.After(6 * time.Second):
		t.Fatal("wait did not time out")
	}
}

func TestWatchStartedBeforeParkPrintsNothing(t *testing.T) {
	e := newServerEnv(t)
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	parkSession(t, e)
	var so, se testkit.LockedBuffer
	done := make(chan int, 1)
	go func() { done <- RunWatch(ctx, nil, e.Environ, strings.NewReader(""), &so, &se) }()
	time.Sleep(300 * time.Millisecond)
	var pso, pse testkit.LockedBuffer
	if code := RunPark(context.Background(), nil, e.Environ, strings.NewReader(""), &pso, &pse); code != 0 {
		t.Fatalf("park: %d %q", code, pse.String())
	}
	if _, err := e.conn(t, "sam").Bus.Send(context.Background(), bus.SendInput{Channel: "general", Content: "hi"}); err != nil {
		t.Fatal(err)
	}
	<-done
	if so.String() != "" {
		t.Fatalf("a parked watch printed %q", so.String())
	}
}

func TestUnparkDrainsLargeStdin(t *testing.T) {
	e := newServerEnv(t)
	sess := parkSession(t, e)
	if err := sessionstate.SetParked(e.DataDir, sess.ID, true); err != nil {
		t.Fatal(err)
	}
	r := &countReader{n: 200 << 10}
	var so, se testkit.LockedBuffer
	if code := RunUnpark(context.Background(), nil, e.Environ, r, &so, &se); code != 0 {
		t.Fatalf("exit %d", code)
	}
	if r.n != 0 {
		t.Fatalf("%d bytes of stdin left unread", r.n)
	}
	if f, _ := sessionstate.Read(e.DataDir, sess.ID); f.Parked {
		t.Fatal("still parked")
	}
}

func TestUnparkHeldOpenStdinDoesNotHang(t *testing.T) {
	e := newServerEnv(t)
	sess := parkSession(t, e)
	if err := sessionstate.SetParked(e.DataDir, sess.ID, true); err != nil {
		t.Fatal(err)
	}
	pr, pw := io.Pipe() // never written, never closed: the harness holds stdin open
	t.Cleanup(func() { _ = pw.Close() })
	var so, se testkit.LockedBuffer
	start := time.Now()
	code := RunUnpark(context.Background(), nil, e.Environ, pr, &so, &se)
	// Hang bound, not a speed check: the span includes setup and a loaded machine
	// stretches it.
	if d := time.Since(start); code != 0 || d > hookBudget+2*time.Second {
		t.Fatalf("exit %d after %v, want 0 within the %v budget plus slack", code, d, hookBudget)
	}
	if f, _ := sessionstate.Read(e.DataDir, sess.ID); f.Parked {
		t.Fatal("still parked")
	}
	if b, err := os.ReadFile(hookLogPath(e.DataDir)); err == nil && len(b) > 0 {
		t.Fatalf("hook log is not empty: %q", b)
	}
}

type countReader struct{ n int }

func (c *countReader) Read(p []byte) (int, error) {
	if c.n == 0 {
		return 0, io.EOF
	}
	k := min(len(p), c.n)
	c.n -= k
	return k, nil
}
