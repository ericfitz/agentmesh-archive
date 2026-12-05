package sample

import (
	"os"
	"testing"
)

func TestDirFS(t *testing.T) {
	_ = os.DirFS("x")
}
