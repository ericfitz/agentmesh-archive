package tui

import (
	"testing"
)

// A GUI $VISUAL runs in the background: o returns at once and the TUI stays
// live; the config check toasts when the editor exits. A terminal editor
// still gets the terminal (blocking).
func TestBackgroundEditorForGUI(t *testing.T) {
	for _, tc := range []struct {
		visual string
		bg     bool
	}{
		{"code --wait", true},
		{"'/Applications/Visual Studio Code.app/Contents/Resources/app/bin/code' --wait", true},
		{"vim", false},
		{"/usr/bin/nano -w", false},
		{"'/opt/homebrew/bin/nvim'", false},
		{"vim.exe", false},
		{"VIM.EXE", false},
		{"", false},
	} {
		t.Setenv("VISUAL", tc.visual)
		if _, ok := backgroundEditor("x.json"); ok != tc.bg {
			t.Errorf("VISUAL=%q: background=%v, want %v", tc.visual, ok, tc.bg)
		}
	}
}
