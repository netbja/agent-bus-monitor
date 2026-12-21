package main

import (
	"bytes"
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/netbja/agent-bus-monitor/codeintel"
)

// code-intel-finish §1, G2: agentbus code-intel bench's arguments, its
// failures before any call, and its scratch copy.

func TestParseBenchArgs(t *testing.T) {
	dir := t.TempDir()
	a, err := parseBenchArgs([]string{"--project", "demo", dir, "--calls", "5", "--seed", "9"})
	real, _ := filepath.EvalSymlinks(dir)
	if err != nil || a.project != "demo" || a.calls != 5 || a.seed != 9 || len(a.worktrees) != 1 || a.worktrees[0] != real {
		t.Fatalf("%+v %v", a, err)
	}
	other := t.TempDir()
	if a, err := parseBenchArgs([]string{"--daemon", "--project", "demo", dir, other}); err != nil || !a.daemon || len(a.worktrees) != 2 {
		t.Fatalf("--daemon %+v %v", a, err)
	}
	if a, err := parseBenchArgs([]string{"--project", "demo", dir}); err != nil || a.calls != codeintel.BenchCalls || a.seed != 0 || a.daemon {
		t.Fatalf("defaults %+v %v", a, err)
	}
	for _, bad := range [][]string{
		{dir},                      // no project
		{"--project", "Demo", dir}, // not a valid name
		{"--project", "demo"},      // no worktree
		{"--project", "demo", "--calls", "0", dir}, // below 1
		{"--project", "demo", "--calls", "x", dir},
		{"--project", "demo", "--seed", "-1", dir},
		{"--project", "demo", "--daemon", dir}, // M7 takes two worktrees
		{"--project", "demo", "--daemon", dir, dir, dir},
		{"--project", "demo", "--fast", dir},
		{"--project", "demo", dir, "--calls"},  // a flag without its value
	} {
		if _, err := parseBenchArgs(bad); err == nil {
			t.Errorf("%q accepted", bad)
		}
	}
}

// A usage error exits 2 with the usage; an unreadable repository or a pool
// that cannot start exits 1 before any call, and prints no report.
func TestRunCodeIntelBenchFailsEarly(t *testing.T) {
	run := func(args []string, d benchDeps) (int, string, string) {
		var out, errw bytes.Buffer
		code := runCodeIntelBench(context.Background(), args, d, &out, &errw)
		return code, out.String(), errw.String()
	}
	ok := benchDeps{Repo: func(string) (string, error) { return t.TempDir(), nil },
		Pool: func() (*codeintel.Pool, error) { return nil, errors.New("no pins") }}
	if code, out, errw := run([]string{"--project", "demo"}, ok); code != 2 || out != "" || !strings.Contains(errw, benchUsage) {
		t.Errorf("usage: %d %q %q", code, out, errw)
	}
	noRepo := ok
	noRepo.Repo = func(string) (string, error) { return "", errors.New("demo has no working_dir") }
	if code, out, errw := run([]string{"--project", "demo", t.TempDir()}, noRepo); code != 1 || out != "" || !strings.Contains(errw, "no working_dir") {
		t.Errorf("no repo: %d %q %q", code, out, errw)
	}
	if code, out, errw := run([]string{"--project", "demo", t.TempDir()}, ok); code != 1 || out != "" || !strings.Contains(errw, "no backend: no pins") {
		t.Errorf("no pool: %d %q %q", code, out, errw)
	}
}

// The scratch copy is a detached worktree of the tree's HEAD, outside it,
// that git lists; checkout moves only its HEAD, over M5's changes; remove takes it away and
// the tree's own HEAD and files never change.
func TestBenchScratch(t *testing.T) {
	env := []string{"HOME=" + t.TempDir(), "PATH=" + os.Getenv("PATH"), "GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL=/dev/null",
		"GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@t", "GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@t"}
	tree := filepath.Join(t.TempDir(), "r")
	git := func(dir string, args ...string) string {
		t.Helper()
		c := exec.Command("git", append([]string{"-C", dir}, args...)...)
		c.Env = env
		out, err := c.CombinedOutput()
		if err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
		return strings.TrimSpace(string(out))
	}
	os.MkdirAll(tree, 0o755)
	git(tree, "init", "-q", "-b", "dev")
	os.WriteFile(filepath.Join(tree, "a.go"), []byte("package a\n"), 0o644)
	git(tree, "add", ".")
	git(tree, "commit", "-qm", "one")
	os.WriteFile(filepath.Join(tree, "a.go"), []byte("package a\n\n// two\n"), 0o644)
	git(tree, "commit", "-qam", "two")
	head := git(tree, "rev-parse", "HEAD")

	ctx := context.Background()
	path, remove, err := benchScratch(ctx, tree, env)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(filepath.Dir(path)) }) // a failed test leaves no folder behind
	if strings.HasPrefix(path, tree) || !strings.Contains(git(tree, "worktree", "list", "--porcelain"), "worktree "+path) {
		t.Fatalf("scratch %q not a listed worktree outside %q", path, tree)
	}
	if got := git(path, "rev-parse", "HEAD"); got != head || git(path, "branch", "--show-current") != "" {
		t.Fatalf("scratch at %q on a branch, want detached %q", got, head)
	}
	os.WriteFile(filepath.Join(path, "a.go"), []byte("package a\n\n// renamed\n"), 0o644) // M5's rename left the copy changed
	if err := benchCheckout(ctx, path, env, "HEAD~1"); err != nil {
		t.Fatal(err)
	}
	if git(path, "rev-parse", "HEAD") == head || git(tree, "rev-parse", "HEAD") != head || git(tree, "status", "--porcelain") != "" {
		t.Fatal("the checkout moved the tree, or not the scratch copy")
	}
	if err := remove(); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) || strings.Contains(git(tree, "worktree", "list", "--porcelain"), path) {
		t.Fatalf("scratch %q left behind: %v", path, err)
	}
}

// M7's forwarders: the relay's servers with -remote=auto;<id> added, the
// pool's environment with the run's own XDG_RUNTIME_DIR, the original pool's
// servers unchanged.
func TestForwarderPool(t *testing.T) {
	base := &codeintel.Pool{Servers: []codeintel.Server{{Name: "gopls", Argv: []string{"/bin/gopls"}}}, Env: []string{"PATH=/bin", "XDG_RUNTIME_DIR=/run/user/1"}}
	p := forwarderPool(base, "bench-7", "/tmp/xdg")
	if got := p.Servers[0].Argv; len(got) != 2 || got[0] != "/bin/gopls" || got[1] != "-remote=auto;bench-7" {
		t.Errorf("argv %q", got)
	}
	if strings.Join(p.Env, " ") != "PATH=/bin XDG_RUNTIME_DIR=/tmp/xdg" {
		t.Errorf("env %q", p.Env)
	}
	if len(base.Servers[0].Argv) != 1 || len(base.Env) != 2 || base.Env[1] != "XDG_RUNTIME_DIR=/run/user/1" {
		t.Errorf("the relay's pool changed: %+v", base)
	}
}
