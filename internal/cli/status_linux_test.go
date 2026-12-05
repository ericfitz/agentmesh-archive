package cli

import (
	"bytes"
	"context"
	"regexp"
	"strings"
	"testing"

	"github.com/ericfitz/agentmesh/internal/bus"
	"github.com/ericfitz/agentmesh/internal/store"
)

// TestStatusReportServer is TestStatusReport on a server profile: the line
// names the server, and the budget line is the Postgres engine's.
func TestStatusReportServer(t *testing.T) {
	e := newServerEnv(t)
	ctx := context.Background()
	pat := e.conn(t, "pat")
	s, err := pat.Bus.Open(ctx, bus.OpenSessionInput{})
	if err != nil {
		t.Fatal(err)
	}
	run := func(args ...string) (int, string, string) {
		var out, errb bytes.Buffer
		code := RunStatus(ctx, args, e.Environ, strings.NewReader(""), &out, &errb)
		return code, out.String(), errb.String()
	}

	code, out, errs := run("-identity", "pat")
	if code != 0 {
		t.Fatalf("status: %d %q", code, errs)
	}
	for _, want := range []string{"profile: default (server, " + e.srv.URL + ")", "identity: pat", "  " + s.DisplayName + " (pat) since ", "  general [ordinary]"} {
		if !strings.Contains(out, want) {
			t.Errorf("report lacks %q:\n%s", want, out)
		}
	}
	if strings.Contains(out, "embedding") || strings.Contains(out, "usage:") {
		t.Errorf("a non-administrator sees the administrator lines:\n%s", out)
	}

	e.srv.MakeAdmin(t, "pat", true)
	code, out, errs = run("-identity", "pat")
	if code != 0 {
		t.Fatalf("admin status: %d %q", code, errs)
	}
	if !regexp.MustCompile(`(?m)^usage: \d+\.\d MiB (of \d+ MiB budget )?\(disk \d+\.\d MiB, \d+\.\d\dx, normal\)$`).MatchString(out) {
		t.Errorf("admin report lacks the usage line:\n%s", out)
	}
	for _, want := range []string{"embedding backlog: ", "general [ordinary] created by "} {
		if !strings.Contains(out, want) {
			t.Errorf("admin report lacks %q:\n%s", want, out)
		}
	}
}

func TestStatusMarksBridged(t *testing.T) {
	e := newServerEnv(t)
	ctx := context.Background()
	err := e.srv.Store.Tx(ctx, func(ctx context.Context, tx store.Tx) error {
		if err := tx.CreateScope(ctx, "job1", 1); err != nil {
			return err
		}
		seq, err := tx.MaxSeq(ctx)
		if err != nil {
			return err
		}
		ch, err := tx.CreateChannel(ctx, store.ChannelCreate{
			Name: "job1-chat", Kind: store.KindOrdinary, Creator: "pat", Scope: "job1",
			ACL:        []store.ACLEntry{{Identity: "everyone", Permissions: []store.Permission{store.PermRead, store.PermWrite}}},
			CreatedSeq: seq, CreatedAt: 2,
		})
		if err != nil {
			return err
		}
		b, err := tx.CreateBridge(ctx, store.Bridge{ChannelID: ch.ID, ChannelName: ch.Name, Scope: "job1", SlackName: "ab-job1-chat", CreatedAt: 3})
		if err != nil {
			return err
		}
		if err := tx.SetBridgeSlackChannel(ctx, b.ID, "G1"); err != nil {
			return err
		}
		return tx.SetBridgeLive(ctx, b.ID)
	})
	if err != nil {
		t.Fatal(err)
	}
	var out, errb bytes.Buffer
	if code := RunStatus(ctx, []string{"-identity", "pat"}, e.Environ, strings.NewReader(""), &out, &errb); code != 0 {
		t.Fatalf("status: %d %q", code, errb.String())
	}
	if !strings.Contains(out.String(), "\n  job1-chat [ordinary] bridged\n") {
		t.Errorf("report lacks the bridged row:\n%s", out.String())
	}
	if strings.Contains(out.String(), "general [ordinary] bridged") {
		t.Errorf("an unbridged channel is marked bridged:\n%s", out.String())
	}
	// The administrator's row carries the creator and then the mark.
	e.srv.MakeAdmin(t, "pat", true)
	out.Reset()
	if code := RunStatus(ctx, []string{"-identity", "pat"}, e.Environ, strings.NewReader(""), &out, &errb); code != 0 {
		t.Fatalf("status as an administrator: %d %q", code, errb.String())
	}
	if !strings.Contains(out.String(), "\n  job1-chat [ordinary] created by pat bridged\n") {
		t.Errorf("the administrator's report lacks the creator and the mark:\n%s", out.String())
	}
}

func TestStatusRejectsBadInput(t *testing.T) {
	e := newServerEnv(t)
	for _, args := range [][]string{{"extra"}, {"-nosuchflag"}, {"-profile", "nosuch"}} {
		var out, errb bytes.Buffer
		if code := RunStatus(context.Background(), args, e.Environ, strings.NewReader(""), &out, &errb); code != 2 {
			t.Errorf("%v: exit %d (stderr %q), want 2", args, code, errb.String())
		}
	}
}
