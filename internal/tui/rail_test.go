package tui

import (
	"testing"

	"github.com/ericfitz/agentmesh/internal/bus"
)

func TestRailWindowScrollsByOneWithArrows(t *testing.T) {
	// 10 items in 5 rows: from the top, 4 items and the down arrow.
	if top, end := railWindow(10, 5, 0, 0, false); top != 0 || end != 4 {
		t.Fatalf("top=%d end=%d, want 0 4", top, end)
	}
	// Stepping past the last shown item scrolls just far enough to show
	// it; the up arrow now takes a row too.
	top, end := railWindow(10, 5, 0, 4, false)
	if top != 2 || end != 5 {
		t.Fatalf("top=%d end=%d, want 2 5", top, end)
	}
	if top, end = railWindow(10, 5, top, 5, false); top != 3 || end != 6 {
		t.Fatalf("top=%d end=%d, want 3 6", top, end)
	}
	// The last item: no down arrow, and no empty rows under it.
	if top, end = railWindow(10, 5, top, 9, false); top != 6 || end != 10 {
		t.Fatalf("top=%d end=%d, want 6 10", top, end)
	}
	// Back up: stepping above the first shown item scrolls by one.
	if top, end = railWindow(10, 5, 6, 5, false); top != 5 || end != 8 {
		t.Fatalf("top=%d end=%d, want 5 8", top, end)
	}
	// Everything fits: no scrolling at all.
	if top, end = railWindow(3, 5, 2, 2, false); top != 0 || end != 3 {
		t.Fatalf("top=%d end=%d, want 0 3", top, end)
	}
	// A selection elsewhere keeps the offset.
	if top, _ = railWindow(10, 5, 3, -1, false); top != 3 {
		t.Fatalf("top=%d, want 3", top)
	}
}

func TestRailLayoutFitsAll(t *testing.T) {
	n := [railSections]int{5, 1, 3, 1, 3}
	b, blanks, compact := railLayout(40, n, [railSections]bool{})
	if b != n || !blanks || compact {
		t.Fatalf("b=%v blanks=%v compact=%v, want every item, blanks, not compact", b, blanks, compact)
	}
}

func TestRailLayoutKeepsFourRowsPerSection(t *testing.T) {
	// Blanks fit, the floors fit: each long section keeps four rows (two
	// items plus both arrows) and the spare row goes round-robin.
	b, blanks, compact := railLayout(railFixed(true)+9, [railSections]int{20, 0, 0, 0, 20}, [railSections]bool{})
	if b != [railSections]int{5, 0, 0, 0, 4} || !blanks || compact {
		t.Fatalf("b=%v blanks=%v compact=%v", b, blanks, compact)
	}
	// A section that fits in fewer rows takes only what it needs.
	b, _, _ = railLayout(railFixed(true)+10, [railSections]int{20, 0, 0, 2, 20}, [railSections]bool{})
	if b != [railSections]int{4, 0, 0, 2, 4} {
		t.Fatalf("b=%v", b)
	}
}

func TestRailLayoutDropsBlanksFirst(t *testing.T) {
	n := [railSections]int{6, 19, 4, 0, 4}
	b, blanks, compact := railLayout(21, n, [railSections]bool{})
	if blanks || compact {
		t.Fatalf("blanks=%v compact=%v, want neither (headings only, four-row floors)", blanks, compact)
	}
	sum := 0
	for i, v := range b {
		if v < min(n[i], 4) {
			t.Fatalf("section %d budget %d, want at least %d", i, v, min(n[i], 4))
		}
		sum += v
	}
	if sum+len(railHeadings) > 21 {
		t.Fatalf("budgets %v need %d rows, have 21", b, sum+len(railHeadings))
	}
}

func TestRailLayoutCompact(t *testing.T) {
	n := [railSections]int{6, 19, 4, 0, 4}
	b, blanks, compact := railLayout(16, n, [railSections]bool{})
	if blanks || !compact {
		t.Fatalf("blanks=%v compact=%v, want compact without blanks", blanks, compact)
	}
	// Two-item floors {2,2,2,0,2} fit (8 + 5 headings <= 16); the three spare
	// rows go round-robin to the sections still short: channels, memories,
	// tasks. Tags is empty and sessions is already full at its floor.
	if want := [railSections]int{3, 3, 3, 0, 2}; b != want {
		t.Fatalf("budgets %v, want %v", b, want)
	}
}

func TestRailLayoutTooShortStillFloors(t *testing.T) {
	// Below the compact floors the layout cannot fit; the rail's MaxHeight
	// clips. The floors are still what is asked for, never less.
	b, blanks, compact := railLayout(8, [railSections]int{20, 0, 0, 0, 20}, [railSections]bool{})
	if b != [railSections]int{2, 0, 0, 0, 2} || blanks || !compact {
		t.Fatalf("b=%v blanks=%v compact=%v", b, blanks, compact)
	}
}

func TestRailLayoutCollapsedGetsNothing(t *testing.T) {
	n := [railSections]int{3, 3, 3, 3, 3}
	b, _, _ := railLayout(40, n, [railSections]bool{secMemories: true})
	if b != [railSections]int{3, 0, 3, 3, 3} {
		t.Fatalf("b=%v", b)
	}
}

func TestRailWindowCompactCombinedArrow(t *testing.T) {
	// Budget 2: one item row and one row for both arrows.
	top, end := railWindow(19, 2, 0, 10, true)
	if top != 10 || end != 11 {
		t.Fatalf("top=%d end=%d, want 10 11", top, end)
	}
	// From the top: one item and a down-only arrow row.
	if top, end = railWindow(19, 2, 0, 0, true); top != 0 || end != 1 {
		t.Fatalf("top=%d end=%d, want 0 1", top, end)
	}
	// The last item: still one item and one (up-only) arrow row.
	if top, end = railWindow(19, 2, 0, 18, true); top != 18 || end != 19 {
		t.Fatalf("top=%d end=%d, want 18 19", top, end)
	}
}

// channelSection is keyed on Kind, never on the name (ADR 0008).
func TestChannelSection(t *testing.T) {
	for _, c := range []struct {
		name string
		kind bus.Kind
		want int
	}{
		{"general", bus.KindOrdinary, secChannels},
		{"general/x", bus.KindOrdinary, secChannels},
		{"memory", bus.KindOrdinary, secChannels},
		{"memory/tmi", bus.KindOrdinary, secChannels},
		{"tasks/aws", bus.KindOrdinary, secChannels},
		{"tasks", bus.KindOrdinary, secChannels},
		{"tmi", bus.KindMemory, secMemories},
		{"memory/tmi", bus.KindMemory, secMemories},
		{"aws", bus.KindTasks, secTasks},
		{"tasks/aws", bus.KindTasks, secTasks},
		{tagPanePrefix + "a,b", kindTags, secTags},
	} {
		if got := channelSection(bus.Channel{Name: c.name, Kind: c.kind}); got != c.want {
			t.Errorf("channelSection(%q, %s) = %d, want %d", c.name, c.kind, got, c.want)
		}
	}
}
