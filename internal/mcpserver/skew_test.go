package mcpserver_test

import (
	"context"
	"testing"

	"github.com/ericfitz/agentmesh/internal/bus"
	"github.com/ericfitz/agentmesh/internal/client"
	"github.com/ericfitz/agentmesh/internal/mcpserver"
)

// A registration whose server reports no time carries no clock members.
// It stays on local mode (ADR 0030 plan 3 ruling 4): a real server always
// reports its time, and a server profile has no seam to wrap the Bus in.
func TestRegisterWithoutServerTime(t *testing.T) {
	e := newTestEnv(t)
	r := startServer(t, e, newFakeTable(), "test-client", func(o *mcpserver.Options) {
		withLocal(o)
		inner := o.Client.Local
		o.Client.Local = func(ctx context.Context, co client.Options, rs client.Resolved) (*client.Conn, error) {
			c, err := inner(ctx, co, rs)
			if err == nil {
				c.Bus = zeroTimeBus{c.Bus}
			}
			return c, err
		}
	})
	got := r.must(t, "register", nil)
	for _, k := range []string{"server_time", "clock_skew_ms", "clock_warning"} {
		if _, ok := got[k]; ok {
			t.Errorf("%s present: %v", k, got)
		}
	}
}

type zeroTimeBus struct{ bus.Bus }

func (b zeroTimeBus) Open(ctx context.Context, in bus.OpenSessionInput) (bus.Session, error) {
	s, err := b.Bus.Open(ctx, in)
	s.ServerTime = 0
	return s, err
}
