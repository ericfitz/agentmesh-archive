package mcpserver_test

import (
	"context"
	"testing"

	"github.com/ericfitz/agentmesh/internal/bus"
	"github.com/ericfitz/agentmesh/internal/client"
	"github.com/ericfitz/agentmesh/internal/mcpserver"
)

// A registration whose server reports no time carries no clock members.
// A real server always reports its time, so a stub Bus (the seam is
// mcpserver.SetTestConn) answers Open without it.
func TestRegisterWithoutServerTime(t *testing.T) {
	e := newTestEnv(t)
	e.saveCredential(t, "pat")
	t.Cleanup(mcpserver.SetTestConn(func(c *client.Conn) { c.Bus = zeroTimeBus{c.Bus} }))
	r := startServer(t, e, newFakeTable(), "test-client", func(o *mcpserver.Options) { o.Client.NoDiscover = true })
	got := r.must(t, "register", nil)
	for _, k := range []string{"server_time", "clock_skew_ms", "clock_warning"} {
		if _, ok := got[k]; ok {
			t.Errorf("%s present: %v", k, got)
		}
	}
}

type zeroTimeBus struct{ bus.Bus }

func (b zeroTimeBus) Open(context.Context, bus.OpenSessionInput) (bus.Session, error) {
	return bus.Session{ID: "s1", Identity: "pat", DisplayName: "pat", ResumeToken: "tok"}, nil
}
