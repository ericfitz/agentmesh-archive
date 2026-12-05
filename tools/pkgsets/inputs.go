package main

import (
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
)

// inputs says what a package's tests read outside the package directory, which the import graph does not show
// (plan 3 ruling 33). Paths are globs relative to the module root (`**` crosses directories); Binaries means the tests
// build or run the module's binaries, so a change to any package a binary links affects them; None is the reason a
// package has a row and no input (its tests only use `..` or a walk on a directory of their own).
type inputs struct {
	Paths    []string
	Binaries bool
	None     string
}

// testInputs is keyed by module-relative package directory ("." for the root). TestTestInputsDeclared holds it to the
// scanner's hits; each row was written from the test files it names.
var testInputs = map[string]inputs{
	// main_test.go: TestNoUnboundedLogsRemain and TestNoRetiredServerCommandText walk internal and cmd (non-test Go
	// files); pty_unix_test.go builds the package's own binary.
	".": {Paths: []string{"internal/**/*.go", "cmd/**/*.go"}},
	// repo_test.go loads api/arazzo.yaml, whose one source description is api/openapi.yaml (document.go loadSource).
	"internal/arazzotest": {Paths: []string{"api/arazzo.yaml", "api/openapi.yaml"}},
	// readers_test.go parses the non-test files of nine sibling packages (os.ReadDir on "../<pkg>").
	"internal/atomicfile": {Paths: []string{
		"internal/profile/*.go", "internal/repoconfig/*.go", "internal/auth/keys/*.go", "internal/credential/*.go",
		"internal/pki/rootca/*.go", "internal/sessionstate/*.go", "internal/trust/*.go", "internal/cli/*.go", "internal/deploy/*.go"}},
	// hooklog_test.go globs, install_test.go and uninstall_test.go walk, and uninstall_test.go:427 names ".." as a
	// path to refuse: all inside temporary directories of the test.
	"internal/cli": {None: "globs and walks its own temporary directories; uses \"..\" only as a path argument to refuse"},
	// conn_test.go globs and trust_test.go walks a temporary directory.
	"internal/client": {None: "globs and walks its own temporary directories"},
	// restore_test.go globs the trust fixture's temporary directory (testdata is its own).
	"internal/conformance/bus": {None: "globs its own temporary fixture directory"},
	// ratelimited_sites_test.go (runtime.Caller, then a walk of internal and cmd).
	"internal/core": {Paths: []string{"internal/**/*.go", "cmd/**/*.go"}},
	// sites_test.go walks internal and, for TestStoretestHasNoNonTestImporter, the whole module.
	"internal/core/access": {Paths: []string{"**/*.go"}},
	// putkey_callers_test.go walks the module root.
	"internal/core/identities": {Paths: []string{"**/*.go"}},
	// source_test.go and store_test.go use ".." as an invalid credential name.
	"internal/credential": {None: "uses \"..\" only as an invalid name to refuse"},
	// render_test.go reads ../../deploy/docker-compose.yml; e2e_real_test.go (tag deploye2e) builds the root binary
	// and runs the server image the Makefile builds; up_test.go and fakedocker_test.go walk temporary directories.
	"internal/deploy": {Paths: []string{"deploy/docker-compose.yml"}, Binaries: true},
	// diaglog_test.go: "../x" is an invalid Kind to refuse.
	"internal/diaglog": {None: "uses \"../x\" only as an invalid name to refuse"},
	// e2e_test.go runs go build for the four binaries; workflows_test.go loads api/arazzo.yaml and, through its source
	// description, api/openapi.yaml; mcponly_test.go walks a temporary directory.
	"internal/e2e": {Paths: []string{"api/arazzo.yaml", "api/openapi.yaml"}, Binaries: true},
	// spec_enum_test.go reads ../../api/openapi.yaml.
	"internal/gen": {Paths: []string{"api/openapi.yaml"}},
	// hashivault_test.go: ".." is an invalid mount name to refuse.
	"internal/keyprovider/hashivault": {None: "uses \"..\" only as an invalid mount name to refuse"},
	// schema_enums_test.go reads api/openapi.yaml through runtime.Caller; coverage_test.go globs its own directory.
	"internal/mcpserver": {Paths: []string{"api/openapi.yaml"}},
	// names_test.go: ".." is an invalid name to refuse.
	"internal/names": {None: "uses \"..\" only as an invalid name to refuse"},
	// config_test.go and select_test.go: ".." and "../x" are invalid profile names and identities to refuse.
	"internal/profile": {None: "uses \"..\" only as invalid names to refuse"},
	// spec_example_test.go reads ../../api/openapi.yaml.
	"internal/provenance": {Paths: []string{"api/openapi.yaml"}},
	// repoconfig_test.go: ".." is an invalid profile name to refuse.
	"internal/repoconfig": {None: "uses \"..\" only as an invalid profile name to refuse"},
	// routes_test.go globs *.go in "cmd" (internal/server/cmd) and "../client/localmode"; wire_roundtrip_test.go globs
	// ../gen/*.go; spec_bounds_test.go reads ../conformance/bus/testdata/core_bound_rows.txt.
	"internal/server": {Paths: []string{
		"internal/server/cmd/*.go", "internal/client/localmode/*.go", "internal/gen/*.go",
		"internal/conformance/bus/testdata/core_bound_rows.txt"}},
	// docs_test.go reads docs/ops/*.md (opsDir) and deploy/docker-compose.yml and deploy/config.example.json (deployDir).
	"internal/server/config": {Paths: []string{"docs/ops/*.md", "deploy/docker-compose.yml", "deploy/config.example.json"}},
	// delivery_test.go and state_test.go: "../x" is an invalid session ID to refuse.
	"internal/sessionstate": {None: "uses \"../x\" only as an invalid session ID to refuse"},
	// doc_test.go reads ../slackapi.go.
	"internal/slackapi/slackgo": {Paths: []string{"internal/slackapi/slackapi.go"}},
	// testkit_test.go runs `go list ./...` at the module root (and in a fixture module of its own).
	"internal/testkit": {Paths: []string{"**/*.go"}},
	// trusttest_test.go: HasPrefix(rel, "..") checks the fixture's files lie inside its temporary directory.
	"internal/trusttest": {None: "uses \"..\" only to check its files lie inside its temporary directory"},
	// version_test.go reads ../../api/openapi.yaml.
	"internal/version": {Paths: []string{"api/openapi.yaml"}},
	// committed_rules_test.go reads api/cats-false-positives.yaml; normalize_test.go reads api/openapi.yaml.
	"tools/catscheck": {Paths: []string{"api/cats-false-positives.yaml", "api/openapi.yaml"}},
	// inputs_test.go walks the module and runs the scanner on it; sets_test.go runs the real `go list` over every
	// package and reads scripts/m11-exit-checks.sh and scripts/pre-push.sh.
	"tools/pkgsets": {Paths: []string{"**/*.go", "go.mod", "scripts/m11-exit-checks.sh", "scripts/pre-push.sh"}},
}

// inputHit is the first reason a directory's test files read outside it.
type inputHit struct{ Dir, File, Why string }

// scanTestInputs walks root and reports, per directory, the first `_test.go` file (in walk order) that has a string
// literal equal to `..` or starting with `../`, a call of filepath.WalkDir, filepath.Walk, filepath.Glob or
// runtime.Caller, or exec.Command("go", ...). Comments are ignored. It skips hidden and underscore directories and
// testdata below root.
func scanTestInputs(root string) ([]inputHit, error) {
	var hits []inputHit
	seen := map[string]bool{}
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
		if seen[dir] {
			return nil
		}
		why, err := inputReason(p)
		if err != nil {
			return err
		}
		if why != "" {
			seen[dir] = true
			hits = append(hits, inputHit{Dir: dir, File: d.Name(), Why: why})
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	sort.Slice(hits, func(i, j int) bool { return hits[i].Dir < hits[j].Dir })
	return hits, nil
}

// inputReason parses one file and returns why it reads outside its package, or "".
func inputReason(path string) (string, error) {
	f, err := parser.ParseFile(token.NewFileSet(), path, nil, parser.SkipObjectResolution)
	if err != nil {
		return "", fmt.Errorf("pkgsets: %v", err)
	}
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
			pkg, ok := sel.X.(*ast.Ident)
			if !ok {
				return true
			}
			switch name := pkg.Name + "." + sel.Sel.Name; name {
			case "filepath.WalkDir", "filepath.Walk", "filepath.Glob", "runtime.Caller":
				why = "call of " + name
			case "exec.Command":
				if len(x.Args) > 0 {
					if lit, ok := x.Args[0].(*ast.BasicLit); ok && lit.Kind == token.STRING && lit.Value == `"go"` {
						why = `call of exec.Command("go", ...)`
					}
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
