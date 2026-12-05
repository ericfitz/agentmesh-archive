//go:build e2eimage

package e2eimage_test

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/ericfitz/agentmesh/internal/e2ekit"
	"github.com/ericfitz/agentmesh/internal/respcheck"
)

// fixtureHuman is the human administrator the main deployment is started for
// (agentmesh-deploy up -human): it signs in through the deployment's Dex.
const fixtureHuman = "human-admin@e2e.test"

// fixture is the deployment of step 0 and the registrations of step 1, started
// once in TestMain and removed after all tests.
type fixture struct {
	*e2ekit.HumanFx
	root                         string
	dep                          *deployment
	homeA, homeB, homeC          string
	port                         string // the published host port
	listening                    string // the server's whole `listening on` line
	tokens                       [3]string
	regPat, regSam               result
	regKimNoToken, regKimControl result

	// proxyURL is the validating reverse proxy every client call crosses (issue #33, ruling 9): the issuer the
	// server advertises is the proxy's URL, so the token exchange crosses it too. setUpstream points it at the
	// published port once the deployment is up.
	proxyURL    string
	setUpstream func(upstream string)
	closeProxy  func()
	check       *respcheck.Checker
	violations  violationLog
}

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

func (f *fixture) serverURL() string { return f.proxyURL }

// Close stops what the fixture runs besides the deployment (a nil fixture's is nothing).
func (f *fixture) Close() {
	if f != nil && f.HumanFx != nil {
		f.HumanFx.Close()
	}
}

// target is the fixture as a replay and workflow target (the image).
func (f *fixture) target() *e2ekit.Target {
	return f.dep.target(f.serverURL(), f.homeA, f.HumanFx)
}

// runIn runs the agentmesh binary to completion under home with stdin.
func runIn(home, stdin string, args ...string) result {
	return e2ekit.RunBinEnv(binPath, home, stdin, nil, args...)
}

func run(home string, args ...string) result { return runIn(home, "", args...) }

// mustRun is run, failing the test unless the exit code is 0.
func mustRun(t testing.TB, home string, args ...string) result {
	t.Helper()
	r := run(home, args...)
	if r.Code != 0 {
		t.Fatalf("agentmesh %s: exit %d, stdout %q, stderr %q", strings.Join(args, " "), r.Code, r.Stdout, r.Stderr)
	}
	return r
}

var listeningRE = regexp.MustCompile(`agentmesh server listening on (\S+) \((postgres), registration (\S+), issuer (\S+), leaf (\S+) until (\S+)\)`)

// startFixture starts the main deployment: enrollment mode (the deployment's
// loopback default is open), the proxy's URL as issuer, the settings the tests
// assume, Dex for the human, and the three enrollment tokens and registrations
// of step 1. A failure returns f (or nil before the first resource), so
// TestMain's teardown removes whatever started.
func startFixture(root string) (*fixture, error) {
	f := &fixture{root: root,
		homeA: filepath.Join(root, "home-a"), homeB: filepath.Join(root, "home-b"), homeC: filepath.Join(root, "home-c")}
	for _, h := range []string{f.homeA, f.homeB, f.homeC} {
		if err := os.MkdirAll(h, 0o700); err != nil {
			return f, err
		}
	}
	repo, err := e2ekit.RepoRoot()
	if err != nil {
		return f, err
	}
	doc, err := e2ekit.LoadSpec(repo)
	if err != nil {
		return f, err
	}
	if f.check, err = respcheck.New(doc); err != nil {
		return f, err
	}
	dep, err := newDeployment(filepath.Join(root, "main"), "", fixtureHuman)
	if err != nil {
		return f, err
	}
	f.dep = dep
	f.HumanFx = e2ekit.NewMintedHumanFx(fixtureHuman, dep.mintHuman)
	f.proxyURL, f.setUpstream, f.closeProxy = e2ekit.NewLateProxy(f.check, f.violations.add)
	f.HumanFx.URL = f.serverURL
	// maintenance_interval_seconds=3600 (the maximum): no maintenance tick runs during the package, so
	// TestRequestExamples' health row sees an empty /maintenance/jobs on every machine.
	if err := dep.up("-set", "registration=enrollment", "-set", "issuer="+f.proxyURL,
		"-set", "session_retention_hours=1", "-set", "maintenance_interval_seconds=3600"); err != nil {
		return f, err
	}
	f.port = itoa(dep.port)
	f.setUpstream(dep.url())
	deadline := time.Now().Add(30 * time.Second)
	for {
		if m := listeningRE.FindStringSubmatch(dep.logs()); m != nil {
			f.listening = m[0]
			break
		}
		if time.Now().After(deadline) {
			return f, errors.New("no listening line in the server's log within 30 s")
		}
		time.Sleep(500 * time.Millisecond)
	}
	if !strings.Contains(f.listening, "registration enrollment") {
		return f, fmt.Errorf("the server is not in enrollment mode: %s", f.listening)
	}
	for i := range f.tokens {
		r := dep.admin("enrollment", "create")
		tok := e2ekit.TokenFrom(r.Stdout)
		if r.Code != 0 || tok == "" {
			return f, fmt.Errorf("enrollment create: exit %d, stdout %q, stderr %q", r.Code, r.Stdout, r.Stderr)
		}
		f.tokens[i] = tok
	}
	reg := func(home, identity, tok string, withServer bool) result {
		args := []string{"register", "-profile", "lab", "-identity", identity}
		if withServer {
			args = append(args, "-server", f.serverURL())
		}
		if tok != "" {
			args = append(args, "-enrollment-token", tok)
		}
		return run(home, args...)
	}
	f.regPat = reg(f.homeA, "pat", f.tokens[0], true)
	f.regSam = reg(f.homeB, "sam", f.tokens[1], true)
	f.regKimNoToken = reg(f.homeA, "kim", "", false)
	// The control: the same identity registers with a valid token, so the refusal above is the missing token
	// and nothing else.
	f.regKimControl = reg(f.homeC, "kim", f.tokens[2], true)
	// up -human admits the human (create-human, users add) and makes no administrator.
	if r := dep.admin("admins", "add", "-identity", fixtureHuman); r.Code != 0 {
		return f, fmt.Errorf("admins add %s: exit %d, stdout %q, stderr %q", fixtureHuman, r.Code, r.Stdout, r.Stderr)
	}
	return f, nil
}
