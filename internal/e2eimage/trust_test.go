//go:build e2eimage

package e2eimage_test

// The certificate hierarchy end to end (ADR 0019 section 7), through the built
// client binary and deployments of their own: first contact and a changed root,
// a forced renewal followed by a list in one home, and a one-shot history after
// a revocation. They are not part of the section 2.4 sequence, so its pinned
// counts do not move. Each test starts its own deployment (e2e-<pid>-t<n>) on
// a loopback address, so registration is open, and removes it when it ends.

import (
	"encoding/json"
	"fmt"
	"net/http"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/ericfitz/agentmesh/internal/e2ekit"
)

// trustHuman is the human of the deployments that need one.
const trustHuman = "trust-admin@e2e.test"

// startTrust starts a deployment of its own on port (0: a free one) under a
// directory of t and removes it when t ends. human names the Dex human ("": none).
func startTrust(t *testing.T, port int, human string) *deployment {
	t.Helper()
	d, err := newDeployment(t.TempDir(), nextSuffix(), human)
	if err != nil {
		t.Fatal(err)
	}
	if port != 0 {
		d.port = port
	}
	t.Cleanup(func() {
		if err := d.purge(); err != nil {
			t.Errorf("purge: %v", err)
		}
	})
	if err := d.up("-set", "maintenance_interval_seconds=3600"); err != nil {
		t.Fatal(err)
	}
	return d
}

// trustHumanFx is d's human as a provider; its server is d itself (no proxy).
func trustHumanFx(d *deployment) *e2ekit.HumanFx {
	h := e2ekit.NewMintedHumanFx(trustHuman, d.mintHuman)
	h.URL = d.url
	return h
}

var pinRE = regexp.MustCompile(`pinned root (\S+), installation (\S+), for profile lab \((\S+)\)`)

// TestFirstContactEndToEnd: register on a fresh home prints what it pinned on
// standard error; the same profile against a deployment of another root (the
// same name and address, removed and started again) is refused (exit 2, both
// thumbprints, -accept-new-root) before anything is registered; and register
// -accept-new-root replaces the pin and says so.
func TestFirstContactEndToEnd(t *testing.T) {
	home := filepath.Join(t.TempDir(), "home")
	port, err := freePort()
	if err != nil {
		t.Fatal(err)
	}
	d := startTrust(t, port, "")

	r := run(home, "register", "-profile", "lab", "-identity", "pin-pat", "-server", d.url())
	if r.Code != 0 {
		t.Fatalf("first contact: exit %d, stdout %q, stderr %q", r.Code, r.Stdout, r.Stderr)
	}
	m := pinRE.FindStringSubmatch(r.Stderr)
	if m == nil || m[2] != "deploy-"+d.name || m[3] != d.url() {
		t.Fatalf("stderr %q does not say what was pinned", r.Stderr)
	}
	thumbA := m[1]
	if strings.Contains(r.Stdout, thumbA) {
		t.Fatalf("the pin went to standard output: %q", r.Stdout)
	}
	// A second call on the same root pins nothing new and says nothing about it.
	if r2 := run(home, "login", "-profile", "lab", "-identity", "pin-pat"); r2.Code != 0 || strings.Contains(r2.Stderr, "pinned root") {
		t.Fatalf("login on the pinned root: exit %d, stderr %q", r2.Code, r2.Stderr)
	}

	// Another root, the same name (so the same installation) and the same address: purged, then started again.
	if err := d.purge(); err != nil {
		t.Fatal(err)
	}
	if err := d.up("-set", "maintenance_interval_seconds=3600"); err != nil {
		t.Fatal(err)
	}
	r = run(home, "register", "-profile", "lab", "-identity", "pin-pat", "-server", d.url())
	if r.Code != 2 || r.Stdout != "" || !strings.Contains(r.Stderr, thumbA) || !strings.Contains(r.Stderr, "-accept-new-root") {
		t.Fatalf("a changed root: exit %d, stdout %q, stderr %q, want exit 2 naming %s and -accept-new-root", r.Code, r.Stdout, r.Stderr, thumbA)
	}
	if got := run(home, "login", "-profile", "lab", "-identity", "pin-pat"); got.Code != 2 {
		t.Fatalf("login against the changed root: exit %d, stderr %q, want 2", got.Code, got.Stderr)
	}

	// Nothing was registered with the second server: the identity is unknown to it.
	if got := run(home, "channels", "list", "-profile", "lab", "-identity", "pin-pat"); got.Code == 0 {
		t.Fatalf("the identity is known to the second server before -accept-new-root: stdout %q", got.Stdout)
	}

	r = run(home, "register", "-profile", "lab", "-identity", "pin-pat", "-server", d.url(), "-accept-new-root")
	if r.Code != 0 || !strings.Contains(r.Stderr, "replaced pinned root "+thumbA+", ") || !strings.Contains(r.Stderr, ", with root ") {
		t.Fatalf("-accept-new-root: exit %d, stdout %q, stderr %q", r.Code, r.Stdout, r.Stderr)
	}
	if got := run(home, "login", "-profile", "lab", "-identity", "pin-pat"); got.Code != 0 {
		t.Fatalf("login after accepting the new root: exit %d, stderr %q", got.Code, got.Stderr)
	}
}

// TestRotateThenList is Review Focus 1: a forced renewal revokes the caller's
// own former leaf, so the bearer the home cached is signed by a leaf that is now
// revoked; the list that follows in the same home must still succeed (after the
// agent's one refresh) and show the leaf the rotation made current. The
// rotation is a human administrator's (ADR 0019 Decision 28), made over HTTP
// with a bearer from the deployment's Dex: the binary cannot take the test
// browser hook (the CLI sign-in is TestRotateSignsIn in internal/cli).
func TestRotateThenList(t *testing.T) {
	home := filepath.Join(t.TempDir(), "home")
	d := startTrust(t, 0, trustHuman)
	h := trustHumanFx(d)
	d.mustAdmin(t, "admins", "add", "-identity", trustHuman)
	mustRun(t, home, "register", "-profile", "lab", "-identity", "rot-admin", "-server", d.url())
	d.mustAdmin(t, "admins", "add", "-identity", "rot-admin")
	mustRun(t, home, "login", "-profile", "lab", "-identity", "rot-admin")

	type key struct {
		Thumbprint string `json:"thumbprint"`
		State      string `json:"state"`
	}
	var rot struct {
		Current key `json:"current"`
		Revoked []struct {
			Thumbprint string `json:"thumbprint"`
		} `json:"revoked"`
	}
	status, body := authedCall(t, d.url(), h.HumanBearer(t, h.HumanAdmin), http.MethodPost, "/v1/admin/signing-keys/rotate", "")
	raw, err := json.Marshal(body)
	if err != nil || status != http.StatusOK {
		t.Fatalf("rotate: %d %v (%v)", status, body, err)
	}
	if err := json.Unmarshal(raw, &rot); err != nil || rot.Current.Thumbprint == "" || len(rot.Revoked) != 1 {
		t.Fatalf("rotate output %s (%v), want a current leaf and the one former leaf revoked", raw, err)
	}
	if rot.Revoked[0].Thumbprint == rot.Current.Thumbprint {
		t.Fatal("the rotation revoked its own new leaf")
	}

	r := mustRun(t, home, "signing-keys", "list", "-profile", "lab", "-identity", "rot-admin")
	var list struct {
		Keys []key `json:"keys"`
	}
	if err := json.Unmarshal([]byte(r.Stdout), &list); err != nil || len(list.Keys) == 0 {
		t.Fatalf("list output %q (%v)", r.Stdout, err)
	}
	if list.Keys[0].Thumbprint != rot.Current.Thumbprint {
		t.Fatalf("the list's first leaf %s is not the rotation's current %s", list.Keys[0].Thumbprint, rot.Current.Thumbprint)
	}
	for _, k := range list.Keys[1:] {
		if k.Thumbprint == rot.Current.Thumbprint {
			t.Fatalf("the current leaf is listed twice: %s", fmt.Sprint(list.Keys))
		}
	}
}

// TestOneShotHistoryAfterRevocation: a one-shot command has no long-lived
// process to hold trust, so history calls discover first when a message needs
// newer trust (ADR 0019 spec 2 section 4.15). After a human message and a
// forced renewal that the second configuration directory has not seen, history
// from that directory prints the message under dropped with revoked and none of
// its content.
func TestOneShotHistoryAfterRevocation(t *testing.T) {
	d := startTrust(t, 0, trustHuman)
	h := trustHumanFx(d)
	d.mustAdmin(t, "admins", "add", "-identity", trustHuman)
	homes := [2]string{filepath.Join(t.TempDir(), "home-1"), filepath.Join(t.TempDir(), "home-2")}
	for i, home := range homes {
		id := fmt.Sprintf("reader-%d", i+1)
		mustRun(t, home, "register", "-profile", "lab", "-identity", id, "-server", d.url())
		d.mustAdmin(t, "admins", "add", "-identity", id)
	}
	bearer := h.HumanBearer(t, h.HumanAdmin)
	if status, body := authedCall(t, d.url(), bearer, http.MethodPost, "/v1/channels", `{"name":"human-room"}`); status != http.StatusCreated {
		t.Fatalf("create channel: %d %v", status, body)
	}
	const secret = "a human message the second directory must not show"
	seq := humanSend(t, h, "human-room", secret)

	// The first directory reads it while the leaf is current: delivered.
	r := mustRun(t, homes[0], "history", "-profile", "lab", "-identity", "reader-1", "human-room")
	var got struct {
		Messages []struct {
			Seq        int64  `json:"seq"`
			SenderKind string `json:"sender_kind"`
		} `json:"messages"`
		Dropped []struct {
			Seq    int64  `json:"seq"`
			Reason string `json:"reason"`
		} `json:"dropped"`
	}
	decode(t, r.Stdout, &got)
	if len(got.Messages) != 1 || got.Messages[0].Seq != seq || got.Messages[0].SenderKind != "human" || len(got.Dropped) != 0 {
		t.Fatalf("history before the renewal: %s", r.Stdout)
	}

	// A forced renewal the second directory has not seen.
	if status, body := authedCall(t, d.url(), h.HumanBearer(t, h.HumanAdmin), http.MethodPost, "/v1/admin/signing-keys/rotate", ""); status != http.StatusOK {
		t.Fatalf("rotate: %d %v", status, body)
	}

	r = mustRun(t, homes[1], "history", "-profile", "lab", "-identity", "reader-2", "human-room")
	got.Messages, got.Dropped = nil, nil
	decode(t, r.Stdout, &got)
	if len(got.Messages) != 0 || len(got.Dropped) != 1 || got.Dropped[0].Seq != seq || got.Dropped[0].Reason != "revoked" {
		t.Fatalf("history after the renewal: %s, want no messages and seq %d dropped as revoked", r.Stdout, seq)
	}
	if strings.Contains(r.Stdout, secret) {
		t.Fatalf("the dropped message's content is in the output: %s", r.Stdout)
	}
}
