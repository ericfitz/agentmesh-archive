//go:build !windows

// Package e2e_test is what stays of the Milestone 6 exit after the black-box
// tests moved to internal/e2eimage (ADR 0030 plan 3 Task 28): the tests that
// need an in-process seam. A second server runs the server wiring in the test
// process through cmd.RunWith with the Slack fake in Config.Slack, over a
// Postgres schema (issue #32, Eric's decision 4), so the bridges journey, the
// human journeys and the selftest detectors (the createChannel and createTask
// example rows, the register-and-login workflow, TestSlackBridgeFixture) run
// against a live bridge; the binary's main calls cmd.Run and nothing but Go
// code selects the fake. The agentmesh client binary, agentmesh-server (for its
// admin commands) and agentmesh-deploy (the root CA tool) are built from the
// tree.
package e2e_test

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/ericfitz/agentmesh/internal/e2ekit"
	"github.com/ericfitz/agentmesh/internal/respcheck"
	"github.com/ericfitz/agentmesh/internal/server"
)

// result is the outcome of one finished command (e2ekit.Result).
type result = e2ekit.Result

var (
	binPath   string
	serverBin string // the built agentmesh-server
	deployBin string // the built agentmesh-deploy
	slackFx   *slackFixture
)

// violationLog is a mutex-guarded list of response-validation failures.
type violationLog struct {
	mu   sync.Mutex
	list []string
}

func (v *violationLog) add(err error) {
	v.mu.Lock()
	defer v.mu.Unlock()
	v.list = append(v.list, err.Error())
}

func (v *violationLog) all() []string {
	v.mu.Lock()
	defer v.mu.Unlock()
	return append([]string(nil), v.list...)
}

// fixtureTargets names the seam server for e2ekit's rows and workflows (the image's rows and workflows are
// internal/e2eimage's).
func fixtureTargets() map[string]*e2ekit.Target {
	return map[string]*e2ekit.Target{"seam": slackFx.target()}
}

// runIn runs the agentmesh binary to completion under home with stdin.
func runIn(home, stdin string, args ...string) result {
	return e2ekit.RunBinEnv(binPath, home, stdin, nil, args...)
}

func run(home string, args ...string) result { return runIn(home, "", args...) }

// runServer runs agentmesh-server to completion under home.
func runServer(dsn, home string, args ...string) result {
	return e2ekit.RunBinEnv(serverBin, home, "", dsnEnv(dsn), args...)
}

// dsnEnv is the child's database setting. The DSN carries the password, so it
// reaches agentmesh-server through the environment and never as an argument.
func dsnEnv(dsn string) []string { return []string{"AGENTMESH_SERVER_POSTGRES=" + dsn} }

// mustRunServer is runServer, failing the test unless the exit code is 0.
func mustRunServer(t testing.TB, dsn, home string, args ...string) result {
	t.Helper()
	r := runServer(dsn, home, args...)
	if r.Code != 0 {
		t.Fatalf("agentmesh-server %s: exit %d, stdout %q, stderr %q", strings.Join(args, " "), r.Code, r.Stdout, r.Stderr)
	}
	return r
}

// mustRun is run, failing the test unless the exit code is 0.
func mustRun(t testing.TB, home string, args ...string) result {
	t.Helper()
	r := run(home, args...)
	if r.Code != 0 {
		t.Fatalf("agentmesh %s: exit %d, stdout %q, stderr %q", strings.Join(args, " "), r.Code, r.Stdout, r.Stderr)
	}
	return r
}

func decode(t testing.TB, s string, v any) {
	t.Helper()
	if err := json.Unmarshal([]byte(s), v); err != nil {
		t.Fatalf("not JSON (%v): %q", err, s)
	}
}

func TestMain(m *testing.M) { os.Exit(runMain(m)) }

func runMain(m *testing.M) int {
	root, err := os.MkdirTemp("", "agentmesh-e2e-")
	if err != nil {
		fmt.Fprintln(os.Stderr, "e2e:", err)
		return 1
	}
	defer func() { _ = os.RemoveAll(root) }()
	bins, err := e2ekit.BuildBinaries(root, map[string]string{
		"agentmesh":        ".",
		"agentmesh-server": "./cmd/agentmesh-server",
		"agentmesh-deploy": "./cmd/agentmesh-deploy",
	})
	if err != nil {
		fmt.Fprintln(os.Stderr, "e2e:", err)
		return 1
	}
	binPath, serverBin, deployBin = bins["agentmesh"], bins["agentmesh-server"], bins["agentmesh-deploy"]
	check, err := respcheck.New(server.Spec())
	if err != nil {
		fmt.Fprintln(os.Stderr, "e2e:", err)
		return 1
	}
	var violations violationLog
	slackFx, err = startSlackFixture(root, check, violations.add)
	if err != nil {
		fmt.Fprintln(os.Stderr, "e2e: Slack fixture:", err)
		if slackFx != nil {
			fmt.Fprintf(os.Stderr, "server stdout: %s\nserver stderr: %s\n", slackFx.out.String(), slackFx.errb.String())
			slackFx.stop()
		}
		return 1
	}
	code := m.Run()
	if c := slackFx.stop(); c != 0 {
		fmt.Fprintf(os.Stderr, "e2e: the in-process Slack server exited %d after cancel, want 0\nstderr: %s\n", c, slackFx.errb.String())
		code = 1
	}
	// The proxy is closed (stop): every response was validated.
	if v := violations.all(); len(v) != 0 {
		fmt.Fprintf(os.Stderr, "e2e: %d response validation failures:\n", len(v))
		for _, e := range v {
			fmt.Fprintln(os.Stderr, "  "+e)
		}
		code = 1
	}
	// No e2e step sends a request outside the document, so an unrouted one is
	// a mistyped path that the checker counted and never reported.
	if n := check.Skipped(); n != 0 {
		fmt.Fprintf(os.Stderr, "e2e: %d responses matched no operation of the document, want 0\n", n)
		code = 1
	}
	return code
}

// bootstrapCA gives the server that will run over the Postgres database dsn a
// CA, through the built binaries (ADR 0019 section 7): `agentmesh-deploy ca
// init` and `ca sign` in dir, `agentmesh-server admin ca csr` and `ca install`
// against the database (dsn goes through the child's environment). It returns
// the server's three trust settings as arguments. home is any directory the
// binaries may use as their own home. The commands are not idempotent: a
// second call for one dir fails at `ca init`.
func bootstrapCA(home, dir, dsn string) ([]string, error) {
	rootDir := filepath.Join(dir, "ca")
	sets := []string{
		"-set", "root_certificate_file=" + filepath.Join(rootDir, "root.pem"),
		"-set", "intermediate_key_file=" + filepath.Join(dir, "intermediate.key"),
		"-set", "installation_name=e2e-installation",
	}
	csr := filepath.Join(dir, "intermediate.csr")
	cert := filepath.Join(dir, "intermediate.pem")
	type step struct {
		bin  string
		args []string
		env  []string
	}
	admin := func(args ...string) step {
		return step{serverBin, append(append([]string{"admin"}, sets...), append([]string{"ca"}, args...)...), dsnEnv(dsn)}
	}
	steps := []step{
		{deployBin, []string{"ca", "init", "-dir", rootDir}, nil},
		admin("csr", "-out", csr),
		{deployBin, []string{"ca", "sign", "-dir", rootDir, csr}, nil},
		admin("install", cert),
	}
	for i, st := range steps {
		r := e2ekit.RunBinEnv(st.bin, home, "", st.env, st.args...)
		if r.Code != 0 {
			return nil, fmt.Errorf("%s %s: exit %d, stdout %q, stderr %q", filepath.Base(st.bin), strings.Join(st.args, " "), r.Code, r.Stdout, r.Stderr)
		}
		if i == 2 {
			if err := os.WriteFile(cert, []byte(r.Stdout), 0o600); err != nil {
				return nil, err
			}
		}
	}
	return sets, nil
}
