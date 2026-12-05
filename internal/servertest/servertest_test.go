package servertest

import (
	"context"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/ericfitz/agentmesh/internal/auth/keys"
	"github.com/ericfitz/agentmesh/internal/bus"
	"github.com/ericfitz/agentmesh/internal/client"
	"github.com/ericfitz/agentmesh/internal/core/identities"
	"github.com/ericfitz/agentmesh/internal/dbtest"
	"github.com/ericfitz/agentmesh/internal/pgtest"
)

func TestMain(m *testing.M) { os.Exit(pgtest.Run(m)) }

// clock is a settable clock shared by the server and the client.
type clock struct {
	mu sync.Mutex
	t  time.Time
}

// newClock starts 30 days before real now, so a component that reads the real clock disagrees with the fake one and fails.
func newClock() *clock {
	return &clock{t: time.Now().Add(-30 * 24 * time.Hour).Truncate(time.Millisecond)}
}

func (c *clock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.t
}

func (c *clock) Advance(d time.Duration) {
	c.mu.Lock()
	c.t = c.t.Add(d)
	c.mu.Unlock()
}

// counting counts the POSTs to the token endpoint.
type counting struct {
	n atomic.Int64
}

func (c *counting) RoundTrip(r *http.Request) (*http.Response, error) {
	if r.Method == http.MethodPost && r.URL.Path == "/v1/auth/token" {
		c.n.Add(1)
	}
	return http.DefaultTransport.RoundTrip(r)
}

type dirs struct{ config, data string }

func newDirs(t *testing.T) dirs {
	t.Helper()
	root := t.TempDir()
	return dirs{config: filepath.Join(root, "config"), data: filepath.Join(root, "data")}
}

func (d dirs) options(profileName, identity string, now func() time.Time) client.Options {
	return client.Options{
		Environ:  []string{"AGENTMESH_CONFIG_DIR=" + d.config, "AGENTMESH_DATA_DIR=" + d.data},
		Cwd:      d.config,
		Profile:  profileName,
		Identity: identity,
		Now:      now,
	}
}

func listChannels(t *testing.T, o client.Options) []bus.Channel {
	t.Helper()
	conn, err := client.Open(context.Background(), o)
	if err != nil {
		t.Fatalf("client.Open: %v", err)
	}
	defer func() { _ = conn.Close() }()
	chs, err := conn.Bus.ListChannels(context.Background())
	if err != nil {
		t.Fatalf("ListChannels: %v", err)
	}
	return chs
}

func TestStartServesAndRegisters(t *testing.T) {
	s := Start(t, Options{})
	d := newDirs(t)
	s.Register(t, d.config, d.data, "lab", "pat", nil)
	chs := listChannels(t, d.options("lab", "pat", nil))
	found := false
	for _, c := range chs {
		if c.Name == "general" {
			found = true
		}
	}
	if !found {
		t.Fatalf("channels %+v lack general", chs)
	}
}

func TestRegisterLeavesNoNotice(t *testing.T) {
	s := Start(t, Options{})
	d := newDirs(t)
	s.Register(t, d.config, d.data, "lab", "pat", nil)
	var notices []string
	o := d.options("lab", "pat", nil)
	o.Notice = func(l string) { notices = append(notices, l) }
	listChannels(t, o)
	if len(notices) != 0 {
		t.Fatalf("notices after Register: %q", notices)
	}
}

func TestFakeClockSurvivesTwoHours(t *testing.T) {
	clk := newClock()
	s := Start(t, Options{Now: clk.Now})
	d := newDirs(t)
	s.Register(t, d.config, d.data, "lab", "pat", clk.Now)
	cnt := &counting{}
	o := d.options("lab", "pat", clk.Now)
	o.HTTP = &http.Client{Transport: cnt}
	listChannels(t, o)
	before := cnt.n.Load()
	if before != 0 {
		t.Fatalf("exchanges before the advance: %d, want 0 (Register cached the bearer)", before)
	}
	cfg := Pinned()
	clk.Advance(time.Duration(cfg.SessionLeaseSeconds+cfg.LeaseSkewSeconds+7200) * time.Second)
	listChannels(t, o)
	// Each listChannels opens a Conn with a cold in-memory state; the bearer
	// cache on disk expired, so exactly one exchange happens after the advance.
	if got := cnt.n.Load() - before; got != 1 {
		t.Fatalf("exchanges after the advance: %d, want 1", got)
	}
}

func TestTickRunsMaintenance(t *testing.T) {
	s := Start(t, Options{})
	for i := range 2 {
		ran, report := s.Tick(context.Background())
		if !ran || len(report) == 0 {
			t.Fatalf("tick %d: ran=%v report=%d", i, ran, len(report))
		}
	}
}

func TestMakeAdminThroughSecondCore(t *testing.T) {
	s := Start(t, Options{})
	d := newDirs(t)
	s.Register(t, d.config, d.data, "lab", "pat", nil)
	create := func() error {
		conn, err := client.Open(context.Background(), d.options("lab", "pat", nil))
		if err != nil {
			t.Fatalf("client.Open: %v", err)
		}
		defer func() { _ = conn.Close() }()
		_, err = conn.Bus.ListScopes(context.Background())
		return err
	}
	if err := create(); bus.CodeOf(err) != bus.CodeForbidden {
		t.Fatalf("before MakeAdmin: %v, want forbidden", err)
	}
	s.MakeAdmin(t, "pat", true)
	if err := create(); err != nil {
		t.Fatalf("after MakeAdmin: %v", err)
	}
}

func TestTwoServersDoNotShareData(t *testing.T) {
	a, b := Start(t, Options{}), Start(t, Options{})
	if a.URL == b.URL || a.DSN == b.DSN {
		t.Fatalf("two servers share URL or DSN: %s %s", a.URL, b.URL)
	}
	d := newDirs(t)
	a.Register(t, d.config, d.data, "a", "pat", nil)
	conn, err := client.Open(context.Background(), d.options("a", "pat", nil))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = conn.Close() }()
	if _, err := conn.Bus.CreateChannel(context.Background(), bus.CreateChannelInput{Name: "only-on-a"}); err != nil {
		t.Fatalf("CreateChannel: %v", err)
	}
	d2 := newDirs(t)
	b.Register(t, d2.config, d2.data, "b", "pat", nil)
	for _, c := range listChannels(t, d2.options("b", "pat", nil)) {
		if c.Name == "only-on-a" {
			t.Fatal("server b holds a channel created on server a")
		}
	}
}

func TestEnrollmentRegistration(t *testing.T) {
	s := Start(t, Options{Registration: identities.ModeEnrollment})
	p := s.Profile("lab", "pat")
	register := func(d dirs, token string) error {
		o := d.options("lab", "pat", nil)
		o.Server, o.RootThumbprint, o.Installation = s.URL, p.RootThumbprint, p.Installation
		_, err := client.RegisterIdentity(context.Background(), client.RegisterRequest{Options: o, EnrollmentToken: token, Algorithm: keys.EdDSA})
		return err
	}
	if err := register(newDirs(t), ""); bus.CodeOf(err) != bus.CodeForbidden {
		t.Fatalf("registration without a token: %v, want code forbidden", err)
	}
	tok, _, err := (identities.Service{Core: s.Core}).CreateEnrollmentToken(context.Background(), identities.TokenInput{})
	if err != nil {
		t.Fatal(err)
	}
	d := newDirs(t)
	if err := register(d, tok); err != nil {
		t.Fatalf("registration with a valid token: %v", err)
	}
	listChannels(t, d.options("lab", "pat", nil))
}

func TestRegisterRefusesMismatchedProfile(t *testing.T) {
	a, b := Start(t, Options{}), Start(t, Options{})
	d := newDirs(t)
	a.Register(t, d.config, d.data, "lab", "pat", nil)
	ft := &fakeT{TB: t}
	func() {
		defer func() { _ = recover() }() // fakeT.Fatalf stops the goroutine by panicking
		b.Register(ft, d.config, d.data, "lab", "pat", nil)
	}()
	if !ft.failed || !strings.Contains(ft.msg, "names server") {
		t.Fatalf("Register on a profile of another server: failed=%v msg=%q", ft.failed, ft.msg)
	}
}

// fakeT records a Fatalf instead of ending the test.
type fakeT struct {
	testing.TB
	failed bool
	msg    string
}

func (f *fakeT) Fatalf(format string, args ...any) {
	f.failed, f.msg = true, fmt.Sprintf(format, args...)
	panic("fakeT: fatal")
}

func TestCleanupStopsServerAndDropsSchema(t *testing.T) {
	var url, dsn string
	t.Run("server", func(t *testing.T) {
		s := Start(t, Options{})
		url, dsn = s.URL, s.DSN
		if _, err := http.Get(url + "/v1/discover"); err != nil {
			t.Fatalf("the server does not answer while the test runs: %v", err)
		}
	})
	if resp, err := http.Get(url + "/v1/discover"); err == nil {
		_ = resp.Body.Close()
		t.Fatal("the URL still answers after the test ended")
	}
	name := regexp.MustCompile(`p_[0-9]+_[0-9a-f]{8}`).FindString(dsn)
	if name == "" {
		t.Fatalf("no schema name in the DSN")
	}
	_, db, err := dbtest.PostgresDB()
	if err != nil {
		t.Fatal(err)
	}
	var n int
	if err := db.QueryRow("SELECT count(*) FROM pg_namespace WHERE nspname = $1", name).Scan(&n); err != nil {
		t.Fatal(err)
	}
	if n != 0 {
		t.Fatalf("schema %s still exists", name)
	}
}
