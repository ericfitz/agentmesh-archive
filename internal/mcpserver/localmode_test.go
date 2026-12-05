package mcpserver_test

import (
	"context"
	"testing"

	"github.com/ericfitz/agentmesh/internal/bus"
	"github.com/ericfitz/agentmesh/internal/client"
	"github.com/ericfitz/agentmesh/internal/client/localmode"
	"github.com/ericfitz/agentmesh/internal/core"
	"github.com/ericfitz/agentmesh/internal/mcpserver"
	"github.com/ericfitz/agentmesh/internal/store"
)

// The helpers of the tests that stay on local mode (ADR 0030 plan 3 ruling 4;
// Task 17 deletes them with local mode): the tests that wrap the local Bus in
// a stub, which a server profile has no seam for, and the tests of a
// behavior only local mode has.

// pinned is core.Defaults with the wake merge window off, so a wake does not
// wait two seconds for more messages.
func pinned() *core.Config {
	c := core.Defaults()
	c.WatchMergeSeconds = 0
	return &c
}

// localOpener opens a local profile over a SQLite file in the data dir.
func localOpener() client.LocalOpener {
	return localmode.Opener(localmode.Options{Config: pinned()})
}

// withLocal gives the server's client the local opener.
func withLocal(o *mcpserver.Options) { o.Client.Local = localOpener() }

// localConn opens the default (local) profile as identity, closed in t.Cleanup.
func (e *testEnv) localConn(t *testing.T, identity string) *client.Conn {
	t.Helper()
	o := e.clientOptions()
	o.Local = localOpener()
	o.Identity = identity
	c, err := client.Open(context.Background(), o)
	if err != nil {
		t.Fatalf("open as %s: %v", identity, err)
	}
	t.Cleanup(func() { _ = c.Close() })
	return c
}

// humanConn creates the human identity email directly in the Store (there is
// no sign-in path in a local profile) and opens it with a live session.
func humanConn(t *testing.T, e *testEnv, email string) *client.Conn {
	t.Helper()
	ctx := context.Background()
	boot := e.localConn(t, "boot") // opening a Conn creates its identity as an agent, so create the human first
	now := localmode.Core(boot).NowMs()
	if err := localmode.Core(boot).Store.Tx(ctx, func(ctx context.Context, tx store.Tx) error {
		return tx.CreateHuman(ctx, store.HumanBinding{Identity: email, ClaimType: store.ClaimEmail, Value: email}, now)
	}); err != nil {
		t.Fatal(err)
	}
	c := e.localConn(t, email)
	if _, err := c.Bus.Open(ctx, bus.OpenSessionInput{}); err != nil {
		t.Fatal(err)
	}
	return c
}
