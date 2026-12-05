package tui

import (
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
)

// Timers (status tick, toast clear) would sleep for real inside run; tests
// drive those messages by hand instead.
func init() { tick = func(time.Duration, func(time.Time) tea.Msg) tea.Cmd { return nil } }

// keyPress is the Bubble Tea v2 key press a terminal sends for k, named as
// keyString names it: "enter", " " (the space bar), "ctrl+u", "alt+enter",
// or text, which a single press types whole (as v1's KeyRunes did).
func keyPress(k string) tea.KeyPressMsg {
	switch k {
	case "enter":
		return tea.KeyPressMsg{Code: tea.KeyEnter}
	case " ":
		// Text carries the literal space so a textarea types it; normal-mode
		// " " (cycle a task's state) matches on keyString, not Text.
		return tea.KeyPressMsg{Code: tea.KeySpace, Text: " "}
	case "esc":
		return tea.KeyPressMsg{Code: tea.KeyEscape}
	case "tab":
		return tea.KeyPressMsg{Code: tea.KeyTab}
	case "shift+tab":
		return tea.KeyPressMsg{Code: tea.KeyTab, Mod: tea.ModShift}
	case "home":
		return tea.KeyPressMsg{Code: tea.KeyHome}
	case "up":
		return tea.KeyPressMsg{Code: tea.KeyUp}
	case "down":
		return tea.KeyPressMsg{Code: tea.KeyDown}
	case "pgup":
		return tea.KeyPressMsg{Code: tea.KeyPgUp}
	case "pgdown":
		return tea.KeyPressMsg{Code: tea.KeyPgDown}
	case "left":
		return tea.KeyPressMsg{Code: tea.KeyLeft}
	case "right":
		return tea.KeyPressMsg{Code: tea.KeyRight}
	case "ctrl+c":
		return tea.KeyPressMsg{Code: 'c', Mod: tea.ModCtrl}
	case "ctrl+u":
		return tea.KeyPressMsg{Code: 'u', Mod: tea.ModCtrl}
	case "alt+enter":
		return tea.KeyPressMsg{Code: tea.KeyEnter, Mod: tea.ModAlt}
	}
	if r := []rune(k); len(r) == 1 {
		return tea.KeyPressMsg{Code: r[0], Text: k}
	}
	return tea.KeyPressMsg{Code: tea.KeyExtended, Text: k}
}

// TestKeyPressNamesMatchKeyString checks the helper against the production
// key names: every key the fixture sends is the one keyString reads back.
func TestKeyPressNamesMatchKeyString(t *testing.T) {
	for _, k := range []string{"enter", " ", "esc", "tab", "shift+tab", "home", "up", "down", "pgup", "pgdown",
		"left", "right", "ctrl+c", "ctrl+u", "alt+enter", "q", "G", "?", "/"} {
		if got := keyString(keyPress(k)); got != k {
			t.Errorf("keyString(keyPress(%q)) = %q", k, got)
		}
	}
	if got := keyString(tea.KeyReleaseMsg{Code: 'q', Text: "q"}); got != "" {
		t.Errorf("a key release is %q, want no key", got)
	}
	if got := keyString(tea.PasteMsg{Content: "q"}); got != "" {
		t.Errorf("a paste is %q, want no key", got)
	}
}

// stripANSI is ansi.Strip.
func stripANSI(s string) string { return ansi.Strip(s) }
