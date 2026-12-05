package mcpcli

import (
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/ericfitz/agentmesh/internal/fileacl"
)

func lines(s string) []string {
	s = strings.TrimRight(s, "\n")
	if s == "" {
		return nil
	}
	return strings.Split(s, "\n")
}

func TestCheckNoServerAndLocalProfile(t *testing.T) {
	environ, cfgDir := testEnviron(t)
	t.Chdir(t.TempDir())
	for _, c := range []string{"check", "config"} {
		code, out, errs := run([]string{c, "-identity", "pat"}, environ)
		if code != 2 || out != "" || !strings.Contains(errs, `profile "default" is not defined in`) || !strings.Contains(errs, "pass -server URL") {
			t.Errorf("%s with no server: code %d, stdout %q, stderr %q", c, code, out, errs)
		}
	}
	// A config.json an earlier build wrote (a profile with a mode member) does not
	// load: the refusal names the file and the member.
	cfgPath := filepath.Join(cfgDir, "config.json")
	if err := os.MkdirAll(cfgDir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(cfgPath, []byte(`{"profiles":{"default":{"mode":"local"}}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, c := range []string{"check", "config"} {
		code, out, errs := run([]string{c, "-identity", "pat"}, environ)
		if code != 2 || out != "" || !strings.Contains(errs, cfgPath) || !strings.Contains(errs, "mode") {
			t.Errorf("%s with an old local profile: code %d, stdout %q, stderr %q", c, code, out, errs)
		}
	}
	if err := os.Remove(cfgPath); err != nil {
		t.Fatal(err)
	}
	// An undefined named profile with no -server is a usage error too.
	for _, c := range []string{"check", "config"} {
		code, out, errs := run([]string{c, "-profile", "lab", "-identity", "pat"}, environ)
		if code != 2 || out != "" || !strings.Contains(errs, `"lab"`) {
			t.Errorf("%s -profile lab: code %d, stdout %q, stderr %q", c, code, out, errs)
		}
	}
}

func TestCheckRejectsPositionalArguments(t *testing.T) {
	for _, c := range []string{"check", "config"} {
		code, out, errs := run([]string{c, "extra"}, nil)
		if code != 2 || out != "" || !strings.Contains(errs, `unexpected argument "extra"`) {
			t.Errorf("%s extra: code %d, stdout %q, stderr %q", c, code, out, errs)
		}
	}
}

// The Windows fix names PowerShell and cmd.exe; it is one text for check and
// CheckOwnerOnly.
func TestOwnerOnlyFixWindowsText(t *testing.T) {
	got := fileacl.WindowsFix(`C:\k`)
	if !strings.Contains(got, "${env:USERNAME}") || !strings.Contains(got, "%USERNAME%") {
		t.Errorf("WindowsFix = %q", got)
	}
}

// The server URL rule holds before any request: no connection is made.
func TestCheckRefusesCleartextBeforeAnyRequest(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = ln.Close() }()
	var conns atomic.Int32
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			conns.Add(1)
			_ = c.Close()
		}
	}()
	environ, _ := testEnviron(t)
	// 127.0.0.2 is not one of the three loopback names, so the rule refuses it
	// at once; without the rule check would dial it (and hang until its timeout).
	port := ln.Addr().(*net.TCPAddr).Port
	for _, host := range []string{"http://elsewhere:1", fmt.Sprintf("http://127.0.0.2:%d", port)} {
		code, out, errs := run([]string{"check", "-server", host}, environ)
		if code != 2 || out != "" || !strings.Contains(errs, "-insecure-http") {
			t.Errorf("%s: code %d, stdout %q, stderr %q", host, code, out, errs)
		}
	}
	if n := conns.Load(); n != 0 {
		t.Errorf("%d connections were made", n)
	}
}
