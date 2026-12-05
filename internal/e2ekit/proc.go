package e2ekit

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

// LockedBuffer is a buffer a goroutine other than the test's can write to
// while the test reads it (internal/testkit has the same type, but testkit may
// not be imported by non-test code, so the kit carries its own). The zero
// value is ready to use.
type LockedBuffer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

// Write appends p.
func (l *LockedBuffer) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.Write(p)
}

// String returns everything written so far.
func (l *LockedBuffer) String() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.String()
}

// Result is the outcome of one finished command.
type Result struct {
	Code           int
	Stdout, Stderr string
}

// Environ is the environment of a command run under home.
func Environ(home string) []string {
	return []string{"PATH=" + os.Getenv("PATH"), "HOME=" + home}
}

// ExitCodeOf is the exit code an error from exec carries: 0 for nil, -2 for an
// error that is not an exit status.
func ExitCodeOf(err error) int {
	if err == nil {
		return 0
	}
	var ee *exec.ExitError
	if errors.As(err, &ee) {
		return ee.ExitCode()
	}
	return -2
}

// RunBin runs bin to completion under home, in directory dir ("" is the
// caller's), and returns its result.
func RunBin(bin, home, dir string, args ...string) Result {
	return run(bin, home, dir, "", nil, args)
}

// RunBinEnv runs bin to completion under home with stdin and extra
// environment entries.
func RunBinEnv(bin, home, stdin string, env []string, args ...string) Result {
	return run(bin, home, "", stdin, env, args)
}

func run(bin, home, dir, stdin string, env, args []string) Result {
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, bin, args...)
	cmd.Dir = dir
	cmd.Env = append(Environ(home), env...)
	if stdin != "" {
		cmd.Stdin = strings.NewReader(stdin)
	}
	var o, e bytes.Buffer
	cmd.Stdout, cmd.Stderr = &o, &e
	err := cmd.Run()
	return Result{Code: ExitCodeOf(err), Stdout: o.String(), Stderr: e.String()}
}

// BuildBinaries builds each pattern of patterns (a name to a `go build`
// package pattern of this module) into the directory root, named by its key,
// and returns each name to the path of its binary.
func BuildBinaries(root string, patterns map[string]string) (map[string]string, error) {
	repo, err := RepoRoot()
	if err != nil {
		return nil, err
	}
	out := map[string]string{}
	for name, pattern := range patterns {
		path := filepath.Join(root, name)
		build := exec.Command("go", "build", "-trimpath", "-o", path, pattern)
		build.Dir = repo
		build.Env = append(os.Environ(), "CGO_ENABLED=0")
		if b, err := build.CombinedOutput(); err != nil {
			return nil, fmt.Errorf("go build %s failed: %w\n%s", name, err, b)
		}
		out[name] = path
	}
	return out, nil
}

// Proc is a command that is still running.
type Proc struct {
	Cmd  *exec.Cmd
	Out  *LockedBuffer
	Errb *LockedBuffer
	done chan struct{}
	Code int
}

// StartProc starts bin under home. It is killed when t ends, so a long
// running process belongs to the t of the test that outlives its steps.
func StartProc(t testing.TB, bin, home string, args ...string) *Proc {
	t.Helper()
	return StartProcEnv(t, bin, home, nil, args...)
}

// StartProcEnv is StartProc with extra environment entries.
func StartProcEnv(t testing.TB, bin, home string, env []string, args ...string) *Proc {
	t.Helper()
	p := &Proc{Out: &LockedBuffer{}, Errb: &LockedBuffer{}, done: make(chan struct{})}
	p.Cmd = exec.Command(bin, args...)
	p.Cmd.Env = append(Environ(home), env...)
	p.Cmd.Stdout, p.Cmd.Stderr = p.Out, p.Errb
	if err := p.Cmd.Start(); err != nil {
		t.Fatal(err)
	}
	go func() {
		err := p.Cmd.Wait()
		p.Code = ExitCodeOf(err)
		close(p.done)
	}()
	t.Cleanup(func() {
		select {
		case <-p.done:
		default:
			_ = p.Cmd.Process.Kill()
			<-p.done
		}
	})
	return p
}

// Exited waits up to d for the process to end and returns its exit code.
func (p *Proc) Exited(d time.Duration) (int, bool) {
	select {
	case <-p.done:
		return p.Code, true
	case <-time.After(d):
		return 0, false
	}
}

// Running reports whether the process has not ended.
func (p *Proc) Running() bool {
	select {
	case <-p.done:
		return false
	default:
		return true
	}
}

// Signal sends s to the process.
func (p *Proc) Signal(s os.Signal) {
	_ = p.Cmd.Process.Signal(s)
}

// WaitLines waits up to d until p.Out holds n complete lines.
func (p *Proc) WaitLines(n int, d time.Duration) []string {
	deadline := time.Now().Add(d)
	for {
		lines := CompleteLines(p.Out.String())
		if len(lines) >= n || time.Now().After(deadline) {
			return lines
		}
		time.Sleep(20 * time.Millisecond)
	}
}

// CompleteLines is the newline-terminated lines of s.
func CompleteLines(s string) []string {
	if i := strings.LastIndex(s, "\n"); i >= 0 {
		return strings.Split(s[:i], "\n")
	}
	return nil
}

// WaitFor polls ok every `every` until it is true, failing t after d with
// what's message.
func WaitFor(t testing.TB, what func() string, d, every time.Duration, ok func() bool) {
	t.Helper()
	deadline := time.Now().Add(d)
	for !ok() {
		if time.Now().After(deadline) {
			t.Fatalf("%s: not within %s", what(), d)
		}
		time.Sleep(every)
	}
}
