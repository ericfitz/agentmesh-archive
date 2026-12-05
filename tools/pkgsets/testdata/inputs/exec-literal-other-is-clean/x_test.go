package sample

import (
	"os/exec"
	"testing"
)

func TestRuns(t *testing.T) {
	_ = exec.Command("docker", "ps").Run()
}
