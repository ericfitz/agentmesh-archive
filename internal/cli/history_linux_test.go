package cli

import (
	"encoding/json"
	"testing"

	"github.com/ericfitz/agentmesh/internal/bus"
)

func TestHistoryPrintsObject(t *testing.T) {
	e := newServerEnv(t)
	if code, _, er := runCmd(t, e.testEnv, RunSend, "general", "hi"); code != 0 {
		t.Fatalf("send: %d %s", code, er)
	}
	code, out, er := runCmd(t, e.testEnv, RunHistory, "general")
	if code != 0 {
		t.Fatalf("history: %d %s", code, er)
	}
	var r struct {
		Messages []struct{ Content string }
		Dropped  *[]bus.Dropped
	}
	if err := json.Unmarshal([]byte(out), &r); err != nil || len(r.Messages) != 1 || r.Messages[0].Content != "hi" {
		t.Fatalf("history output %q: %v", out, err)
	}
	if r.Dropped == nil || len(*r.Dropped) != 0 || members(t, out)["dropped"] != "[]" {
		t.Fatalf("dropped must be an empty array: %q", out)
	}
	// An empty channel prints empty arrays, never null.
	_, out, _ = runCmd(t, e.testEnv, RunHistory, "-after", "99", "general")
	if m := members(t, out); m["messages"] != "[]" || m["dropped"] != "[]" {
		t.Fatalf("empty history: %q", out)
	}
}
