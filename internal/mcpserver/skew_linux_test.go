package mcpserver_test

import (
	"bytes"
	"log/slog"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/ericfitz/agentmesh/internal/mcpserver"
	"github.com/ericfitz/agentmesh/internal/provenance"
	"github.com/ericfitz/agentmesh/internal/servertest"
)

type lockedBuf struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (l *lockedBuf) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.Write(p)
}
func (l *lockedBuf) String() string { l.mu.Lock(); defer l.mu.Unlock(); return l.b.String() }

// registerWithSkew registers with a server clock offset ahead of the client's
// by offset (negative: behind) and returns the result and the log text.
func registerWithSkew(t *testing.T, offset time.Duration) (map[string]any, string) {
	t.Helper()
	fixed := time.Date(2026, 12, 2, 12, 0, 0, 0, time.UTC)
	// The server's clock is offset ahead of the client's: the real server
	// reports its own time in the open result.
	e := newServerEnv(t, servertest.Options{Now: func() time.Time { return fixed.Add(offset) }})
	e.Now = func() time.Time { return fixed }
	buf := &lockedBuf{}
	r := startServer(t, e.testEnv, newFakeTable(), "test-client", func(o *mcpserver.Options) {
		o.Log = slog.New(slog.NewJSONHandler(buf, nil))
	})
	return r.must(t, "register", nil), buf.String()
}

func TestRegisterClockSkew(t *testing.T) {
	L := provenance.Leeway
	for _, c := range []struct {
		name   string
		offset time.Duration
		warn   string // substring of the warning; "" none
	}{
		{"within bounds", 20 * time.Second, ""},
		{"in sync", 0, ""},
		{"client behind by more than the leeway", 61 * time.Second, "postdated"},
		{"client ahead by more than the leeway", -61 * time.Second, "before_session"},
		{"boundary: exactly the leeway behind is no warning", L, ""},
		{"boundary: exactly the leeway ahead is no warning", -L, ""},
	} {
		t.Run(c.name, func(t *testing.T) {
			got, log := registerWithSkew(t, c.offset)
			if got["clock_skew_ms"] != float64(c.offset.Milliseconds()) {
				t.Errorf("clock_skew_ms = %v, want %d", got["clock_skew_ms"], c.offset.Milliseconds())
			}
			if _, ok := got["server_time"].(float64); !ok {
				t.Errorf("server_time = %v", got["server_time"])
			}
			w, _ := got["clock_warning"].(string)
			if c.warn == "" {
				if w != "" {
					t.Errorf("unexpected warning %q", w)
				}
				if !strings.Contains(log, `"msg":"clock skew"`) || strings.Contains(log, "above the leeway") {
					t.Errorf("log lacks the skew record, or warns: %s", log)
				}
				return
			}
			if !strings.Contains(w, c.warn) || !strings.Contains(w, "2026-12-02T12:00:00Z") {
				t.Errorf("warning = %q", w)
			}
			if !strings.Contains(log, "clock skew above the leeway") {
				t.Errorf("log lacks the warning record: %s", log)
			}
		})
	}
}
