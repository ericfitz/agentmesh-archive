package sample

import (
	"io/fs"
	"path/filepath"
	"testing"
)

func TestWalks(t *testing.T) {
	_ = filepath.WalkDir(".", func(string, fs.DirEntry, error) error { return nil })
}
