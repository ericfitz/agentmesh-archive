package mcpserver_test

import (
	"github.com/ericfitz/agentmesh/internal/client"
	"github.com/ericfitz/agentmesh/internal/client/localmode"
	"github.com/ericfitz/agentmesh/internal/core"
	"github.com/ericfitz/agentmesh/internal/mcpserver"
)

// The helpers of the tests that stay on local mode (ADR 0030 plan 3 ruling 4;
// Task 17 deletes them with local mode): the tests that wrap the local Bus in
// a stub, which a server profile has no seam for, and the tests of a
// behavior only local mode has.

// pinned is core.Defaults with the wake merge window off, so a wake does not
// wait two seconds for more messages.
func pinned() *core.Config {
	c := core.Defaults()
	c.WatchMergeSeconds = 0
	return &c
}

// localOpener opens a local profile over a SQLite file in the data dir.
func localOpener() client.LocalOpener {
	return localmode.Opener(localmode.Options{Config: pinned()})
}

// withLocal gives the server's client the local opener.
func withLocal(o *mcpserver.Options) { o.Client.Local = localOpener() }
