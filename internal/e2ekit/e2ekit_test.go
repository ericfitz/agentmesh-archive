package e2ekit

import (
	"bufio"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/ericfitz/agentmesh/internal/arazzotest"
	"github.com/ericfitz/agentmesh/internal/respcheck"
)

// TestExampleRowsTotal pins the replay table: 58 rows (57 operations,
// openSession twice), each naming the image or the seam target.
func TestExampleRowsTotal(t *testing.T) {
	rows := ExampleRows()
	if len(rows) != 58 {
		t.Fatalf("%d example rows, want 58", len(rows))
	}
	var also []string
	for _, r := range rows {
		if r.Target != "image" && r.Target != "seam" {
			t.Errorf("row %s names target %q, want image or seam", rowKey(r.op, r.example), r.Target)
		}
		if r.AlsoSeam {
			also = append(also, r.op)
			if r.Target != "image" {
				t.Errorf("row %s is AlsoSeam but targets %s", rowKey(r.op, r.example), r.Target)
			}
		}
	}
	// The selftest detectors (plan ruling 27) that a routine package replays on the seam.
	if !slices.Equal(also, []string{"createChannel", "createTask"}) {
		t.Errorf("AlsoSeam rows %v, want createChannel and createTask", also)
	}
}

// TestExampleRowsCoverage: every request example of the document has a row and every row names one (the check
// ReplayExamples ran as its "coverage" subtest before the image suite split off; it needs no server).
func TestExampleRowsCoverage(t *testing.T) {
	root, err := RepoRoot()
	if err != nil {
		t.Fatal(err)
	}
	doc, err := LoadSpec(root)
	if err != nil {
		t.Fatal(err)
	}
	have := map[string]int{}
	for _, r := range ExampleRows() {
		have[rowKey(r.op, r.example)]++
	}
	wantSet := map[string]bool{}
	for _, k := range coverageKeys(t, doc) {
		wantSet[k] = true
		if have[k] == 0 {
			op, _, _ := strings.Cut(k, "/")
			t.Errorf("no row for %s (operation %s)", k, op)
		}
	}
	var extra []string
	for k, n := range have {
		if !wantSet[k] {
			extra = append(extra, k)
		}
		if n > 1 {
			t.Errorf("%d rows for %s", n, k)
		}
	}
	slices.Sort(extra)
	for _, k := range extra {
		t.Errorf("row %s names no operation or request example of the document", k)
	}
}

// TestWorkflowsCoverage: every workflow of api/arazzo.yaml is in Workflows (RunWorkflows no longer checks it, since
// each package runs the workflows of its own targets).
func TestWorkflowsCoverage(t *testing.T) {
	root, err := RepoRoot()
	if err != nil {
		t.Fatal(err)
	}
	doc, err := arazzotest.Load(filepath.Join(root, "api", "arazzo.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	have := map[string]bool{}
	for _, w := range Workflows() {
		have[w.ID] = true
	}
	for _, wf := range doc.Workflows {
		if !have[wf.ID] {
			t.Errorf("workflow %s of api/arazzo.yaml is in no Workflows entry", wf.ID)
		}
		delete(have, wf.ID)
	}
	for id := range have {
		t.Errorf("Workflows names %s, which api/arazzo.yaml lacks", id)
	}
}

// TestWorkflowsTotal pins the workflow list: the 15 workflows of
// api/arazzo.yaml, each once, each with known targets.
func TestWorkflowsTotal(t *testing.T) {
	ws := Workflows()
	if len(ws) != 15 {
		t.Fatalf("%d workflows, want 15", len(ws))
	}
	seen := map[string]bool{}
	for _, w := range ws {
		if seen[w.ID] {
			t.Errorf("workflow %s listed twice", w.ID)
		}
		seen[w.ID] = true
		if len(w.Targets) == 0 || w.run == nil {
			t.Errorf("workflow %s has no target or no body", w.ID)
		}
		for _, tg := range w.Targets {
			if tg != "image" && tg != "seam" {
				t.Errorf("workflow %s names target %q, want image or seam", w.ID, tg)
			}
		}
	}
}

// TestMain lets the test binary be its own helper process (the tests run on
// every host, so none relies on a shell): TestHelperProcess is the child.
func TestMain(m *testing.M) { os.Exit(m.Run()) }

// helperArgs are the arguments that run TestHelperProcess in mode.
func helperArgs(mode string) []string {
	return []string{"-test.run=^TestHelperProcess$", "--", mode}
}

// TestHelperProcess is not a test of its own: it is the child of the tests
// below, and does nothing unless run with a mode after `--`.
func TestHelperProcess(t *testing.T) {
	i := slices.Index(os.Args, "--")
	if i < 0 || i+1 >= len(os.Args) {
		return
	}
	switch os.Args[i+1] {
	case "report": // output, both streams, HOME, the working directory, exit 3
		wd, _ := os.Getwd()
		fmt.Println("out")
		fmt.Fprintln(os.Stderr, "err")
		fmt.Println(os.Getenv("HOME"))
		fmt.Println(wd)
		os.Exit(3)
	case "ok":
		os.Exit(0)
	case "stdin": // echoes the first stdin line followed by $X
		line, _ := bufio.NewReader(os.Stdin).ReadString('\n')
		fmt.Println(strings.TrimSpace(line) + os.Getenv("X"))
		os.Exit(0)
	case "serve": // says it is up, then waits to be stopped
		fmt.Println("up")
		time.Sleep(time.Minute)
		os.Exit(0)
	}
}

// TestRunBinExitCode: RunBin reports the exit code, both streams, the
// working directory and the not-an-exit-status code.
func TestRunBinExitCode(t *testing.T) {
	home, dir := t.TempDir(), t.TempDir()
	r := RunBin(os.Args[0], home, dir, helperArgs("report")...)
	realDir, err := filepath.EvalSymlinks(dir)
	if err != nil {
		t.Fatal(err)
	}
	if r.Code != 3 || !strings.HasPrefix(r.Stdout, "out\n") || r.Stderr != "err\n" ||
		!strings.Contains(r.Stdout, home) || !strings.Contains(r.Stdout, realDir) {
		t.Fatalf("result %+v, want exit 3, stdout out/home/dir, stderr err", r)
	}
	if r := RunBin(os.Args[0], home, "", helperArgs("ok")...); r.Code != 0 {
		t.Fatalf("exit 0 reported as %+v", r)
	}
	if r := RunBin(filepath.Join(dir, "no-such-binary"), home, ""); r.Code != -2 {
		t.Fatalf("a missing binary reported as %d, want -2", r.Code)
	}
	if r := RunBinEnv(os.Args[0], home, "in\n", []string{"X=1"}, helperArgs("stdin")...); r.Stdout != "in1\n" {
		t.Fatalf("stdin and env: %+v", r)
	}
}

// TestProcSignal: StartProc supervises a long-running process.
func TestProcSignal(t *testing.T) {
	p := StartProc(t, os.Args[0], t.TempDir(), helperArgs("serve")...)
	if lines := p.WaitLines(1, 10*time.Second); len(lines) != 1 || lines[0] != "up" {
		t.Fatalf("lines %q", lines)
	}
	if !p.Running() {
		t.Fatal("not running")
	}
	p.Signal(os.Kill)
	if _, ok := p.Exited(10 * time.Second); !ok {
		t.Fatal("did not exit after the kill")
	}
	if p.Running() {
		t.Fatal("still running")
	}
}

// TestProxy: the late proxy answers 503 until an upstream is set, then passes
// a response through; a request outside the document is counted, not reported.
func TestProxy(t *testing.T) {
	root, err := RepoRoot()
	if err != nil {
		t.Fatal(err)
	}
	doc, err := LoadSpec(root)
	if err != nil {
		t.Fatal(err)
	}
	check, err := respcheck.New(doc)
	if err != nil {
		t.Fatal(err)
	}
	var failures []error
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { _, _ = io.WriteString(w, "pong") }))
	defer up.Close()
	u, set, closeProxy := NewLateProxy(check, func(err error) { failures = append(failures, err) })
	defer closeProxy()
	get := func() (int, string) {
		resp, err := http.Get(u + "/not-in-the-document")
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = resp.Body.Close() }()
		b, _ := io.ReadAll(resp.Body)
		return resp.StatusCode, string(b)
	}
	if code, _ := get(); code != http.StatusServiceUnavailable {
		t.Fatalf("before the upstream: %d, want 503", code)
	}
	set(up.URL)
	if code, body := get(); code != http.StatusOK || body != "pong" {
		t.Fatalf("after the upstream: %d %q", code, body)
	}
	if len(failures) != 0 || check.Skipped() != 1 {
		t.Fatalf("failures %v, skipped %d, want none and 1", failures, check.Skipped())
	}
	u2, closeTwo := NewProxy(up.URL, check, func(error) {})
	defer closeTwo()
	resp, err := http.Get(u2 + "/x")
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("NewProxy: %d", resp.StatusCode)
	}
}
