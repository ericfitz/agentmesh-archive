package mcpserver

import "github.com/ericfitz/agentmesh/internal/client"

// SetTestConn installs f as the seam getConn applies to every Conn it opens
// and returns the function that restores the previous one. Tests of the
// result rendering use it to put a stub Bus in front of the opened one.
func SetTestConn(f func(*client.Conn)) (restore func()) {
	prev := testConn
	testConn = f
	return func() { testConn = prev }
}
