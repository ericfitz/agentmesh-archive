package tui

import (
	"strings"
	"testing"

	"github.com/ericfitz/agentmesh/internal/bus"
)

func TestBoardSortTiesByIdentity(t *testing.T) {
	now := int64(1000)
	mk := func(id string, live bool, tag bus.StatusTag, at int64) boardRow {
		return boardRow{identity: id, live: live, tag: tag, st: &bus.AgentStatus{Tag: tag, SetAt: at}}
	}
	rows := []boardRow{mk("b", true, bus.StatusIdle, now), mk("a", true, bus.StatusIdle, now), mk("c", true, bus.StatusIdle, now)}
	for _, mode := range []boardSort{sortTime, sortName, sortTag} {
		sortBoardRows(rows, mode)
		if rows[0].identity != "a" || rows[1].identity != "b" || rows[2].identity != "c" {
			t.Fatalf("mode %v: ties not by identity: %v %v %v", mode, rows[0].identity, rows[1].identity, rows[2].identity)
		}
	}
}

func TestAgentsBoardHistoryEmptyAndTail(t *testing.T) {
	m := Model{}
	if got := m.renderHistory("x", nil, 5, 0); !strings.Contains(got, "no status yet") {
		t.Fatalf("empty history: %q", got)
	}
	var rows []bus.AgentStatus
	for i := range 10 {
		rows = append(rows, bus.AgentStatus{Revision: int64(i + 1), Tag: bus.StatusWaiting, Text: "rev" + string(rune('a'+i)), DisplayName: "x"})
	}
	got := stripANSI(m.renderHistory("x", rows, 4, 0))
	if strings.Contains(got, "reva") || !strings.Contains(got, "revj") {
		t.Fatalf("a long history must keep the newest rows:\n%s", got)
	}
}
