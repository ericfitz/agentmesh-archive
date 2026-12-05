// Command pkgsets computes the server-only and native package sets from `go list` (ADR 0030 addendum, 2026-12-04).
//
//	pkgsets server-only [-dirs]
//	pkgsets native [-goos G] [-dirs]
//	pkgsets affected [-goos G]   (changed paths on standard input, one per line; prints `native|linux|suite <import path> code|inputs`)
//	pkgsets plan -gate check|verify|tests [-full] [-old-makefile FILE] [-goos G]   (changed paths on standard input; prints `run|skip <step>` rows of the table in gates.go, then the affected lines)
//	pkgsets tagged [-goos G]   (prints `<dir> <tags> <goos>` for each package of taggedTests)
//	pkgsets check   (client packages native, nativeDespite not stale, scripts/pre-push.sh SERVER_ONLY_DIRS current)
//
// Exit 0; 1 a violation (check), or a .go file, go.mod or go.sum in the input of affected and no line printed, or (plan) an
// uncovered path, a stale row under -full or no changed path; 2 usage, a go list failure or an empty set.
package main

import (
	"bytes"
	"flag"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
)

var rootDir string

// goList is the real lister: the caller's environment plus GOOS and CGO_ENABLED=0, run at the module root.
func goList(goos string, args ...string) ([]byte, error) {
	cmd := exec.Command("go", args...)
	cmd.Env = append(os.Environ(), "GOOS="+goos, "CGO_ENABLED=0")
	cmd.Dir = rootDir
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		return nil, fmt.Errorf("go %s (GOOS=%s): %v: %s", strings.Join(args, " "), goos, err, strings.TrimSpace(stderr.String()))
	}
	return out, nil
}

// readPrePush returns the text of scripts/pre-push.sh (a variable so tests of the fake module can replace it).
var readPrePush = func() (string, error) {
	b, err := os.ReadFile(filepath.Join(rootDir, "scripts", "pre-push.sh"))
	return string(b), err
}

// stdin is where affected reads the changed paths (a variable so tests can replace it).
var stdin io.Reader = os.Stdin

// hostGOOS is the -goos default: GOOS from the environment, else the running system.
func hostGOOS() string {
	if g := os.Getenv("GOOS"); g != "" {
		return g
	}
	return runtime.GOOS
}

func main() { os.Exit(run(os.Args[1:], os.Stdout, os.Stderr, goList)) }

func run(args []string, stdout, stderr io.Writer, ls lister) int {
	usage := func(msg string) int {
		_, _ = fmt.Fprintf(stderr, "pkgsets: %s\nusage: pkgsets server-only [-dirs] | native [-goos G] [-dirs] | affected [-goos G] | plan -gate check|verify|tests [-full] [-old-makefile FILE] [-goos G] | tagged [-goos G] | check\n", msg)
		return 2
	}
	if len(args) == 0 {
		return usage("no command")
	}
	switch args[0] {
	case "plan":
		return runPlan(args[1:], stdout, stderr, ls)
	case "tagged":
		return runTagged(args[1:], stdout, stderr)
	}
	fs := flag.NewFlagSet(args[0], flag.ContinueOnError)
	fs.SetOutput(stderr)
	dirs := new(bool)
	if args[0] != "check" && args[0] != "affected" {
		dirs = fs.Bool("dirs", false, "print ./relative/dir in place of import paths")
	}
	var goos *string
	if args[0] == "native" || args[0] == "affected" {
		goos = fs.String("goos", "", "the system (default: go env GOOS)")
	}
	switch args[0] {
	case "server-only", "native", "affected", "check":
	default:
		return usage("unknown command " + args[0])
	}
	if err := fs.Parse(args[1:]); err != nil {
		return 2
	}
	if fs.NArg() > 0 {
		return usage("unexpected argument " + fs.Arg(0))
	}
	fail := func(err error) int { _, _ = fmt.Fprintln(stderr, err); return 2 }
	switch args[0] {
	case "server-only":
		p, err := serverOnly(ls)
		if err != nil {
			return fail(err)
		}
		printAll(stdout, format(p, *dirs))
	case "native":
		g := *goos
		if g == "" {
			g = hostGOOS()
		}
		if !validGOOS[g] {
			return usage("unsupported -goos " + g)
		}
		p, err := native(ls, g)
		if err != nil {
			return fail(err)
		}
		printAll(stdout, format(p, *dirs))
	case "affected":
		g := *goos
		if g == "" {
			g = hostGOOS()
		}
		if !validGOOS[g] {
			return usage("unsupported -goos " + g)
		}
		// On a Linux host every package is native, so a server-only package prints both a `linux` and a `native` line: intended.
		in, err := io.ReadAll(stdin)
		if err != nil {
			return fail(err)
		}
		paths := strings.Split(string(in), "\n")
		lines, err := affected(ls, g, paths)
		if err != nil {
			return fail(err)
		}
		if len(lines) == 0 && len(goInputs(paths)) > 0 {
			_, _ = fmt.Fprintf(stderr, "pkgsets: a .go file, go.mod or go.sum changed and no package is affected: %s\n", strings.Join(goInputs(paths), ", "))
			return 1
		}
		printAll(stdout, lines)
	case "check":
		v, err := check(ls)
		if err != nil {
			return fail(err)
		}
		only, err := serverOnly(ls)
		if err != nil {
			return fail(err)
		}
		text, err := readPrePush()
		if err != nil {
			return fail(err)
		}
		v = append(v, checkPrePush(text, only)...)
		if len(v) > 0 {
			printAll(stdout, v)
			return 1
		}
		nd, err := native(ls, "darwin")
		if err != nil {
			return fail(err)
		}
		nw, err := native(ls, "windows")
		if err != nil {
			return fail(err)
		}
		_, _ = fmt.Fprintf(stdout, "platform_ok=1 server_only=%d native_darwin=%d native_windows=%d\n", len(only), len(nd), len(nw))
	}
	return 0
}

var validGOOS = map[string]bool{"linux": true, "darwin": true, "windows": true}

func printAll(w io.Writer, lines []string) {
	for _, l := range lines {
		_, _ = fmt.Fprintln(w, l)
	}
}

func init() {
	out, err := exec.Command("go", "env", "GOMOD").Output()
	if err == nil {
		if m := strings.TrimSpace(string(out)); m != "" && m != os.DevNull {
			rootDir = filepath.Dir(m)
		}
	}
}
