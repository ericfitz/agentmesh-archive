package cli

import (
	"context"
	"errors"
	"io"
	"strings"
	"testing"
	"time"

	"github.com/ericfitz/agentmesh/internal/testkit"

	"github.com/ericfitz/agentmesh/internal/bus"
)

func TestWaitFlags(t *testing.T) {
	e := newTestEnv(t)
	for _, args := range [][]string{{"-channel", "x"}, {"-filter", "x"}, {"-timeout", "-1s"}, {"-timeout", "soon"}, {"extra"}} {
		var so, se testkit.LockedBuffer
		if code := RunWait(context.Background(), args, e.Environ, strings.NewReader(""), &so, &se); code != 2 {
			t.Errorf("%v: exit %d, want 2", args, code)
		}
	}
	var so, se testkit.LockedBuffer
	if code := RunWait(context.Background(), []string{"-h"}, e.Environ, strings.NewReader(""), &so, &se); code != 0 {
		t.Errorf("-h: exit %d", code)
	}
}

// waitOnce never asks one Watch for more than the server's per-call ceiling:
// a -timeout of ten minutes arms a 240 s watch and loops (issue #34).
func TestWaitOnceClampsWatchTimeout(t *testing.T) {
	var got []time.Duration
	stop := errors.New("stop")
	s := stubSessions{watch: func(_ context.Context, in bus.WatchInput) (bus.WatchResult, error) {
		got = append(got, in.Timeout)
		return bus.WatchResult{}, stop
	}}
	err := waitOnce(context.Background(), s, nil, "sess", false, 10*time.Minute, io.Discard)
	if !errors.Is(err, stop) || len(got) != 1 || got[0] != bus.MaxWatchTimeout {
		t.Fatalf("waitOnce = %v, watch timeouts %v, want one call of %v", err, got, bus.MaxWatchTimeout)
	}
}
