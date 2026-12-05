//go:build e2eimage && !windows

package e2eimage_test

import "syscall"

// pidAlive reports whether pid is a running process.
func pidAlive(pid int) bool {
	err := syscall.Kill(pid, 0)
	return err == nil || err == syscall.EPERM
}
