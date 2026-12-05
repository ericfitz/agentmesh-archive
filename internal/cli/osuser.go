package cli

import (
	"os/user"

	"github.com/ericfitz/agentmesh/internal/osuser"
)

// currentUser is user.Current; tests replace it.
var currentUser = user.Current

// osUserName is the OS login name, the human's identity that Decision 16's
// guard keeps an agent from using, and the base of the `<user>-home` identity
// of `agentmesh config`.
func osUserName() string { return osuser.NameFrom(currentUser) }
