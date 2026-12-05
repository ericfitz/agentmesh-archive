package tui

import (
	"strings"
	"testing"

	"charm.land/lipgloss/v2"
)

// The gear is three columns to lipgloss in both its forms, or the rail
// border drifts: the plain emoji and a space, and the Terminal.app variant
// whose U+200B pad lipgloss counts zero.
func TestIconAgentWidth(t *testing.T) {
	if w := lipgloss.Width(iconAgent); w != lipgloss.Width("⚙️ ") {
		t.Fatal(w)
	}
	for name, g := range appleTerminalIcons {
		if w := lipgloss.Width(g); w != 3 {
			t.Fatalf("Terminal.app %s width = %d, want 3 (%q)", name, w, g)
		}
	}
}

// The task-list icon is a Wide emoji like chat and memory, so it needs no
// CSI erase/cursor trick: rail, compose, search, and the task pane title all
// line up on the same column.
func TestIconTasksIsWideEmojiWithoutEscapes(t *testing.T) {
	if w := lipgloss.Width(iconTasks); w != lipgloss.Width(iconChat) {
		t.Fatalf("iconTasks width %d, want %d", w, lipgloss.Width(iconChat))
	}
	if strings.Contains(iconTasks, "\x1b[") {
		t.Fatalf("iconTasks must not need the CSI erase trick: %q", iconTasks)
	}
}
