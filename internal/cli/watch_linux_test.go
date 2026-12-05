package cli

import (
	"context"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/ericfitz/agentmesh/internal/testkit"

	"github.com/ericfitz/agentmesh/internal/bus"
	"github.com/ericfitz/agentmesh/internal/sessionstate"
)

func TestWatchPrintsOneLinePerWakeAndNeverExits(t *testing.T) {
	e := newServerEnv(t)
	prev := watchMinGap
	watchMinGap = 40 * time.Millisecond
	t.Cleanup(func() { watchMinGap = prev })
	ctx := context.Background()

	pat, sam := e.conn(t, "pat"), e.conn(t, "sam")
	sess, err := pat.Bus.Open(ctx, bus.OpenSessionInput{})
	if err != nil {
		t.Fatal(err)
	}
	e.writeState(t, sessionstate.File{Session: sess.ID, Identity: "pat", Profile: "default", DisplayName: sess.DisplayName, ResumeToken: sess.ResumeToken,
		HarnessPID: testHarness.Pid, HarnessStart: testHarness.Start, Primary: true, OpenedAt: 1})
	send := func() {
		t.Helper()
		if _, err := sam.Bus.Send(ctx, bus.SendInput{Channel: "general", Content: "hi"}); err != nil {
			t.Fatal(err)
		}
	}
	send() // the backlog, announced once

	wctx, cancel := context.WithCancel(ctx)
	defer cancel()
	var so, se testkit.LockedBuffer
	done := make(chan int, 1)
	go func() { done <- RunWatch(wctx, nil, e.Environ, strings.NewReader(""), &so, &se) }()

	var stamps []time.Time
	lines := func() []string {
		s := strings.TrimSpace(so.String())
		if s == "" {
			return nil
		}
		return strings.Split(s, "\n")
	}
	waitLines := func(n int) {
		t.Helper()
		deadline := time.Now().Add(3 * time.Second)
		for len(lines()) < n {
			if time.Now().After(deadline) {
				t.Fatalf("want %d lines, have %q (stderr %q)", n, so.String(), se.String())
			}
			time.Sleep(5 * time.Millisecond)
		}
		stamps = append(stamps, time.Now())
	}
	waitLines(1)
	time.Sleep(300 * time.Millisecond)
	send()
	waitLines(2)
	time.Sleep(300 * time.Millisecond)
	send()
	waitLines(3)

	re := regexp.MustCompile(`^agentmesh: \d+ new message\(s\) for ` + regexp.QuoteMeta(sess.DisplayName) + ` on general; call receive$`)
	for i, l := range lines() {
		if !re.MatchString(l) {
			t.Errorf("line %d %q does not match", i, l)
		}
	}
	if !strings.Contains(lines()[0], "1 new message(s)") {
		t.Errorf("the backlog line %q", lines()[0])
	}
	for i := 1; i < len(stamps); i++ {
		if stamps[i].Sub(stamps[i-1]) < watchMinGap {
			t.Errorf("lines %d and %d only %v apart", i, i+1, stamps[i].Sub(stamps[i-1]))
		}
	}
	select {
	case code := <-done:
		t.Fatalf("watch exited %d on its own", code)
	case <-time.After(500 * time.Millisecond):
	}
	before := so.String()
	cancel()
	select {
	case code := <-done:
		if code != 3 {
			t.Fatalf("exit %d after cancel, want 3 (stderr %q)", code, se.String())
		}
	case <-time.After(2 * time.Second):
		t.Fatal("watch did not exit after cancel")
	}
	if so.String() != before || se.String() != "" {
		t.Fatalf("output after cancel: stdout %q stderr %q", so.String(), se.String())
	}
}

func TestWatchResumesLapsedSession(t *testing.T) {
	e := newServerEnv(t)
	prev := watchMinGap
	watchMinGap = 40 * time.Millisecond
	t.Cleanup(func() { watchMinGap = prev })
	ctx := context.Background()

	old := e.conn(t, "pat")
	sess, err := old.Bus.Open(ctx, bus.OpenSessionInput{})
	if err != nil {
		t.Fatal(err)
	}
	e.lapse(t, sess.ID)
	sam := e.conn(t, "sam")
	e.writeState(t, sessionstate.File{Session: sess.ID, Identity: "pat", Profile: "default", DisplayName: sess.DisplayName, ResumeToken: sess.ResumeToken,
		HarnessPID: testHarness.Pid, HarnessStart: testHarness.Start, Primary: true, OpenedAt: 1})

	wctx, cancel := context.WithCancel(ctx)
	defer cancel()
	var so, se testkit.LockedBuffer
	done := make(chan int, 1)
	go func() { done <- RunWatch(wctx, nil, e.Environ, strings.NewReader(""), &so, &se) }()
	time.Sleep(300 * time.Millisecond)
	if _, err := sam.Bus.Send(ctx, bus.SendInput{Channel: "general", Content: "hi"}); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(3 * time.Second)
	for !strings.Contains(so.String(), "call receive") {
		select {
		case code := <-done:
			t.Fatalf("exit %d (stderr %q)", code, se.String())
		default:
		}
		if time.Now().After(deadline) {
			t.Fatalf("no line; stdout %q stderr %q", so.String(), se.String())
		}
		time.Sleep(5 * time.Millisecond)
	}
	cancel()
	if code := <-done; code != 3 {
		t.Fatalf("exit %d, want 3", code)
	}

	// -session with no state file: nothing to resume with.
	e2 := newServerEnv(t)
	old2 := e2.conn(t, "pat")
	sess2, err := old2.Bus.Open(ctx, bus.OpenSessionInput{})
	if err != nil {
		t.Fatal(err)
	}
	e2.lapse(t, sess2.ID)
	var so2, se2 testkit.LockedBuffer
	if code := RunWatch(ctx, []string{"-session", sess2.ID}, e2.Environ, strings.NewReader(""), &so2, &se2); code != 2 ||
		!strings.Contains(se2.String(), "session_lapsed") {
		t.Fatalf("exit %d, stderr %q", code, se2.String())
	}
}

func TestWatchReplacedExits3Silent(t *testing.T) {
	e := newServerEnv(t)
	ctx := context.Background()
	pat := e.conn(t, "pat")
	sess, err := pat.Bus.Open(ctx, bus.OpenSessionInput{})
	if err != nil {
		t.Fatal(err)
	}
	e.writeState(t, sessionstate.File{Session: sess.ID, Identity: "pat", Profile: "default", DisplayName: sess.DisplayName, ResumeToken: sess.ResumeToken,
		HarnessPID: testHarness.Pid, HarnessStart: testHarness.Start, Primary: true, OpenedAt: 1})

	var so1, se1, so2, se2 testkit.LockedBuffer
	c1, c2 := make(chan int, 1), make(chan int, 1)
	ctx2, cancel2 := context.WithCancel(ctx)
	defer cancel2()
	go func() { c1 <- RunWatch(ctx, nil, e.Environ, strings.NewReader(""), &so1, &se1) }()
	time.Sleep(400 * time.Millisecond)
	go func() { c2 <- RunWatch(ctx2, nil, e.Environ, strings.NewReader(""), &so2, &se2) }()
	select {
	case code := <-c1:
		if code != 3 || so1.String() != "" || se1.String() != "" {
			t.Fatalf("first: exit %d stdout %q stderr %q", code, so1.String(), se1.String())
		}
	case <-time.After(time.Second):
		t.Fatal("the first watch was not replaced within 1 s")
	}
	select {
	case code := <-c2:
		t.Fatalf("the second watch exited %d", code)
	case <-time.After(200 * time.Millisecond):
	}
	cancel2()
	if code := <-c2; code != 3 {
		t.Fatalf("second after cancel: %d", code)
	}
}

func TestWatchHarnessGoneExits4(t *testing.T) {
	e := newServerEnv(t)
	ctx := context.Background()
	pat := e.conn(t, "pat")
	sess, err := pat.Bus.Open(ctx, bus.OpenSessionInput{})
	if err != nil {
		t.Fatal(err)
	}
	e.writeState(t, sessionstate.File{Session: sess.ID, Identity: "pat", Profile: "default", DisplayName: sess.DisplayName, ResumeToken: sess.ResumeToken,
		HarnessPID: testHarness.Pid, HarnessStart: testHarness.Start, Primary: true, OpenedAt: 1})

	var so, se testkit.LockedBuffer
	done := make(chan int, 1)
	go func() { done <- RunWatch(ctx, nil, e.Environ, strings.NewReader(""), &so, &se) }()
	time.Sleep(300 * time.Millisecond)
	processTable.(*fakeTable).set(10, 1, 5, "claude") // keep the walk answering
	processTable.(*fakeTable).setGone(10)
	select {
	case code := <-done:
		if code != 4 || so.String() != "" || se.String() != "" {
			t.Fatalf("exit %d stdout %q stderr %q", code, so.String(), se.String())
		}
	case <-time.After(time.Second):
		t.Fatal("no exit 4")
	}

	// -no-harness-watch: the lookup finds the harness gone only at the start;
	// here the harness is already gone, so the start exits 4 at once.
	var so2, se2 testkit.LockedBuffer
	if code := RunWatch(ctx, []string{"-no-harness-watch"}, e.Environ, strings.NewReader(""), &so2, &se2); code != 4 {
		t.Fatalf("already-gone harness: exit %d", code)
	}
}

func TestWatchNoHarnessWatchKeepsRunning(t *testing.T) {
	e := newServerEnv(t)
	ctx := context.Background()
	pat := e.conn(t, "pat")
	sess, err := pat.Bus.Open(ctx, bus.OpenSessionInput{})
	if err != nil {
		t.Fatal(err)
	}
	e.writeState(t, sessionstate.File{Session: sess.ID, Identity: "pat", Profile: "default", DisplayName: sess.DisplayName, ResumeToken: sess.ResumeToken,
		HarnessPID: testHarness.Pid, HarnessStart: testHarness.Start, Primary: true, OpenedAt: 1})
	wctx, cancel := context.WithCancel(ctx)
	defer cancel()
	var so, se testkit.LockedBuffer
	done := make(chan int, 1)
	go func() {
		done <- RunWatch(wctx, []string{"-no-harness-watch"}, e.Environ, strings.NewReader(""), &so, &se)
	}()
	time.Sleep(200 * time.Millisecond)
	// The harness's start time changes (pid reuse) after the lookup.
	processTable.(*fakeTable).set(10, 1, 6, "claude")
	select {
	case code := <-done:
		t.Fatalf("exited %d with -no-harness-watch", code)
	case <-time.After(300 * time.Millisecond):
	}
	cancel()
	if code := <-done; code != 3 {
		t.Fatalf("exit %d", code)
	}
}

// TestWatchStartedInGapReplacesOlder is the review's gap inversion: a newer
// watch started while the older one is in its post-wake gap replaces the
// older (spec 3.5, Decision 68), not the other way round. The older stays
// armed through its gap, so its next arm cannot replace the newer one.
func TestWatchStartedInGapReplacesOlder(t *testing.T) {
	prev := watchMinGap
	watchMinGap = 1500 * time.Millisecond
	t.Cleanup(func() { watchMinGap = prev })
	e := newServerEnv(t)
	ctx := context.Background()
	pat, sam := e.conn(t, "pat"), e.conn(t, "sam")
	sess, err := pat.Bus.Open(ctx, bus.OpenSessionInput{})
	if err != nil {
		t.Fatal(err)
	}
	e.writeState(t, sessionstate.File{Session: sess.ID, Identity: "pat", Profile: "default", DisplayName: sess.DisplayName, ResumeToken: sess.ResumeToken,
		HarnessPID: testHarness.Pid, HarnessStart: testHarness.Start, Primary: true, OpenedAt: 1})
	var so1, se1, so2, se2 testkit.LockedBuffer
	older, newer := make(chan int, 1), make(chan int, 1)
	ctx2, cancel2 := context.WithCancel(ctx)
	defer cancel2()
	go func() { older <- RunWatch(ctx, nil, e.Environ, strings.NewReader(""), &so1, &se1) }()
	time.Sleep(400 * time.Millisecond)
	if _, err := sam.Bus.Send(ctx, bus.SendInput{Channel: "general", Content: "hi"}); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(3 * time.Second)
	for so1.String() == "" {
		if time.Now().After(deadline) {
			t.Fatalf("no wake line (stderr %q)", se1.String())
		}
		time.Sleep(10 * time.Millisecond)
	}
	// The agent receives (its batch is pending, so nothing wakes), then starts
	// a newer watch inside the older one's gap.
	if _, err := pat.Bus.Receive(ctx, bus.ReceiveInput{Session: sess.ID}); err != nil {
		t.Fatal(err)
	}
	go func() { newer <- RunWatch(ctx2, nil, e.Environ, strings.NewReader(""), &so2, &se2) }()
	select {
	case code := <-older:
		if code != 3 {
			t.Fatalf("older exited %d, want 3 (stderr %q)", code, se1.String())
		}
	case code := <-newer:
		t.Fatalf("the newer watch exited %d and the older kept running (stderr %q)", code, se2.String())
	case <-time.After(4 * time.Second):
		t.Fatal("the older watch was never replaced")
	}
	select {
	case code := <-newer:
		t.Fatalf("the newer watch exited %d after replacing the older (stderr %q)", code, se2.String())
	case <-time.After(2 * watchMinGap):
	}
}
