package main

import (
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
)

// inputs says what a package's tests read outside the package directory, which the import graph does not show
// (plan 3 ruling 33). Paths are globs relative to the module root (`**` crosses directories); Binaries means the tests
// build or run the module's binaries, so a change to any package a binary links affects them; None is the reason a
// package has a row and no input (its tests only use `..` or a walk on a directory of their own); Files then names
// every test file the scanner flags in the package, so a new flagged file fails TestTestInputsDeclared until someone
// reads it and decides.
type inputs struct {
	Paths    []string
	Binaries bool
	None     string
	Files    []string
}

// testInputs is keyed by module-relative package directory ("." for the root). TestTestInputsDeclared holds it to the
// scanner's hits; each row was written from the test files it names.
var testInputs = map[string]inputs{
	// main_test.go: TestNoUnboundedLogsRemain and TestNoRetiredServerCommandText walk internal and cmd (non-test Go
	// files); pty_unix_test.go builds the package's own binary.
	".": {Paths: []string{"internal/**/*.go", "cmd/**/*.go"}},
	// main_test.go:100 re-executes the test binary itself (os.Args[0]) as a signal helper.
	"cmd/agentmesh-server": {None: "re-executes its own test binary as a helper process", Files: []string{"main_test.go"}},
	// helper_test.go:24 re-executes the test binary itself (os.Args[0]) as a sleeping child.
	"internal/procs": {None: "re-executes its own test binary as a helper process", Files: []string{"helper_test.go"}},
	// replaced_test.go:79 re-executes the test binary itself (os.Args[0]) as a helper process.
	"internal/server/cmd": {None: "re-executes its own test binary as a helper process", Files: []string{"replaced_test.go"}},
	// repo_test.go loads api/arazzo.yaml, whose one source description is api/openapi.yaml (document.go loadSource).
	"internal/arazzotest": {Paths: []string{"api/arazzo.yaml", "api/openapi.yaml"}},
	// readers_test.go parses the non-test files of nine sibling packages (os.ReadDir on "../<pkg>").
	"internal/atomicfile": {Paths: []string{
		"internal/profile/*.go", "internal/repoconfig/*.go", "internal/auth/keys/*.go", "internal/credential/*.go",
		"internal/pki/rootca/*.go", "internal/sessionstate/*.go", "internal/trust/*.go", "internal/cli/*.go", "internal/deploy/*.go"}},
	// hooklog_test.go globs, install_test.go and uninstall_test.go walk, and uninstall_test.go:427 names ".." as a
	// path to refuse: all inside temporary directories of the test.
	"internal/cli": {None: "globs and walks its own temporary directories; uses \"..\" only as a path argument to refuse", Files: []string{"hooklog_test.go", "install_test.go", "uninstall_test.go", "watch_test.go"}},
	// conn_test.go globs and trust_test.go walks a temporary directory.
	"internal/client": {None: "globs and walks its own temporary directories", Files: []string{"conn_test.go", "trust_test.go"}},
	// restore_test.go globs the trust fixture's temporary directory (testdata is its own).
	"internal/conformance/bus": {None: "globs its own temporary fixture directory", Files: []string{"restore_test.go"}},
	// ratelimited_sites_test.go (runtime.Caller, then a walk of internal and cmd).
	"internal/core": {Paths: []string{"internal/**/*.go", "cmd/**/*.go"}},
	// sites_test.go walks internal and, for TestStoretestHasNoNonTestImporter, the whole module.
	"internal/core/access": {Paths: []string{"**/*.go"}},
	// putkey_callers_test.go walks the module root.
	"internal/core/identities": {Paths: []string{"**/*.go"}},
	// source_test.go and store_test.go use ".." as an invalid credential name.
	"internal/credential": {None: "uses \"..\" only as an invalid name to refuse", Files: []string{"source_test.go", "store_test.go"}},
	// render_test.go reads ../../deploy/docker-compose.yml; e2e_real_test.go (tag deploye2e) builds the root binary
	// and runs the server image the Makefile builds; up_test.go and fakedocker_test.go walk temporary directories.
	"internal/deploy": {Paths: []string{"deploy/docker-compose.yml"}, Binaries: true},
	// diaglog_test.go: "../x" is an invalid Kind to refuse.
	"internal/diaglog": {None: "uses \"../x\" only as an invalid name to refuse", Files: []string{"diaglog_test.go"}},
	// main_test.go runs go build for the three client binaries (tag e2eimage) and fixture_test.go loads
	// api/openapi.yaml through e2ekit; workflows_test.go runs the workflows of api/arazzo.yaml.
	"internal/e2eimage": {Paths: []string{"api/arazzo.yaml", "api/openapi.yaml"}, Binaries: true},
	// The seam package: e2e_test.go runs go build for the agentmesh binary (and the in-process Slack server's journeys use
	// it), and workflows_test.go, zz_examples_test.go and spec_test.go replay api/arazzo.yaml and api/openapi.yaml
	// through e2ekit.
	"internal/e2e": {Paths: []string{"api/arazzo.yaml", "api/openapi.yaml"}, Binaries: true},
	// e2ekit's TestExampleRowsCoverage and TestWorkflowsCoverage diff its tables against both files (LoadSpec, arazzotest).
	"internal/e2ekit": {Paths: []string{"api/arazzo.yaml", "api/openapi.yaml"}},
	// spec_enum_test.go reads ../../api/openapi.yaml.
	"internal/gen": {Paths: []string{"api/openapi.yaml"}},
	// hashivault_test.go: ".." is an invalid mount name to refuse.
	"internal/keyprovider/hashivault": {None: "uses \"..\" only as an invalid mount name to refuse", Files: []string{"hashivault_test.go"}},
	// schema_enums_test.go reads api/openapi.yaml through runtime.Caller; coverage_test.go globs its own directory.
	"internal/mcpserver": {Paths: []string{"api/openapi.yaml"}},
	// names_test.go: ".." is an invalid name to refuse.
	"internal/names": {None: "uses \"..\" only as an invalid name to refuse", Files: []string{"names_test.go"}},
	// config_test.go and select_test.go: ".." and "../x" are invalid profile names and identities to refuse.
	"internal/profile": {None: "uses \"..\" only as invalid names to refuse", Files: []string{"config_test.go", "select_test.go"}},
	// spec_example_test.go reads ../../api/openapi.yaml.
	"internal/provenance": {Paths: []string{"api/openapi.yaml"}},
	// repoconfig_test.go: ".." is an invalid profile name to refuse.
	"internal/repoconfig": {None: "uses \"..\" only as an invalid profile name to refuse", Files: []string{"repoconfig_test.go"}},
	// routes_test.go globs *.go in "cmd" (internal/server/cmd); wire_roundtrip_test.go globs
	// ../gen/*.go; spec_bounds_test.go reads ../conformance/bus/testdata/core_bound_rows.txt.
	"internal/server": {Paths: []string{
		"internal/server/cmd/*.go", "internal/gen/*.go",
		"internal/conformance/bus/testdata/core_bound_rows.txt"}},
	// docs_test.go reads docs/ops/*.md (opsDir) and deploy/docker-compose.yml and deploy/config.example.json (deployDir).
	"internal/server/config": {Paths: []string{"docs/ops/*.md", "deploy/docker-compose.yml", "deploy/config.example.json"}},
	// delivery_test.go and state_test.go: "../x" is an invalid session ID to refuse.
	"internal/sessionstate": {None: "uses \"../x\" only as an invalid session ID to refuse", Files: []string{"delivery_test.go", "state_test.go"}},
	// doc_test.go reads ../slackapi.go.
	"internal/slackapi/slackgo": {Paths: []string{"internal/slackapi/slackapi.go"}},
	// testkit_test.go runs `go list ./...` at the module root (and in a fixture module of its own).
	"internal/testkit": {Paths: []string{"**/*.go"}},
	// trusttest_test.go: HasPrefix(rel, "..") checks the fixture's files lie inside its temporary directory.
	"internal/trusttest": {None: "uses \"..\" only to check its files lie inside its temporary directory", Files: []string{"trusttest_test.go"}},
	// version_test.go reads ../../api/openapi.yaml.
	"internal/version": {Paths: []string{"api/openapi.yaml"}},
	// committed_rules_test.go reads api/cats-false-positives.yaml; normalize_test.go reads api/openapi.yaml.
	"tools/catscheck": {Paths: []string{"api/cats-false-positives.yaml", "api/openapi.yaml"}},
	// inputs_test.go walks the module and runs the scanner on it; sets_test.go runs the real `go list` over every
	// package and reads scripts/m11-exit-checks.sh and scripts/pre-push.sh; plan_test.go reads the Makefile and
	// checks that the scripts the table runs exist. (TestRowsCoverTrackedPaths also reads the whole tree, which is
	// not declared: the gate asks that question of every change, and `**` would select the package on a docs change.)
	"tools/pkgsets": {Paths: []string{"**/*.go", "go.mod", "Makefile", "scripts/*.sh"}},
}

// inputHit is the first reason one test file reads outside its directory.
type inputHit struct{ Dir, File, Why string }

// scanTestInputs walks root and reports every `_test.go` file (one hit each, sorted by directory and file) that has a
// string literal equal to `..` or starting with `../`, a call of filepath.WalkDir, filepath.Walk, filepath.Glob,
// fs.WalkDir, fs.Glob, os.DirFS or runtime.Caller, or a call of exec.Command or exec.CommandContext whose program is
// "go" or not a string literal, or a call of e2ekit.BuildBinaries, e2ekit.LoadSpec or arazzotest.Load. Packages are found through the file's import specs, so an alias counts and a local
// variable of the same name does not. Comments are ignored. It skips hidden and underscore directories and testdata
// below root.
func scanTestInputs(root string) ([]inputHit, error) {
	var hits []inputHit
	err := filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			n := d.Name()
			if p != root && (strings.HasPrefix(n, ".") || strings.HasPrefix(n, "_") || n == "testdata" || n == "node_modules") {
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(d.Name(), "_test.go") {
			return nil
		}
		dirAbs := filepath.Dir(p)
		r, err := filepath.Rel(root, dirAbs)
		if err != nil {
			return err
		}
		dir := filepath.ToSlash(r)
		why, err := inputReason(p)
		if err != nil {
			return err
		}
		if why != "" {
			hits = append(hits, inputHit{Dir: dir, File: d.Name(), Why: why})
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	sort.Slice(hits, func(i, j int) bool {
		if hits[i].Dir != hits[j].Dir {
			return hits[i].Dir < hits[j].Dir
		}
		return hits[i].File < hits[j].File
	})
	return hits, nil
}

// importNames maps each local package name of the file's imports to its import path (blank and dot imports skipped).
func importNames(f *ast.File) map[string]string {
	m := map[string]string{}
	for _, spec := range f.Imports {
		p, err := strconv.Unquote(spec.Path.Value)
		if err != nil {
			continue
		}
		name := path.Base(p)
		if spec.Name != nil {
			name = spec.Name.Name
		}
		if name != "_" && name != "." {
			m[name] = p
		}
	}
	return m
}

// inputCalls maps an import path to the functions of it that read outside the package directory.
var inputCalls = map[string][]string{
	"path/filepath": {"WalkDir", "Walk", "Glob"},
	"io/fs":         {"WalkDir", "Glob"},
	"os":            {"DirFS"},
	"runtime":       {"Caller"},
	// The seam helpers read api/*.yaml and build the client binaries on behalf of the test files that call them.
	module + "/internal/e2ekit":     {"BuildBinaries", "LoadSpec"},
	module + "/internal/arazzotest": {"Load"},
}

// inputReason parses one file and returns why it reads outside its package, or "".
func inputReason(file string) (string, error) {
	f, err := parser.ParseFile(token.NewFileSet(), file, nil, parser.SkipObjectResolution)
	if err != nil {
		return "", fmt.Errorf("pkgsets: %v", err)
	}
	imports := importNames(f)
	var why string
	ast.Inspect(f, func(n ast.Node) bool {
		if why != "" {
			return false
		}
		switch x := n.(type) {
		case *ast.BasicLit:
			if x.Kind == token.STRING {
				if s, err := strconv.Unquote(x.Value); err == nil && (s == ".." || strings.HasPrefix(s, "../")) {
					why = "string literal " + x.Value
				}
			}
		case *ast.CallExpr:
			sel, ok := x.Fun.(*ast.SelectorExpr)
			if !ok {
				return true
			}
			id, ok := sel.X.(*ast.Ident)
			if !ok {
				return true
			}
			pkg, ok := imports[id.Name]
			if !ok {
				return true
			}
			fn := sel.Sel.Name
			if slices.Contains(inputCalls[pkg], fn) {
				why = "call of " + id.Name + "." + fn
				return true
			}
			if pkg == "os/exec" && (fn == "Command" || fn == "CommandContext") {
				i := 0
				if fn == "CommandContext" {
					i = 1
				}
				if len(x.Args) <= i {
					return true
				}
				lit, isLit := x.Args[i].(*ast.BasicLit)
				switch {
				case !isLit || lit.Kind != token.STRING:
					why = "call of exec." + fn + " with a program that is not a string literal"
				case lit.Value == `"go"` || lit.Value == "`go`":
					why = "call of exec." + fn + `("go", ...)`
				}
			}
		}
		return true
	})
	return why, nil
}

// globRegexp compiles a glob: `**` crosses directories (`**/` is zero or more directories, a trailing `/**` is
// anything below), `*` and `?` stay inside one path segment.
func globRegexp(glob string) *regexp.Regexp {
	var b strings.Builder
	b.WriteString("^")
	for i := 0; i < len(glob); {
		switch {
		case strings.HasPrefix(glob[i:], "**/"):
			b.WriteString("(?:.*/)?")
			i += 3
		case glob[i:] == "/**":
			b.WriteString("/.+")
			i += 3
		case strings.HasPrefix(glob[i:], "**"):
			b.WriteString(".*")
			i += 2
		case glob[i] == '*':
			b.WriteString("[^/]*")
			i++
		case glob[i] == '?':
			b.WriteString("[^/]")
			i++
		default:
			b.WriteString(regexp.QuoteMeta(glob[i : i+1]))
			i++
		}
	}
	b.WriteString("$")
	return regexp.MustCompile(b.String())
}

// matchGlob reports whether the slash-separated path matches the glob.
func matchGlob(glob, path string) bool { return globRegexp(glob).MatchString(path) }
