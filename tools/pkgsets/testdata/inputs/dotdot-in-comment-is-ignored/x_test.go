package sample

import "testing"

// The test once read "../trust/trust.go" and called filepath.Walk and exec.Command("go", "build").
func TestNothing(t *testing.T) {
	t.Log("a string that mentions .. in the middle is not a path")
}
