package cli

import (
	"bytes"
	"context"
	"strings"
	"testing"
)

func TestSessionGrammarExits2(t *testing.T) {
	e := newTestEnv(t)
	ctx := context.Background()
	for _, args := range [][]string{
		nil,
		{"bogus"},
		{"open", "-cursor", "general"},
		{"open", "-cursor", "general=x"},
		{"open", "-cursor", "=5"},
		{"open", "-filter", "x"},
		{"open", "extra"},
		{"close"},
		{"close", "a", "b"},
		{"close", "-nope", "a"},
	} {
		var o, er bytes.Buffer
		if code := RunSession(ctx, args, e.Environ, strings.NewReader(""), &o, &er); code != 2 {
			t.Errorf("%v: exit %d, want 2 (stderr %q)", args, code, er.String())
		}
	}
	for _, args := range [][]string{{"-h"}, {"open", "-h"}, {"close", "-h"}} {
		var o, er bytes.Buffer
		if code := RunSession(ctx, args, e.Environ, strings.NewReader(""), &o, &er); code != 0 {
			t.Errorf("%v: exit %d, want 0", args, code)
		}
	}
}
