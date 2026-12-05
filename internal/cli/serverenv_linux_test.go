package cli

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/ericfitz/agentmesh/internal/client"
	"github.com/ericfitz/agentmesh/internal/pgtest"
	"github.com/ericfitz/agentmesh/internal/procs"
	"github.com/ericfitz/agentmesh/internal/profile"
	"github.com/ericfitz/agentmesh/internal/servertest"
	"github.com/ericfitz/agentmesh/internal/store"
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
	now func() time.Time // servertest.Options.Now: the one clock of the server and the clients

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
	se := &serverEnv{testEnv: e, srv: srv, now: so.Now, registered: map[string]bool{}}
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
		e.srv.Register(t, e.ConfigDir, e.DataDir, "default", id, e.now)
		e.registered[id] = true
	}
}

// conn opens the default profile as identity (registered first when it is not),
// closed in t.Cleanup.
func (e *serverEnv) conn(t *testing.T, identity string, tune ...func(*client.Options)) *client.Conn {
	t.Helper()
	e.register(t, identity)
	o := client.Options{Environ: e.Environ, Cwd: e.Home, Identity: identity, Now: e.now}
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

// lapse expires the session's lease a day ago, past the skew, as a session
// whose harness idled longer than the lease: the next write needs a resume.
func (e *serverEnv) lapse(t *testing.T, session string) {
	t.Helper()
	now := time.Now
	if e.now != nil {
		now = e.now
	}
	until := now().Add(-24 * time.Hour).UnixMilli()
	err := e.srv.Store.Tx(context.Background(), func(ctx context.Context, tx store.Tx) error {
		return tx.RenewLease(ctx, session, until)
	})
	if err != nil {
		t.Fatal(err)
	}
}

// adminServerEnv makes pat an administrator of a fresh server.
func adminServerEnv(t *testing.T) *serverEnv {
	t.Helper()
	e := newServerEnv(t)
	e.srv.MakeAdmin(t, "pat", true)
	return e
}

// TestServerEnvFixture: pat is registered at start, a second register is a
// no-op (the key file is not rewritten), conn opens any registered identity, and
// the package globals newTestEnv pinned are restored after the cleanup.
func TestServerEnvFixture(t *testing.T) {
	prevPoll, prevSelf := procs.HarnessPollInterval, selfPID()
	t.Run("inner", func(t *testing.T) {
		e := newServerEnv(t)
		key := filepath.Join(profile.CredentialDir(e.ConfigDir, "default"), "pat")
		before, err := os.ReadFile(key)
		if err != nil {
			t.Fatalf("pat has no key after newServerEnv: %v", err)
		}
		e.register(t, "pat", "pat")
		after, err := os.ReadFile(key)
		if err != nil || !bytes.Equal(before, after) {
			t.Fatalf("a second register rewrote the key: %v", err)
		}
		pat, sam := e.conn(t, "pat"), e.conn(t, "sam")
		if pat.Resolved.Identity != "pat" || sam.Resolved.Identity != "sam" || pat.Resolved.Profile.Mode != profile.ModeServer {
			t.Fatalf("resolved %+v %+v", pat.Resolved, sam.Resolved)
		}
		if _, err := sam.Bus.ListChannels(context.Background()); err != nil {
			t.Fatal(err)
		}
		if testClientOptions == nil || selfPID() != 42 {
			t.Fatal("the globals are not pinned inside the test")
		}
	})
	if testClientOptions != nil || procs.HarnessPollInterval != prevPoll || selfPID() != prevSelf {
		t.Fatal("the globals were not restored after the cleanup")
	}
	if _, ok := processTable.(*fakeTable); ok {
		t.Fatal("processTable is still the fake after the cleanup")
	}
}
