package main

import (
	"bytes"
	"slices"
	"sort"
	"strings"
	"testing"
)

// tpkg is one package of the fake module. dir "" is the module root.
type tpkg struct {
	dir        string
	deps       []string // module directories this package imports (non-test)
	tdeps      []string // directories its test binary links on every system
	linuxTdeps []string // directories its test binary links only on Linux (a _linux_test.go file)
	tests      []string // test files on every system
	linuxTests []string // test files only on Linux
	client     bool     // a client binary links it
	server     bool     // the server binary links it
	tagOnly    bool     // every file of it builds only with a tag of taggedTests
}

type world struct {
	pkgs []tpkg
}

func imp(dir string) string {
	if dir == "" {
		return module
	}
	return module + "/" + dir
}

func (w world) byDir(dir string) tpkg {
	for _, p := range w.pkgs {
		if p.dir == dir {
			return p
		}
	}
	panic("no package " + dir)
}

// closure returns the directories p links, itself included.
func (w world) closure(dir string, withTests, linux bool) map[string]bool {
	seen := map[string]bool{}
	var walk func(d string)
	walk = func(d string) {
		if seen[d] {
			return
		}
		seen[d] = true
		p := w.byDir(d)
		for _, x := range p.deps {
			walk(x)
		}
		if withTests {
			for _, x := range p.tdeps {
				walk(x)
			}
			if linux {
				for _, x := range p.linuxTdeps {
					walk(x)
				}
			}
		}
	}
	walk(dir)
	return seen
}

func (w world) links(linux bool) string {
	var b strings.Builder
	for _, p := range w.pkgs {
		if p.tagOnly {
			continue
		}
		var deps, tdeps []string
		for d := range w.closure(p.dir, false, linux) {
			if d != p.dir {
				deps = append(deps, imp(d))
			}
		}
		for d := range w.closure(p.dir, true, linux) {
			tdeps = append(tdeps, imp(d))
		}
		sort.Strings(deps)
		sort.Strings(tdeps)
		b.WriteString(imp(p.dir) + "\t" + strings.Join(deps, ";") + "\n")
		b.WriteString(imp(p.dir) + ".test\t" + strings.Join(tdeps, ";") + "\n")
	}
	return b.String()
}

func (w world) listing(linux, tags bool) string {
	var b strings.Builder
	for _, p := range w.pkgs {
		if p.tagOnly && !tags {
			continue
		}
		tests := slices.Clone(p.tests)
		if linux {
			tests = append(tests, p.linuxTests...)
		}
		b.WriteString(imp(p.dir) + "\t" + strings.Join(tests, ";") + "\t\n")
	}
	return b.String()
}

func (w world) binary(pick func(tpkg) bool) string {
	all := map[string]bool{}
	for _, p := range w.pkgs {
		if pick(p) && !p.tagOnly {
			for d := range w.closure(p.dir, false, true) {
				all[imp(d)] = true
			}
		}
	}
	var out []string
	for p := range all {
		out = append(out, p)
	}
	sort.Strings(out)
	return lines(out...)
}

// afake answers the calls of affected on top of fake.
type afake struct {
	fake
	w    world
	host string
}

func (w world) fake(host string) afake {
	f := fake{
		server:  w.binary(func(p tpkg) bool { return p.server }),
		clients: w.binary(func(p tpkg) bool { return p.client }),
		links:   map[string]string{"linux": w.links(true), host: w.links(host == "linux")},
	}
	return afake{fake: f, w: w, host: host}
}

func (a afake) ls(goos string, args ...string) ([]byte, error) {
	joined := strings.Join(args, " ")
	if goos != a.failOn && strings.Contains(joined, "TestGoFiles") {
		return []byte(a.w.listing(goos == "linux", strings.Contains(joined, "-tags"))), nil
	}
	return a.fake.ls(goos, args...)
}

// runAffected runs `pkgsets affected -goos host` over paths and returns the exit code and the sorted lines.
func runAffected(t *testing.T, f afake, paths ...string) (int, []string, string) {
	t.Helper()
	old := stdin
	stdin = strings.NewReader(strings.Join(paths, "\n") + "\n")
	t.Cleanup(func() { stdin = old })
	var out, errb bytes.Buffer
	code := run([]string{"affected", "-goos", f.host}, &out, &errb, f.ls)
	var got []string
	for _, l := range strings.Split(out.String(), "\n") {
		if l != "" {
			got = append(got, l)
		}
	}
	return code, got, errb.String()
}

func want(t *testing.T, got []string, exp ...string) {
	t.Helper()
	if !slices.Equal(got, exp) {
		t.Fatalf("got\n  %s\nwant\n  %s", strings.Join(got, "\n  "), strings.Join(exp, "\n  "))
	}
}

func withTables(t *testing.T, in map[string]inputs, tags map[string]string) {
	t.Helper()
	oi, ot := testInputs, taggedTests
	testInputs, taggedTests = in, tags
	t.Cleanup(func() { testInputs, taggedTests = oi, ot })
}

func clientWorld() world {
	return world{pkgs: []tpkg{
		{dir: "", deps: []string{"internal/a"}, client: true},
		{dir: "internal/a", client: true, tests: []string{"a_test.go"}},
		{dir: "internal/b", deps: []string{"internal/a"}, client: true},
		{dir: "internal/c", client: true},
		{dir: "internal/zsrv", server: true},
	}}
}

func TestAffectedClientPackage(t *testing.T) {
	withTables(t, nil, nil)
	code, got, _ := runAffected(t, clientWorld().fake("darwin"), "internal/a/x.go")
	if code != 0 {
		t.Fatalf("exit %d", code)
	}
	want(t, got,
		"native "+module+" code",
		"native "+module+"/internal/a code",
		"native "+module+"/internal/b code")
}

func serverWorld() world {
	return world{pkgs: []tpkg{
		{dir: "internal/a", client: true, server: true},
		{dir: "internal/srv", server: true},
		{dir: "internal/cli", client: true, deps: []string{"internal/a"}, tests: []string{"cli_test.go"},
			linuxTests: []string{"cli_linux_test.go"}, linuxTdeps: []string{"internal/srv"}},
		{dir: "internal/plain", client: true},
	}}
}

func TestAffectedServerPackage(t *testing.T) {
	withTables(t, nil, nil)
	code, got, _ := runAffected(t, serverWorld().fake("darwin"), "internal/srv/x.go")
	if code != 0 {
		t.Fatalf("exit %d", code)
	}
	// srv is server-only: linux only. cli's Linux test binary links it: linux, and still native (its darwin tests do not).
	want(t, got,
		"linux "+module+"/internal/cli code",
		"linux "+module+"/internal/srv code",
		"native "+module+"/internal/cli code")
}

func TestAffectedLinuxTestFile(t *testing.T) {
	withTables(t, nil, nil)
	_, got, _ := runAffected(t, serverWorld().fake("darwin"), "internal/cli/x.go")
	want(t, got,
		"linux "+module+"/internal/cli code",
		"native "+module+"/internal/cli code")
}

func TestAffectedGoModSelectsAll(t *testing.T) {
	withTables(t, nil, nil)
	for _, p := range []string{"go.mod", "go.sum"} {
		code, got, _ := runAffected(t, serverWorld().fake("darwin"), p)
		if code != 0 {
			t.Fatalf("%s: exit %d", p, code)
		}
		want(t, got,
			"linux "+module+"/internal/cli code",
			"linux "+module+"/internal/srv code",
			"native "+module+"/internal/a code",
			"native "+module+"/internal/cli code",
			"native "+module+"/internal/plain code")
	}
}

func TestAffectedTestdataMapsToPackage(t *testing.T) {
	withTables(t, nil, nil)
	_, got, _ := runAffected(t, clientWorld().fake("darwin"), "internal/a/testdata/deep/x.json")
	want(t, got,
		"native "+module+" code",
		"native "+module+"/internal/a code",
		"native "+module+"/internal/b code")
}

func TestAffectedDeletedFile(t *testing.T) {
	withTables(t, nil, nil)
	// internal/c/gone.go is in no listing: the file was deleted, the directory is still a package.
	_, got, _ := runAffected(t, clientWorld().fake("darwin"), "internal/c/gone.go")
	want(t, got, "native "+module+"/internal/c code")
}

func TestAffectedDocsSelectNothing(t *testing.T) {
	withTables(t, nil, nil)
	code, got, errs := runAffected(t, clientWorld().fake("darwin"), "docs/x.md", "scripts/x.sh", "Makefile", "docs/deep/er/y.md")
	if code != 0 || len(got) != 0 {
		t.Fatalf("exit %d, lines %v, stderr %q", code, got, errs)
	}
}

func TestAffectedRootGoFileSelectsRoot(t *testing.T) {
	withTables(t, nil, nil)
	_, got, _ := runAffected(t, clientWorld().fake("darwin"), "main.go", "docs/x.md")
	want(t, got, "native "+module+" code")
}

func TestAffectedGoFileSelectsNothingIsAnError(t *testing.T) {
	withTables(t, nil, nil)
	code, got, errs := runAffected(t, clientWorld().fake("darwin"), "cmd/nopkg/x.go")
	if code != 1 || len(got) != 0 || !strings.Contains(errs, "cmd/nopkg/x.go") {
		t.Fatalf("exit %d, lines %v, stderr %q", code, got, errs)
	}
}

func TestAffectedSuiteLine(t *testing.T) {
	withTables(t, nil, nil)
	w := world{pkgs: []tpkg{
		{dir: "internal/core/delivery", server: true},
		{dir: "internal/conformance/bus", server: true, tdeps: []string{"internal/core/delivery"}, tests: []string{"bus_test.go"}},
		{dir: "internal/conformance/store", server: true},
		{dir: "internal/other", client: true},
	}}
	_, got, _ := runAffected(t, w.fake("darwin"), "internal/core/delivery/receive.go")
	want(t, got,
		"linux "+module+"/internal/core/delivery code",
		"suite "+module+"/internal/conformance/bus code")
}

func TestAffectedInputPath(t *testing.T) {
	withTables(t, map[string]inputs{"internal/cfg": {Paths: []string{"docs/ops/**"}}}, nil)
	w := world{pkgs: []tpkg{
		{dir: "internal/cfg", server: true},
		{dir: "internal/user", server: true, deps: []string{"internal/cfg"}},
		{dir: "internal/free", client: true},
	}}
	_, got, _ := runAffected(t, w.fake("darwin"), "docs/ops/x.md")
	want(t, got, "linux "+module+"/internal/cfg inputs")
}

func TestAffectedCodeWinsOverInputs(t *testing.T) {
	withTables(t, map[string]inputs{"internal/a": {Paths: []string{"docs/ops/**"}}}, nil)
	_, got, _ := runAffected(t, clientWorld().fake("darwin"), "docs/ops/x.md", "internal/a/x.go")
	want(t, got,
		"native "+module+" code",
		"native "+module+"/internal/a code",
		"native "+module+"/internal/b code")
	_, got, _ = runAffected(t, clientWorld().fake("darwin"), "docs/ops/x.md")
	want(t, got, "native "+module+"/internal/a inputs")
}

func TestAffectedBinaries(t *testing.T) {
	withTables(t, map[string]inputs{"internal/e2e": {Binaries: true}}, nil)
	w := world{pkgs: []tpkg{
		{dir: "internal/srv", server: true},
		{dir: "internal/e2e", server: true, tests: []string{"e2e_test.go"}},
		{dir: "internal/orphan", client: false},
	}}
	_, got, _ := runAffected(t, w.fake("darwin"), "internal/srv/x.go")
	want(t, got,
		"linux "+module+"/internal/e2e inputs",
		"linux "+module+"/internal/srv code")
	_, got, _ = runAffected(t, w.fake("darwin"), "internal/orphan/x.go")
	want(t, got, "native "+module+"/internal/orphan code")
}

func TestAffectedTaggedOnlyFile(t *testing.T) {
	withTables(t, nil, map[string]string{"internal/tagged": "sometag"})
	w := world{pkgs: []tpkg{
		{dir: "internal/tagged", tagOnly: true},
		{dir: "internal/other", client: true},
		{dir: "internal/zsrv", server: true},
	}}
	_, got, _ := runAffected(t, w.fake("darwin"), "internal/tagged/x_sometag.go")
	// A package whose every file is tagged is in neither the native nor the Linux list (a plain go vet, lint or test
	// cannot name it); the tagged list keeps it selected for the vet-tagged row.
	want(t, got, "tagged "+module+"/internal/tagged code")
}

func TestAffectedListFailure(t *testing.T) {
	withTables(t, nil, nil)
	f := clientWorld().fake("darwin")
	f.failOn = "darwin"
	code, got, errs := runAffected(t, f, "internal/a/x.go")
	if code != 2 || len(got) != 0 || !strings.Contains(errs, "go list failed") {
		t.Fatalf("exit %d, lines %v, stderr %q", code, got, errs)
	}
}

func TestAffectedRejectsBadInput(t *testing.T) {
	withTables(t, nil, nil)
	f := clientWorld().fake("darwin")
	for _, args := range [][]string{{"affected", "-goos", "plan9"}, {"affected", "extra"}, {"affected", "-dirs"}} {
		var out, errb bytes.Buffer
		if code := run(args, &out, &errb, f.ls); code != 2 {
			t.Fatalf("%v: exit %d", args, code)
		}
	}
}

// TestAffectedTestsLinkServerCode: a package that is not server-only but whose tests link server-only code on every
// system is not native on the host, so only the container runs it: a linux line and no native line.
func TestAffectedTestsLinkServerCode(t *testing.T) {
	withTables(t, nil, nil)
	w := world{pkgs: []tpkg{
		{dir: "internal/srv", server: true},
		{dir: "internal/e2e", tdeps: []string{"internal/srv"}, tests: []string{"e2e_test.go"}},
		{dir: "internal/free", client: true},
	}}
	_, got, _ := runAffected(t, w.fake("darwin"), "internal/e2e/x.go")
	want(t, got, "linux "+module+"/internal/e2e code")
}
