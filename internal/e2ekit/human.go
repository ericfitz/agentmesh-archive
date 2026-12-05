package e2ekit

import (
	"context"
	"encoding/json"
	"fmt"
	"regexp"
	"strings"
	"sync"
	"testing"

	"github.com/ericfitz/agentmesh/internal/bus/remote"
	"github.com/ericfitz/agentmesh/internal/gen"
	"github.com/ericfitz/agentmesh/internal/oidctest"
)

// HumanFx is what a server under test shares for a human administrator (ADR
// 0019 spec 2 section 9): one fake provider named in the server's issuers
// setting and one email on the users and admins lists before any sign-in. The
// provider starts in TestMain, where there is no *testing.T, so mainTB stands
// in for it.
type HumanFx struct {
	Prov *oidctest.Provider
	// Mint, when set, replaces the fake provider: it returns a provider access
	// token for email (the image suite's deployment has its own Dex).
	Mint       func(t testing.TB, email string) string
	Issuers    string // the value of the issuers setting
	HumanAdmin string // the email on the admins and users lists
	URL        func() string
	tb         *mainTB
}

// HumanAdminEmail is the administrator every fixture prepares.
const HumanAdminEmail = "human-admin@e2e.test"

// NewHumanFx starts the provider and returns the server settings that name it.
func NewHumanFx() *HumanFx {
	tb := &mainTB{}
	prov := oidctest.New(tb, oidctest.Options{Audience: "e2e"})
	issuers, err := json.Marshal([]map[string]any{{
		"name": "corp", "issuer": prov.URL(), "jwks_uri": prov.JWKSURI(), "audience": "e2e",
	}})
	if err != nil {
		panic(err) // a fixed literal
	}
	return &HumanFx{Prov: prov, Issuers: "issuers=" + string(issuers), HumanAdmin: HumanAdminEmail, tb: tb}
}

// Seed puts the administrator on the users and admins lists with the host
// commands; admin runs `agentmesh-server admin ARGS` against the server's
// database.
func (h *HumanFx) Seed(admin func(args ...string) Result) error {
	for _, list := range []string{"users", "admins"} {
		r := admin("-set", h.Issuers, list, "add", "-issuer", "corp", "-email", h.HumanAdmin)
		if r.Code != 0 {
			return fmt.Errorf("admin %s add: exit %d, stdout %q, stderr %q", list, r.Code, r.Stdout, r.Stderr)
		}
	}
	return nil
}

// NewMintedHumanFx is a HumanFx whose provider tokens come from mint (a sign-in
// to the deployment's own provider) and whose administrator is admin. It has no
// fake provider and no issuers setting: the server already trusts the provider.
func NewMintedHumanFx(admin string, mint func(t testing.TB, email string) string) *HumanFx {
	return &HumanFx{Mint: mint, HumanAdmin: admin, tb: &mainTB{}}
}

// ProviderToken is a provider access token for email.
func (h *HumanFx) ProviderToken(t testing.TB, email string) string {
	t.Helper()
	if h.Mint != nil {
		return h.Mint(t, email)
	}
	return h.Prov.Mint(map[string]any{"email": email, "sub": "sub-" + email})
}

// Exchange exchanges the provider token for email at the server's token
// endpoint.
func (h *HumanFx) Exchange(t testing.TB, email string) (remote.AccessToken, error) {
	t.Helper()
	cl, err := gen.NewClientWithResponses(h.URL())
	if err != nil {
		t.Fatal(err)
	}
	return remote.TokenExchange(context.Background(), cl, h.ProviderToken(t, email))
}

// HumanBearer is the server bearer of the human with email; the exchange must
// succeed.
func (h *HumanFx) HumanBearer(t testing.TB, email string) string {
	t.Helper()
	at, err := h.Exchange(t, email)
	if err != nil {
		t.Fatalf("token exchange for %s: %v", email, err)
	}
	return at.Token
}

// Close stops the provider.
func (h *HumanFx) Close() { h.tb.runCleanups() }

// mainTB is the slice of testing.TB oidctest.New uses, for a caller with no
// test (TestMain).
type mainTB struct {
	testing.TB
	mu       sync.Mutex
	cleanups []func()
}

func (m *mainTB) Helper() {}

func (m *mainTB) Cleanup(f func()) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.cleanups = append(m.cleanups, f)
}

// Fatalf panics: TestMain has no test to fail, and the panic stops the package
// before any test runs, with the provider's message.
func (m *mainTB) Fatalf(format string, args ...any) {
	panic(fmt.Sprintf(format, args...))
}

func (m *mainTB) runCleanups() {
	m.mu.Lock()
	fs := m.cleanups
	m.cleanups = nil
	m.mu.Unlock()
	for i := len(fs) - 1; i >= 0; i-- {
		fs[i]()
	}
}

// SlackHooks is what a Target with a Slack fake offers the rows and workflows
// (a nil one: the server has no bridge).
type SlackHooks struct {
	AddUser func(id, teamID, email, displayName string)
	// Posted reports whether a post to the Slack channel contains text.
	Posted func(channelID, text string) bool
	// Say has the Slack user write text in the channel.
	Say func(channelID, userID, text string)
}

// Target is one server under test.
type Target struct {
	URL, Home string
	// Admin runs `agentmesh-server admin ARGS` against the target's database.
	Admin func(args ...string) Result
	Human *HumanFx
	Slack *SlackHooks
}

var tokenRE = regexp.MustCompile(`(?m)^token: (abe_\S+)$`)

// TokenFrom is the enrollment token `admin enrollment create` printed in
// stdout ("" when there is none).
func TokenFrom(stdout string) string {
	if m := tokenRE.FindStringSubmatch(stdout); m != nil {
		return m[1]
	}
	return ""
}

// MustAdmin runs the host command and fails t unless it exits 0.
func (tg *Target) MustAdmin(t testing.TB, args ...string) Result {
	t.Helper()
	r := tg.Admin(args...)
	if r.Code != 0 {
		t.Fatalf("agentmesh-server admin %s: exit %d, stdout %q, stderr %q", strings.Join(args, " "), r.Code, r.Stdout, r.Stderr)
	}
	return r
}

// EnrollmentToken creates an enrollment token with the host command.
func (tg *Target) EnrollmentToken(t testing.TB) string {
	t.Helper()
	r := tg.MustAdmin(t, "enrollment", "create")
	tok := TokenFrom(r.Stdout)
	if tok == "" {
		t.Fatalf("enrollment create printed %q", r.Stdout)
	}
	return tok
}
