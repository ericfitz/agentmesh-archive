// Package servertest runs the real server in the test process over a pgtest
// schema, so a client test dials it as a server profile (ADR 0030 plan 3).
// It composes what internal/server/cmd does for a start (trust fixture, leaf
// manager, issuer, bearer authentication) and calls cmd.Serve on a listener it
// bound itself. Imported by test code only; it links the server, so its
// importers' tests are server-only.
package servertest

import (
	"context"
	"errors"
	"net"
	"testing"
	"time"

	"github.com/ericfitz/agentmesh/internal/auth/keys"
	"github.com/ericfitz/agentmesh/internal/auth/token"
	"github.com/ericfitz/agentmesh/internal/client"
	"github.com/ericfitz/agentmesh/internal/core"
	"github.com/ericfitz/agentmesh/internal/core/identities"
	"github.com/ericfitz/agentmesh/internal/core/maintenance"
	"github.com/ericfitz/agentmesh/internal/core/notify"
	"github.com/ericfitz/agentmesh/internal/pgtest"
	"github.com/ericfitz/agentmesh/internal/pki"
	"github.com/ericfitz/agentmesh/internal/profile"
	"github.com/ericfitz/agentmesh/internal/server"
	"github.com/ericfitz/agentmesh/internal/server/cmd"
	"github.com/ericfitz/agentmesh/internal/store"
	"github.com/ericfitz/agentmesh/internal/store/postgres"
	"github.com/ericfitz/agentmesh/internal/trusttest"
)

const (
	// defaultTokenLifetime is the bearer's lifetime when Options.TokenLifetime is 0.
	defaultTokenLifetime = time.Hour
	// stopTimeout bounds the wait for Serve to return at cleanup.
	stopTimeout = 30 * time.Second
	// startTimeout bounds the wait for Serve to listen.
	startTimeout = 30 * time.Second
)

// Options configure Start; every zero value is the default named.
type Options struct {
	Config       *core.Config     // nil: Pinned()
	Now          func() time.Time // nil: time.Now; the clock of the trust fixture, both cores and the issuer
	Registration identities.Mode  // "": identities.ModeOpen
	Notifier     notify.Notifier  // nil: Serve's default
	// TokenLifetime is the bearer's lifetime (cmd.Run's token_lifetime_seconds);
	// 0: one hour. Leaf validity (168 hours) must stay above twice it.
	TokenLifetime time.Duration
}

// Server is a running server and the handles a test uses beside the wire.
type Server struct {
	URL   string      // http://127.0.0.1:<port>
	DSN   string      // the schema-scoped DSN
	Store store.Store // a handle on the server's database
	// Core is a second core over Store with the same Config, clock, trust
	// source and signer (plan ruling 3); it serves no requests. Its writes do
	// not wake the serving core's watchers: the two cores have separate
	// in-process notifiers (Start does not share Options.Notifier with this
	// core), so a wake needs a write through the wire.
	Core  *core.Core
	Trust *trusttest.Fixture

	maint maintenance.Service
}

// Pinned is core.Defaults with the watch merge window off (a wake delivers at
// once) and the maintenance interval at an hour (no tick runs on its own).
func Pinned() *core.Config {
	c := core.Defaults()
	c.WatchMergeSeconds = 0
	c.MaintenanceIntervalSeconds = 3600
	return &c
}

// Start serves until t.Cleanup and fails the test if Serve returns an error.
func Start(t testing.TB, o Options) *Server {
	t.Helper()
	cfg := o.Config
	if cfg == nil {
		cfg = Pinned()
	}
	now := o.Now
	if now == nil {
		now = time.Now
	}
	mode := o.Registration
	if mode == "" {
		mode = identities.ModeOpen
	}
	life := o.TokenLifetime
	if life == 0 {
		life = defaultTokenLifetime
	}
	ctx := context.Background()

	dsn := pgtest.DSN(t)
	serveStore := pgtest.OpenDSN(t, dsn, postgres.Options{})
	testStore := pgtest.OpenDSN(t, dsn, postgres.Options{})

	fx := trusttest.New(t, now())
	// The first core is the manager's, as in cmd.Run; the serving core is
	// built by Serve.
	c1, err := core.New(serveStore, *cfg, core.Options{Now: now})
	if err != nil {
		t.Fatalf("servertest: core: %v", err)
	}
	mgr := fx.Manager(t, c1)

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("servertest: listen: %v", err)
	}
	url := "http://" + ln.Addr().String()
	issuer, err := token.NewIssuer(ctx, url, mgr, life, now)
	if err != nil {
		_ = ln.Close()
		t.Fatalf("servertest: issuer: %v", err)
	}
	mgr.SetOnChange(issuer.Invalidate)

	sctx, cancel := context.WithCancel(ctx)
	ready := make(chan struct{})
	errc := make(chan error, 1)
	go func() {
		errc <- cmd.Serve(sctx, cmd.Config{
			Listener:     ln,
			Store:        serveStore,
			Notifier:     o.Notifier,
			Auth:         server.Bearer{Verifier: token.Verifier{Own: issuer}, Now: now},
			Cfg:          cfg,
			Now:          now,
			Registration: mode,
			Issuer:       issuer,
			SigningKeys:  mgr,
			Ready:        func(net.Addr) { close(ready) },
		})
	}()
	var served bool
	stop := func() {
		cancel()
		select {
		case err := <-errc:
			if err != nil && !errors.Is(err, context.Canceled) && served {
				t.Errorf("servertest: Serve: %v", err)
			}
		case <-time.After(stopTimeout):
			t.Errorf("servertest: Serve did not return within %v", stopTimeout)
		}
	}
	select {
	case <-ready:
		served = true
	case err := <-errc:
		cancel()
		t.Fatalf("servertest: Serve returned before listening: %v", err)
	case <-time.After(startTimeout):
		stop()
		t.Fatalf("servertest: Serve did not listen within %v", startTimeout)
	}
	// Registered after the stores' closes, so it runs before them.
	t.Cleanup(stop)

	// The manager is the trust source and the signer, as in Serve, so a write
	// through Core under core.WithCaller (a human claim) is signed like a
	// request's.
	c2, err := core.New(testStore, *cfg, core.Options{Now: now, Trust: mgr, Signer: mgr})
	if err != nil {
		t.Fatalf("servertest: second core: %v", err)
	}
	m := maintenance.New(c2)
	tr := mgr.Trust()
	m.Trust = &tr
	return &Server{URL: url, DSN: dsn, Store: testStore, Core: c2, Trust: fx, maint: m}
}

// Tick runs one maintenance pass on the second core; it holds the maintenance
// lock from the first call on (the serving core never ticks: the interval is
// an hour), so ran is true each time.
func (s *Server) Tick(ctx context.Context) (ran bool, report []maintenance.JobResult) {
	return s.maint.Tick(ctx)
}

// MakeAdmin sets or clears the administrator flag through the second core.
func (s *Server) MakeAdmin(t testing.TB, identity string, on bool) {
	t.Helper()
	if err := (identities.Service{Core: s.Core}).MakeAdmin(context.Background(), identity, on); err != nil {
		t.Fatalf("servertest: MakeAdmin(%q, %v): %v", identity, on, err)
	}
}

// Profile is the server profile for this server: Server, RootThumbprint and
// Installation of the fixture.
func (s *Server) Profile(name, identity string) profile.Profile {
	return profile.Profile{
		Name:           name,
		Mode:           profile.ModeServer,
		Server:         s.URL,
		Identity:       identity,
		RootThumbprint: pki.Thumbprint(s.Trust.Root.Raw),
		Installation:   s.Trust.Installation,
	}
}

// Register creates a key for identity, registers it, saves it under
// profile.CredentialDir(configDir, profileName) and makes the first contact
// (the pin and one bearer exchange into dataDir), so a later command prints no
// trust notice. When config.json does not define profileName, the registration
// writes it from Profile. now nil: time.Now.
func (s *Server) Register(t testing.TB, configDir, dataDir, profileName, identity string, now func() time.Time) {
	t.Helper()
	p := s.Profile(profileName, identity)
	o := client.Options{
		Environ:  []string{"AGENTMESH_CONFIG_DIR=" + configDir, "AGENTMESH_DATA_DIR=" + dataDir},
		Cwd:      configDir,
		Profile:  profileName,
		Identity: identity,
		Now:      now,
	}
	sel, err := client.SelectProfile(o)
	if err != nil {
		t.Fatalf("servertest: select profile: %v", err)
	}
	if sel.Defined {
		// A defined profile must already name this server and its trust, or
		// the registration would silently talk to another installation.
		d := sel.Profile
		if d.Server != p.Server || d.RootThumbprint != p.RootThumbprint || d.Installation != p.Installation {
			t.Fatalf("servertest: profile %q in %s names server %q, root_thumbprint %q, installation %q; this server is %q, %q, %q",
				profileName, configDir, d.Server, d.RootThumbprint, d.Installation, p.Server, p.RootThumbprint, p.Installation)
		}
	} else {
		o.Server, o.RootThumbprint, o.Installation = p.Server, p.RootThumbprint, p.Installation
	}
	ctx := context.Background()
	if _, err := client.RegisterIdentity(ctx, client.RegisterRequest{Options: o, Algorithm: keys.EdDSA}); err != nil {
		t.Fatalf("servertest: register %q: %v", identity, err)
	}
	o.Server, o.RootThumbprint, o.Installation = "", "", ""
	conn, err := client.Open(ctx, o)
	if err != nil {
		t.Fatalf("servertest: first contact: %v", err)
	}
	defer func() { _ = conn.Close() }()
	if _, err := conn.Bus.ListChannels(ctx); err != nil {
		t.Fatalf("servertest: first call: %v", err)
	}
}
