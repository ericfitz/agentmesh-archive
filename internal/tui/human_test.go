package tui

import (
	"testing"

	"github.com/ericfitz/agentmesh/internal/bus"
)

func humanMsg(ch string, id, seq int64, src, email string) bus.Message {
	return bus.Message{
		Seq: seq, Channel: ch, ChannelID: id, Sender: email, SenderKind: bus.IdentityHuman, CreatedAt: 1,
		Content: "signed hello", Origin: &bus.Origin{Source: src, Email: email},
	}
}

func TestHumanLabel(t *testing.T) {
	cases := []struct {
		name string
		m    bus.Message
		want string
	}{
		{"api", humanMsg("dev", 1, 1, "api", "dana@example.com"), "dana@example.com"},
		{"slack", humanMsg("dev", 1, 1, "slack", "dana@example.com"), "dana@example.com via Slack"},
		{"agent", bus.Message{Sender: "sam"}, ""},
		{"no email", bus.Message{Origin: &bus.Origin{Source: "api"}}, ""},
	}
	for _, c := range cases {
		if got := humanLabel(c.m); got != c.want {
			t.Errorf("%s: humanLabel = %q, want %q", c.name, got, c.want)
		}
	}
}
