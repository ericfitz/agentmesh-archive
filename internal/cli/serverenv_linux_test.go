package cli

import (
	"context"
	"sync"
	"testing"

	"github.com/ericfitz/agentmesh/internal/client"
	"github.com/ericfitz/agentmesh/internal/pgtest"
	"github.com/ericfitz/agentmesh/internal/servertest"
)

func init() { runTests = pgtest.Run }

// serverEnv is a testEnv whose profile `default` is a server profile for an
// in-process server over Postgres (ADR 0030 plan 3), identity pat registered.
// The commands under test open it through testClientOptions, which pins
// nothing: server mode reads neither PollInterval nor Notifier, and the wake
// speed is servertest.Pinned's.
type serverEnv struct {
	*testEnv
	srv *servertest.Server

	mu         sync.Mutex
	registered map[string]bool
}

// newServerEnv starts the server (o[0], or servertest's defaults) and points
// the default profile at it.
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
	// newTestEnv pinned the local opener; a server profile reads none of it.
	testClientOptions = func(*client.Options) {}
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
		e.srv.Register(t, e.ConfigDir, e.DataDir, "default", id, nil)
		e.registered[id] = true
	}
}

// conn opens the default profile as identity (registered first when it is not),
// closed in t.Cleanup.
func (e *serverEnv) conn(t *testing.T, identity string, tune ...func(*client.Options)) *client.Conn {
	t.Helper()
	e.register(t, identity)
	o := client.Options{Environ: e.Environ, Cwd: e.Home, Identity: identity}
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

// subscribeRaw writes a subscription into the server's database, past the Bus
// (see pgtest.SubscribeRaw).
func (e *serverEnv) subscribeRaw(t *testing.T, identity, channel string) {
	t.Helper()
	pgtest.SubscribeRaw(t, e.srv.Store, identity, channel)
}

// adminServerEnv makes pat an administrator of a fresh server.
func adminServerEnv(t *testing.T) *serverEnv {
	t.Helper()
	e := newServerEnv(t)
	e.srv.MakeAdmin(t, "pat", true)
	return e
}
