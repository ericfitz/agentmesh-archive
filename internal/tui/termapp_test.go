package tui

import (
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"
)

// fakeTerm is a cell-grid emulator for the byte stream run writes, with a
// pluggable width rule, so a test can check which column a terminal with
// that rule puts each glyph in. It handles the sequences Bubble Tea v2's
// renderer emits and fails the test on any other, so an unhandled sequence
// is a loud gap, not a silent misplacement.
type fakeTerm struct {
	t     *testing.T
	w, h  int
	cells [][]string // "" is a blank or a wide glyph's continuation cell
	x, y  int
	wrap  bool // pending wrap: a glyph filled the last column
	top   int  // scroll region, 0-based inclusive
	bot   int
	sx    int // saved cursor (ESC 7 / ESC 8)
	sy    int
	last  string // the last graphic cluster put, for REP
	lastW int
	width func(cluster string) int
}

func newFakeTerm(t *testing.T, w, h int, width func(string) int) *fakeTerm {
	f := &fakeTerm{t: t, w: w, h: h, bot: h - 1, width: width}
	f.cells = make([][]string, h)
	for i := range f.cells {
		f.cells[i] = make([]string, w)
	}
	return f
}

// graphemeTerminalWidth is a terminal that measures like lipgloss and the
// renderer (mode 2027 semantics: iTerm2, Ghostty, Windows Terminal): VS16
// widens, format characters are zero.
func graphemeTerminalWidth(cluster string) int {
	return ansi.GraphemeWidth.StringWidth(cluster)
}

func (f *fakeTerm) feed(stream string) {
	p := ansi.NewParser()
	p.SetParamsSize(32)
	p.SetDataSize(1024)
	var state byte
	for len(stream) > 0 {
		seq, width, n, newState := ansi.DecodeSequence(stream, state, p)
		stream, state = stream[n:], newState
		switch {
		case width > 0:
			f.put(seq, f.width(seq))
		case ansi.HasCsiPrefix(seq):
			f.csi(seq, p)
		case ansi.HasOscPrefix(seq), ansi.HasDcsPrefix(seq), ansi.HasApcPrefix(seq), ansi.HasPmPrefix(seq), ansi.HasSosPrefix(seq):
		case ansi.HasEscPrefix(seq):
			switch seq {
			case "\x1b7":
				f.sx, f.sy = f.x, f.y
			case "\x1b8":
				f.x, f.y, f.wrap = f.sx, f.sy, false
			case "\x1bD": // IND
				f.wrap = false
				f.lineFeed()
			case "\x1bM": // RI
				f.wrap = false
				if f.y == f.top {
					f.scrollDown(1)
				} else if f.y > 0 {
					f.y--
				}
			case "\x1b=", "\x1b>":
			default:
				f.t.Fatalf("fakeTerm: unhandled escape %q", seq)
			}
		case len(seq) == 1 && seq[0] < 0x20:
			switch seq[0] {
			case '\r':
				f.x, f.wrap = 0, false
			case '\n':
				// The pty's ONLCR maps a bare LF to CR LF, and the
				// renderer relies on it (SetMapNewline) when the input
				// is no tty.
				f.x, f.wrap = 0, false
				f.lineFeed()
			case '\b':
				f.x, f.wrap = max(f.x-1, 0), false
			case '\t':
				f.x, f.wrap = min((f.x/8+1)*8, f.w-1), false
			default:
				f.t.Fatalf("fakeTerm: unhandled control %q", seq)
			}
		case len(seq) > 0 && seq[0] >= 0xc0:
			// A zero-width cluster by the decoder's measure (a format
			// character, a combining mark after an escape): the terminal's
			// rule decides whether it takes a cell.
			if w := f.width(seq); w > 0 {
				f.put(seq, w)
			} else if f.x > 0 {
				f.cells[f.y][f.x-1] += seq
			}
		default:
			f.t.Fatalf("fakeTerm: unhandled sequence %q", seq)
		}
	}
}

func (f *fakeTerm) put(cluster string, w int) {
	if w > 0 {
		f.last, f.lastW = cluster, w
	}
	if w <= 0 {
		if f.x > 0 {
			f.cells[f.y][f.x-1] += cluster
		}
		return
	}
	if f.wrap {
		f.x, f.wrap = 0, false
		f.lineFeed()
	}
	if f.x+w > f.w {
		// A wide glyph that does not fit: wrap it whole.
		f.x = 0
		f.lineFeed()
	}
	f.cells[f.y][f.x] = cluster
	for i := 1; i < w && f.x+i < f.w; i++ {
		f.cells[f.y][f.x+i] = ""
	}
	f.x += w
	if f.x >= f.w {
		f.x, f.wrap = f.w-1, true
	}
}

func (f *fakeTerm) lineFeed() {
	if f.y == f.bot {
		f.scrollUp(1)
		return
	}
	if f.y < f.h-1 {
		f.y++
	}
}

func (f *fakeTerm) blankRow() []string { return make([]string, f.w) }

func (f *fakeTerm) scrollUp(n int) {
	for ; n > 0; n-- {
		copy(f.cells[f.top:f.bot], f.cells[f.top+1:f.bot+1])
		f.cells[f.bot] = f.blankRow()
	}
}

func (f *fakeTerm) scrollDown(n int) {
	for ; n > 0; n-- {
		copy(f.cells[f.top+1:f.bot+1], f.cells[f.top:f.bot])
		f.cells[f.top] = f.blankRow()
	}
}

func (f *fakeTerm) csi(seq string, p *ansi.Parser) {
	cmd := ansi.Cmd(p.Command())
	param := func(i, def int) int {
		v, _ := p.Param(i, def)
		if v == 0 && cmd.Final() != 'J' && cmd.Final() != 'K' && cmd.Final() != 'm' {
			return def
		}
		return v
	}
	if cmd.Prefix() != 0 || cmd.Intermediate() != 0 {
		// Private modes (DECSET, DECRST, DECRQM), keyboard protocols, the
		// mode reports: nothing a cell grid shows.
		return
	}
	if cmd.Final() == 'b' {
		// REP repeats the last graphic cluster like printing it again, so a
		// pending wrap applies; a renderer picks it for some TERMs
		// (xterm-ghostty). Nothing printed yet: nothing to repeat.
		if f.last != "" {
			for range param(0, 1) {
				f.put(f.last, f.lastW)
			}
		}
		return
	}
	f.wrap = false
	clampX := func(x int) int { return min(max(x, 0), f.w-1) }
	clampY := func(y int) int { return min(max(y, 0), f.h-1) }
	switch cmd.Final() {
	case 'H', 'f':
		f.y, f.x = clampY(param(0, 1)-1), clampX(param(1, 1)-1)
	case 'G', '`': // CHA, and HPA, which a renderer picks for some TERMs (linux)
		f.x = clampX(param(0, 1) - 1)
	case 'd':
		f.y = clampY(param(0, 1) - 1)
	case 'A':
		f.y = clampY(f.y - param(0, 1))
	case 'B':
		f.y = clampY(f.y + param(0, 1))
	case 'C':
		f.x = clampX(f.x + param(0, 1))
	case 'D':
		f.x = clampX(f.x - param(0, 1))
	case 'K':
		switch param(0, 0) {
		case 0:
			f.eraseCells(f.y, f.x, f.w)
		case 1:
			f.eraseCells(f.y, 0, f.x+1)
		case 2:
			f.eraseCells(f.y, 0, f.w)
		}
	case 'J':
		switch param(0, 0) {
		case 0:
			f.eraseCells(f.y, f.x, f.w)
			for y := f.y + 1; y < f.h; y++ {
				f.cells[y] = f.blankRow()
			}
		case 1:
			for y := 0; y < f.y; y++ {
				f.cells[y] = f.blankRow()
			}
			f.eraseCells(f.y, 0, f.x+1)
		case 2, 3:
			for y := range f.cells {
				f.cells[y] = f.blankRow()
			}
		}
	case 'X':
		f.eraseCells(f.y, f.x, f.x+param(0, 1))
	case '@':
		n := param(0, 1)
		row := f.cells[f.y]
		copy(row[f.x+n:], row[f.x:])
		for i := f.x; i < min(f.x+n, f.w); i++ {
			row[i] = ""
		}
	case 'P':
		n := param(0, 1)
		row := f.cells[f.y]
		copy(row[f.x:], row[min(f.x+n, f.w):])
		for i := max(f.w-n, f.x); i < f.w; i++ {
			row[i] = ""
		}
	case 'L':
		if f.y >= f.top && f.y <= f.bot {
			saved := f.top
			f.top = f.y
			f.scrollDown(param(0, 1))
			f.top = saved
		}
	case 'M':
		if f.y >= f.top && f.y <= f.bot {
			saved := f.top
			f.top = f.y
			f.scrollUp(param(0, 1))
			f.top = saved
		}
	case 'S':
		f.scrollUp(param(0, 1))
	case 'T':
		f.scrollDown(param(0, 1))
	case 'r':
		f.top, f.bot = clampY(param(0, 1)-1), clampY(param(1, f.h)-1)
		f.x, f.y = 0, 0
	case 'm', 'n', 'c', 't', 'q':
	default:
		f.t.Fatalf("fakeTerm: unhandled CSI %q", seq)
	}
}

func (f *fakeTerm) eraseCells(y, from, to int) {
	for x := max(from, 0); x < min(to, f.w); x++ {
		f.cells[y][x] = ""
	}
}

// TestFakeTermREP pins the harness's REP (CSI n b): it repeats the last
// graphic cluster, wide glyphs included, honors a pending wrap, defaults to
// one, and is a no-op before anything was printed.
func TestFakeTermREP(t *testing.T) {
	row := func(f *fakeTerm, y int) string { return strings.Join(f.cells[y], "|") }

	f := newFakeTerm(t, 6, 2, graphemeTerminalWidth)
	f.feed("\x1b[3b")
	if got := row(f, 0); got != "|||||" {
		t.Fatalf("REP before any glyph: row 0 = %q, want blank", got)
	}
	f.feed("ab\x1b[2b\x1b[b")
	if got := row(f, 0); got != "a|b|b|b|b|" {
		t.Fatalf("REP of b: row 0 = %q", got)
	}
	f.feed("c\x1b[b") // c fills the last column; the repeat wraps
	if got := row(f, 1); got != "c|||||" {
		t.Fatalf("REP across a pending wrap: row 1 = %q", got)
	}

	g := newFakeTerm(t, 6, 1, graphemeTerminalWidth)
	g.feed("🔗\x1b[1b")
	if got := row(g, 0); got != "🔗||🔗|||" {
		t.Fatalf("REP of a wide glyph: row 0 = %q", got)
	}
}
