//go:build e2eimage && windows

package e2eimage_test

import "os"

// pidAlive reports whether pid is a running process: on Windows os.FindProcess opens the process and fails when none
// exists.
func pidAlive(pid int) bool {
	p, err := os.FindProcess(pid)
	if err != nil {
		return false
	}
	_ = p.Release()
	return true
}
