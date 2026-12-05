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
	why := map[string]string{}
	for _, h := range hits {
		if h.File != "x_test.go" {
			t.Fatalf("hit file %q", h.File)
		}
		why[h.Dir] = h.Why
	}
	exp := map[string]string{
		"dotdot-literal":             `"../trust/trust.go"`,
		"exec-go":                    `exec.Command("go"`,
		"module-walk-without-dotdot": "filepath.WalkDir",
		"runtime-caller":             "runtime.Caller",
	}
	if len(why) != len(exp) {
		t.Fatalf("hits %v", why)
	}
	for d, w := range exp {
		if !strings.Contains(why[d], w) {
			t.Fatalf("%s: reason %q lacks %q", d, why[d], w)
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
// build binaries has a row, and a row belongs to such a package.
func TestTestInputsDeclared(t *testing.T) {
	hits, err := scanTestInputs(rootDir)
	if err != nil {
		t.Fatal(err)
	}
	have := map[string]bool{}
	for _, h := range hits {
		have[h.Dir] = true
		if _, ok := testInputs[h.Dir]; !ok {
			t.Errorf("package %s has no testInputs row (%s: %s)", h.Dir, h.File, h.Why)
		}
	}
	for dir, row := range testInputs {
		if !have[dir] {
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
