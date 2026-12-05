package mcpserver_test

import (
	"context"
	"testing"

	"github.com/ericfitz/agentmesh/internal/bus"
	"github.com/ericfitz/agentmesh/internal/bus/local"
	"github.com/ericfitz/agentmesh/internal/core"

	"github.com/ericfitz/agentmesh/internal/store"
)

func TestDiscoverShowsKind(t *testing.T) {
	e := newServerEnv(t)
	r := startServer(t, e.testEnv, newFakeTable(), "test-client")
	r.must(t, "register", nil)
	// There is no sign-in path here: the human identity is written directly.
	now := e.srv.Core.NowMs()
	if err := e.srv.Core.Store.Tx(context.Background(), func(ctx context.Context, tx store.Tx) error {
		return tx.CreateHuman(ctx, store.HumanBinding{Identity: "eric@corp.example", ClaimType: store.ClaimEmail, Value: "eric@corp.example"}, now)
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := local.New(e.srv.Core, "eric@corp.example").Open(context.Background(), bus.OpenSessionInput{}); err != nil {
		t.Fatal(err)
	}
	d := r.must(t, "discover", nil)
	kinds := map[string]string{}
	for _, x := range arr(d, "identities") {
		m := x.(map[string]any)
		kinds[str(m, "name")] = str(m, "kind")
	}
	if kinds["eric@corp.example"] != "human" || kinds["pat"] != "agent" {
		t.Fatalf("discover kinds = %v", kinds)
	}
}

// TestReceiveCarriesSenderKind: a human message the server signed reaches the
// agent through receive with sender_kind human.
func TestReceiveCarriesSenderKind(t *testing.T) {
	e := newServerEnv(t)
	r := startServer(t, e.testEnv, newFakeTable(), "test-client")
	sid := str(r.must(t, "register", nil), "session")
	r.must(t, "subscribe", map[string]any{"channel": "general"})
	const email = "eric@corp.example"
	now := e.srv.Core.NowMs()
	if err := e.srv.Core.Store.Tx(context.Background(), func(ctx context.Context, tx store.Tx) error {
		return tx.CreateHuman(ctx, store.HumanBinding{Identity: email, ClaimType: store.ClaimEmail, Value: email}, now)
	}); err != nil {
		t.Fatal(err)
	}
	// The human's write is signed by the server's core under the human claim.
	ctx := core.WithCaller(context.Background(), core.Caller{Kind: "human", Email: email})
	eric := local.New(e.srv.Core, email)
	if _, err := eric.Open(ctx, bus.OpenSessionInput{}); err != nil {
		t.Fatal(err)
	}
	if _, err := eric.Send(ctx, bus.SendInput{Channel: "general", Content: "steer"}); err != nil {
		t.Fatal(err)
	}
	got := r.must(t, "receive", map[string]any{"session": sid})
	msgs := arr(got, "messages")
	if len(msgs) != 1 || str(msgs[0].(map[string]any), "sender_kind") != "human" {
		t.Fatalf("receive: %v", got)
	}
}
