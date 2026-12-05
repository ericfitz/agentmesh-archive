package mcpserver_test

import (
	"context"
	"sync"
	"testing"

	"github.com/ericfitz/agentmesh/internal/client"
	"github.com/ericfitz/agentmesh/internal/pgtest"
	"github.com/ericfitz/agentmesh/internal/servertest"
)

// The package's TestMain runs the tests through pgtest.Run in a Linux build,
// which stops the Postgres container the tests started (run_test.go).
func init() { runTests = pgtest.Run }

// serverEnv is a testEnv whose profile `default` is a server profile for an
// in-process server over Postgres (ADR 0030 plan 3), identity pat registered.
type serverEnv struct {
	*testEnv
	srv *servertest.Server

	mu         sync.Mutex
	registered map[string]bool
}

// newServerEnv starts the server (o[0], or servertest's defaults) and points
// the default profile at it. The server's clock, when o.Now is set, is also
// the clients' (testEnv.Now), so a test that advances it moves both.
func newServerEnv(t *testing.T, o ...servertest.Options) *serverEnv {
	t.Helper()
	if len(o) > 1 {
		t.Fatalf("newServerEnv: %d option sets", len(o))
	}
	var so servertest.Options
	if len(o) == 1 {
		so = o[0]
	}
	e := newTestEnv(t)
	e.Now = so.Now
	srv := servertest.Start(t, so)
	e.Config.Profiles["default"] = srv.Profile("default", "pat")
	if err := e.Config.Save(); err != nil {
		t.Fatal(err)
	}
	se := &serverEnv{testEnv: e, srv: srv, registered: map[string]bool{}}
	se.register(t, "pat")
	return se
}

// register creates a key for each identity that is not registered yet and
// registers it with the server (open registration); a repeat is a no-op.
func (e *serverEnv) register(t *testing.T, identities ...string) {
	t.Helper()
	e.mu.Lock()
	defer e.mu.Unlock()
	for _, id := range identities {
		if e.registered[id] {
			continue
		}
		e.srv.Register(t, e.ConfigDir, e.DataDir, "default", id, e.Now)
		e.registered[id] = true
	}
}

// conn opens the default profile as identity (registered first when it is not),
// closed in t.Cleanup.
func (e *serverEnv) conn(t *testing.T, identity string, tune ...func(*client.Options)) *client.Conn {
	t.Helper()
	e.register(t, identity)
	o := e.clientOptions()
	o.Identity = identity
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
