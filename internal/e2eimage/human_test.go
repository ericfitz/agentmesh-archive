//go:build e2eimage

package e2eimage_test

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/ericfitz/agentmesh/internal/e2ekit"
)

// humanReceipt is an MCP receive result with the provenance members (ADR 0019
// spec 2 section 4.14); raw is the text the tool returned.
type humanReceipt struct {
	Messages []struct {
		Seq        int64  `json:"seq"`
		Subject    string `json:"subject"`
		SenderKind string `json:"sender_kind"`
		Origin     struct {
			Email string `json:"email"`
		} `json:"origin"`
		InContext *bool `json:"in_context"`
	} `json:"messages"`
	Dropped []struct {
		Channel string `json:"channel"`
		Seq     int64  `json:"seq"`
		Reason  string `json:"reason"`
	} `json:"dropped"`
	Batch      string `json:"batch"`
	AckIgnored bool   `json:"ack_ignored"`
	raw        string
}

func (r *humanReceipt) UnmarshalJSON(b []byte) error {
	type plain humanReceipt
	r.raw = string(b)
	return json.Unmarshal(b, (*plain)(r))
}

// humanSend sends content to channel as the deployment's human (signed in
// through its Dex) and returns the seq.
func humanSend(t *testing.T, h *e2ekit.HumanFx, channel, content string) int64 {
	t.Helper()
	body, err := json.Marshal(map[string]string{"content": content})
	if err != nil {
		t.Fatal(err)
	}
	status, res := authedCall(t, h.URL(), h.HumanBearer(t, h.HumanAdmin), http.MethodPost, "/v1/channels/"+channel+"/messages", string(body))
	m, _ := res.(map[string]any)
	seq, _ := m["seq"].(float64)
	if status != http.StatusCreated || seq == 0 {
		t.Fatalf("human send to %s: %d %v", channel, status, res)
	}
	return int64(seq)
}

// tamperSigned changes the signature of the signed column of message seq in
// the deployment's Postgres, through psql inside its postgres container (the
// database is not published to the host).
func tamperSigned(t *testing.T, d *deployment, seq int64) {
	t.Helper()
	out := d.psql(t, "SELECT signed FROM messages WHERE seq = "+itoa(seq))
	signed := strings.TrimSpace(out)
	i := strings.LastIndex(signed, ".")
	if i < 0 || len(signed)-i < 20 {
		t.Fatalf("signed column %q is not a compact JWS", signed)
	}
	pos := i + 10 // inside the signature, clear of the padding bits at its end
	repl := "A"
	if signed[pos] == 'A' {
		repl = "B"
	}
	tampered := signed[:pos] + repl + signed[pos+1:]
	got := strings.Fields(d.psql(t, "UPDATE messages SET signed = '"+tampered+"' WHERE seq = "+itoa(seq)+" RETURNING seq"))
	if len(got) == 0 || got[0] != itoa(seq) {
		t.Fatalf("the update touched %q, want seq %d", got, seq)
	}
}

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
