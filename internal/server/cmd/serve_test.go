package cmd

import (
	"bytes"
	"context"
	"database/sql"
	"errors"
	"io"
	"log/slog"
	"net"
	"net/http"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/ericfitz/agentmesh/internal/bus"
	"github.com/ericfitz/agentmesh/internal/core"
	"github.com/ericfitz/agentmesh/internal/core/identities"
	"github.com/ericfitz/agentmesh/internal/core/maintenance"
	"github.com/ericfitz/agentmesh/internal/core/notify"
	"github.com/ericfitz/agentmesh/internal/core/signingkeys"
	"github.com/ericfitz/agentmesh/internal/pgtest"
	"github.com/ericfitz/agentmesh/internal/slackapi"
	"github.com/ericfitz/agentmesh/internal/slackapi/slackfake"
	"github.com/ericfitz/agentmesh/internal/slackbridge"
	"github.com/ericfitz/agentmesh/internal/store"
	"github.com/ericfitz/agentmesh/internal/store/postgres"
	"github.com/ericfitz/agentmesh/internal/trusttest"
)

// pgStore opens a Store on the Postgres schema dsn names; the Store closes
// with the test.
func pgStore(t *testing.T, dsn string) store.Store {
	t.Helper()
	return pgtest.OpenDSN(t, dsn, postgres.Options{})
}

// startServe runs Serve on 127.0.0.1:0 and returns once it is listening. stop
// cancels it and returns Serve's error, waiting at most 10 s.
func startServe(t *testing.T, c Config) (addr string, stop func() error) {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	ready := make(chan net.Addr, 1)
	c.Listen = "127.0.0.1:0"
	if c.Registration == "" {
		c.Registration = identities.ModeOpen
	}
	c.Ready = func(a net.Addr) { ready <- a }
	errc := make(chan error, 1)
	finished := make(chan struct{})
	go func() {
		errc <- Serve(ctx, c)
		close(finished)
	}()
	// A test that fails before stop must not leave Serve running over a store
	// the cleanups are about to close.
	t.Cleanup(func() {
		cancel()
		select {
		case <-finished:
		case <-time.After(10 * time.Second):
			t.Error("Serve did not return after the test ended")
		}
	})
	select {
	case a := <-ready:
		addr = a.String()
	case err := <-errc:
		t.Fatalf("Serve returned before listening: %v", err)
	case <-time.After(10 * time.Second):
		t.Fatal("Serve did not become ready")
	}
	return addr, func() error {
		cancel()
		select {
		case err := <-errc:
			return err
		case <-time.After(10 * time.Second):
			t.Fatal("Serve did not return after cancel")
			return nil
		}
	}
}

func oneSecond() *core.Config {
	cfg := core.Defaults()
	cfg.MaintenanceIntervalSeconds = 1
	return &cfg
}

func channelNames(t *testing.T, s store.Store) []string {
	t.Helper()
	var names []string
	err := s.Tx(context.Background(), func(ctx context.Context, tx store.Tx) error {
		chs, err := tx.ListChannels(ctx)
		for _, c := range chs {
			names = append(names, c.Name)
		}
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return names
}

func TestServeStartsGeneralAndMaintenance(t *testing.T) {
	s := pgStore(t, pgtest.DSN(t))
	err := s.Tx(context.Background(), func(ctx context.Context, tx store.Tx) error {
		return tx.PutReceipt(ctx, store.Receipt{Identity: "pat", Key: "k", Fingerprint: "f", Result: []byte("{}"), ExpiresAt: 1})
	})
	if err != nil {
		t.Fatal(err)
	}
	_, stop := startServe(t, Config{Store: s, Cfg: oneSecond()})

	var general store.Channel
	err = s.Tx(context.Background(), func(ctx context.Context, tx store.Tx) error {
		var err error
		general, err = tx.ChannelByName(ctx, "general")
		return err
	})
	if err != nil {
		t.Fatalf("general: %v", err)
	}
	if general.Creator != "" {
		t.Fatalf("general creator %q, want none (Decision 92)", general.Creator)
	}
	var acl []store.ACLEntry
	err = s.Tx(context.Background(), func(ctx context.Context, tx store.Tx) error {
		var err error
		acl, err = tx.ACL(ctx, general.ID)
		return err
	})
	if err != nil {
		t.Fatalf("general ACL: %v", err)
	}
	if want := store.DefaultACL(""); !reflect.DeepEqual(acl, want) {
		t.Fatalf("general ACL %+v, want the default rows without a creator entry %+v (Decision 92)", acl, want)
	}

	deadline := time.Now().Add(3 * time.Second)
	for {
		var found bool
		err := s.Tx(context.Background(), func(ctx context.Context, tx store.Tx) error {
			var err error
			_, found, err = tx.Receipt(ctx, "pat", "k", 0)
			return err
		})
		if err != nil {
			t.Fatal(err)
		}
		if !found {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("the expired receipt survived 3 s of maintenance")
		}
		time.Sleep(50 * time.Millisecond)
	}
	if err := stop(); err != nil {
		t.Fatalf("Serve: %v", err)
	}
}

func schemaVersion(t *testing.T, db *sql.DB) int64 {
	t.Helper()
	var v int64
	if err := db.QueryRow("SELECT schema_version FROM schema_meta WHERE id = 1").Scan(&v); err != nil {
		t.Fatal(err)
	}
	return v
}

// lockFree reports whether the named Store lock is free: the probe Store (its
// own connection, so no re-entry) takes it and gives it back. It is how a
// test sees that a graceful stop released the lock while the stopped server's
// own Store is still open.
func lockFree(t *testing.T, probe store.Store, name string) bool {
	t.Helper()
	ctx := context.Background()
	now := time.Now().UnixMilli()
	held, err := probe.TryLock(ctx, name, "probe", now, now+60_000)
	if err != nil {
		t.Fatal(err)
	}
	if held {
		if err := probe.Unlock(ctx, name, "probe"); err != nil {
			t.Fatal(err)
		}
	}
	return held
}

// crashHolder takes the named lock through its own Store, as another replica,
// and kills that Store's backend, so the lock is left by a holder that never
// released it (a crash). It returns once Postgres has dropped the lock.
func crashHolder(t *testing.T, dsn, name string) {
	t.Helper()
	ctx := context.Background()
	dead := pgStore(t, dsn)
	now := time.Now().UnixMilli()
	if held, err := dead.TryLock(ctx, name, "crashed-replica", now, now+60_000); err != nil || !held {
		t.Fatalf("the crashing replica did not take the lock: %v, %v", held, err)
	}
	db := rawDB(t, dsn)
	const holder = "FROM pg_locks l WHERE l.locktype = 'advisory' AND l.classid = hashtext(current_schema())::oid AND l.objid = hashtext($1)::oid AND l.pid <> pg_backend_pid()"
	var seen int
	if err := db.QueryRowContext(ctx, "SELECT count(*) "+holder, name).Scan(&seen); err != nil || seen != 1 {
		t.Fatalf("the crashing replica's lock is not visible in pg_locks: count %d, %v", seen, err)
	}
	if _, err := db.ExecContext(ctx, "SELECT pg_terminate_backend(l.pid) "+holder, name); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(5 * time.Second)
	for {
		var c int
		if err := db.QueryRowContext(ctx, "SELECT count(*) "+holder, name).Scan(&c); err != nil {
			t.Fatal(err)
		}
		if c == 0 {
			return
		}
		if time.Now().After(deadline) {
			t.Fatal("the advisory lock is still held after pg_terminate_backend")
		}
		time.Sleep(10 * time.Millisecond)
	}
}

type fakeClock struct {
	mu sync.Mutex
	t  time.Time
}

func (f *fakeClock) Now() time.Time {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.t
}

func (f *fakeClock) Advance(d time.Duration) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.t = f.t.Add(d)
}

// Definition of Done D: a second run over the same database writes nothing
// new (one general, the same schema version).
func TestServeSecondRun(t *testing.T) {
	dsn := pgtest.DSN(t)
	clock := &fakeClock{t: time.UnixMilli(1_700_000_000_000)}
	var version int64
	for i := 0; i < 2; i++ {
		s := pgStore(t, dsn)
		_, stop := startServe(t, Config{Store: s, Cfg: oneSecond(), Now: clock.Now})
		if err := stop(); err != nil {
			t.Fatalf("run %d: %v", i+1, err)
		}
		if got := channelNames(t, s); len(got) != 1 || got[0] != "general" {
			t.Fatalf("run %d: channels %v, want [general]", i+1, got)
		}
		v := schemaVersion(t, rawDB(t, dsn))
		if i == 0 {
			version = v
		} else if v != version {
			t.Fatalf("schema version %d on the second run, was %d", v, version)
		}
	}
}

// Definition of Done D: a start after a crash. A replica took the maintenance
// lock and died without releasing it (its backend is killed, the way a crash
// drops the connection); the next server takes the lock on its first tick and
// the schema is as it was. The database is fresh, so nothing but the dead
// replica ever held the lock.
func TestServeCrashLeftovers(t *testing.T) {
	dsn := pgtest.DSN(t)
	db := rawDB(t, dsn)
	pgStore(t, dsn) // migrates, so the schema version can be read
	version := schemaVersion(t, db)
	crashHolder(t, dsn, "maintenance")

	ran := make(chan struct{})
	var once sync.Once
	onTick := func(didRun bool, _ []maintenance.JobResult) {
		if didRun {
			once.Do(func() { close(ran) })
		}
	}
	_, stop := startServe(t, Config{Store: pgStore(t, dsn), Cfg: oneSecond(), OnTick: onTick})
	select {
	case <-ran:
	case <-time.After(5 * time.Second):
		t.Fatal("the server never took the lock the crashed replica left")
	}
	if got := schemaVersion(t, db); got != version {
		t.Fatalf("schema version %d after the crash, was %d", got, version)
	}
	if err := stop(); err != nil {
		t.Fatal(err)
	}
}

func TestServeTimeoutsAllowLongPoll(t *testing.T) {
	srv := httpServer(Config{}, nil)
	if srv.WriteTimeout != 0 || srv.ReadHeaderTimeout != 10*time.Second ||
		srv.ReadTimeout != 30*time.Second || srv.IdleTimeout != 120*time.Second {
		t.Fatalf("timeouts: write %v header %v read %v idle %v", srv.WriteTimeout, srv.ReadHeaderTimeout, srv.ReadTimeout, srv.IdleTimeout)
	}
	if got := httpServer(Config{ReadTimeout: 2 * time.Second}, nil).ReadTimeout; got != 2*time.Second {
		t.Fatalf("ReadTimeout %v, want the configured 2s", got)
	}
}

// net/http's own errors (accept failures, handler panics) go to the Logger,
// not to the standard logger.
func TestHTTPServerErrorLogUsesLogger(t *testing.T) {
	var buf bytes.Buffer
	srv := httpServer(Config{Logger: slog.New(slog.NewTextHandler(&buf, nil))}, nil)
	if srv.ErrorLog == nil {
		t.Fatal("ErrorLog is nil: net/http would write to the standard logger")
	}
	srv.ErrorLog.Print("http: accept error")
	if got := buf.String(); !strings.Contains(got, "http: accept error") || !strings.Contains(got, "level=ERROR") {
		t.Fatalf("logger saw %q", got)
	}
}

func TestServeRequiresStore(t *testing.T) {
	if err := Serve(context.Background(), Config{Listen: "127.0.0.1:0"}); err == nil {
		t.Fatal("Serve with no Store succeeded")
	}
}

// Serve never defaults the registration mode: "" and an unknown value are
// refused before anything is opened.
func TestServeRefusesMissingOrUnknownRegistration(t *testing.T) {
	s := pgStore(t, pgtest.DSN(t))
	for _, mode := range []identities.Mode{"", "tofu", "OPEN"} {
		err := Serve(context.Background(), Config{Listen: "127.0.0.1:0", Store: s, Registration: mode})
		if err == nil || !strings.Contains(err.Error(), "registration") {
			t.Errorf("mode %q: err %v, want a registration error", mode, err)
		}
	}
	if got := channelNames(t, s); len(got) != 0 {
		t.Errorf("a refused start created channels %v", got)
	}
}

// Config.Listener is served as given, and Listen is not consulted.
func TestServeUsesGivenListener(t *testing.T) {
	s := pgStore(t, pgtest.DSN(t))
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	ready := make(chan net.Addr, 1)
	errc := make(chan error, 1)
	go func() {
		errc <- Serve(ctx, Config{Listen: "not an address", Listener: ln, Store: s, Registration: identities.ModeOpen, Ready: func(a net.Addr) { ready <- a }})
	}()
	select {
	case a := <-ready:
		if a.String() != ln.Addr().String() {
			t.Fatalf("Ready got %v, want %v", a, ln.Addr())
		}
	case err := <-errc:
		t.Fatalf("Serve: %v", err)
	case <-time.After(10 * time.Second):
		t.Fatal("not ready")
	}
	cancel()
	if err := <-errc; err != nil {
		t.Fatalf("Serve: %v", err)
	}
}

// A Serve that fails before serving still closes a given Listener, as the
// Config field documents.
func TestServeClosesGivenListenerOnEarlyError(t *testing.T) {
	s := pgStore(t, pgtest.DSN(t))
	for _, c := range []Config{
		{Registration: identities.ModeOpen}, // no Store
		{Store: s, Registration: "tofu"},    // unknown mode
		{Store: s, Registration: ""},        // missing mode
	} {
		ln, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		c.Listener = ln
		if err := Serve(context.Background(), c); err == nil {
			t.Fatalf("Serve(%+v) succeeded", c)
		}
		_ = ln.(*net.TCPListener).SetDeadline(time.Now().Add(100 * time.Millisecond))
		if _, err := ln.Accept(); !errors.Is(err, net.ErrClosed) {
			t.Errorf("registration %q: Accept after a failed Serve: %v, want net.ErrClosed", c.Registration, err)
			_ = ln.Close()
		}
	}
}

// A graceful stop releases the maintenance lock, so the next server takes it
// on its first tick, with no clock advance (Milestone 7 Task 5: Release after
// the maintenance goroutine returns).
func TestServeReleasesLockOnShutdown(t *testing.T) {
	dsn := pgtest.DSN(t)
	clock := &fakeClock{t: time.UnixMilli(1_700_000_000_000)}
	firstRan := func() (func(bool, []maintenance.JobResult), <-chan struct{}) {
		ch := make(chan struct{})
		var once sync.Once
		return func(ran bool, _ []maintenance.JobResult) {
			if ran {
				once.Do(func() { close(ch) })
			}
		}, ch
	}
	wait := func(name string, ch <-chan struct{}) {
		t.Helper()
		select {
		case <-ch:
		case <-time.After(5 * time.Second):
			t.Fatalf("server %s never ran a maintenance tick", name)
		}
	}

	onA, ranA := firstRan()
	probe := pgStore(t, dsn)
	sA := pgStore(t, dsn) // stays open: the lock is released by the stop, not by closing the Store
	_, stopA := startServe(t, Config{Store: sA, Cfg: oneSecond(), Now: clock.Now, OnTick: onA})
	wait("A", ranA)
	if lockFree(t, probe, "maintenance") {
		t.Fatal("the maintenance lock is free while server A runs")
	}
	if err := stopA(); err != nil {
		t.Fatal(err)
	}
	if !lockFree(t, probe, "maintenance") {
		t.Fatal("the maintenance lock is still held after a graceful stop")
	}

	onB, ranB := firstRan()
	_, stopB := startServe(t, Config{Store: pgStore(t, dsn), Cfg: oneSecond(), Now: clock.Now, OnTick: onB})
	wait("B", ranB)
	if err := stopB(); err != nil {
		t.Fatal(err)
	}
}

// A wrong Slack token stops Serve before it listens, naming the setting and no
// token; a Slack that cannot be reached starts the server with the bridge not
// yet ready, and Run (started by Serve) makes it ready once Slack answers.
func TestServeSlackBridge(t *testing.T) {
	scfg := slackbridge.Config{ArchiveAfterDone: time.Hour, MaxMessageChars: 3000, LockRenew: 5 * time.Millisecond}

	t.Run("invalid_auth stops the start", func(t *testing.T) {
		f := slackfake.New(slackapi.Self{UserID: "UBOT"})
		f.FailNext("AuthTest", &slackapi.APIError{Method: "AuthTest", Code: "invalid_auth"})
		ln, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		err = Serve(context.Background(), Config{
			Store: pgStore(t, pgtest.DSN(t)), Listener: ln, Registration: identities.ModeOpen,
			Slack: f, SlackCfg: scfg,
		})
		if err == nil || !strings.Contains(err.Error(), "slack_bot_token_file") || !strings.Contains(err.Error(), "invalid_auth") {
			t.Fatalf("Serve = %v", err)
		}
	})

	t.Run("a graceful stop releases the runner lock", func(t *testing.T) {
		dsn := pgtest.DSN(t)
		probe := pgStore(t, dsn)
		f := slackfake.New(slackapi.Self{UserID: "UBOT"})
		_, stop := startServe(t, Config{Store: pgStore(t, dsn), Slack: f, SlackCfg: scfg})
		deadline := time.Now().Add(10 * time.Second)
		for lockFree(t, probe, slackbridge.LockName) {
			if time.Now().After(deadline) {
				t.Fatal("the Slack runner never took its lock")
			}
			time.Sleep(5 * time.Millisecond)
		}
		if err := stop(); err != nil {
			t.Fatalf("Serve: %v", err)
		}
		if !lockFree(t, probe, slackbridge.LockName) {
			t.Fatal("the runner lock is still held after a graceful stop")
		}
	})

	t.Run("unreachable Slack starts the server and Run recovers", func(t *testing.T) {
		f := slackfake.New(slackapi.Self{UserID: "UBOT"})
		f.FailNext("AuthTest", errors.New("network down"))
		_, stop := startServe(t, Config{
			Store: pgStore(t, pgtest.DSN(t)), Slack: f, SlackCfg: scfg,
		})
		deadline := time.Now().Add(10 * time.Second)
		for f.Calls("AuthTest") < 2 {
			if time.Now().After(deadline) {
				t.Fatalf("Run did not retry AuthTest (calls %d)", f.Calls("AuthTest"))
			}
			time.Sleep(5 * time.Millisecond)
		}
		if err := stop(); err != nil {
			t.Fatalf("Serve: %v", err)
		}
	})
}

// Serve wires the admin API's signing key operations only when the caller
// passes a key service: without one they answer unavailable (a typed-nil
// interface would panic instead), with one an administrator lists the key set.
func TestServeSigningKeysAdminAPI(t *testing.T) {
	get := func(t *testing.T, c Config) (int, string) {
		t.Helper()
		dsn := pgtest.DSN(t)
		seedIdentities(t, dsn, "root")
		st := pgStore(t, dsn)
		if err := st.Tx(context.Background(), func(ctx context.Context, tx store.Tx) error { return tx.SetAdmin(ctx, "root", true) }); err != nil {
			t.Fatal(err)
		}
		c.Store, c.Auth = st, headerAuth{}
		if c.SigningKeys != nil {
			cr, err := core.New(st, core.Defaults(), core.Options{Now: time.Now})
			if err != nil {
				t.Fatal(err)
			}
			c.SigningKeys = trusttest.New(t, time.Time{}).Manager(t, cr)
		}
		addr, _ := startServe(t, c)
		req, err := http.NewRequest(http.MethodGet, "http://"+addr+"/v1/admin/signing-keys", nil)
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set(identityHeader, "root")
		resp, err := checkedClient(t, nil).Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = resp.Body.Close() }()
		b, _ := io.ReadAll(resp.Body)
		return resp.StatusCode, string(b)
	}
	if st, body := get(t, Config{}); st != 503 || !strings.Contains(body, `"code":"unavailable"`) || !strings.Contains(body, bus.SigningKeysNotConfigured) {
		t.Errorf("without a service: %d %s", st, body)
	}
	if st, body := get(t, Config{SigningKeys: &signingkeys.Manager{}}); st != 200 || !strings.Contains(body, `"state":"current"`) {
		t.Errorf("with a service: %d %s", st, body)
	}
}

// Serve runs the expired leaf removal job when it is given a leaf manager and
// lists no such job without one.
func TestServeExpiredLeafRemovalJob(t *testing.T) {
	jobs := func(t *testing.T, withManager bool) []string {
		t.Helper()
		st := pgStore(t, pgtest.DSN(t))
		c := Config{Store: st, Cfg: oneSecond()}
		if withManager {
			cr, err := core.New(st, core.Defaults(), core.Options{Now: time.Now})
			if err != nil {
				t.Fatal(err)
			}
			c.SigningKeys = trusttest.New(t, time.Time{}).Manager(t, cr)
		}
		got := make(chan []string, 1)
		c.OnTick = func(ran bool, report []maintenance.JobResult) {
			if !ran {
				return
			}
			names := make([]string, len(report))
			for i, r := range report {
				names[i] = r.Name
			}
			select {
			case got <- names:
			default:
			}
		}
		startServe(t, c)
		select {
		case names := <-got:
			return names
		case <-time.After(10 * time.Second):
			t.Fatal("no maintenance tick ran")
			return nil
		}
	}
	has := func(names []string) bool { return slices.Contains(names, "expired leaf removal") }
	if names := jobs(t, true); !has(names) {
		t.Errorf("with a leaf manager the jobs are %v, want expired leaf removal", names)
	}
	if names := jobs(t, false); has(names) {
		t.Errorf("without a leaf manager the jobs are %v, want no expired leaf removal", names)
	}
}

// serveWithManager starts Serve over a memory notifier and a real leaf manager
// and returns the manager, the notifier and a function that bumps the stored
// trust number the way another process does (no hint).
func serveWithManager(t *testing.T) (*signingkeys.Manager, *notify.Memory, func()) {
	t.Helper()
	st := pgStore(t, pgtest.DSN(t))
	cr, err := core.New(st, core.Defaults(), core.Options{Now: time.Now})
	if err != nil {
		t.Fatal(err)
	}
	m := trusttest.New(t, time.Time{}).Manager(t, cr)
	n := notify.NewMemory()
	startServe(t, Config{Store: st, Notifier: n, SigningKeys: m})
	return m, n, func() {
		t.Helper()
		err := st.Tx(context.Background(), func(ctx context.Context, tx store.Tx) error {
			_, err := tx.BumpTrustNumber(ctx, time.Now().UnixMilli())
			return err
		})
		if err != nil {
			t.Fatal(err)
		}
	}
}

// Serve connects the trust manager to the serving core's notifier in both
// directions (ADR 0019 section 4.9, Task 29): a change of the manager's trust
// material publishes a Seq-0 hint, and a Seq-0 hint makes the manager read the
// stored trust number. Deleting either line in Serve fails one subtest.
func TestServeWiresTrustDoorbell(t *testing.T) {
	t.Run("OnChange publishes a hint", func(t *testing.T) {
		m, n, bump := serveWithManager(t)
		hints, cancel := n.Subscribe()
		defer cancel()
		time.Sleep(300 * time.Millisecond)
		select {
		case <-hints:
		default:
		}
		bump()
		if err := m.Reload(context.Background()); err != nil {
			t.Fatal(err)
		}
		select {
		case h := <-hints:
			if h != (notify.Hint{}) {
				t.Fatalf("hint = %v, want the Seq-0 hint", h)
			}
		case <-time.After(3 * time.Second):
			t.Fatal("a change of the trust material published no hint on the serving core")
		}
	})
	t.Run("Run listens to the serving core's hints", func(t *testing.T) {
		m, n, bump := serveWithManager(t)
		held := m.Bundle().TrustNumber
		time.Sleep(300 * time.Millisecond) // Run has subscribed
		bump()
		n.Publish(notify.Hint{})
		deadline := time.Now().Add(5 * time.Second) // the periodic reload is 30 s away
		for m.Bundle().TrustNumber == held {
			if time.Now().After(deadline) {
				t.Fatal("a Seq-0 hint did not make the manager reload")
			}
			time.Sleep(20 * time.Millisecond)
		}
	})
}
