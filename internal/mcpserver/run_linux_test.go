package mcpserver_test

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/ericfitz/agentmesh/internal/procs"
	"github.com/ericfitz/agentmesh/internal/sessionstate"
)

func TestRunServesStdio(t *testing.T) {
	e := newServerEnv(t)
	// A stale file whose MCP server and harness are both dead is swept at start.
	if err := sessionstate.Write(e.DataDir, sessionstate.File{
		Session: "stale", Identity: "pat", Profile: "default", HarnessPID: 2147483000, MCPPID: 2147483001, Primary: true, OpenedAt: 1,
	}); err != nil {
		t.Fatal(err)
	}

	r, stderr := helperSession(t, e.testEnv)
	tools, err := r.CS.ListTools(context.Background(), nil)
	if err != nil || len(tools.Tools) != toolCount {
		t.Fatalf("tools/list: %v, %d tools", err, len(tools.Tools))
	}
	if _, err := sessionstate.Read(e.DataDir, "stale"); err == nil {
		t.Errorf("the stale state file was not swept")
	}
	reg := r.must(t, "register", nil)
	sid := str(reg, "session")
	f, err := sessionstate.Read(e.DataDir, sid)
	if err != nil {
		t.Fatal(err)
	}
	if f.HarnessClient != "claude-code" || f.HarnessClientVersion != "2.0.0" || !f.Primary || f.HarnessPID != os.Getpid() || f.MCPPID == 0 {
		t.Fatalf("state file: %+v", f)
	}
	if got := logFiles(t, e.testEnv); len(got) != 1 {
		t.Fatalf("log files while running: %v", got)
	}

	// A clean close keeps both the log file and the state file.
	if err := r.CS.Close(); err != nil {
		t.Logf("close: %v", err)
	}
	// The log file no longer signals the exit: wait for the server process.
	waitFor(t, "the first server to exit", func() bool {
		_, err := procs.System.StartTime(f.MCPPID)
		return err != nil
	})
	if got := logFiles(t, e.testEnv); len(got) != 1 {
		t.Fatalf("log files after a clean close: %v", got)
	}
	if _, err := sessionstate.Read(e.DataDir, sid); err != nil {
		t.Fatalf("state file after a clean close: %v", err)
	}
	if stderr.Len() != 0 {
		t.Errorf("the server wrote to stderr: %q", stderr.String())
	}

	// The restart under the same harness (this process) resumes the session.
	r2, stderr2 := helperSession(t, e.testEnv)
	got := r2.must(t, "register", nil)
	if got["resumed"] != true || str(got, "session") != sid {
		t.Fatalf("register after the restart: %v (first %v)", got, reg)
	}
	if stderr2.Len() != 0 {
		t.Errorf("the restarted server wrote to stderr: %q", stderr2.String())
	}
}

func TestRunSurvivesHarnessLookupFailure(t *testing.T) {
	e := newServerEnv(t)
	r, _ := helperSession(t, e.testEnv, "AGENTMESH_MCP_HELPER_TABLE=error")
	reg := r.must(t, "register", nil)
	f, err := sessionstate.Read(e.DataDir, str(reg, "session"))
	if err != nil {
		t.Fatal(err)
	}
	if f.HarnessPID != 0 || f.HarnessStart != 0 || f.MCPPID == 0 {
		t.Fatalf("state file with an unknown harness: %+v", f)
	}
	// With no harness a restart cannot identify its file, so it starts anew.
	_ = r.CS.Close()
	r2, _ := helperSession(t, e.testEnv, "AGENTMESH_MCP_HELPER_TABLE=error")
	got := r2.must(t, "register", nil)
	if got["resumed"] != false {
		t.Errorf("resumed without a harness: %v", got)
	}
}

func TestRunWritesDiagnosticLog(t *testing.T) {
	e := newServerEnv(t)
	r, stderr := helperSession(t, e.testEnv)
	sid := str(r.must(t, "register", nil), "session")
	sf, err := sessionstate.Read(e.DataDir, sid)
	if err != nil {
		t.Fatal(err)
	}
	files := logFiles(t, e.testEnv)
	if len(files) != 1 {
		t.Fatalf("log files while running: %v", files)
	}
	var text string
	waitFor(t, "the start line in the log", func() bool {
		b, err := os.ReadFile(files[0])
		text = string(b)
		return err == nil && strings.Contains(text, "started")
	})
	for _, line := range strings.Split(strings.TrimSpace(text), "\n") {
		var m map[string]any
		if err := json.Unmarshal([]byte(line), &m); err != nil {
			t.Fatalf("log line %q is not JSON: %v", line, err)
		}
		if m["kind"] != "mcp" {
			t.Errorf("log line without kind mcp: %s", line)
		}
	}
	if st, err := os.Stat(files[0]); err != nil || st.Mode().Perm() != 0o600 {
		t.Errorf("log mode: %v, %v", st, err)
	}
	_ = r.CS.Close()
	waitFor(t, "the server to exit", func() bool { _, err := procs.System.StartTime(sf.MCPPID); return err != nil })
	if got := logFiles(t, e.testEnv); len(got) != 1 {
		t.Fatalf("log files after a clean exit: %v", got)
	}
	if stderr.Len() != 0 {
		t.Errorf("the server wrote to stderr: %q", stderr.String())
	}
}

func TestStateFileRecordsLogFile(t *testing.T) {
	e := newServerEnv(t)
	r, _ := helperSession(t, e.testEnv)
	sid := str(r.must(t, "register", nil), "session")
	f, err := sessionstate.Read(e.DataDir, sid)
	if err != nil {
		t.Fatal(err)
	}
	files := logFiles(t, e.testEnv)
	if len(files) != 1 || f.LogFile != files[0] {
		t.Fatalf("state log_file %q, log files %v", f.LogFile, files)
	}
}

func TestLogFileFlag(t *testing.T) {
	e := newServerEnv(t)
	want := filepath.Join(t.TempDir(), "custom", "my.log")
	r, _ := helperSession(t, e.testEnv, "AGENTMESH_MCP_HELPER_LOGFILE="+want)
	sid := str(r.must(t, "register", nil), "session")
	f, err := sessionstate.Read(e.DataDir, sid)
	if err != nil {
		t.Fatal(err)
	}
	if f.LogFile != want {
		t.Fatalf("state log_file %q, want %q", f.LogFile, want)
	}
	waitFor(t, "the log at the flag path", func() bool {
		b, err := os.ReadFile(want)
		return err == nil && strings.Contains(string(b), "started")
	})
	if got := logFiles(t, e.testEnv); len(got) != 0 {
		t.Errorf("default log files with an explicit path: %v", got)
	}
}

func TestUnwritableLogFileStartsAnyway(t *testing.T) {
	e := newServerEnv(t)
	// A regular file stands where the directory must be: the path cannot be created.
	blocker := filepath.Join(t.TempDir(), "blocker")
	if err := os.WriteFile(blocker, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	bad := filepath.Join(blocker, "sub", "x.log")
	for name, env := range map[string]string{"flag": "AGENTMESH_MCP_HELPER_LOGFILE=" + bad, "env": "AGENTMESH_LOG_FILE=" + bad} {
		t.Run(name, func(t *testing.T) {
			r, stderr := helperSession(t, e.testEnv, env)
			sid := str(r.must(t, "register", nil), "session")
			f, err := sessionstate.Read(e.DataDir, sid)
			if err != nil {
				t.Fatal(err)
			}
			if f.LogFile != "" {
				t.Errorf("state log_file %q, want empty", f.LogFile)
			}
			if got := logFiles(t, e.testEnv); len(got) != 0 {
				t.Errorf("a log file appeared: %v", got)
			}
			_ = r.CS.Close()
			if stderr.Len() != 0 {
				t.Errorf("the server wrote to stderr: %q", stderr.String())
			}
		})
	}
}

func TestSweepRunsAtStart(t *testing.T) {
	e := newServerEnv(t)
	dir := filepath.Join(e.DataDir, "logs")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	dead := filepath.Join(dir, "mcp-2147483000.log")
	unknown := filepath.Join(dir, "mcp-2147483001.log") // the table cannot tell: kept
	other := filepath.Join(dir, "other.log")
	deadFresh := filepath.Join(dir, "mcp-2147483002.log") // gone, but younger than 7 days: kept
	old := time.Now().Add(-8 * 24 * time.Hour)
	for _, p := range []string{dead, unknown, other, deadFresh} {
		if err := os.WriteFile(p, []byte("x\n"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	for _, p := range []string{dead, unknown, other} {
		if err := os.Chtimes(p, old, old); err != nil {
			t.Fatal(err)
		}
	}
	r, _ := helperSession(t, e.testEnv, "AGENTMESH_MCP_HELPER_TABLE=sweep")
	r.must(t, "register", nil)
	if _, err := os.Stat(dead); !os.IsNotExist(err) {
		t.Errorf("gone pid's old log not swept: %v", err)
	}
	for _, p := range []string{unknown, other, deadFresh} {
		if _, err := os.Stat(p); err != nil {
			t.Errorf("%s was removed: %v", p, err)
		}
	}
	if got := logFiles(t, e.testEnv); len(got) != 3 { // own + the unknown pid's + the fresh gone pid's
		t.Errorf("log files: %v", got)
	}
}

func TestStateFileRecordsAbsoluteLogFile(t *testing.T) {
	e := newServerEnv(t)
	rel := filepath.Join("relative-logs", "my.log")
	r, _ := helperSession(t, e.testEnv, "AGENTMESH_MCP_HELPER_LOGFILE="+rel)
	sid := str(r.must(t, "register", nil), "session")
	f, err := sessionstate.Read(e.DataDir, sid)
	if err != nil {
		t.Fatal(err)
	}
	if !filepath.IsAbs(f.LogFile) || filepath.Base(f.LogFile) != "my.log" {
		t.Fatalf("state log_file %q is not the absolute path", f.LogFile)
	}
}

func logFiles(t *testing.T, e *testEnv) []string {
	t.Helper()
	m, err := filepath.Glob(filepath.Join(e.DataDir, "logs", "mcp-*.log"))
	if err != nil {
		t.Fatal(err)
	}
	return m
}

func waitFor(t *testing.T, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		if cond() {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for %s", what)
}
