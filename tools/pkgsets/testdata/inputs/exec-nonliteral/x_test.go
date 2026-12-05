package sample

import (
	"os/exec"
	"testing"
)

func TestRuns(t *testing.T) {
	bin := "tool"
	_ = exec.Command(bin, "x").Run()
}
