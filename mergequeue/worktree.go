package mergequeue

import (
	"context"
	"strings"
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
