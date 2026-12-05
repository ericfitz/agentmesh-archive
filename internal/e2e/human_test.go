//go:build !windows

package e2e_test

import (
	"net/http"
	"strings"
	"testing"

	"github.com/ericfitz/agentmesh/internal/e2ekit"
)

// authedCall is a by-hand request with a bearer against base.
func authedCall(t *testing.T, base, bearer, method, path, body string) (int, any) {
	t.Helper()
	req, err := http.NewRequest(method, base+path, strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	if body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	req.Header.Set("Authorization", "Bearer "+bearer)
	return e2ekit.Do(t, req)
}

// TestHumanSignIn proves the in-process server's human administrator: its
// provider token is exchanged for a bearer that lists the signing keys and
// sends, and an email on neither list is refused. (The image's human signs in
// through the deployment's Dex: internal/e2eimage.)
func TestHumanSignIn(t *testing.T) {
	h := slackFx.HumanFx
	bearer := h.HumanBearer(t, h.HumanAdmin)
	base := h.URL()
	if status, body := authedCall(t, base, bearer, http.MethodGet, "/v1/admin/signing-keys", ""); status != http.StatusOK {
		t.Fatalf("list signing keys: %d %v, want 200", status, body)
	}
	const room = "human-room"
	if status, body := authedCall(t, base, bearer, http.MethodPost, "/v1/channels", `{"name":"`+room+`"}`); status != http.StatusCreated {
		t.Fatalf("create channel: %d %v, want 201", status, body)
	}
	if status, body := authedCall(t, base, bearer, http.MethodPost, "/v1/channels/"+room+"/messages", `{"content":"hello from the human administrator"}`); status != http.StatusCreated {
		t.Fatalf("send: %d %v, want 201", status, body)
	}
	if _, err := h.Exchange(t, "outsider@e2e.test"); err == nil {
		t.Fatal("the exchange for an email on neither list succeeded, want a refusal")
	}
}
