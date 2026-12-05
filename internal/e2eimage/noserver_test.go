//go:build e2eimage

package e2eimage_test

import (
	"strings"
	"testing"
)

// TestClientHasNoServerCommand: the client binary no longer carries `server`
// (ADR 0030 Decision 6); the server is the agentmesh-server binary, here the
// one in the image.
func TestClientHasNoServerCommand(t *testing.T) {
	r := run(fx.homeA, "server", "-listen", "127.0.0.1:0")
	if r.Code != 2 || !strings.Contains(r.Stderr, `unknown command "server"`) {
		t.Fatalf("exit %d, stdout %q, stderr %q", r.Code, r.Stdout, r.Stderr)
	}
}

// TestClientHasNoCACommand: the root CA tool is agentmesh-deploy's, not the
// client's (ADR 0030 Decision 7).
func TestClientHasNoCACommand(t *testing.T) {
	r := run(fx.homeA, "ca", "init", "-dir", t.TempDir())
	if r.Code != 2 || !strings.Contains(r.Stderr, `unknown command "ca"`) {
		t.Fatalf("ca init: exit %d, stdout %q, stderr %q", r.Code, r.Stdout, r.Stderr)
	}
}

// TestBridgesUnavailableWithoutSlack is the control of internal/e2e's
// TestSlackBridgeFixture: the image has no Slack token files, so a bridges
// call is the not retryable unavailable.
func TestBridgesUnavailableWithoutSlack(t *testing.T) {
	r := run(fx.homeA, "bridges", "list", "-profile", "lab", "-identity", "pat")
	if r.Code != 1 || !strings.Contains(r.Stderr, "agentmesh: unavailable:") || !strings.Contains(r.Stderr, "the Slack bridge is not configured") {
		t.Errorf("bridges list on the image: exit %d, stderr %q; want exit 1, unavailable, 'the Slack bridge is not configured'", r.Code, r.Stderr)
	}
}
