package client

import (
	"context"
	"fmt"

	"github.com/ericfitz/agentmesh/internal/bus"
	"github.com/ericfitz/agentmesh/internal/credential"
	"github.com/ericfitz/agentmesh/internal/gen"
	"github.com/ericfitz/agentmesh/internal/profile"
	"github.com/ericfitz/agentmesh/internal/trust"
)

// Conn is one open Bus for one resolved profile and identity.
type Conn struct {
	Bus      bus.Bus
	Resolved Resolved
	Client   *gen.ClientWithResponses
	Source   *credential.Source // agent identity
	// Human is the sign-in source of a Conn opened with Options.HumanSignIn.
	Human *credential.HumanSource

	trust trust.Store // server mode: the profile's trust directory
	close func() error
}

// RootThumbprint is the SHA-256 thumbprint of the root the profile has pinned,
// or "" for a local profile and for one with no pin.
func (c *Conn) RootThumbprint() string {
	if c == nil || c.trust.Dir == "" {
		return ""
	}
	p, ok, err := c.trust.Pinned()
	if err != nil || !ok {
		return ""
	}
	return p.Thumbprint
}

// Open resolves the profile and identity and builds the Bus. Nothing is dialed
// or exchanged until the first call. A profile of mode local is a ResolveError
// (LocalModeError): every profile is a server profile.
func Open(ctx context.Context, o Options) (*Conn, error) {
	r, err := Resolve(o)
	if err != nil {
		return nil, err
	}
	switch r.Profile.Mode {
	case profile.ModeLocal:
		return nil, LocalModeError(r.Profile.Name)
	case profile.ModeServer:
		return openServer(ctx, o, r)
	}
	return nil, resolveErr(fmt.Errorf("profile %q: unknown mode %q", r.Profile.Name, r.Profile.Mode))
}

// Close releases what Open acquired. A second call does nothing.
func (c *Conn) Close() error {
	if c == nil || c.close == nil {
		return nil
	}
	f := c.close
	c.close = nil
	return f()
}
