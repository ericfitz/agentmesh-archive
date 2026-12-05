// Package client is the connect layer: it resolves the profile and the
// identity (Decisions 21, 71) and builds one bus.Bus for them. Every profile
// is a server profile (ADR 0030): it dials the server with a bearer minted from
// the identity's credential, and the caller holds a bus.Bus whose remote
// implementation is the one the wire tests exercise. The built-in default is
// the server agentmesh-deploy up starts on this machine. The package links no
// core, server or Store package; a profile of mode local is refused
// (LocalModeError).
//
// Every function that reads the environment takes it from Options.Environ.
package client
