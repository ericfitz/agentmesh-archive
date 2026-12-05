package mcpserver_test

import (
	"testing"

	"github.com/ericfitz/agentmesh/internal/pgtest"
)

// subscribeRaw writes a subscription into the server's database, past the Bus
// (see pgtest.SubscribeRaw).
func (e *serverEnv) subscribeRaw(t *testing.T, identity, channel string) {
	t.Helper()
	pgtest.SubscribeRaw(t, e.srv.Store, identity, channel)
}
