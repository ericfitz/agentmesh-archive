package main

import (
	"fmt"
	"path"
	"sort"
	"strings"
)

// taggedTests names, per package directory, the build tags its tests (or files) need; a file that builds only with
// them still has a package. scripts/vet-tagged.sh (plan 3 Task 2.3) reads the same table.
var taggedTests = map[string]string{
	"internal/deploy":     "deploye2e",
	"internal/e2eimage":   "e2eimage",
	"internal/server/cmd": serverTags,
}

// suitePrefix is the directory of the conformance suites, which only the push tier runs.
const suitePrefix = "internal/conformance/"

// relDir is the module-relative directory of an import path ("." for the root).
func relDir(importPath string) string {
	if r := rel(importPath); r != "" {
		return r
	}
	return "."
}

func importOf(dir string) string {
	if dir == "." {
		return module
	}
	return module + "/" + dir
}

// pkgFiles is, per module package of one `go list ./...`, the set of its test files (internal and external).
type pkgFiles map[string]string

// listPackages runs `go list ./...` for goos, with tags when not empty, and returns import path -> test files.
func listPackages(ls lister, goos, tags string) (pkgFiles, error) {
	args := []string{"list"}
	if tags != "" {
		args = append(args, "-tags", tags)
	}
	args = append(args, "-f", `{{.ImportPath}}`+"\t"+`{{join .TestGoFiles ";"}}`+"\t"+`{{join .XTestGoFiles ";"}}`, "./...")
	out, err := ls(goos, args...)
	if err != nil {
		return nil, err
	}
	res := pkgFiles{}
	for _, l := range strings.Split(string(out), "\n") {
		l = strings.TrimRight(l, "\r")
		if strings.TrimSpace(l) == "" {
			continue
		}
		f := strings.Split(l, "\t")
		p := stripVariant(f[0])
		if !inModule(p) {
			continue
		}
		var files []string
		for _, col := range f[1:] {
			for _, n := range strings.Split(col, ";") {
				if n != "" {
					files = append(files, n)
				}
			}
		}
		sort.Strings(files)
		res[p] = strings.Join(files, ";")
	}
	return res, nil
}

func allTags() string {
	seen := map[string]bool{}
	for _, t := range taggedTests {
		for _, x := range strings.Split(t, ",") {
			seen[x] = true
		}
	}
	return strings.Join(sortedKeys(seen), ",")
}

func cleanPaths(in []string) []string {
	var out []string
	for _, p := range in {
		p = strings.TrimSpace(strings.ReplaceAll(p, "\\", "/"))
		if p == "" {
			continue
		}
		out = append(out, path.Clean(p))
	}
	return out
}

// ownerOf returns the package directory the path belongs to by rule 2, or "" for none.
func ownerOf(p string, dirs map[string]bool) string {
	d := path.Dir(p)
	for d != "." && d != "/" {
		if dirs[d] {
			return d
		}
		d = path.Dir(d)
	}
	if strings.HasSuffix(p, ".go") && path.Dir(p) == "." && dirs["."] {
		return "."
	}
	return ""
}

// affected is affectedSet without the package directories.
func affected(ls lister, host string, paths []string) ([]string, error) {
	out, _, err := affectedSet(ls, host, paths)
	return out, err
}

// affectedSet maps changed repository paths to `<list> <import path> <how>` lines, sorted (see Task 2.1 of plan 3),
// and returns the module-relative directories of every package (with or without the tags of taggedTests, for Linux
// and the host), which plan uses to tell a path that selects a package from one that does not.
func affectedSet(ls lister, host string, paths []string) ([]string, map[string]bool, error) {
	paths = cleanPaths(paths)
	systems := []string{"linux"}
	if host != "linux" {
		systems = append(systems, host)
	}
	// The packages that exist, with or without the tags of taggedTests, for Linux or the host.
	dirs := map[string]bool{}
	testFiles := map[string]pkgFiles{} // goos -> the untagged listing
	for _, g := range systems {
		plain, err := listPackages(ls, g, "")
		if err != nil {
			return nil, nil, err
		}
		testFiles[g] = plain
		tagged, err := listPackages(ls, g, allTags())
		if err != nil {
			return nil, nil, err
		}
		for _, m := range []pkgFiles{plain, tagged} {
			for p := range m {
				dirs[relDir(p)] = true
			}
		}
	}
	only, err := serverOnly(ls)
	if err != nil {
		return nil, nil, err
	}
	onlySet := setOf(only)
	links := map[string]map[string][]string{}
	for _, g := range systems {
		if links[g], err = linkSets(ls, g); err != nil {
			return nil, nil, err
		}
	}
	nat, err := nativeOf(links[host], only, host)
	if err != nil {
		return nil, nil, err
	}
	natSet := setOf(nat)

	// Rules 1 and 2: the packages the paths select directly.
	direct := map[string]bool{}
	for _, p := range paths {
		if p == "go.mod" || p == "go.sum" {
			for d := range dirs {
				direct[importOf(d)] = true
			}
			continue
		}
		if d := ownerOf(p, dirs); d != "" {
			direct[importOf(d)] = true
		}
	}
	// code: the direct packages and everyone whose own or test dependencies include one.
	code := map[string]bool{}
	for p := range direct {
		code[p] = true
	}
	for _, g := range systems {
		for p, l := range links[g] {
			for _, d := range l {
				if direct[d] {
					code[p] = true
					break
				}
			}
		}
	}
	// inputs: rules 3 and 4.
	in := map[string]bool{}
	var linkedByBinary map[string]bool
	rows := sortedKeysIn(testInputs)
	for _, dir := range rows {
		row := testInputs[dir]
		pkg := importOf(dir)
		if !dirs[dir] || code[pkg] {
			continue
		}
		for _, g := range row.Paths {
			for _, p := range paths {
				if matchGlob(g, p) {
					in[pkg] = true
				}
			}
		}
		if row.Binaries && len(direct) > 0 {
			if linkedByBinary == nil {
				if linkedByBinary, err = binaryLinked(ls, systems); err != nil {
					return nil, nil, err
				}
			}
			for p := range direct {
				if linkedByBinary[p] {
					in[pkg] = true
				}
			}
		}
	}

	var out []string
	emit := func(pkg, how string) {
		d := relDir(pkg)
		if strings.HasPrefix(d, suitePrefix) {
			out = append(out, fmt.Sprintf("suite %s %s", pkg, how))
			return
		}
		// linux: the package is server-only, its Linux test files differ from the host's, or it is not native on the
		// host (its tests link server-only code on every system, as internal/e2e's do): only the container runs it.
		// tagged: every file of the package builds only with a tag of taggedTests (the image suite), so no plain
		// go vet, golangci-lint or go test can name it; make vet-tagged compiles it with its tag.
		if _, plain := testFiles["linux"][pkg]; !plain {
			if _, plain = testFiles[host][pkg]; !plain {
				out = append(out, fmt.Sprintf("tagged %s %s", pkg, how))
				return
			}
		}
		differs := testFiles["linux"][pkg] != testFiles[host][pkg]
		if onlySet[pkg] || differs || !natSet[pkg] {
			out = append(out, fmt.Sprintf("linux %s %s", pkg, how))
		}
		if natSet[pkg] {
			out = append(out, fmt.Sprintf("native %s %s", pkg, how))
		}
	}
	for p := range code {
		emit(p, "code")
	}
	for p := range in {
		if !code[p] {
			emit(p, "inputs")
		}
	}
	sort.Strings(out)
	return out, dirs, nil
}

func sortedKeysIn(m map[string]inputs) []string {
	s := make([]string, 0, len(m))
	for k := range m {
		s = append(s, k)
	}
	sort.Strings(s)
	return s
}

// binaryLinked is the module packages one of the four binaries links.
func binaryLinked(ls lister, systems []string) (map[string]bool, error) {
	res, err := listModule(ls, "linux", "list", "-deps", "-tags", serverTags, "-f", "{{.ImportPath}}", serverBinary)
	if err != nil {
		return nil, err
	}
	for _, g := range systems {
		cl, err := clientDeps(ls, g)
		if err != nil {
			return nil, err
		}
		for p := range cl {
			res[p] = true
		}
	}
	return res, nil
}

// goInputs lists the paths the affected set must always select something for: a .go file, go.mod or go.sum.
func goInputs(paths []string) []string {
	var out []string
	for _, p := range cleanPaths(paths) {
		if strings.HasSuffix(p, ".go") || p == "go.mod" || p == "go.sum" {
			out = append(out, p)
		}
	}
	return out
}
