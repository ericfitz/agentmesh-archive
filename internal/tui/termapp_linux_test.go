package tui

import (
	"context"
	"io"
	"strings"
	"testing"
	"time"

	"github.com/charmbracelet/x/ansi"
	"github.com/ericfitz/agentmesh/internal/bus"
	"github.com/ericfitz/agentmesh/internal/testkit"
)

// railStream runs the TUI as pat beside sam's live session with env as the
// environment, under a width x height screen, and returns the byte stream
// up to and including the first frame that holds both the gear (sam's row)
// and the rail border.
func railStream(t *testing.T, env []string, width, height int) string {
	t.Helper()
	c := newCore(t)
	sam := identityBus(t, c, "sam")
	if _, err := sam.Open(context.Background(), bus.OpenSessionInput{Hint: "worker"}); err != nil {
		t.Fatalf("sam Open: %v", err)
	}
	ensureIdentity(t, c, "pat")
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	pr, pw := io.Pipe()
	t.Cleanup(func() { _ = pw.Close() })
	out := &testkit.LockedBuffer{}
	done := make(chan runResult, 1)
	go func() {
		_, err := run(ctx, Options{Bus: identityBus(t, c, "pat"), Identity: "pat", Input: pr, Output: out, Stderr: io.Discard, Width: width, Height: height, Environ: env})
		done <- runResult{err: err}
	}()
	var snap string
	waitFor(t, 5*time.Second, func() bool {
		snap = out.String()
		return strings.Contains(snap, "⚙") && strings.Contains(snap, "│") && strings.Contains(snap, "\U0001F9D1")
	})
	cancel()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("run did not return after cancel")
	}
	return snap
}

// TestRailBorderAlignsInTerminalApp: in Terminal.app the gear advances one
// column, not the two lipgloss and the renderer count, so without a
// correction every cell after it, the rail border included, lands one column
// left (Eric's screenshot, 2026-10-25). The gear's icon string carries its
// own one-column advance there, and the cell after the glyph stays blank, so
// the glyph is not clipped.
func TestRailBorderAlignsInTerminalApp(t *testing.T) {
	const w, h = 72, 18
	stream := railStream(t, []string{"TERM_PROGRAM=Apple_Terminal", "TERM=xterm-256color"}, w, h)
	gear, user, f := borderColumns(t, stream, w, h, appleTerminalWidth)
	if gear != user {
		t.Fatalf("border at column %d on the gear row, %d on the user row:\n%s", gear, user, f.dump())
	}
	for y := 0; y < h; y++ {
		if x := f.column(y, "⚙"); x >= 0 {
			if next := f.cells[y][x+1]; strings.TrimSpace(strings.ReplaceAll(next, "\u200b", "")) != "" {
				t.Fatalf("glyph %q in the cell after the gear would clip it: %q", next, f.rowText(y))
			}
		}
	}
}

// TestRailBorderAlignsOnGraphemeTerminals: a terminal that measures like the
// renderer (VS16 widens, format characters are zero) gets the plain icon
// and lines up too; the Terminal.app pad is never sent to it.
func TestRailBorderAlignsOnGraphemeTerminals(t *testing.T) {
	const w, h = 72, 18
	for _, env := range [][]string{
		{"TERM_PROGRAM=iTerm.app", "TERM=xterm-256color"},
		{"TERM=xterm-ghostty"},
	} {
		stream := railStream(t, env, w, h)
		if strings.Contains(stream, "\u200b") {
			t.Fatalf("%v: the Terminal.app pad U+200B reached a grapheme-width terminal", env)
		}
		gear, user, f := borderColumns(t, stream, w, h, graphemeTerminalWidth)
		if gear != user {
			t.Fatalf("%v: border at column %d on the gear row, %d on the user row:\n%s", env, gear, user, f.dump())
		}
	}
}

// appleTerminalWidth is Terminal.app's advance for the clusters the TUI
// draws, measured with CPR (CSI 6n) on 2026-10-25 (macOS 27, Terminal.app,
// TERM_PROGRAM=Apple_Terminal; the same with mode 2027 set, which it
// ignores): a rune with U+FE0F advances like the rune alone (⚙️, ⏱️ and ⚠️ one
// column, 💬️ two), Emoji_Presentation emoji two (🧑, ✅, 📥), a combining
// mark zero, and the format characters U+200B and U+200D one each.
func appleTerminalWidth(cluster string) int {
	w := 0
	for _, r := range cluster {
		switch r {
		case 0xFE0F:
		case 0x200B, 0x200D:
			w++
		default:
			w += ansi.WcWidth.StringWidth(string(r))
		}
	}
	return w
}

// column returns the column of the first cell on row y containing glyph, or
// -1.
func (f *fakeTerm) column(y int, glyph string) int {
	for x, c := range f.cells[y] {
		if strings.Contains(c, glyph) {
			return x
		}
	}
	return -1
}

// rowText is row y's cells as one string, for failure messages.
func (f *fakeTerm) rowText(y int) string {
	var b strings.Builder
	for _, c := range f.cells[y] {
		if c == "" {
			b.WriteByte('.')
		} else {
			b.WriteString(c)
		}
	}
	return b.String()
}

// borderColumns emulates stream on a terminal with the width rule and
// returns the border column of the gear row and of the user row.
func borderColumns(t *testing.T, stream string, width, height int, rule func(string) int) (gear, user int, f *fakeTerm) {
	t.Helper()
	f = newFakeTerm(t, width, height, rule)
	f.feed(stream)
	gearRow, userRow := -1, -1
	for y := 0; y < height; y++ {
		if f.column(y, "⚙") >= 0 {
			gearRow = y
		}
		if f.column(y, "\U0001F9D1") >= 0 {
			userRow = y
		}
	}
	if gearRow < 0 || userRow < 0 {
		t.Fatalf("gear row %d, user row %d not both on screen:\n%s", gearRow, userRow, f.dump())
	}
	gear, user = f.column(gearRow, "│"), f.column(userRow, "│")
	if gear < 0 || user < 0 {
		t.Fatalf("no border on gear row %q or user row %q", f.rowText(gearRow), f.rowText(userRow))
	}
	return gear, user, f
}

func (f *fakeTerm) dump() string {
	var b strings.Builder
	for y := range f.cells {
		b.WriteString(f.rowText(y))
		b.WriteByte('\n')
	}
	return b.String()
}
