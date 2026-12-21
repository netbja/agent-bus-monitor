package main

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/netbja/agent-bus-monitor/bus"
	"github.com/netbja/agent-bus-monitor/codeintel"
)

const benchUsage = "usage: agentbus code-intel bench --project <p> [--calls <n>] [--seed <n>] <worktree>..."

// benchDeps are what the bench reads: the project's repository, the
// relay's backends and git's environment.
type benchDeps struct {
	Repo func(project string) (string, error)
	Pool func() (*codeintel.Pool, error)
	Env  []string
}

// benchArgs are the bench's flags and worktrees.
type benchArgs struct {
	project   string
	calls     int
	seed      uint64
	worktrees []string
}

func parseBenchArgs(args []string) (benchArgs, error) {
	a := benchArgs{calls: codeintel.BenchCalls}
	for len(args) > 0 {
		f := args[0]
		if !strings.HasPrefix(f, "--") {
			a.worktrees = append(a.worktrees, f)
			args = args[1:]
			continue
		}
		if len(args) < 2 {
			return a, fmt.Errorf("%s without its value", f)
		}
		v := args[1]
		switch f {
		case "--project":
			a.project = v
		case "--calls":
			n, err := strconv.Atoi(v)
			if err != nil || n < 1 || n > 1000 {
				return a, fmt.Errorf("--calls %q: a number from 1 to 1000", v)
			}
			a.calls = n
		case "--seed":
			n, err := strconv.ParseUint(v, 10, 64)
			if err != nil {
				return a, fmt.Errorf("--seed %q: a number", v)
			}
			a.seed = n
		default:
			return a, fmt.Errorf("unknown flag %s", f)
		}
		args = args[2:]
	}
	if !bus.ValidName(a.project) {
		return a, fmt.Errorf("--project %q is not a valid name", a.project)
	}
	if len(a.worktrees) == 0 {
		return a, fmt.Errorf("no worktree given")
	}
	for i, w := range a.worktrees {
		abs, err := filepath.Abs(w)
		if err != nil {
			return a, err
		}
		if r, err := filepath.EvalSymlinks(abs); err == nil {
			abs = r
		}
		a.worktrees[i] = abs
	}
	return a, nil
}

// runCodeIntelBench is agentbus code-intel bench (code-intel-finish §1,
// G2): it drives its own relay over MCP stdio on each worktree and prints
// one JSON report; nothing is stored. A person or master runs it, never the
// dispatcher. The pool is the relay's own, under the person's settings.
func runCodeIntelBench(ctx context.Context, args []string, d benchDeps, stdout, stderr io.Writer) int {
	a, err := parseBenchArgs(args)
	if err != nil {
		fmt.Fprintf(stderr, "agentbus code-intel bench: %v\n%s\n", err, benchUsage)
		return 2
	}
	repo, err := d.Repo(a.project)
	if err != nil {
		fmt.Fprintln(stderr, "agentbus code-intel bench:", err)
		return 1
	}
	pool, err := d.Pool()
	if err != nil {
		fmt.Fprintln(stderr, "agentbus code-intel bench: no backend:", err)
		return 1
	}
	defer pool.Close()
	relay := &codeintel.Relay{Project: a.project, Role: "coder", Pool: pool,
		Trees: func(ctx context.Context) (codeintel.Trees, error) { return codeintel.List(ctx, a.project, repo, d.Env) },
		Stamp: func(ctx context.Context, w codeintel.Worktree) (codeintel.Revision, error) {
			return codeintel.Stamp(ctx, w, d.Env)
		}}
	hard := pool.MemoryMode() == "hard"
	rep, err := codeintel.Bench(ctx, codeintel.BenchConfig{Relay: relay, Worktrees: a.worktrees, Calls: a.calls, Seed: a.seed,
		Scratch: func(ctx context.Context, tree string) (string, func() error, error) {
			return benchScratch(ctx, tree, d.Env)
		},
		Checkout: func(ctx context.Context, path, rev string) error { return benchCheckout(ctx, path, d.Env, rev) },
		Memory:   func(pid int) (codeintel.BenchMemory, error) { return codeintel.BackendMemory(pid, hard) },
	})
	if err != nil {
		fmt.Fprintln(stderr, "agentbus code-intel bench:", err)
		return 1
	}
	out, _ := json.MarshalIndent(rep, "", "  ")
	fmt.Fprintln(stdout, string(out))
	return 0
}

// benchScratch adds a detached worktree of tree's HEAD in a new temporary
// folder (M5, M6): the bench renames and checks out there, never in tree.
// remove takes the worktree and its folder away.
func benchScratch(ctx context.Context, tree string, env []string) (string, func() error, error) {
	dir, err := os.MkdirTemp("", "agentbus-bench-")
	if err != nil {
		return "", nil, err
	}
	path := filepath.Join(dir, "scratch")
	if err := benchGit(ctx, tree, env, "worktree", "add", "-q", "--detach", path, "HEAD"); err != nil {
		os.RemoveAll(dir)
		return "", nil, err
	}
	if r, err := filepath.EvalSymlinks(path); err == nil {
		path = r
	}
	remove := func() error {
		err := benchGit(context.WithoutCancel(ctx), tree, env, "worktree", "remove", "--force", path)
		os.RemoveAll(dir)
		return err
	}
	return path, remove, nil
}

// benchCheckout moves the scratch copy to rev, M5's rename discarded: the
// copy is the bench's own.
func benchCheckout(ctx context.Context, path string, env []string, rev string) error {
	return benchGit(ctx, path, env, "checkout", "-q", "-f", "--detach", rev)
}

// benchGit runs git in dir with env.
func benchGit(ctx context.Context, dir string, env []string, args ...string) error {
	c := exec.CommandContext(ctx, "git", append([]string{"-C", dir}, args...)...)
	c.Env = env
	if out, err := c.CombinedOutput(); err != nil {
		return fmt.Errorf("git %s: %v: %s", strings.Join(args, " "), err, strings.TrimSpace(string(out)))
	}
	return nil
}

func realBenchDeps() benchDeps {
	r := realRelayDeps()
	return benchDeps{Repo: r.Repo, Pool: realPool, Env: relayGitEnv(os.Environ())}
}
