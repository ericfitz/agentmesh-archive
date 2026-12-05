package sample

import (
	"io/fs"
	"path/filepath"
	"testing"
)

func TestWalk(t *testing.T) {
	_ = filepath.WalkDir(".", func(string, fs.DirEntry, error) error { return nil })
}
