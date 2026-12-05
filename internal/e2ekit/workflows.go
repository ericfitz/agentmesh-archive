package e2ekit

// The Arazzo workflow run (moved from internal/e2e/workflows_test.go by ADR
// 0030 plan 3 Task 27): the workflows of api/arazzo.yaml (the journeys of
// docs/journeys.md as fifteen workflows), each run against its target or
// targets. Every request crosses the caller's validating proxy, so the
// caller's final violation and Skipped checks cover these responses too.

import (
	"context"
	"crypto"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"path/filepath"
	"testing"
	"time"

	"github.com/ericfitz/agentmesh/internal/arazzotest"
	"github.com/ericfitz/agentmesh/internal/auth/assertion"
	"github.com/ericfitz/agentmesh/internal/auth/keys"
)

// inboundText is the literal of api/arazzo.yaml's bridges-inbound-remove
// history criterion; outboundText the one of bridges' send-outbound content.
const (
	outboundText = "hello slack from arazzo"
	inboundText  = "hello bus from slack"
)

// wfRunner runs workflows of the repository document against one server, one
// Runner per target (bearers do not cross targets and dependsOn is checked per
// Runner).
type wfRunner struct {
	r        *arazzotest.Runner
	audience string
	prefix   string // "" or "slack:"
	ran      map[string]bool
}

// run runs one workflow as a subtest named name; a failure ends the sequence,
// since later workflows depend on earlier outputs.
func (w *wfRunner) run(t *testing.T, name, id string, in map[string]any) map[string]any {
	t.Helper()
	var out map[string]any
	if w.ran == nil {
		w.ran = map[string]bool{}
	}
	w.ran[id] = true
	ok := t.Run(w.prefix+name, func(t *testing.T) {
		res, err := w.r.Run(context.Background(), id, in)
		if err != nil {
			t.Fatalf("workflow %s: %v", id, err)
		}
		out = res.Outputs
	})
	if !ok {
		t.FailNow()
	}
	return out
}

// freshKeyJWK generates an EdDSA key and returns it with its key id and the
// public JWK as the server emits it (keys.ToJWK), decoded to a JSON object.
func freshKeyJWK(t testing.TB) (crypto.Signer, string, map[string]any) {
	t.Helper()
	key, err := keys.Generate(keys.EdDSA)
	if err != nil {
		t.Fatal(err)
	}
	kid, err := keys.KID(key.Public())
	if err != nil {
		t.Fatal(err)
	}
	jwk, err := keys.ToJWK(key.Public(), kid)
	if err != nil {
		t.Fatal(err)
	}
	raw, err := json.Marshal(jwk)
	if err != nil {
		t.Fatal(err)
	}
	var pub map[string]any
	if err := json.Unmarshal(raw, &pub); err != nil {
		t.Fatal(err)
	}
	return key, kid, pub
}

// register runs register-and-login for a new identity with a fresh enrollment
// token and returns its access token.
func (w *wfRunner) register(t *testing.T, identity, enrollmentToken string) string {
	t.Helper()
	tok, _, _ := w.registerWithKey(t, identity, enrollmentToken)
	return tok
}

// registerWithKey is register that also returns the identity's key and kid, so
// a test can sign a further assertion for it.
func (w *wfRunner) registerWithKey(t *testing.T, identity, enrollmentToken string) (string, crypto.Signer, string) {
	t.Helper()
	key, kid, pub := freshKeyJWK(t)
	ca, err := assertion.Sign(assertion.Input{Identity: identity, Audience: w.audience, Key: key, KID: kid, Now: time.Now()})
	if err != nil {
		t.Fatal(err)
	}
	out := w.run(t, "register-and-login/"+identity, "register-and-login", map[string]any{
		"identity": identity, "public_key_jwk": pub, "enrollment_token": enrollmentToken, "client_assertion": ca,
	})
	tok, _ := out["access_token"].(string)
	if tok == "" {
		t.Fatalf("register-and-login %s: no access_token in %v", identity, out)
	}
	return tok, key, kid
}

func str(t *testing.T, out map[string]any, name string) string {
	t.Helper()
	s, ok := out[name].(string)
	if !ok || s == "" {
		t.Fatalf("output %s = %v, want a non-empty string", name, out[name])
	}
	return s
}

// Workflow is one workflow of api/arazzo.yaml with the targets it runs on, in
// run order.
type Workflow struct {
	ID      string
	Targets []string // "image", "seam"
	run     func(c *wfCtx, target string)
}

// wfCtx is what the workflows share: the runners and the values an earlier
// workflow leaves for a later one.
type wfCtx struct {
	t       *testing.T
	runners map[string]*wfRunner
	tg      map[string]*Target

	// image target
	ann, bob, root string
	// seam target
	jroot, humanID, slackID, humanBearer, agent string
	seq                                         any
	boot                                        map[string]any
}

// Workflows is the fifteen workflows of api/arazzo.yaml in run order: the
// image target's first journeys, then the seam target's (the bridges and the
// three human journeys), the signing-key rotation last on the image target
// (it revokes the leaf that signed the other bearers).
func Workflows() []Workflow {
	const image, seam = "image", "seam"
	return []Workflow{
		{ID: "register-and-login", Targets: []string{image, seam}, run: func(c *wfCtx, tg string) {
			w, t := c.runners[tg], c.t
			if tg == image {
				c.ann = w.register(t, "arazzo-ann", c.tg[tg].EnrollmentToken(t))
				c.bob = w.register(t, "arazzo-bob", c.tg[tg].EnrollmentToken(t))
				c.root = w.register(t, "arazzo-root", c.tg[tg].EnrollmentToken(t))
				c.tg[tg].MustAdmin(t, "admins", "add", "-identity", "arazzo-root")
				return
			}
			c.jroot = w.register(t, "arazzo-j9-root", c.tg[tg].EnrollmentToken(t))
			c.tg[tg].MustAdmin(t, "admins", "add", "-identity", "arazzo-j9-root")
		}},
		{ID: "send-receive-ack", Targets: []string{image}, run: func(c *wfCtx, tg string) {
			c.runners[tg].run(c.t, "send-receive-ack", "send-receive-ack", map[string]any{"bearer": c.ann, "peer_bearer": c.bob, "channel": "arazzo-inbox"})
		}},
		{ID: "memories", Targets: []string{image}, run: func(c *wfCtx, tg string) {
			c.runners[tg].run(c.t, "memories", "memories", map[string]any{"bearer": c.ann, "channel": "arazzo-memories"})
		}},
		{ID: "task-claim-complete", Targets: []string{image}, run: func(c *wfCtx, tg string) {
			c.runners[tg].run(c.t, "task-claim-complete", "task-claim-complete", map[string]any{"bearer": c.ann, "channel": "arazzo-tasks"})
		}},
		{ID: "task-list-maintain", Targets: []string{image}, run: func(c *wfCtx, tg string) {
			c.runners[tg].run(c.t, "task-list-maintain", "task-list-maintain", map[string]any{"bearer": c.ann, "channel": "arazzo-plan", "identity": "arazzo-ann"})
		}},
		{ID: "admin-bootstrap", Targets: []string{image, seam}, run: func(c *wfCtx, tg string) {
			w, t := c.runners[tg], c.t
			if tg == image {
				w.run(t, "admin-bootstrap", "admin-bootstrap", map[string]any{
					"admin_bearer": c.root, "scope": "arazzo-fx", "agent_name": "arazzo-fx-coder", "human_email": "arazzo-human@example.test"})
				return
			}
			c.boot = w.run(t, "admin-bootstrap", "admin-bootstrap", map[string]any{
				"admin_bearer": c.jroot, "scope": "j9wf", "agent_name": "j9wf-coder", "human_email": "j9@example.test"})
			c.humanID = str(t, c.boot, "human_identity")
		}},
		{ID: "search-history", Targets: []string{image}, run: func(c *wfCtx, tg string) {
			c.runners[tg].run(c.t, "search-history", "search-history", map[string]any{"bearer": c.ann, "channel": "arazzo-search"})
		}},
		{ID: "agent-status", Targets: []string{image}, run: func(c *wfCtx, tg string) {
			c.runners[tg].run(c.t, "agent-status", "agent-status", map[string]any{"bearer": c.ann, "identity": "arazzo-ann"})
		}},
		{ID: "channel-access", Targets: []string{image}, run: func(c *wfCtx, tg string) {
			c.runners[tg].run(c.t, "channel-access", "channel-access", map[string]any{
				"bearer": c.ann, "identity": "arazzo-ann", "peer_bearer": c.bob, "peer_identity": "arazzo-bob",
				"channel": "arazzo-acl", "new_name": "arazzo-acl-renamed"})
		}},
		// The rotation needs the human claim (ADR 0019 Decision 28): the
		// workflow runs as the target's human administrator and, the rotation
		// having revoked the leaf that signed its bearer, signs in again with a
		// second provider token (Plan ruling 30).
		{ID: "signing-key-rotation", Targets: []string{image}, run: func(c *wfCtx, tg string) {
			h := c.tg[tg].Human
			c.runners[tg].run(c.t, "signing-key-rotation", "signing-key-rotation", map[string]any{
				"admin_bearer": h.HumanBearer(c.t, h.HumanAdmin), "subject_token": h.ProviderToken(c.t, h.HumanAdmin), "channel": "arazzo-rotation"})
		}},
		{ID: "bridges", Targets: []string{seam}, run: func(c *wfCtx, tg string) {
			t, target := c.t, c.tg[tg]
			target.Slack.AddUser("U2", "T1", "j9@example.test", "J9")
			br := c.runners[tg].run(t, "bridges", "bridges", map[string]any{
				"admin_bearer": c.jroot, "admin_identity": "arazzo-j9-root", "scope": str(t, c.boot, "scope"),
				"channel": "j9wf-room", "slack_name": "j9wf-room", "human_identity": c.humanID})
			c.slackID = str(t, br, "slack_channel_id")
			c.seq = br["seq"]
		}},
		{ID: "bridges-inbound-remove", Targets: []string{seam}, run: func(c *wfCtx, tg string) {
			t, target := c.t, c.tg[tg]
			// Between the two halves: the outbound text reaches Slack, then the
			// Slack user answers and the bridge appends the answer as the
			// human's.
			WaitFor(t, func() string { return "an outbound post containing " + outboundText }, 20*time.Second, 100*time.Millisecond, func() bool {
				return target.Slack.Posted(c.slackID, outboundText)
			})
			target.Slack.Say(c.slackID, "U2", inboundText)
			WaitFor(t, func() string { return "the inbound message in history" }, 20*time.Second, 200*time.Millisecond, func() bool {
				req, err := http.NewRequest(http.MethodGet, fmt.Sprintf("%s/v1/channels/j9wf-room/messages?after=%v", target.URL, c.seq), nil)
				if err != nil {
					t.Fatal(err)
				}
				req.Header.Set("Authorization", "Bearer "+c.jroot)
				resp, err := (&http.Client{Timeout: 5 * time.Second}).Do(req)
				if err != nil {
					return false
				}
				defer func() { _ = resp.Body.Close() }()
				b, _ := io.ReadAll(resp.Body)
				var ms []struct {
					Sender     string `json:"sender"`
					SenderKind string `json:"sender_kind"`
					Content    string `json:"content"`
				}
				if resp.StatusCode != http.StatusOK || json.Unmarshal(b, &ms) != nil {
					return false
				}
				for _, m := range ms {
					if m.Content == inboundText && m.Sender == c.humanID && m.SenderKind == "human" {
						return true
					}
				}
				return false
			})
			c.runners[tg].run(t, "bridges-inbound-remove", "bridges-inbound-remove", map[string]any{
				"admin_bearer": c.jroot, "channel": "j9wf-room", "after": c.seq})
		}},
		// The human journeys (J12 to J14) run on the seam target, which never
		// rotates: the human's reply is a signed message, and the rotation of
		// the image target reports and revokes the messages of the leaf it
		// replaces. The person is admitted on the host first (a users entry),
		// then signs in through the target's fake provider.
		{ID: "human-sign-in", Targets: []string{seam}, run: func(c *wfCtx, tg string) {
			t, target := c.t, c.tg[tg]
			const humanEmail = "arazzo-human@e2e.test"
			target.MustAdmin(t, "-set", target.Human.Issuers, "users", "add", "-issuer", "corp", "-email", humanEmail)
			_, _, humanJWK := freshKeyJWK(t)
			signIn := c.runners[tg].run(t, "human-sign-in", "human-sign-in", map[string]any{
				"subject_token": target.Human.ProviderToken(t, humanEmail), "second_subject_token": target.Human.ProviderToken(t, humanEmail),
				"identity": humanEmail, "public_key_jwk": humanJWK, "enrollment_token": target.EnrollmentToken(t)})
			c.humanBearer = str(t, signIn, "access_token")
			c.agent = c.runners[tg].register(t, "arazzo-j13-agent", target.EnrollmentToken(t))
		}},
		{ID: "human-follow-bus", Targets: []string{seam}, run: func(c *wfCtx, tg string) {
			c.runners[tg].run(c.t, "human-follow-bus", "human-follow-bus", map[string]any{
				"agent_bearer": c.agent, "human_bearer": c.humanBearer, "channel": "j13-room", "memory_channel": "j13-memory"})
		}},
		{ID: "human-answer-agent", Targets: []string{seam}, run: func(c *wfCtx, tg string) {
			c.runners[tg].run(c.t, "human-answer-agent", "human-answer-agent", map[string]any{
				"agent_bearer": c.agent, "human_bearer": c.humanBearer, "channel": "j14-room"})
		}},
	}
}

// RunWorkflows runs ws against targets (a name, "image" or "seam", to a
// server) as the subtests of t, in order, and fails when a workflow of
// api/arazzo.yaml is in neither ws nor run.
func RunWorkflows(t *testing.T, ws []Workflow, targets map[string]*Target) {
	t.Helper()
	root, err := RepoRoot()
	if err != nil {
		t.Fatal(err)
	}
	doc, err := arazzotest.Load(filepath.Join(root, "api", "arazzo.yaml"))
	if err != nil {
		t.Fatalf("Load(api/arazzo.yaml): %v", err)
	}
	c := &wfCtx{t: t, runners: map[string]*wfRunner{}, tg: targets}
	for name, tg := range targets {
		w := &wfRunner{r: &arazzotest.Runner{Doc: doc, BaseURL: tg.URL, Log: t.Logf}, audience: tg.URL}
		if name == "seam" {
			w.prefix = "slack:"
		}
		c.runners[name] = w
	}
	for _, wf := range ws {
		for _, name := range wf.Targets {
			if targets[name] == nil {
				t.Fatalf("workflow %s names target %q, which the caller did not supply", wf.ID, name)
			}
			wf.run(c, name)
		}
	}
	// Every workflow of the document ran against some target.
	for _, wf := range doc.Workflows {
		ran := false
		for _, w := range c.runners {
			ran = ran || w.ran[wf.ID]
		}
		if !ran {
			t.Errorf("workflow %s of api/arazzo.yaml was run against no target", wf.ID)
		}
	}
}
