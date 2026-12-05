package sample

import (
	"os/exec"
	"testing"
)

func TestBuilds(t *testing.T) {
	if err := exec.Command("go", "build", "./...").Run(); err != nil {
		t.Fatal(err)
	}
}
