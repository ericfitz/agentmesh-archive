package mcpcli

import (
	"context"
	"regexp"
	"testing"
	"time"

	"github.com/ericfitz/agentmesh/internal/pgtest"
	"github.com/ericfitz/agentmesh/internal/server/cmd"
	"github.com/ericfitz/agentmesh/internal/store/postgres"
	"github.com/ericfitz/agentmesh/internal/testkit"
	"github.com/ericfitz/agentmesh/internal/trusttest"
)

var listeningRE = regexp.MustCompile(`listening on (\S+) `)

// pgServer is a schema of the test Postgres with the trust fixture's
// intermediate installed.
type pgServer struct {
	DSN   string
	Trust *trusttest.Fixture
}

// newPGServer makes the database and installs the fixture's intermediate; it
// serves nothing yet, so a test can run host commands first (see admin).
func newPGServer(t *testing.T) *pgServer {
	t.Helper()
	dsn := pgtest.DSN(t)
	st := pgtest.OpenDSN(t, dsn, postgres.Options{})
	fx := trusttest.New(t, time.Time{})
	fx.InstallStore(t, st)
	return &pgServer{DSN: dsn, Trust: fx}
}

// start runs `agentmesh-server` on a loopback port over the database until
// the test ends (the cleanup runs before the store closes and the schema
// drops) and returns its base URL.
func (p *pgServer) start(t *testing.T, extra ...string) string {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	out, errb := &testkit.LockedBuffer{}, &testkit.LockedBuffer{}
	done := make(chan int, 1)
	args := append([]string{"-listen", "127.0.0.1:0", "-postgres", p.DSN}, p.Trust.Sets()...)
	args = append(args, extra...)
	go func() { done <- cmd.Run(ctx, args, nil, out, errb) }()
	t.Cleanup(func() {
		cancel()
		select {
		case <-done:
		case <-time.After(15 * time.Second):
			t.Error("server did not stop")
		}
	})
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		if m := listeningRE.FindStringSubmatch(out.String()); m != nil {
			return "http://" + m[1]
		}
		select {
		case code := <-done:
			t.Fatalf("server exited %d: %s %s", code, out.String(), errb.String())
		case <-time.After(10 * time.Millisecond):
		}
	}
	t.Fatalf("no listening line: %s %s", out.String(), errb.String())
	return ""
}

// startServer runs `agentmesh-server` on a loopback port over a fresh
// Postgres schema (open registration unless extra says otherwise) and returns
// its base URL.
func startServer(t *testing.T, extra ...string) string {
	t.Helper()
	return newPGServer(t).start(t, extra...)
}
