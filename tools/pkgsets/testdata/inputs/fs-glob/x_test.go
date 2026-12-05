package sample

import (
	"io/fs"
	"testing"
)

func TestGlobs(t *testing.T) {
	var fsys fs.FS
	_, _ = fs.Glob(fsys, "*.go")
}
