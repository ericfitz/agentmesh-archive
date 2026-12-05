//go:build e2eimage

package e2eimage_test

// A deployment is one `agentmesh-deploy up` of the image: the compose project
// agentmesh-deploy-<name> with its own configuration and data directories, so
// the suite never touches the developer's own deployments or profile. Every
// deployment the run starts is removed at its end with `down -purge` (an exact
// `yes` on standard input), and the next run removes the projects of a run that
// was killed (sweepDead).

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/cookiejar"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/ericfitz/agentmesh/internal/e2ekit"
	"github.com/ericfitz/agentmesh/internal/oidcclient"
)

const (
	// dexClientID and dexRedirectPort are the deployment's Dex client (internal/deploy). The redirect port is not
	// per run: internal/deploy registers the loopback redirect URI http://127.0.0.1:8765/callback in the Dex static
	// client with no flag to change it, and the suite's sign-ins run one at a time, each closing its listener when
	// it ends. (The Dex and server host ports are per run: freePort.)
	dexClientID     = "agentmesh-deploy"
	dexRedirectPort = 8765
)

// result is the outcome of one finished command (e2ekit.Result).
type result = e2ekit.Result

// projectPrefix names the compose projects of this suite: agentmesh-deploy-e2e-<pid>[-t<n>].
const projectPrefix = "agentmesh-deploy-e2e-"

var projectRE = regexp.MustCompile(`^` + projectPrefix + `(\d+)(-t\d+)?$`)

func itoa[T ~int | ~int64](n T) string { return strconv.FormatInt(int64(n), 10) }

// dockerBin is the docker binary (AGENTMESH_DOCKER, as the deploy tool reads it).
func dockerBin() string {
	if b := os.Getenv("AGENTMESH_DOCKER"); b != "" {
		return b
	}
	return "docker"
}

// imageRef is the server image under test.
func imageRef() string {
	if v := os.Getenv("AGENTMESH_E2E_IMAGE"); v != "" {
		return v
	}
	return "agentmesh-server:local"
}

// docker runs the docker CLI and returns its result.
func docker(stdin string, args ...string) result {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	cmd := exec.CommandContext(ctx, dockerBin(), args...)
	cmd.Env = os.Environ()
	if stdin != "" {
		cmd.Stdin = strings.NewReader(stdin)
	}
	var o, e strings.Builder
	cmd.Stdout, cmd.Stderr = &o, &e
	return result{Code: e2ekit.ExitCodeOf(cmd.Run()), Stdout: o.String(), Stderr: e.String()}
}

// dockerReachable fails when the Docker daemon or its compose plugin does not
// answer: a skip is not a pass, so the suite refuses to start.
func dockerReachable() error {
	if r := docker("", "info", "--format", "{{.ServerVersion}}"); r.Code != 0 {
		return fmt.Errorf("docker is not reachable (exit %d): %s", r.Code, strings.TrimSpace(r.Stderr))
	}
	if r := docker("", "compose", "version"); r.Code != 0 {
		return fmt.Errorf("docker compose is not available (exit %d): %s", r.Code, strings.TrimSpace(r.Stderr))
	}
	return nil
}

// composeProjects lists every compose project Docker holds, stopped ones included.
func composeProjects() ([]string, error) {
	r := docker("", "compose", "ls", "-a", "--format", "json")
	if r.Code != 0 {
		return nil, fmt.Errorf("docker compose ls: exit %d: %s", r.Code, strings.TrimSpace(r.Stderr))
	}
	var list []struct{ Name string }
	if err := json.Unmarshal([]byte(r.Stdout), &list); err != nil {
		return nil, fmt.Errorf("docker compose ls printed %q: %w", r.Stdout, err)
	}
	var names []string
	for _, p := range list {
		names = append(names, p.Name)
	}
	return names, nil
}

// sweepDead removes what a run that no longer exists left: its compose projects
// (with their volumes) whose pid is not a live process, the volumes of such a
// run that no project holds any more, and its directory under the temp dir.
// It never touches another name (the deploy tool's own end-to-end test uses
// e2e<pid> with no hyphen).
func sweepDead() {
	own := os.Getpid()
	dead := func(pid string) bool {
		n, err := strconv.Atoi(pid)
		return err == nil && n != own && !pidAlive(n)
	}
	projects, err := composeProjects()
	if err != nil {
		fmt.Fprintln(os.Stderr, "e2eimage: sweep:", err)
	}
	for _, p := range projects {
		if m := projectRE.FindStringSubmatch(p); m != nil && dead(m[1]) {
			fmt.Fprintf(os.Stderr, "e2eimage: removing the leftovers of the dead run %s (project %s)\n", m[1], p)
			docker("", "compose", "-p", p, "down", "-v", "--remove-orphans")
		}
	}
	// A project with no container left shows in no `compose ls`, but its volumes remain.
	if r := docker("", "volume", "ls", "-q", "--filter", "name="+projectPrefix); r.Code == 0 {
		for _, v := range strings.Fields(r.Stdout) {
			name, _, _ := strings.Cut(v, "_")
			if m := projectRE.FindStringSubmatch(name); m != nil && dead(m[1]) {
				docker("", "volume", "rm", v)
			}
		}
	}
	dirs, _ := filepath.Glob(filepath.Join(os.TempDir(), "agentmesh-e2eimage-*"))
	for _, d := range dirs {
		rest := strings.TrimPrefix(filepath.Base(d), "agentmesh-e2eimage-")
		pid, _, _ := strings.Cut(rest, "-")
		if dead(pid) {
			_ = os.RemoveAll(d)
		}
	}
}

// freePort returns a loopback port nothing listens on now.
func freePort() (int, error) {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return 0, err
	}
	defer func() { _ = l.Close() }()
	return l.Addr().(*net.TCPAddr).Port, nil
}

// deployment is one agentmesh-deploy deployment of this run.
type deployment struct {
	name, project string
	cfg, data     string
	port, dexPort int
	human         string // the -human email ("": no Dex)
}

var (
	depMu       sync.Mutex
	deployments []*deployment
	depCounter  int
)

// newDeployment prepares a deployment under dir: a name of this run (the main one is e2e-<pid>, the others
// e2e-<pid>-t<n>), two directories and a free port (and a Dex port with human).
func newDeployment(dir, suffix, human string) (*deployment, error) {
	name := "e2e-" + itoa(os.Getpid()) + suffix
	d := &deployment{name: name, project: "agentmesh-deploy-" + name, human: human,
		cfg: filepath.Join(dir, "config"), data: filepath.Join(dir, "data")}
	for _, p := range []string{d.cfg, d.data} {
		if err := os.MkdirAll(p, 0o700); err != nil {
			return nil, err
		}
	}
	var err error
	if d.port, err = freePort(); err != nil {
		return nil, err
	}
	if human != "" {
		if d.dexPort, err = freePort(); err != nil {
			return nil, err
		}
	}
	depMu.Lock()
	deployments = append(deployments, d)
	depMu.Unlock()
	return d, nil
}

// nextSuffix is "-t<n>" for the n-th additional deployment of the run.
func nextSuffix() string {
	depMu.Lock()
	defer depMu.Unlock()
	depCounter++
	return "-t" + itoa(depCounter)
}

// url is the server's published address (not the validating proxy).
func (d *deployment) url() string { return "http://127.0.0.1:" + itoa(d.port) }

// env is the environment of the deploy tool and of agentmesh under this deployment's directories.
func (d *deployment) env() []string {
	env := []string{"AGENTMESH_CONFIG_DIR=" + d.cfg, "AGENTMESH_DATA_DIR=" + d.data}
	for _, k := range []string{"DOCKER_HOST", "DOCKER_CONFIG", "DOCKER_CONTEXT", "AGENTMESH_DOCKER", "XDG_RUNTIME_DIR"} {
		if v := os.Getenv(k); v != "" {
			env = append(env, k+"="+v)
		}
	}
	return env
}

// deploy runs agentmesh-deploy with stdin under this deployment's directories. The real HOME is kept (docker
// finds its compose plugin and contexts through it); the deploy tool's own state lives under d.cfg.
func (d *deployment) deploy(stdin string, timeout time.Duration, args ...string) result {
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, deployBin, args...)
	cmd.Env = append(e2ekit.Environ(os.Getenv("HOME")), d.env()...)
	if stdin != "" {
		cmd.Stdin = strings.NewReader(stdin)
	}
	var o, e strings.Builder
	cmd.Stdout, cmd.Stderr = &o, &e
	return result{Code: e2ekit.ExitCodeOf(cmd.Run()), Stdout: o.String(), Stderr: e.String()}
}

// up starts (or reconciles) the deployment; extra are further up flags.
func (d *deployment) up(extra ...string) error {
	args := []string{"up", "-name", d.name, "-port", itoa(d.port), "-image", imageRef(), "-wait", "5m"}
	if d.human != "" {
		args = append(args, "-dex-port", itoa(d.dexPort), "-human", d.human)
	}
	r := d.deploy("", 10*time.Minute, append(args, extra...)...)
	if r.Code != 0 {
		return fmt.Errorf("agentmesh-deploy up -name %s: exit %d, stdout %q, stderr %q", d.name, r.Code, r.Stdout, r.Stderr)
	}
	return nil
}

// admin runs `agentmesh-server admin ARGS` in the deployment's server container.
func (d *deployment) admin(args ...string) result {
	return d.deploy("", 2*time.Minute, append([]string{"admin", "-name", d.name}, args...)...)
}

// mustAdmin is admin, failing t unless the exit code is 0.
func (d *deployment) mustAdmin(t testing.TB, args ...string) result {
	t.Helper()
	r := d.admin(args...)
	if r.Code != 0 {
		t.Fatalf("agentmesh-server admin %s: exit %d, stdout %q, stderr %q", strings.Join(args, " "), r.Code, r.Stdout, r.Stderr)
	}
	return r
}

// target is the deployment as a replay and workflow target (the image: a server
// reached from outside, with no Slack fake).
func (d *deployment) target(base string, home string, h *e2ekit.HumanFx) *e2ekit.Target {
	return &e2ekit.Target{URL: base, Home: home, Human: h, Admin: d.admin}
}

// logs is the server's log.
func (d *deployment) logs() string {
	return d.deploy("", 2*time.Minute, "logs", "-name", d.name, "-n", "500", "server").Stdout
}

// psql runs one SQL statement in the deployment's postgres container (local socket, the image's own role and
// database) and returns its output.
func (d *deployment) psql(t testing.TB, sql string) string {
	t.Helper()
	ps := docker("", "ps", "-q", "--filter", "label=com.docker.compose.project="+d.project, "--filter", "label=com.docker.compose.service=postgres")
	id := strings.TrimSpace(ps.Stdout)
	if ps.Code != 0 || id == "" || strings.Contains(id, "\n") {
		t.Fatalf("postgres container of %s: exit %d, ids %q, stderr %q", d.project, ps.Code, ps.Stdout, ps.Stderr)
	}
	r := docker(sql, "exec", "-i", id, "psql", "-U", "agentmesh", "-d", "agentmesh", "-v", "ON_ERROR_STOP=1", "-tA")
	if r.Code != 0 {
		t.Fatalf("psql in %s: exit %d, stdout %q, stderr %q", d.project, r.Code, r.Stdout, r.Stderr)
	}
	return r.Stdout
}

// purge removes the deployment: `down -purge` with an exact yes, then, when that fails, the compose project by
// name. It is safe to call twice.
func (d *deployment) purge() error {
	r := d.deploy("yes\n", 5*time.Minute, "down", "-name", d.name, "-purge")
	var err error
	if r.Code != 0 {
		err = fmt.Errorf("agentmesh-deploy down -purge -name %s: exit %d, stderr %q", d.name, r.Code, r.Stderr)
		docker("", "compose", "-p", d.project, "down", "-v", "--remove-orphans")
	}
	return err
}

// purgeAll removes every deployment of the run and reports each deployment that is still listed.
func purgeAll() []string {
	depMu.Lock()
	ds := append([]*deployment(nil), deployments...)
	depMu.Unlock()
	var problems []string
	for _, d := range ds {
		if err := d.purge(); err != nil {
			problems = append(problems, err.Error())
		}
	}
	projects, err := composeProjects()
	if err != nil {
		return append(problems, err.Error())
	}
	for _, p := range projects {
		for _, d := range ds {
			if p == d.project {
				problems = append(problems, "docker compose ls still lists "+p)
			}
		}
	}
	return problems
}

// mintHuman is the deployment's human as a provider: it signs in through the
// deployment's Dex (the browser is walked by this test) and returns the Dex
// access token the server's token endpoint exchanges. Each call signs in again
// (a provider token is not reused).
func (d *deployment) mintHuman(t testing.TB, email string) string {
	t.Helper()
	if d.human == "" || email != d.human {
		t.Fatalf("deployment %s has human %q, not %q", d.name, d.human, email)
	}
	pw, err := os.ReadFile(filepath.Join(d.cfg, "deploy", d.name, "dex-password"))
	if err != nil {
		t.Fatal(err)
	}
	password := strings.TrimSpace(string(pw))
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	browserErr := make(chan error, 1)
	tokens, err := oidcclient.SignIn(ctx, oidcclient.Config{
		Issuer: "http://localhost:" + itoa(d.dexPort) + "/dex", ClientID: dexClientID, RedirectPort: dexRedirectPort,
		Scopes: []string{"openid", "email"},
		OpenBrowser: func(raw string) error {
			go func() {
				err := walkDex(raw, email, password)
				browserErr <- err
				if err != nil {
					cancel() // the sign-in cannot finish: fail now, not after the timeout
				}
			}()
			return nil
		},
	})
	if err != nil {
		select {
		case berr := <-browserErr:
			t.Fatalf("sign in to %s: %v (browser: %v)", d.name, err, berr)
		default:
		}
		t.Fatalf("sign in to %s: %v", d.name, err)
	}
	return tokens.AccessToken
}

// walkDex is the browser: GET the authorization URL, follow to the login form,
// POST the credentials to the form's action and follow the redirects to the callback.
func walkDex(raw, login, password string) error {
	jar, _ := cookiejar.New(nil)
	hc := &http.Client{Jar: jar, Timeout: 30 * time.Second}
	resp, err := hc.Get(raw)
	if err != nil {
		if strings.Contains(err.Error(), "/callback") {
			return nil
		}
		return err
	}
	body, _ := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	if strings.Contains(resp.Request.URL.Path, "/callback") {
		return nil
	}
	m := regexp.MustCompile(`<form[^>]*action="([^"]*)"`).FindSubmatch(body)
	if m == nil {
		return fmt.Errorf("no login form at %s (status %d): %.300s", resp.Request.URL, resp.StatusCode, body)
	}
	action := strings.ReplaceAll(string(m[1]), "&amp;", "&")
	au, err := resp.Request.URL.Parse(action)
	if err != nil {
		return err
	}
	resp, err = hc.PostForm(au.String(), url.Values{"login": {login}, "password": {password}})
	if err != nil {
		return err
	}
	b2, _ := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	if !strings.Contains(resp.Request.URL.Path, "/callback") {
		return fmt.Errorf("after login at %s (status %d): %.300s", resp.Request.URL, resp.StatusCode, b2)
	}
	return nil
}
