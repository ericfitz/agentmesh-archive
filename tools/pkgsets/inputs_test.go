package main

import (
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestScannerFindsInputs(t *testing.T) {
	hits, err := scanTestInputs(filepath.Join("testdata", "inputs"))
	if err != nil {
		t.Fatal(err)
	}
	why := map[string]string{} // "dir/file" -> reason
	for _, h := range hits {
		why[h.Dir+"/"+h.File] = h.Why
	}
	exp := map[string]string{
		"dotdot-literal/x_test.go":             `"../trust/trust.go"`,
		"exec-go/x_test.go":                    `exec.Command("go"`,
		"module-walk-without-dotdot/x_test.go": "filepath.WalkDir",
		"runtime-caller/x_test.go":             "runtime.Caller",
		"fs-walkdir/x_test.go":                 "fs.WalkDir",
		"fs-glob/x_test.go":                    "fs.Glob",
		"os-dirfs/x_test.go":                   "os.DirFS",
		"exec-commandcontext-go/x_test.go":     `exec.CommandContext("go"`,
		"exec-nonliteral/x_test.go":            "not a string literal",
		"alias-import/x_test.go":               "fp.Walk",
		"e2ekit-helper/x_test.go":              "e2ekit.LoadSpec",
		// Every flagged file of a directory is a hit, not only the first.
		"two-files-one-harmless/x_test.go": `"../x"`,
		"two-files-one-harmless/y_test.go": "filepath.WalkDir",
	}
	// Not hits: a comment, a plain program, a local variable named like a package, a clean file.
	for _, d := range []string{"dotdot-in-comment-is-ignored", "exec-literal-other-is-clean", "shadow-without-import", "clean"} {
		for k := range why {
			if strings.HasPrefix(k, d+"/") {
				t.Errorf("%s is flagged: %s", d, why[k])
			}
		}
	}
	if len(why) != len(exp) {
		t.Fatalf("hits %v", why)
	}
	for k, w := range exp {
		if !strings.Contains(why[k], w) {
			t.Fatalf("%s: reason %q lacks %q", k, why[k], w)
		}
	}
}

func TestInputGlobs(t *testing.T) {
	cases := []struct {
		glob, path string
		ok         bool
	}{
		{"api/openapi.yaml", "api/openapi.yaml", true},
		{"api/openapi.yaml", "api/openapi.yaml.bak", false},
		{"api/openapi.yaml", "x/api/openapi.yaml", false},
		{"docs/ops/**", "docs/ops/health.md", true},
		{"docs/ops/**", "docs/ops/deep/er/x.md", true},
		{"docs/ops/**", "docs/ops", false},
		{"docs/ops/**", "docs/opsy/x.md", false},
		{"docs/ops/**", "docs/x.md", false},
		{"**/*.go", "x.go", true},
		{"**/*.go", "a/b/x.go", true},
		{"**/*.go", "a/b/x.txt", false},
		{"internal/*.go", "internal/x.go", true},
		{"internal/*.go", "internal/a/x.go", false},
		{"internal/**/x.go", "internal/x.go", true},
		{"internal/**/x.go", "internal/a/b/x.go", true},
		{"internal/**/x.go", "internal/a/y.go", false},
		{"cmd/**", "cmd/agentmesh-server/main.go", true},
		{"a.b", "aXb", false},
	}
	for _, c := range cases {
		if got := matchGlob(c.glob, c.path); got != c.ok {
			t.Errorf("matchGlob(%q, %q) = %v, want %v", c.glob, c.path, got, c.ok)
		}
	}
}

// TestTestInputsDeclared reads the real tree: a package whose tests read outside their directory, walk the module or
// build binaries has a row, a row belongs to such a package, and a None row names every flagged file of its package.
func TestTestInputsDeclared(t *testing.T) {
	hits, err := scanTestInputs(rootDir)
	if err != nil {
		t.Fatal(err)
	}
	byDir := map[string][]inputHit{}
	for _, h := range hits {
		byDir[h.Dir] = append(byDir[h.Dir], h)
		row, ok := testInputs[h.Dir]
		if !ok {
			t.Errorf("package %s has no testInputs row (%s: %s)", h.Dir, h.File, h.Why)
			continue
		}
		if row.None != "" && !slices.Contains(row.Files, h.File) {
			t.Errorf("package %s: its None row does not name %s (%s): read it and add it, or give the package Paths", h.Dir, h.File, h.Why)
		}
	}
	for dir, row := range testInputs {
		if len(byDir[dir]) == 0 {
			t.Errorf("testInputs row %s belongs to a package whose tests read nothing outside it", dir)
		}
		n := 0
		if len(row.Paths) > 0 {
			n++
		}
		if row.Binaries {
			n++
		}
		if n == 0 && row.None == "" {
			t.Errorf("testInputs row %s has neither Paths, Binaries nor a None reason", dir)
		}
		if row.None != "" && n > 0 {
			t.Errorf("testInputs row %s has a None reason and an input", dir)
		}
		if row.None != "" && len(row.Files) == 0 {
			t.Errorf("testInputs row %s has a None reason and names no file", dir)
		}
		if row.None == "" && len(row.Files) > 0 {
			t.Errorf("testInputs row %s names files without a None reason", dir)
		}
		for _, f := range row.Files {
			if !slices.ContainsFunc(byDir[dir], func(h inputHit) bool { return h.File == f }) {
				t.Errorf("testInputs row %s names %s, which the scanner no longer flags", dir, f)
			}
		}
	}
}

// TestInputRowsMatchFiles: every glob of every row matches at least one file of the tree, so a typo or a moved file shows.
func TestInputRowsMatchFiles(t *testing.T) {
	var files []string
	err := filepath.WalkDir(rootDir, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() && (d.Name() == ".git" || d.Name() == ".local" || d.Name() == "logs" && p == filepath.Join(rootDir, "logs")) {
			return filepath.SkipDir
		}
		if !d.IsDir() {
			r, _ := filepath.Rel(rootDir, p)
			files = append(files, filepath.ToSlash(r))
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	for dir, row := range testInputs {
		if _, err := os.Stat(filepath.Join(rootDir, filepath.FromSlash(dir))); err != nil {
			t.Errorf("row %s: no such directory", dir)
		}
		for _, g := range row.Paths {
			if !slices.ContainsFunc(files, func(f string) bool { return matchGlob(g, f) }) {
				t.Errorf("row %s: glob %q matches no file", dir, g)
			}
		}
	}
}
