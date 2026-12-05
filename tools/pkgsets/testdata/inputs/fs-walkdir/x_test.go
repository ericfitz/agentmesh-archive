package sample

import (
	"io/fs"
	"os"
	"testing"
)

func TestWalks(t *testing.T) {
	_ = fs.WalkDir(os.DirFS("."), ".", func(string, fs.DirEntry, error) error { return nil })
}
