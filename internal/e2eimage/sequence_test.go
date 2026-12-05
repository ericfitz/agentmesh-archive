//go:build e2eimage

package e2eimage_test

import (
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/ericfitz/agentmesh/internal/sessionstate"
)

func TestSection24Sequence(t *testing.T) {
	parent := t // long-lived processes belong to the test, not to a step
	homeA, homeB := fx.homeA, fx.homeB
	var (
		s1, s2     sessionInfo
		waiter     *proc
		watcher    *proc
		seq1       int64
		hookLogErr string
	)
	var (
		batch1   string // the batch of step 7, acknowledged in step 8
		mcp2     *mcpProc
		mcpSess  string
		mcpBatch string
		mcpName  string

		humanSeq1 int64  // the human message of step 13
		humanSeq2 int64  // the tampered one of step 14
		stepBatch string // the batch step 13 and 14 hand on
	)
	steps := []struct {
		name string
		fn   func(t *testing.T)
	}{
		{"0-server", func(t *testing.T) {
			if !strings.Contains(fx.listening, "registration enrollment") {
				t.Fatalf("listening line %q lacks 'registration enrollment'", fx.listening)
			}
			if fx.port == "" || fx.port == "0" {
				t.Fatalf("no port in %q", fx.listening)
			}
			for i, tk := range fx.tokens {
				if !strings.HasPrefix(tk, "abe_") {
					t.Fatalf("token %d is %q", i, tk)
				}
			}
		}},
		{"1-register", func(t *testing.T) {
			for name, r := range map[string]result{"pat": fx.regPat, "sam": fx.regSam, "kim with a token": fx.regKimControl} {
				if r.Code != 0 {
					t.Fatalf("register %s: exit %d, stdout %q, stderr %q", name, r.Code, r.Stdout, r.Stderr)
				}
			}
			cfg, err := os.ReadFile(filepath.Join(configDir(homeA), "config.json"))
			if err != nil || !strings.Contains(string(cfg), `"lab"`) {
				t.Fatalf("config.json under host A: %v, %q", err, cfg)
			}
			cred := filepath.Join(configDir(homeA), "credentials", "lab", "pat")
			fi, err := os.Stat(cred)
			if err != nil {
				t.Fatal(err)
			}
			if fi.Mode().Perm() != 0o600 {
				t.Fatalf("credential file %s has mode %v, want 0600", cred, fi.Mode().Perm())
			}
			if r := fx.regKimNoToken; r.Code != 1 || !strings.Contains(r.Stderr, "forbidden") {
				t.Fatalf("register without a token: exit %d, stderr %q, want 1 and forbidden", r.Code, r.Stderr)
			}
			if _, err := os.Stat(filepath.Join(configDir(homeA), "credentials", "lab", "kim")); err == nil {
				t.Fatal("a refused registration left a credential file")
			}
		}},
		{"2-token", func(t *testing.T) {
			r := mustRun(t, homeA, "login", "-profile", "lab", "-identity", "pat")
			if !strings.Contains(r.Stdout, "logged in as pat") {
				t.Fatalf("login printed %q", r.Stdout)
			}
			if _, err := os.Stat(filepath.Join(dataDir(homeA), "tokens", "lab", "pat.json")); err != nil {
				t.Fatalf("no token cache under host A's data dir: %v", err)
			}
		}},
		{"3-open-session", func(t *testing.T) {
			s1 = openSession(t, homeA, "pat")
			s2 = openSession(t, homeA, "pat")
			if s1.ResumeToken == "" || s2.ResumeToken == "" {
				t.Fatal("no resume token")
			}
			// sessions.DisplayName: <identity>, <identity>-2, ... for hintless
			// sessions, counting the identity's open ones; nothing has opened a
			// pat session before this test.
			if s1.DisplayName != "pat" || s2.DisplayName != "pat-2" {
				t.Fatalf("display names %q and %q, want pat and pat-2", s1.DisplayName, s2.DisplayName)
			}
		}},
		{"4-watch", func(t *testing.T) {
			waiter = startProc(parent, homeA, "wait", "-profile", "lab", "-identity", "pat", "-session", s1.Session, "-timeout", "30s")
			watcher = startProc(parent, homeA, "watch", "-profile", "lab", "-identity", "pat", "-session", s2.Session)
		}},
		{"5-send-from-another-identity", func(t *testing.T) {
			time.Sleep(300 * time.Millisecond)
			seq1 = sendAs(t, homeB, "sam", "hello from sam", "-subject", "e2e", "-key", "e2e-1")
		}},
		{"6-wake", func(t *testing.T) {
			code, ok := waiter.Exited(5 * time.Second)
			if !ok || code != 0 {
				t.Fatalf("wait: exited %v with code %d, stdout %q, stderr %q", ok, code, waiter.Out.String(), waiter.Errb.String())
			}
			want := fmt.Sprintf("{\"seq\":%d,\"count\":1,\"channels\":[\"general\"]}\n", seq1)
			if waiter.Out.String() != want {
				t.Fatalf("wait printed %q, want %q", waiter.Out.String(), want)
			}
			lines := watcher.WaitLines(1, 5*time.Second)
			wantLine := "agentmesh: 1 new message(s) for " + s2.DisplayName + " on general; call receive"
			if len(lines) != 1 || lines[0] != wantLine {
				t.Fatalf("watch printed %q, want exactly %q", watcher.Out.String(), wantLine)
			}
			time.Sleep(time.Second)
			if !watcher.Running() {
				t.Fatalf("watch exited %d after its wake line: stderr %q", watcher.Code, watcher.Errb.String())
			}
		}},
		{"7-receive", func(t *testing.T) {
			r := receiveOn(t, homeA, s1.Session, "")
			if len(r.Messages) != 1 || r.Messages[0].Subject != "e2e" || r.Messages[0].Seq != seq1 || r.Messages[0].Sender != "sam" || r.Batch == "" {
				t.Fatalf("receive: %+v", r)
			}
			batch1 = r.Batch
		}},
		{"8-ack", func(t *testing.T) {
			batch := batch1
			if batch == "" {
				t.Fatal("no batch from step 7")
			}
			r := receiveOn(t, homeA, s1.Session, batch)
			if len(r.Messages) != 0 || r.AckIgnored {
				t.Fatalf("receive -ack: %+v, want no messages and ack_ignored false", r)
			}
			// -no-ack here is accepted and has no effect with -session.
			again := mustRun(t, homeA, "receive", "-profile", "lab", "-identity", "pat", "-session", s1.Session, "-no-ack")
			var rc receipt
			decode(t, again.Stdout, &rc)
			if len(rc.Messages) != 0 {
				t.Fatalf("a further receive returned %+v: the batch is not consumed", rc)
			}
		}},
		{"9-stale-bearer-refreshes", func(t *testing.T) {
			path := filepath.Join(dataDir(homeA), "tokens", "lab", "pat.json")
			b, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			var entry map[string]any
			decode(t, string(b), &entry)
			old, _ := entry["access_token"].(string)
			// A bearer the server refuses: the real one with a changed signature. The server answers 401, and the
			// client refreshes once and retries (it cannot forge a foreign issuer's bearer here: the issuer is
			// server-only code).
			i := strings.LastIndex(old, ".")
			if i < 0 || len(old)-i < 20 {
				t.Fatalf("the cached bearer %q is not a compact JWS", old)
			}
			pos := i + 10 // inside the signature, clear of the padding bits at its end
			repl := "A"
			if old[pos] == 'A' {
				repl = "B"
			}
			forged := old[:pos] + repl + old[pos+1:]
			entry["access_token"] = forged
			nb, err := json.Marshal(entry)
			if err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(path, nb, 0o600); err != nil {
				t.Fatal(err)
			}
			mustRun(t, homeA, "channels", "list", "-profile", "lab", "-identity", "pat")
			after, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			var e2 map[string]any
			decode(t, string(after), &e2)
			if got, _ := e2["access_token"].(string); got == forged || got == "" {
				t.Fatalf("the cache still holds the forged bearer (old token %q)", old)
			}
		}},
		{"10-mcp-over-stdio", func(t *testing.T) {
			p := spawnMCP(parent, homeA)
			parent.Cleanup(func() { _ = p.cs.Close() })
			var reg registered
			p.call(t, "register", map[string]any{}, &reg)
			if reg.DisplayName != "pat-3" || reg.Resumed {
				t.Fatalf("register: %+v, want pat-3 and not resumed (S and S2 are still open)", reg)
			}
			st, err := sessionstate.Read(dataDir(homeA), reg.Session)
			if err != nil {
				t.Fatal(err)
			}
			if st.HarnessPID != os.Getpid() || st.HarnessClient != "claude-code" {
				t.Fatalf("state file: harness_pid %d (test %d), harness_client %q", st.HarnessPID, os.Getpid(), st.HarnessClient)
			}
			sendAs(t, homeB, "sam", "second from sam", "-subject", "e2e-2", "-key", "e2e-2")
			var rc receipt
			p.call(t, "receive", map[string]any{"session": reg.Session}, &rc)
			if len(rc.Messages) != 1 || rc.Messages[0].Subject != "e2e-2" || rc.Batch == "" {
				t.Fatalf("mcp receive: %+v", rc)
			}
			if err := p.cs.Close(); err != nil {
				t.Logf("closing the first mcp client: %v", err)
			}
			if _, err := os.Stat(filepath.Join(dataDir(homeA), "sessions", reg.Session+".json")); err != nil {
				t.Fatalf("the state file is gone after a clean exit: %v", err)
			}
			// Restart: the same primary session resumes (Decision 79).
			p2 := spawnMCP(parent, homeA)
			parent.Cleanup(func() { _ = p2.cs.Close() })
			var again registered
			p2.call(t, "register", map[string]any{}, &again)
			if !again.Resumed || again.Session != reg.Session {
				t.Fatalf("restart register: %+v, want resumed session %s", again, reg.Session)
			}
			st2, err := sessionstate.Read(dataDir(homeA), reg.Session)
			if err != nil {
				t.Fatal(err)
			}
			if st2.MCPPID != p2.cmd.Process.Pid || st2.MCPPID == st.MCPPID {
				t.Fatalf("state file mcp_pid %d, want the new process %d (old %d)", st2.MCPPID, p2.cmd.Process.Pid, st.MCPPID)
			}
			// Hand the open MCP process and the batch to step 11.
			mcp2, mcpSess, mcpBatch, mcpName = p2, reg.Session, rc.Batch, reg.DisplayName
		}},
		{"11-stop-hook", func(t *testing.T) {
			if mcp2 == nil {
				t.Fatal("no mcp process from step 10")
			}
			sendAs(t, homeB, "sam", "third from sam", "-subject", "e2e-3", "-key", "e2e-3")
			readHookLogs := func() []byte { // hook-<pid>.log of every hook process
				var all []byte
				m, _ := filepath.Glob(filepath.Join(dataDir(homeA), "logs", "hook-*.log"))
				for _, f := range m {
					b, _ := os.ReadFile(f)
					all = append(all, b...)
				}
				return all
			}
			var r result
			for attempt := range 2 {
				if attempt > 0 {
					time.Sleep(200 * time.Millisecond)
				}
				r = runIn(homeA, `{"stop_hook_active":false}`, "stop-hook")
				if strings.TrimSpace(r.Stdout) != "" {
					break
				}
			}
			hookLogErr = string(readHookLogs())
			var out struct {
				Decision string `json:"decision"`
				Reason   string `json:"reason"`
			}
			if err := json.Unmarshal([]byte(r.Stdout), &out); err != nil {
				t.Fatalf("stop-hook: exit %d, stdout %q, stderr %q, hook log %q", r.Code, r.Stdout, r.Stderr, hookLogErr)
			}
			if r.Code != 0 || out.Decision != "block" ||
				!strings.Contains(out.Reason, "1 new message(s) for "+mcpName) || !strings.Contains(out.Reason, "background `agentmesh wait`") {
				t.Fatalf("stop-hook: exit %d, %+v, hook log %q", r.Code, out, hookLogErr)
			}
			if !strings.HasPrefix(out.Reason, "Agentmesh: you have no status; call set_status. ") {
				t.Fatalf("stop-hook with no status: reason %q lacks the nudge prefix", out.Reason)
			}
			logBefore := hookLogErr
			// Receive and ack through the MCP client; the hook then stays silent.
			var rc receipt
			mcp2.call(t, "receive", map[string]any{"session": mcpSess, "ack": mcpBatch}, &rc)
			if len(rc.Messages) != 1 || rc.Messages[0].Subject != "e2e-3" || rc.Batch == "" {
				t.Fatalf("mcp receive with ack: %+v", rc)
			}
			var last receipt
			mcp2.call(t, "receive", map[string]any{"session": mcpSess, "ack": rc.Batch}, &last)
			if len(last.Messages) != 0 || last.AckIgnored {
				t.Fatalf("mcp ack: %+v", last)
			}
			// With a fresh status the hook has nothing to nudge about.
			mcp2.call(t, "set_status", map[string]any{"session": mcpSess, "tag": "idle", "text": "e2e stop-hook check"}, new(json.RawMessage))
			silent := runIn(homeA, `{"stop_hook_active":false}`, "stop-hook")
			if silent.Code != 0 || silent.Stdout != "" {
				t.Fatalf("stop-hook after the ack: exit %d, stdout %q", silent.Code, silent.Stdout)
			}
			lg := readHookLogs()
			if string(lg) != logBefore {
				t.Fatalf("the silent hook fell open: hook log grew from %q to %q", logBefore, lg)
			}
		}},
		{"12-watch-ends-only-by-signal", func(t *testing.T) {
			if !watcher.Running() {
				t.Fatalf("watch exited %d before the signal: stderr %q", watcher.Code, watcher.Errb.String())
			}
			before := watcher.Out.String()
			watcher.Signal(syscall.SIGTERM)
			code, ok := watcher.Exited(5 * time.Second)
			if !ok || code != 3 {
				t.Fatalf("watch after SIGTERM: exited %v with code %d, stderr %q", ok, code, watcher.Errb.String())
			}
			if watcher.Out.String() != before {
				t.Fatalf("watch printed after the signal: %q, was %q", watcher.Out.String(), before)
			}
		}},
		{"13-human-message-verified", func(t *testing.T) {
			if mcp2 == nil {
				t.Fatal("no mcp process from step 10")
			}
			humanSeq1 = humanSend(t, fx.HumanFx, "general", "human one, signed by the server")
			var rc humanReceipt
			mcp2.call(t, "receive", map[string]any{"session": mcpSess}, &rc)
			if len(rc.Messages) != 1 || len(rc.Dropped) != 0 {
				t.Fatalf("receive after a human message: %+v", rc)
			}
			m := rc.Messages[0]
			if m.Seq != humanSeq1 || m.SenderKind != "human" || m.Origin.Email != fx.HumanAdmin || m.InContext == nil || !*m.InContext {
				t.Fatalf("human message as the agent sees it: %+v, want seq %d, human, email %s, in_context true", m, humanSeq1, fx.HumanAdmin)
			}
			stepBatch = rc.Batch
		}},
		{"14-tampered-human-row-dropped", func(t *testing.T) {
			secret := "human two, content that must not appear"
			humanSeq2 = humanSend(t, fx.HumanFx, "general", secret)
			tamperSigned(t, fx.dep, humanSeq2)
			var rc humanReceipt
			mcp2.call(t, "receive", map[string]any{"session": mcpSess, "ack": stepBatch}, &rc)
			if len(rc.Messages) != 0 || len(rc.Dropped) != 1 || rc.Dropped[0].Seq != humanSeq2 || rc.Dropped[0].Reason != "bad_signature" || rc.Batch == "" {
				t.Fatalf("receive after a tampered row: %+v, want one dropped entry for seq %d with bad_signature and a batch", rc, humanSeq2)
			}
			if strings.Contains(rc.raw, secret) || strings.Contains(rc.raw, `"signed":`) || strings.Contains(rc.raw, `"certificate":`) {
				t.Fatalf("the dropped message leaked into the result: %s", rc.raw)
			}
			stepBatch = rc.Batch
		}},
		{"15-rewound-human-message-silent", func(t *testing.T) {
			var drained humanReceipt
			mcp2.call(t, "receive", map[string]any{"session": mcpSess, "ack": stepBatch}, &drained)
			if len(drained.Messages) != 0 || len(drained.Dropped) != 0 || drained.AckIgnored {
				t.Fatalf("acknowledging the tampered batch: %+v", drained)
			}
			mcp2.call(t, "unsubscribe", map[string]any{"session": mcpSess, "channel": "general"}, new(json.RawMessage))
			// The unsubscribe dropped the session's cursor on the channel (issue
			// #68); the new subscription starts the session at its own mark.
			mcp2.call(t, "subscribe", map[string]any{"session": mcpSess, "channel": "general", "from": "oldest"}, new(json.RawMessage))
			var rc humanReceipt
			mcp2.call(t, "receive", map[string]any{"session": mcpSess}, &rc)
			agents := 0
			for _, m := range rc.Messages {
				if m.SenderKind == "human" || m.Seq == humanSeq1 {
					t.Fatalf("the rewound receive shows the human message again: %s", rc.raw)
				}
				if m.Subject == "e2e-2" || m.Subject == "e2e-3" {
					agents++
				}
			}
			if agents != 2 {
				t.Fatalf("the rewound receive shows %d of the agent messages e2e-2 and e2e-3: %s", agents, rc.raw)
			}
			// A drop is reported each time it is delivered and never enters the seen
			// set (spec 4.11, 4.12): the tampered row comes back as one entry.
			tampered := 0
			for _, d := range rc.Dropped {
				if d.Seq == humanSeq1 {
					t.Fatalf("an entry for the delivered human message: %s", rc.raw)
				}
				if d.Seq == humanSeq2 && d.Reason == "bad_signature" {
					tampered++
				}
			}
			if tampered != 1 || len(rc.Dropped) != 1 {
				t.Fatalf("the rewound receive's dropped list: %s, want exactly one bad_signature entry for seq %d", rc.raw, humanSeq2)
			}
			// Acknowledge everything the rewind brought back, so the identity's mark
			// is where the later tests expect it (they open sessions at it).
			for ack, n := rc.Batch, 0; ack != ""; n++ {
				if n > 20 {
					t.Fatal("still receiving after 20 batches")
				}
				var more humanReceipt
				mcp2.call(t, "receive", map[string]any{"session": mcpSess, "ack": ack}, &more)
				ack = more.Batch
			}
			// The in-process rotation workflow (api/arazzo.yaml) wants a leaf that
			// has signed no human message, so the administrator renews the leaf now.
			status, body := authedCall(t, fx.URL(), fx.HumanBearer(t, fx.HumanAdmin), http.MethodPost, "/v1/admin/signing-keys/rotate", "")
			if status != http.StatusOK {
				t.Fatalf("rotate after the human steps: %d %v", status, body)
			}
		}},
	}
	// The steps are subtests in this order. A step that fails ends the test:
	// the later ones depend on its state.
	for _, st := range steps {
		if !t.Run(st.name, st.fn) {
			t.FailNow()
		}
	}
}
