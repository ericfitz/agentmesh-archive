package sample

import (
	fp "path/filepath"
	"testing"
)

func TestWalks(t *testing.T) {
	_ = fp.Walk(".", nil)
}
