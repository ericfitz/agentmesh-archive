package cli

import (
	"regexp"
	"strings"
	"testing"
)

func TestSubagentName(t *testing.T) {
	for in, re := range map[string]string{
		"general-purpose":       `^general-purpose-[0-9a-f]{4}$`,
		"Code Reviewer":         `^code-reviewer-[0-9a-f]{4}$`,
		"":                      `^subagent-[0-9a-f]{4}$`,
		"!!!":                   `^subagent-[0-9a-f]{4}$`,
		strings.Repeat("a", 60): `^a{40}-[0-9a-f]{4}$`,
	} {
		if got := subagentName(in); !regexp.MustCompile(re).MatchString(got) {
			t.Errorf("subagentName(%q) = %q, want %s", in, got, re)
		}
	}
	if a, b := subagentName("x"), subagentName("x"); a == b {
		t.Errorf("two names for one type are equal: %s", a)
	}
}
