package mergequeue

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os/exec"
	"strings"
	"time"
)

// Worktree is one of a repository's working trees and the branch it has
// checked out ("" when detached).
type Worktree struct{ Path, Branch string }

// Worktrees are the repository's working trees (git worktree list
// --porcelain), the main one first, run like LocalTips: in dir with exactly
// env.
func Worktrees(ctx context.Context, dir string, env []string) ([]Worktree, error) {
	out, err := run(ctx, dir, env, "git", "worktree", "list", "--porcelain")
	if err != nil {
		return nil, err
	}
	var wts []Worktree
	for _, line := range strings.Split(string(out), "\n") {
		switch {
		case strings.HasPrefix(line, "worktree "):
			wts = append(wts, Worktree{Path: strings.TrimPrefix(line, "worktree ")})
		case strings.HasPrefix(line, "branch refs/heads/") && len(wts) > 0:
			wts[len(wts)-1].Branch = strings.TrimPrefix(line, "branch refs/heads/")
		}
	}
	return wts, nil
}

// Porcelain is dir's working tree's uncommitted changes, untracked files
// included (git status --porcelain), trimmed: "" when it is clean. fsmonitor
// is pinned off, so no configured command runs.
func Porcelain(ctx context.Context, dir string, env []string) (string, error) {
	out, err := run(ctx, dir, env, "git", "-c", "core.fsmonitor=false", "status", "--porcelain")
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(string(out)), nil
}

// InWorkTree tells whether dir is inside a git working tree. false only on
// git's own answer that neither it nor a parent is a repository: exit 128,
// "not a git repository (or any of the parent directories)" or "(or any
// parent up to mount point …)", in the C locale env carries. git missing, a
// folder gone or unreadable, a .git file whose gitdir is gone (a broken
// worktree may still hold work), a timeout or any other failure is an error.
func InWorkTree(ctx context.Context, dir string, env []string) (bool, error) {
	path, err := lookIn(env, "git")
	if err != nil {
		return false, err
	}
	cmd := exec.CommandContext(ctx, path, "rev-parse", "--is-inside-work-tree")
	var out, errb bytes.Buffer
	cmd.Dir, cmd.Env, cmd.Stdout, cmd.Stderr, cmd.WaitDelay = dir, env, &out, &errb, time.Second
	err = cmd.Run()
	if ctx.Err() != nil {
		return false, fmt.Errorf("git rev-parse: %w", ctx.Err())
	}
	var ee *exec.ExitError
	switch {
	case err == nil && strings.TrimSpace(out.String()) == "true":
		return true, nil
	case errors.As(err, &ee) && ee.ExitCode() == 128 && strings.Contains(errb.String(), "not a git repository (or any "):
		return false, nil
	case err == nil:
		return false, fmt.Errorf("git rev-parse --is-inside-work-tree: %q", strings.TrimSpace(out.String()))
	}
	return false, fmt.Errorf("git rev-parse: %v: %s", err, strings.TrimSpace(errb.String()))
}
