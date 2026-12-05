package sample

import (
	"os"
	"testing"
)

func TestReadsSibling(t *testing.T) {
	if _, err := os.ReadFile("../trust/trust.go"); err != nil {
		t.Fatal(err)
	}
}
