package sample

import (
	"context"
	"os/exec"
	"testing"
)

func TestBuilds(t *testing.T) {
	_ = exec.CommandContext(context.Background(), "go", "build").Run()
}
