//go:build !windows

package tui

import (
	"testing"
)

// The background half of TestVisualEditorRunsInBackground: "true" is a Unix
// command.
func TestVisualEditorBackgroundCommandUnix(t *testing.T) {
	f := newFixture(t)
	f.key("esc")
	f.key("h")
	t.Setenv("VISUAL", "true")
	cmd := f.m.updateHealth(keyPress("o"))
	if cmd == nil || f.m.mode != modeHealth {
		t.Fatalf("o must return a background command and stay in health, mode=%v", f.m.mode)
	}
	if msg, ok := cmd().(configEditedMsg); !ok || msg.err != nil {
		t.Fatalf("editor exit must report configEditedMsg without error, got %#v", msg)
	}
}
