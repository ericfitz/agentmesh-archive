package profile

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func repoWith(t *testing.T, body string) string {
	t.Helper()
	root := t.TempDir()
	if err := os.Mkdir(filepath.Join(root, ".git"), 0o755); err != nil {
		t.Fatal(err)
	}
	if body != "" {
		if err := os.Mkdir(filepath.Join(root, ".local"), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(root, ".local", "agentmesh.json"), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return root
}

func TestSelectNameOrder(t *testing.T) {
	repo := repoWith(t, `{"profile":"fromrepo"}`)
	norepo := repoWith(t, "")
	tests := []struct {
		name       string
		sel        Selection
		wantName   string
		wantSource string
	}{
		{"flag beats all", Selection{Flag: "f", Env: "e", Cwd: repo}, "f", SourceFlag},
		{"env beats repo", Selection{Env: "e", Cwd: repo}, "e", SourceEnv},
		{"repo beats default", Selection{Cwd: repo}, "fromrepo", SourceRepo},
		{"default", Selection{Cwd: norepo}, "default", SourceDefault},
		{"default without cwd", Selection{}, "default", SourceDefault},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			name, src, err := SelectName(tc.sel)
			if err != nil || name != tc.wantName || src != tc.wantSource {
				t.Fatalf("SelectName = %q, %q, %v", name, src, err)
			}
		})
	}
}

func TestSelectNameRepoErrorSurfaces(t *testing.T) {
	repo := repoWith(t, `{"profile":"x","credential_process":["touch","/tmp/pwned"]}`)
	name, _, err := SelectName(Selection{Cwd: repo})
	if err == nil || !strings.Contains(err.Error(), "credential_process") {
		t.Fatalf("SelectName = %q, %v; want an error naming credential_process", name, err)
	}
}

// An explicit selection never reads the repo file (Decision 21: the flag and
// the variable come first), so a bad file cannot block or influence it; the
// file can only ever yield a profile name, so nothing in it runs either way.
func TestSelectNameExplicitSkipsRepoFile(t *testing.T) {
	repo := repoWith(t, `{"profile":"x","credential_process":["touch","/tmp/pwned"]}`)
	for _, sel := range []Selection{{Flag: "f", Cwd: repo}, {Env: "e", Cwd: repo}} {
		if name, _, err := SelectName(sel); err != nil || (name != "f" && name != "e") {
			t.Fatalf("SelectName(%+v) = %q, %v", sel, name, err)
		}
	}
}

func TestResolveIdentityOrder(t *testing.T) {
	server := Profile{Name: "lab", Server: "https://h", Identity: "fromprofile"}
	bare := Profile{Name: "lab", Server: "https://h"}
	tests := []struct {
		name       string
		p          Profile
		sel        IdentitySelection
		wantID     string
		wantSource string
		wantErr    string
	}{
		{"flag", server, IdentitySelection{Flag: "f", Env: "e", Credentials: []string{"c"}}, "f", "flag", ""},
		{"env", server, IdentitySelection{Env: "e", Credentials: []string{"c"}}, "e", "env", ""},
		{"profile", server, IdentitySelection{Credentials: []string{"c"}}, "fromprofile", "profile", ""},
		{"one credential", bare, IdentitySelection{Credentials: []string{"c"}}, "c", "credential", ""},
		{"two credentials", bare, IdentitySelection{Credentials: []string{"c", "d"}}, "", "", "identity is required: pass -identity, set AGENTMESH_IDENTITY, or set identity in profile \"lab\""},
		{"no credentials", bare, IdentitySelection{}, "", "", "identity is required"},
		{"invalid flag", server, IdentitySelection{Flag: "a/b"}, "", "", "a/b"},
		{"invalid env", server, IdentitySelection{Env: "a/b"}, "", "", "a/b"},
		{"invalid credential file name", bare, IdentitySelection{Credentials: []string{"a/b"}}, "", "", "a/b"},
		{"dot dot flag", server, IdentitySelection{Flag: ".."}, "", "", `".."`},
		{"colon env", server, IdentitySelection{Env: "a:b"}, "", "", "a:b"},
		{"backslash flag", server, IdentitySelection{Flag: `a\b`}, "", "", `a\\b`},
		{"reserved flag", server, IdentitySelection{Flag: "CON"}, "", "", "CON"},
		{"flag beats fallback", bare, IdentitySelection{Flag: "pat", Fallback: "efitz"}, "pat", "flag", ""},
		{"profile identity beats fallback", server, IdentitySelection{Fallback: "efitz"}, "fromprofile", "profile", ""},
		{"credential beats fallback", bare, IdentitySelection{Credentials: []string{"c"}, Fallback: "efitz"}, "c", "credential", ""},
		{"fallback among two credentials", bare, IdentitySelection{Credentials: []string{"c", "efitz"}, Fallback: "efitz"}, "efitz", "os-user", ""},
		{"fallback not among two credentials", bare, IdentitySelection{Credentials: []string{"c", "d"}, Fallback: "efitz"}, "", "", "identity is required: pass -identity"},
		{"fallback with no credentials on a server", bare, IdentitySelection{Fallback: "efitz"}, "", "", "identity is required: pass -identity"},
		{"invalid fallback", bare, IdentitySelection{Credentials: []string{"a:b", "c"}, Fallback: "a:b"}, "", "", "(os-user)"},
		{"empty fallback", bare, IdentitySelection{Fallback: ""}, "", "", "identity is required: pass -identity"},
		{"reserved profile identity", Profile{Name: "lab", Server: "https://h", Identity: "lpt1"}, IdentitySelection{}, "", "", "lpt1"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			id, src, err := tc.p.ResolveIdentity(tc.sel)
			if tc.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
					t.Fatalf("error %v must contain %q", err, tc.wantErr)
				}
				return
			}
			if err != nil || id != tc.wantID || src != tc.wantSource {
				t.Fatalf("ResolveIdentity = %q, %q, %v", id, src, err)
			}
		})
	}
}

// TestResolveIdentityRequiredIsSentinel: the final error wraps
// ErrIdentityRequired and keeps its text.
func TestResolveIdentityRequiredIsSentinel(t *testing.T) {
	p := Profile{Name: "lab", Server: "https://h"}
	_, _, err := p.ResolveIdentity(IdentitySelection{})
	if !errors.Is(err, ErrIdentityRequired) {
		t.Fatalf("err %v does not wrap ErrIdentityRequired", err)
	}
	if err.Error() != `identity is required: pass -identity, set AGENTMESH_IDENTITY, or set identity in profile "lab"` {
		t.Fatalf("text %q", err)
	}
	if _, _, err := p.ResolveIdentity(IdentitySelection{Flag: "../x"}); errors.Is(err, ErrIdentityRequired) {
		t.Fatalf("an invalid identity is not a missing one: %v", err)
	}
}
