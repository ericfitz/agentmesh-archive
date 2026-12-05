package mcpserver_test

import (
	"context"
	"testing"

	"github.com/ericfitz/agentmesh/internal/bus"
	"github.com/ericfitz/agentmesh/internal/bus/local"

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
