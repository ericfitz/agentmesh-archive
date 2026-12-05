package main

import (
	"bytes"
	"flag"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"testing"
)

var updatePlan = flag.Bool("update-plan", false, "rewrite testdata/plan/*.want from the output (review the diff before committing)")

// planWorld is the fake module of the recorded cases: a client binary and root, the two server-linked packages that
// have inputs, a conformance suite, the deploy tool and the three main packages.
func planWorld() world {
	return world{pkgs: []tpkg{
		{dir: "", deps: []string{"internal/client"}, client: true},
		{dir: "internal/client", deps: []string{"internal/gen"}, tests: []string{"client_test.go"}},
		{dir: "internal/gen", tests: []string{"gen_test.go"}},
		{dir: "internal/core/delivery"},
		{dir: "internal/server", deps: []string{"internal/gen", "internal/core/delivery"}, tests: []string{"server_test.go"}},
		{dir: "internal/server/config", tests: []string{"config_test.go"}},
		{dir: "internal/server/cmd", deps: []string{"internal/server", "internal/server/config"}, tests: []string{"cmd_test.go"}},
		{dir: "internal/dbtest"},
		{dir: "internal/conformance/bus", tdeps: []string{"internal/server", "internal/dbtest"}, tests: []string{"bus_test.go"}},
		{dir: "internal/deploy", tests: []string{"deploy_test.go"}},
		{dir: "tools/pkgsets", tests: []string{"sets_test.go"}},
		{dir: "cmd/agentmesh-server", deps: []string{"internal/server/cmd"}, server: true},
		{dir: "cmd/agentmesh-deploy", deps: []string{"internal/deploy"}, client: true},
		{dir: "cmd/agentmesh-mcponly", deps: []string{"internal/client"}, client: true},
	}}
}

func planInputs() map[string]inputs {
	return map[string]inputs{
		"internal/server/config": {Paths: []string{"docs/ops/*.md", "deploy/docker-compose.yml", "deploy/config.example.json"}},
		"internal/deploy":        {Paths: []string{"deploy/docker-compose.yml"}, Binaries: true},
		"internal/gen":           {Paths: []string{"api/openapi.yaml"}},
		"tools/pkgsets":          {Paths: []string{"Makefile"}},
	}
}

func realTagged() map[string]string {
	return map[string]string{"internal/deploy": "deploye2e", "internal/server/cmd": serverTags}
}

// planRun runs `pkgsets plan` over paths with a fake lister pinned to darwin and returns the exit code, stdout and stderr.
func planRun(t *testing.T, w world, args []string, paths string) (int, string, string) {
	t.Helper()
	old := stdin
	stdin = strings.NewReader(paths)
	t.Cleanup(func() { stdin = old })
	var out, errb bytes.Buffer
	code := run(append([]string{"plan", "-goos", "darwin"}, args...), &out, &errb, w.fake("darwin").ls)
	return code, out.String(), errb.String()
}

// render is the form of a .want file: the exit code, stdout, and each stderr line prefixed `stderr: `.
func render(code int, out, errs string) string {
	var b strings.Builder
	b.WriteString("exit " + string(rune('0'+code)) + "\n" + out)
	for _, l := range strings.Split(strings.TrimRight(errs, "\n"), "\n") {
		if l != "" {
			b.WriteString("stderr: " + l + "\n")
		}
	}
	return b.String()
}

func readOptional(t *testing.T, p string) (string, bool) {
	t.Helper()
	b, err := os.ReadFile(p)
	if os.IsNotExist(err) {
		return "", false
	}
	if err != nil {
		t.Fatal(err)
	}
	return string(b), true
}

// planCases are the recorded cases: <case>.paths (the changed paths), <case>.args (default `-gate verify`),
// <case>.new (the current Makefile, when the case has one) and <case>.want.
func planCases(t *testing.T) []string {
	t.Helper()
	files, err := filepath.Glob(filepath.Join("testdata", "plan", "*.paths"))
	if err != nil || len(files) == 0 {
		t.Fatalf("no recorded cases: %v", err)
	}
	var names []string
	for _, f := range files {
		names = append(names, strings.TrimSuffix(filepath.Base(f), ".paths"))
	}
	sort.Strings(names)
	return names
}

func TestPlanRecordedCases(t *testing.T) {
	withTables(t, planInputs(), realTagged())
	for _, name := range planCases(t) {
		t.Run(name, func(t *testing.T) {
			base := filepath.Join("testdata", "plan", name)
			paths, _ := readOptional(t, base+".paths")
			argText, ok := readOptional(t, base+".args")
			if !ok {
				argText = "-gate verify"
			}
			if mk, ok := readOptional(t, base+".new"); ok {
				old := readMakefile
				readMakefile = func() (string, error) { return mk, nil }
				t.Cleanup(func() { readMakefile = old })
			}
			code, out, errs := planRun(t, planWorld(), strings.Fields(argText), paths)
			got := render(code, out, errs)
			if *updatePlan {
				if err := os.WriteFile(base+".want", []byte(got), 0o644); err != nil {
					t.Fatal(err)
				}
				return
			}
			want, ok := readOptional(t, base+".want")
			if !ok {
				t.Fatalf("no %s.want; got\n%s", base, got)
			}
			if got != want {
				t.Fatalf("got\n%s\nwant\n%s", got, want)
			}
		})
	}
}

// stepStates parses the run and skip lines of a plan output into name -> "run" or "skip".
func stepStates(out string) map[string]string {
	m := map[string]string{}
	for _, l := range strings.Split(out, "\n") {
		f := strings.SplitN(l, "\t", 2)
		w := strings.Fields(f[0])
		if len(w) == 2 && (w[0] == "run" || w[0] == "skip") {
			m[w[1]] = w[0]
		}
	}
	return m
}

func ran(out string) []string {
	var r []string
	for _, l := range strings.Split(out, "\n") {
		if strings.HasPrefix(l, "run ") {
			r = append(r, strings.Fields(strings.SplitN(l, "\t", 2)[0])[1])
		}
	}
	return r
}

// A rule that differs also selects the tools/pkgsets tests (planInputs: they read the Makefile); help text alone does not.
// The brief's expectations for the named cases, stated as the set of steps that run (the .want files hold the whole output).
func TestPlanSelections(t *testing.T) {
	withTables(t, planInputs(), realTagged())
	cases := []struct {
		name string
		args []string
		in   string
		want []string
	}{
		{"docs-only: only the precondition", []string{"-gate", "verify"}, "docs/tui.md\nREADME.md\n", []string{"hooks-check"}},
		{"docs-ops: tests for the config package alone", []string{"-gate", "check"}, "docs/ops/deploy.md\n", []string{"tests"}},
		{"one exit script", []string{"-gate", "check"}, "scripts/m8-exit-checks.sh\n", []string{"m8", "anchors-check"}},
		// m7-exit-checks.sh is also a file the anchors of check-gates-selftest.sh name, so anchors-check runs with it.
		{"one anchored exit script", []string{"-gate", "check"}, "scripts/m7-exit-checks.sh\n", []string{"m7", "anchors-check"}},
		{"makefile one target", []string{"-gate", "check", "-old-makefile", "testdata/plan/makefile-one-target.old"}, "Makefile\n", []string{"spec-lint", "tests"}},
		{"makefile help text only", []string{"-gate", "check", "-old-makefile", "testdata/plan/makefile-help-text-only.old"}, "Makefile\n", nil},
		{"dockerfile at verify", []string{"-gate", "verify"}, "Dockerfile\n", []string{"hooks-check", "anchors-check", "deploy-e2e", "cats-selftest"}},
		{"dockerfile at check", []string{"-gate", "check"}, "Dockerfile\n", []string{"anchors-check"}},
		{"makefile lint recipe", []string{"-gate", "check", "-old-makefile", "testdata/plan/makefile-lint-recipe.old"}, "Makefile\n", []string{"lint", "tests"}},
		{"makefile test recipe", []string{"-gate", "check", "-old-makefile", "testdata/plan/makefile-test-filter.old"}, "Makefile\n", []string{"anchors-check", "tests"}},
		{"makefile verify m10 line", []string{"-gate", "check", "-old-makefile", "testdata/plan/makefile-verify-m10-line.old"}, "Makefile\n", []string{"m10", "tests"}},
		{"tests gate", []string{"-gate", "tests"}, "internal/client/x.go\n", []string{"tests"}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			mk := map[string]string{
				"makefile one target":      "makefile-one-target",
				"makefile help text only":  "makefile-help-text-only",
				"makefile lint recipe":     "makefile-lint-recipe",
				"makefile test recipe":     "makefile-test-filter",
				"makefile verify m10 line": "makefile-verify-m10-line",
			}[c.name]
			if mk != "" {
				text, _ := readOptional(t, filepath.Join("testdata", "plan", mk+".new"))
				old := readMakefile
				readMakefile = func() (string, error) { return text, nil }
				t.Cleanup(func() { readMakefile = old })
			}
			code, out, errs := planRun(t, planWorld(), c.args, c.in)
			if code != 0 {
				t.Fatalf("exit %d: %s%s", code, out, errs)
			}
			if got := ran(out); !slices.Equal(got, c.want) {
				t.Fatalf("ran %v, want %v\n%s", got, c.want, out)
			}
		})
	}
}

// TestPlanCheckPrintsNoPushRow: at check no push-tier row is printed at all, and verify prints the push rows too.
func TestPlanCheckPrintsNoPushRow(t *testing.T) {
	withTables(t, planInputs(), realTagged())
	_, out, _ := planRun(t, planWorld(), []string{"-gate", "check"}, "internal/core/delivery/x.go\n")
	st := stepStates(out)
	for _, g := range gates {
		_, has := st[g.Name]
		if g.Tier == "push" && has {
			t.Errorf("check printed the push row %s", g.Name)
		}
		if g.Tier == "commit" && !has {
			t.Errorf("check did not print the commit row %s", g.Name)
		}
	}
	_, out, _ = planRun(t, planWorld(), []string{"-gate", "verify"}, "internal/core/delivery/x.go\n")
	st = stepStates(out)
	for _, n := range []string{"suites", "check-gates", "deploy-e2e", "vet-cross"} {
		if st[n] != "run" {
			t.Errorf("verify: %s is %q, want run for a server change", n, st[n])
		}
	}
}

// TestPlanOrderAtVerify: table order, hooks-check first, then the commit rows, then the push rows.
func TestPlanOrderAtVerify(t *testing.T) {
	withTables(t, planInputs(), realTagged())
	_, out, _ := planRun(t, planWorld(), []string{"-gate", "verify"}, "go.mod\n")
	var names []string
	for _, l := range strings.Split(out, "\n") {
		if strings.HasPrefix(l, "run ") || strings.HasPrefix(l, "skip ") {
			names = append(names, strings.Fields(strings.SplitN(l, "\t", 2)[0])[1])
		}
	}
	var want []string
	for _, g := range gates {
		if g.Tier == "commit" || g.Tier == "push" {
			want = append(want, g.Name)
		}
	}
	if !slices.Equal(names, want) {
		t.Fatalf("order %v, want %v", names, want)
	}
	if names[0] != "hooks-check" {
		t.Fatalf("first step is %s", names[0])
	}
}

func TestPlanGoModRunsEveryAnyGoRow(t *testing.T) {
	withTables(t, planInputs(), realTagged())
	_, out, _ := planRun(t, planWorld(), []string{"-gate", "verify"}, "go.mod\n")
	st := stepStates(out)
	for _, g := range gates {
		if g.AnyGo && st[g.Name] != "run" {
			t.Errorf("go.mod: AnyGo row %s is %q", g.Name, st[g.Name])
		}
	}
	for _, d := range []string{"internal/client", "internal/server", "cmd/agentmesh-server"} {
		if !strings.Contains(out, importOf(d)+" code") {
			t.Errorf("go.mod does not select %s", d)
		}
	}
}

// TestPlanAnyGoLooksAtCodeOnly: docs/ops selects the config package by its inputs, and only the tests row counts that.
func TestPlanAnyGoLooksAtCodeOnly(t *testing.T) {
	withTables(t, planInputs(), realTagged())
	_, out, _ := planRun(t, planWorld(), []string{"-gate", "verify"}, "docs/ops/deploy.md\n")
	if !strings.Contains(out, "linux "+importOf("internal/server/config")+" inputs") {
		t.Fatalf("the config package is not selected by its inputs:\n%s", out)
	}
	st := stepStates(out)
	if st["tests"] != "run" || st["build-all"] != "skip" || st["vet"] != "skip" || st["lint"] != "skip" || st["vet-cross"] != "skip" {
		t.Fatalf("states %v", st)
	}
}

func TestPlanUncoveredPrintsNothingElse(t *testing.T) {
	withTables(t, planInputs(), realTagged())
	code, out, errs := planRun(t, planWorld(), []string{"-gate", "check"}, "docs/tui.md\nscripts/new.sh\nlogs/x.log\n")
	if code != 1 || out != "uncovered logs/x.log\nuncovered scripts/new.sh\n" {
		t.Fatalf("exit %d, stdout %q, stderr %q", code, out, errs)
	}
}

func TestPlanEmptyInput(t *testing.T) {
	withTables(t, planInputs(), realTagged())
	code, out, errs := planRun(t, planWorld(), []string{"-gate", "check"}, "\n  \n")
	if code != 1 || out != "" || !strings.Contains(errs, "plan: no changed path") {
		t.Fatalf("exit %d, stdout %q, stderr %q", code, out, errs)
	}
}

func TestPlanRejectsBadInput(t *testing.T) {
	withTables(t, planInputs(), realTagged())
	for _, args := range [][]string{
		nil,
		{"-gate", "bogus"},
		{"-gate", "check", "extra"},
		{"-gate", "check", "-goos", "plan9"},
		{"-gate", "check", "-old-makefile", "testdata/plan/no-such-file"},
		{"-gate", "check", "-dirs"},
	} {
		code, out, errs := planRun(t, planWorld(), args, "Makefile\n")
		if code != 2 || out != "" {
			t.Errorf("%v: exit %d, stdout %q, stderr %q", args, code, out, errs)
		}
	}
}

func TestPlanListFailure(t *testing.T) {
	withTables(t, planInputs(), realTagged())
	f := planWorld().fake("darwin")
	f.failOn = "darwin"
	old := stdin
	stdin = strings.NewReader("internal/client/x.go\n")
	t.Cleanup(func() { stdin = old })
	var out, errb bytes.Buffer
	if code := run([]string{"plan", "-goos", "darwin", "-gate", "check"}, &out, &errb, f.ls); code != 2 || out.Len() != 0 {
		t.Fatalf("exit %d, stdout %q, stderr %q", code, out.String(), errb.String())
	}
}

// trackedWorld is a module with one package per directory of the recorded list that holds a .go file outside testdata,
// every package a client except the server binary and what lies under the server's directories.
func trackedWorld(paths []string) world {
	seen := map[string]bool{}
	var w world
	for _, p := range paths {
		if !strings.HasSuffix(p, ".go") || strings.Contains("/"+p, "/testdata/") {
			continue
		}
		d := filepath.ToSlash(filepath.Dir(p))
		if d == "." {
			d = ""
		}
		if seen[d] || strings.HasPrefix(d, "release/") || strings.HasPrefix(d, "scripts/") {
			continue
		}
		seen[d] = true
		serverSide := d == "cmd/agentmesh-server" || strings.HasPrefix(d, "internal/conformance/")
		isMain := d == "" || strings.HasPrefix(d, "cmd/agentmesh-")
		w.pkgs = append(w.pkgs, tpkg{dir: d, server: serverSide && isMain, client: isMain && !serverSide})
	}
	return w
}

func recordedTracked(t *testing.T) []string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("testdata", "plan", "full.tracked"))
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, l := range strings.Split(string(b), "\n") {
		if l != "" {
			out = append(out, l)
		}
	}
	return out
}

// TestPlanFull: every path of the recorded tracked list (HEAD of the task base, c8ae82f) is the change; every step
// row runs, and nothing is uncovered or stale.
func TestPlanFull(t *testing.T) {
	withTables(t, planInputs(), realTagged())
	paths := recordedTracked(t)
	w := trackedWorld(paths)
	code, out, errs := planRun(t, w, []string{"-gate", "verify", "-full"}, strings.Join(paths, "\n")+"\n")
	if code != 0 {
		t.Fatalf("exit %d\n%s\n%s", code, firstLines(out, 40), errs)
	}
	st := stepStates(out)
	for _, g := range gates {
		if g.Tier != "commit" && g.Tier != "push" {
			continue
		}
		if st[g.Name] != "run" {
			t.Errorf("full: %s is %q", g.Name, st[g.Name])
		}
	}
	if strings.Contains(out, "uncovered ") || strings.Contains(out, "stale ") {
		t.Fatalf("output has uncovered or stale lines:\n%s", firstLines(out, 60))
	}
}

func firstLines(s string, n int) string {
	l := strings.Split(s, "\n")
	if len(l) > n {
		l = l[:n]
	}
	return strings.Join(l, "\n")
}

func withGates(t *testing.T, rows []gate) {
	t.Helper()
	old := gates
	gates = rows
	t.Cleanup(func() { gates = old })
}

func TestPlanFullStaleRow(t *testing.T) {
	withTables(t, planInputs(), realTagged())
	withGates(t, append(slices.Clone(gates), gate{Name: "extra", Tier: "commit", Run: "make extra", Paths: []string{"nowhere/**"}}))
	paths := recordedTracked(t)
	code, out, errs := planRun(t, trackedWorld(paths), []string{"-gate", "verify", "-full"}, strings.Join(paths, "\n")+"\n")
	if code != 1 || !strings.Contains(out, "stale extra: covers no tracked path\n") || strings.Count(out, "stale ") != 1 {
		t.Fatalf("exit %d, stderr %q\n%s", code, errs, grep(out, "stale"))
	}
}

func grep(s, sub string) string {
	var out []string
	for _, l := range strings.Split(s, "\n") {
		if strings.Contains(l, sub) {
			out = append(out, l)
		}
	}
	return strings.Join(out, "\n")
}

// TestPlanFullUncoveredPath: a recorded path no row and no package covers fails the full mode too.
func TestPlanFullUncoveredPath(t *testing.T) {
	withTables(t, planInputs(), realTagged())
	paths := append(recordedTracked(t), "scripts/new.sh")
	code, out, _ := planRun(t, trackedWorld(paths), []string{"-gate", "verify", "-full"}, strings.Join(paths, "\n")+"\n")
	if code != 1 || !strings.Contains(out, "uncovered scripts/new.sh\n") {
		t.Fatalf("exit %d\n%s", code, grep(out, "uncovered"))
	}
}

// TestPlanMakefileWithoutOldSelectsEverything: a changed Makefile with no -old-makefile cannot be compared, so every step runs.
func TestPlanMakefileWithoutOldSelectsEverything(t *testing.T) {
	withTables(t, planInputs(), realTagged())
	mk, _ := readOptional(t, filepath.Join("testdata", "plan", "makefile-no-old.new"))
	old := readMakefile
	readMakefile = func() (string, error) { return mk, nil }
	t.Cleanup(func() { readMakefile = old })
	_, out, _ := planRun(t, planWorld(), []string{"-gate", "check"}, "Makefile\n")
	for _, g := range gates {
		if g.Tier == "commit" && stepStates(out)[g.Name] != "run" {
			t.Errorf("%s did not run", g.Name)
		}
	}
}

func TestParseMakefile(t *testing.T) {
	a := parseMakefile(".PHONY: a\nX := 1\na: b  ## help\n\t@# comment\n\tone\n\n# c\nb:\n\t$(MAKE) c\nc:\n\tthree\n")
	b := parseMakefile(".PHONY: a b c\nX := 1\n\na: b\n\tone\nb: ## other help\n\t$(MAKE) c\nc:\n\tthree\n")
	if d := changedTargets(a, b); len(d) != 0 || a.outside != b.outside {
		t.Fatalf("help text, comments, blanks and .PHONY changed something: %v %q %q", d, a.outside, b.outside)
	}
	if got := a.needs("a"); !slices.Equal(got, []string{"a", "b", "c"}) {
		t.Fatalf("needs(a) = %v", got)
	}
	c := parseMakefile("a: b\n\tone\nb:\n\t$(MAKE) c\nc:\n\tfour\n")
	if d := changedTargets(b, c); !slices.Equal(d, []string{"c"}) {
		t.Fatalf("changed %v", d)
	}
	e := parseMakefile("X := 2\na: b\n\tone\nb:\n\t$(MAKE) c\nc:\n\tthree\n")
	if a.outside == e.outside {
		t.Fatal("a variable change was not seen")
	}
	f := parseMakefile("define D\nx\nendef\na:\n\tone\n")
	g := parseMakefile("define D\ny\nendef\na:\n\tone\n")
	if f.outside == g.outside {
		t.Fatal("a define change was not seen")
	}
}

// TestParseMakefileJoinsContinuedLines: a recipe continued with a backslash is one line, so a `target|text` matcher
// sees a change on a continuation line that does not itself hold the text.
func TestParseMakefileJoinsContinuedLines(t *testing.T) {
	a := parseMakefile("t:\n\tgo vet -tags x \\\n\t\t./a/\n")
	b := parseMakefile("t:\n\tgo vet -tags x \\\n\t\t./b/\n")
	if len(a.lines["t"]) != 1 {
		t.Fatalf("continued recipe is %d lines: %q", len(a.lines["t"]), a.lines["t"])
	}
	if linesWith(a.lines["t"], "go vet") == linesWith(b.lines["t"], "go vet") {
		t.Fatal("a change on the continuation line was not seen by the matcher")
	}
}

func TestPlanTagged(t *testing.T) {
	withTables(t, nil, map[string]string{"internal/deploy": "deploye2e", "internal/server/cmd": "a,b", "internal/zzz": "t"})
	old := taggedGOOS
	taggedGOOS = map[string]string{"internal/server/cmd": "linux"}
	t.Cleanup(func() { taggedGOOS = old })
	var out, errb bytes.Buffer
	if code := run([]string{"tagged", "-goos", "darwin"}, &out, &errb, nil); code != 0 {
		t.Fatalf("exit %d: %s", code, errb.String())
	}
	want := "internal/deploy deploye2e darwin\ninternal/server/cmd a,b linux\ninternal/zzz t darwin\n"
	if out.String() != want {
		t.Fatalf("got %q want %q", out.String(), want)
	}
	for _, args := range [][]string{{"tagged", "extra"}, {"tagged", "-goos", "plan9"}} {
		if code := run(args, &out, &errb, nil); code != 2 {
			t.Fatalf("%v: exit %d", args, code)
		}
	}
}

// ---- the table itself

func TestRowsDeclareCoverage(t *testing.T) {
	names := map[string]bool{}
	for _, g := range gates {
		if g.Name == "" || names[g.Name] {
			t.Errorf("row name %q is empty or repeated", g.Name)
		}
		names[g.Name] = true
		switch g.Tier {
		case "commit", "push":
			if g.Run == "" {
				t.Errorf("%s: a step row has no Run", g.Name)
			}
			if g.Why != "" {
				t.Errorf("%s: only a none row has Why", g.Name)
			}
		case "none":
			if g.Why == "" {
				t.Errorf("%s: a none row has no Why", g.Name)
			}
			if len(g.Paths) == 0 || len(g.Pkgs) > 0 || g.AnyGo || g.Always != "" || g.Run != "" {
				t.Errorf("%s: a none row has only Paths and Why", g.Name)
			}
		case "block":
			if len(g.Paths) == 0 || len(g.Pkgs) > 0 || g.AnyGo || g.Always != "" || g.Run != "" || g.Why != "" || len(g.Make) > 0 {
				t.Errorf("%s: a block row has only Paths", g.Name)
			}
		default:
			t.Errorf("%s: unknown tier %q", g.Name, g.Tier)
		}
		if len(g.Paths) == 0 && len(g.Pkgs) == 0 && !g.AnyGo && g.Always == "" {
			t.Errorf("%s: no Paths, Pkgs, AnyGo or Always", g.Name)
		}
		if g.Always != "" && g.Name != "hooks-check" {
			t.Errorf("%s: only hooks-check runs on every change", g.Name)
		}
	}
	if !names["hooks-check"] {
		t.Error("hooks-check is missing")
	}
}

// TestStepRowsEqualVerify: the 32 lines of the verify recipe of c8ae82f, each mapped to its row, cover every commit and
// push row except the three that are new (vet-tagged, gate-selftest and cats-selftest), so no step is lost in the move.
func TestStepRowsEqualVerify(t *testing.T) {
	recipe := map[string][]string{
		"$(MAKE) hooks-check":                         {"hooks-check"},
		"$(MAKE) build":                               {"build"},
		"$(MAKE) build-all":                           {"build-all"},
		"$(MAKE) build-mcponly":                       {"build-mcponly"},
		"$(MAKE) build-server":                        {"build-server"},
		"$(MAKE) build-deploy":                        {"build-deploy"},
		"bash scripts/m10-exit-checks.sh --deps-only": {"m10"},
		"bash scripts/m11-exit-checks.sh --deps-only": {"m11"},
		"bash scripts/m5-exit-checks.sh --deps-only":  {"m5"},
		"bash scripts/m6-exit-checks.sh --deps-only":  {"m6"},
		"bash scripts/m4-exit-checks.sh --deps-only":  {"m4"},
		"bash scripts/m7-exit-checks.sh --deps-only":  {"m7"},
		"bash scripts/m8-exit-checks.sh --deps-only":  {"m8"},
		"$(MAKE) platform-check":                      {"platform-check"},
		"$(MAKE) vet":                                 {"vet"},
		"$(MAKE) fmt-check":                           {"fmt-check"},
		"$(MAKE) lint":                                {"lint"},
		"$(MAKE) spec-lint":                           {"spec-lint"},
		"$(MAKE) tidy-check":                          {"tidy-check"},
		"$(MAKE) generate-check":                      {"generate-check"},
		"$(MAKE) anchors-check":                       {"anchors-check"},
		"$(MAKE) test":                                {"tests"},
		"$(MAKE) test-server":                         {"tests", "suites"},
		"$(MAKE) check-gates":                         {"check-gates"},
		"$(MAKE) deploy-e2e":                          {"deploy-e2e"},
		"$(MAKE) pen-check":                           {"pen-check"},
		"$(MAKE) vet-cross":                           {"vet-cross"},
		"$(MAKE) pre-push-selftest":                   {"pre-push-selftest"},
		"$(MAKE) check-gates-signal-selftest":         {"check-gates-signal-selftest"},
		"$(MAKE) check-gates-anchors-selftest":        {"check-gates-anchors-selftest"},
		"$(MAKE) verify-linux-selftest":               {"verify-linux-selftest"},
		"$(MAKE) windows-test-selftest":               {"windows-test-selftest"},
	}
	if len(recipe) != 32 {
		t.Fatalf("the recorded recipe has %d lines, want 32", len(recipe))
	}
	covered := map[string]bool{}
	for line, rows := range recipe {
		for _, r := range rows {
			covered[r] = true
			if !slices.ContainsFunc(gates, func(g gate) bool { return g.Name == r }) {
				t.Errorf("%q maps to %s, which is not a row", line, r)
			}
		}
	}
	for _, g := range gates {
		if (g.Tier == "commit" || g.Tier == "push") && !covered[g.Name] && g.Name != "vet-tagged" && g.Name != "gate-selftest" && g.Name != "cats-selftest" {
			t.Errorf("row %s is in no line of the verify recipe", g.Name)
		}
	}
}

// TestVetTaggedRowMatchesTable: the vet-tagged row names exactly the packages of taggedTests, for code changes only.
func TestVetTaggedRowMatchesTable(t *testing.T) {
	var want []string
	for d := range taggedTests {
		want = append(want, "code:"+importOf(d))
	}
	sort.Strings(want)
	for _, g := range gates {
		if g.Name == "vet-tagged" {
			got := slices.Clone(g.Pkgs)
			sort.Strings(got)
			if !slices.Equal(got, want) {
				t.Fatalf("vet-tagged Pkgs %v, want %v", got, want)
			}
			return
		}
	}
	t.Fatal("no vet-tagged row")
}

// pendingRuns are the Run commands whose target or script a later task writes (none now).
var pendingRuns = map[string]string{}

// TestRunsNameRealTargets: a `make X` Run names a target of the Makefile and a `bash scripts/X` Run an existing script.
func TestRunsNameRealTargets(t *testing.T) {
	text, err := os.ReadFile(filepath.Join(rootDir, "Makefile"))
	if err != nil {
		t.Fatal(err)
	}
	mf := parseMakefile(string(text))
	for _, g := range gates {
		if g.Run == "" || g.Run == "tests" || g.Run == "suites" || g.Run == "go vet" || g.Run == "golangci-lint run" {
			continue
		}
		f := strings.Fields(g.Run)
		var missing bool
		switch {
		case f[0] == "make" && len(f) == 2:
			_, ok := mf.blocks[f[1]]
			missing = !ok
		case f[0] == "bash" && len(f) >= 2 && strings.HasPrefix(f[1], "scripts/"):
			_, err := os.Stat(filepath.Join(rootDir, filepath.FromSlash(f[1])))
			missing = err != nil
		default:
			t.Errorf("%s: Run %q is neither `make X`, `bash scripts/X ...`, tests, suites nor a tool", g.Name, g.Run)
			continue
		}
		if why, pending := pendingRuns[g.Name]; pending {
			if !missing {
				t.Errorf("%s exists now: delete its pendingRuns entry (%s)", g.Name, why)
			}
			continue
		}
		if missing {
			t.Errorf("%s: Run %q names no Makefile target or script", g.Name, g.Run)
		}
	}
}

// treePaths are the files of the working tree that are not ignored: git's list when the tree is a repository, else (a
// snapshot in the Linux container, which has no .git and holds no ignored file) a walk.
func treePaths(t *testing.T) []string {
	t.Helper()
	if _, err := os.Stat(filepath.Join(rootDir, ".git")); err == nil {
		cmd := exec.Command("git", "-C", rootDir, "ls-files", "-co", "--exclude-standard", "-z")
		out, err := cmd.Output()
		if err != nil {
			t.Fatalf("git ls-files: %v", err)
		}
		var res []string
		for _, p := range strings.Split(string(out), "\x00") {
			if p == "" {
				continue
			}
			if _, err := os.Lstat(filepath.Join(rootDir, filepath.FromSlash(p))); err == nil {
				res = append(res, p)
			}
		}
		return res
	}
	var res []string
	err := filepath.WalkDir(rootDir, func(p string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() && d.Name() == ".git" {
			return filepath.SkipDir
		}
		if !d.IsDir() {
			r, _ := filepath.Rel(rootDir, p)
			res = append(res, filepath.ToSlash(r))
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return res
}

// TestRowsCoverTrackedPaths reads the real tree: every file that is not ignored is covered by a row or selects a
// package, and every row covers something. (The gate asks the first question of every change too, so this test is
// not a declared input of the package: it would select it on a documentation change.)
func TestRowsCoverTrackedPaths(t *testing.T) {
	paths := treePaths(t)
	if len(paths) < 100 {
		t.Fatalf("only %d paths in the tree", len(paths))
	}
	for _, g := range gates {
		for _, glob := range g.Paths {
			if !slices.ContainsFunc(paths, func(p string) bool { return matchGlob(glob, p) }) {
				// A glob that names a file a later task writes is left out of the table until that task.
				t.Errorf("row %s: glob %q matches no path of the tree", g.Name, glob)
			}
		}
	}
	code, out, errs := planRealRun(t, paths)
	if code != 0 {
		t.Fatalf("plan -full over the real tree: exit %d\n%s\n%s", code, firstLines(grep2(out, "uncovered", "stale"), 40), errs)
	}
}

func grep2(s string, subs ...string) string {
	var out []string
	for _, l := range strings.Split(s, "\n") {
		for _, sub := range subs {
			if strings.Contains(l, sub) {
				out = append(out, l)
				break
			}
		}
	}
	return strings.Join(out, "\n")
}

// planRealRun is `pkgsets plan -gate verify -full` over paths with the real `go list`.
func planRealRun(t *testing.T, paths []string) (int, string, string) {
	t.Helper()
	old := stdin
	stdin = strings.NewReader(strings.Join(paths, "\n") + "\n")
	t.Cleanup(func() { stdin = old })
	var out, errb bytes.Buffer
	code := run([]string{"plan", "-gate", "verify", "-full"}, &out, &errb, goList)
	return code, out.String(), errb.String()
}

// TestTaggedGOOSNamesTaggedPackages pins taggedGOOS to taggedTests: a system for a package that is not tagged is stale.
func TestTaggedGOOSNamesTaggedPackages(t *testing.T) {
	for d, g := range taggedGOOS {
		if _, ok := taggedTests[d]; !ok {
			t.Errorf("taggedGOOS names %s, which is not in taggedTests", d)
		}
		if !validGOOS[g] {
			t.Errorf("taggedGOOS[%s] = %q", d, g)
		}
	}
	if taggedGOOS["internal/server/cmd"] != "linux" {
		t.Error("internal/server/cmd must be vetted for linux (the key provider tags)")
	}
}

// ---- the selftest blocks (Task 7.2)

func selftestRun(t *testing.T, args []string, paths string) (int, string, string) {
	t.Helper()
	return planRun(t, planWorld(), append([]string{"-gate", "selftest"}, args...), paths)
}

func blockRows() []gate {
	var rows []gate
	for _, g := range gates {
		if g.Tier == "block" {
			rows = append(rows, g)
		}
	}
	return rows
}

// TestBlockRowsDeclarePaths: every block row is named once, every glob is relative and plain, and the rows are
// exactly the labels of the BLOCKS table of the script, in its order (the script checks the same at start).
func TestBlockRowsDeclarePaths(t *testing.T) {
	b, err := os.ReadFile(filepath.Join(rootDir, selftestScript))
	if err != nil {
		t.Fatal(err)
	}
	var want []string
	for l := range strings.SplitSeq(string(b), "\n") {
		if m := blocksTableLine.FindStringSubmatch(l); m != nil {
			want = append(want, m[1])
		}
	}
	var got []string
	for _, g := range blockRows() {
		got = append(got, g.Name)
		if len(g.Paths) == 0 {
			t.Errorf("%s: no Paths", g.Name)
		}
		for _, p := range g.Paths {
			if strings.HasPrefix(p, "/") || strings.Contains(p, "..") {
				t.Errorf("%s: glob %q is not a repository-relative path", g.Name, p)
			}
		}
	}
	if !slices.Equal(got, want) {
		t.Errorf("block rows %v\nBLOCKS table %v", got, want)
	}
	anchors := gates[slices.IndexFunc(gates, func(g gate) bool { return g.Name == "anchors-check" })]
	for _, g := range blockRows() {
		for _, p := range g.Paths {
			if p != "Makefile" && !slices.Contains(anchors.Paths, p) {
				t.Errorf("anchors-check lacks %s of block %s", p, g.Name)
			}
		}
	}
}

// prePushRuleGlobs are the globs of Eric's gates-selftest path rule, as the header of scripts/pre-push.sh states them.
var prePushRuleGlobs = []string{"scripts/check-gates*.sh", "scripts/m*-exit-checks.sh", "scripts/ci-gate-negative.sh",
	"scripts/ci-sim.sh", "scripts/pen-gate*.sh", "internal/dbtest/**", "api/arazzo.yaml", "api/openapi.yaml"}

// noBlock are the files of that rule that no block row names, each with its reason (2026-12-04).
var noBlock = map[string]string{
	"scripts/m9-exit-checks.sh":               "tested by the release preflight; a change to it alone runs every block (rule 3)",
	"scripts/check-gates-anchors-selftest.sh": "a selftest of the selftest script, run by make verify; a change alone runs every block (rule 3)",
	"scripts/check-gates-signal-selftest.sh":  "a selftest of the selftest script, run by make verify; a change alone runs every block (rule 3)",
	"scripts/check-gates-selftest.sh":         "the script itself: its blocks are selected by comparing block functions",
}

// TestPrePushRuleFilesHaveBlocks reads the real tree: every tracked file of the gates-selftest path rule matches a
// block row or is in noBlock, and the globs above are the ones the header of scripts/pre-push.sh states.
func TestPrePushRuleFilesHaveBlocks(t *testing.T) {
	hdr, err := os.ReadFile(filepath.Join(rootDir, "scripts", "pre-push.sh"))
	if err != nil {
		t.Fatal(err)
	}
	head := string(hdr)
	if i := strings.Index(head, "gates-selftest  "); i >= 0 {
		head = head[i:]
		if j := strings.Index(head, "windows-test    "); j >= 0 {
			head = head[:j]
		}
	} else {
		t.Fatal("no gates-selftest rule in the header of scripts/pre-push.sh")
	}
	for _, g := range prePushRuleGlobs {
		if !strings.Contains(head, g) {
			t.Errorf("glob %s is not in the gates-selftest rule of scripts/pre-push.sh", g)
		}
	}
	for p := range noBlock {
		if !slices.ContainsFunc(prePushRuleGlobs, func(g string) bool { return matchGlob(g, p) }) {
			t.Errorf("noBlock names %s, which the rule does not match", p)
		}
	}
	rows := blockRows()
	for _, p := range treePaths(t) {
		if !slices.ContainsFunc(prePushRuleGlobs, func(g string) bool { return matchGlob(g, p) }) {
			continue
		}
		if _, ok := noBlock[p]; ok {
			continue
		}
		if !slices.ContainsFunc(rows, func(g gate) bool {
			return slices.ContainsFunc(g.Paths, func(glob string) bool { return matchGlob(glob, p) })
		}) {
			t.Errorf("%s matches the gates-selftest rule and no block row, and is not in noBlock", p)
		}
	}
}

func TestSelftestPlanSelections(t *testing.T) {
	all := func() []string {
		var l []string
		for _, g := range blockRows() {
			l = append(l, g.Name)
		}
		return l
	}()
	cases := []struct {
		name, paths string
		args        []string
		want        []string // nil: every block
		stderr      string
	}{
		{"one anchor file", "internal/core/delivery/receive.go\n", nil, []string{"acl-check-removed"}, ""},
		{"full", "internal/core/delivery/receive.go\n", []string{"-full"}, nil, ""},
		{"nothing declared", "docs/x.md\n", nil, nil, "plan: no block declares a changed path: every block runs\n"},
		{"no input", "", nil, nil, "plan: no block declares a changed path: every block runs\n"},
		{"cats path", "scripts/cats-harness.sh\n", nil, []string{"cats-gates-fire"}, ""},
		{"m11 script", "scripts/m11-exit-checks.sh\n", nil, []string{"m11-deps-rule-fires"}, ""},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			code, out, errs := selftestRun(t, c.args, c.paths)
			if code != 0 || errs != c.stderr {
				t.Fatalf("exit %d, stderr %q, want %q", code, errs, c.stderr)
			}
			want := c.want
			if want == nil {
				want = all
			}
			if got := ran(out); !slices.Equal(got, want) {
				t.Fatalf("ran %v, want %v", got, want)
			}
			if n := strings.Count(out, "skip ") + len(ran(out)); n != len(all) {
				t.Fatalf("%d lines, want one per block (%d)", n, len(all))
			}
		})
	}
}

func TestSelftestPlanRejectsOneScript(t *testing.T) {
	code, _, errs := selftestRun(t, []string{"-old-script", "x"}, "a\n")
	if code != 2 || !strings.Contains(errs, "go together") {
		t.Fatalf("exit %d, stderr %q", code, errs)
	}
	code, _, _ = planRun(t, planWorld(), []string{"-gate", "check", "-old-script", "x", "-new-script", "y"}, "a\n")
	if code != 2 {
		t.Fatalf("-old-script with -gate check: exit %d", code)
	}
}

func TestParseSelftestScript(t *testing.T) {
	text := "# header\nBLOCKS=(\n\t\"a block_a covered server\"\n\t\"b block_b uncovered host\"\n)\nhelper() {\n\ttrue\n}\n# about a\nblock_a() {\n\tone\n}\nblock_b() {\n\ttwo\n}\n"
	p := parseSelftestScript(text)
	if len(p.blocks) != 2 || !strings.Contains(p.blocks["a"], "# about a") || strings.Contains(p.blocks["b"], "one") {
		t.Fatalf("blocks %q", p.blocks)
	}
	if strings.Contains(p.outside, "block_") || !strings.Contains(p.outside, "helper()") || strings.Contains(p.outside, "about a") {
		t.Fatalf("outside %q", p.outside)
	}
}

// TestPlanTaggedNativePackageSelectsPlatformCheck: a change to only the tagged test files of a taggedNative package
// plans platform-check (and vet-tagged), the step that proves its tagged test binary links no server-only package.
func TestPlanTaggedNativePackageSelectsPlatformCheck(t *testing.T) {
	for _, gate := range []string{"check", "verify"} {
		for pkg, tag := range taggedNative {
			t.Run(gate+"/"+pkg, func(t *testing.T) {
				withTables(t, planInputs(), map[string]string{pkg: tag})
				w := world{pkgs: []tpkg{
					{dir: pkg, tagOnly: true},
					{dir: "internal/other", client: true, tests: []string{"o_test.go"}},
					{dir: "internal/zsrv", server: true, tests: []string{"s_test.go"}},
				}}
				code, out, errs := planRun(t, w, []string{"-gate", gate}, pkg+"/main_test.go\n")
				if code != 0 {
					t.Fatalf("exit %d: %s%s", code, out, errs)
				}
				got := stepStates(out)
				for _, step := range []string{"platform-check", "vet-tagged"} {
					if got[step] != "run" {
						t.Errorf("%s: %s, want run\n%s", pkg, step, out)
					}
				}
			})
		}
	}
}

// TestPlanSeamInputs: api/arazzo.yaml and api/openapi.yaml, and a change to a client package, select the tests of the
// seam package internal/e2e and of internal/e2ekit (it builds the agentmesh binary and replays the spec through e2ekit).
func TestPlanSeamInputs(t *testing.T) {
	old := testInputs
	t.Cleanup(func() { testInputs = old })
	withTables(t, testInputs, realTagged())
	w := world{pkgs: []tpkg{
		{dir: "", deps: []string{"internal/cli"}, client: true},
		{dir: "internal/cli", tests: []string{"c_test.go"}},
		{dir: "internal/e2e", tests: []string{"e_test.go"}},
		{dir: "internal/e2ekit", tests: []string{"k_test.go"}},
		{dir: "internal/zsrv", server: true, tests: []string{"s_test.go"}},
	}}
	for _, in := range []string{"api/arazzo.yaml", "api/openapi.yaml"} {
		code, out, errs := planRun(t, w, []string{"-gate", "check"}, in+"\n")
		if code != 0 {
			t.Fatalf("%s: exit %d: %s%s", in, code, out, errs)
		}
		for _, pkg := range []string{"internal/e2e", "internal/e2ekit"} {
			if !strings.Contains(out, "native "+module+"/"+pkg+" inputs") {
				t.Errorf("%s did not select %s\n%s", in, pkg, out)
			}
		}
	}
}
