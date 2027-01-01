package noderun

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
)

// Snapshot is a worktree as it is: a commit that no branch names.
type Snapshot struct {
	Top    string // the worktree's top folder
	Common string // its repository's folder, shared by its worktrees
	Prefix string // the folder the command runs in, "" the top
	Format string
	Commit string
	Tree   string
}

// snapshotWho makes the commit a function of its tree: the same tree is the
// same commit, and nothing is sent twice.
var snapshotWho = []string{
	"GIT_AUTHOR_NAME=agentbus", "GIT_AUTHOR_EMAIL=agentbus@localhost", "GIT_AUTHOR_DATE=@0 +0000",
	"GIT_COMMITTER_NAME=agentbus", "GIT_COMMITTER_EMAIL=agentbus@localhost", "GIT_COMMITTER_DATE=@0 +0000",
}

// Take snapshots the worktree that holds dir, uncommitted changes and new
// files included, without what is both ignored and untracked. The
// repository's index, branch and stash are not touched: git works on a copy
// of the index. From an empty one, a tracked file that .gitignore covers
// would be lost.
func Take(ctx context.Context, dir string) (Snapshot, error) {
	g := gitAt{dir, repoEnv()}
	out, err := g.out(ctx, nil, "rev-parse", "--path-format=absolute", "--show-toplevel", "--git-common-dir", "--git-path", "index", "--show-object-format")
	if err != nil {
		return Snapshot{}, fmt.Errorf("only a git worktree can be sent: %w", err)
	}
	f := strings.Split(strings.TrimSuffix(out, "\n"), "\n")
	if len(f) != 4 {
		return Snapshot{}, fmt.Errorf("git rev-parse: %d lines, not 4", len(f))
	}
	s := Snapshot{Top: f[0], Common: f[1], Format: f[3]}
	prefix, err := g.out(ctx, nil, "rev-parse", "--show-prefix")
	if err != nil {
		return Snapshot{}, err
	}
	s.Prefix = strings.TrimSuffix(strings.TrimSuffix(prefix, "\n"), "/")

	tmp, err := os.MkdirTemp("", "agentbus-snapshot-")
	if err != nil {
		return Snapshot{}, err
	}
	defer os.RemoveAll(tmp)
	index := filepath.Join(tmp, "index")
	if err := copyIndex(f[2], index); err != nil {
		return Snapshot{}, err
	}
	g = gitAt{s.Top, repoEnv(append([]string{"GIT_INDEX_FILE=" + index}, snapshotWho...)...)}
	if _, err := g.out(ctx, nil, "add", "-A"); err != nil {
		return Snapshot{}, err
	}
	tree, err := g.out(ctx, nil, "write-tree")
	if err != nil {
		return Snapshot{}, err
	}
	s.Tree = strings.TrimSpace(tree)
	if err := sendable(ctx, g, s.Tree); err != nil {
		return Snapshot{}, err
	}
	commit, err := g.out(ctx, nil, "commit-tree", "-m", "agentbus snapshot", s.Tree)
	if err != nil {
		return Snapshot{}, err
	}
	s.Commit = strings.TrimSpace(commit)
	return s, nil
}

// copyIndex copies a repository's index with its time: git reads again only
// the files whose own time is not before the index's (git's racy-git.txt), so
// a younger copy would pass an edit made right after the index was written.
func copyIndex(from, to string) error {
	st, err := os.Stat(from)
	if errors.Is(err, fs.ErrNotExist) { // a repository with nothing added yet
		return nil
	}
	if err != nil {
		return err
	}
	b, err := os.ReadFile(from)
	if err != nil {
		return err
	}
	if err := os.WriteFile(to, b, 0o600); err != nil {
		return err
	}
	return os.Chtimes(to, st.ModTime(), st.ModTime())
}

// sendable refuses what a snapshot would not carry whole: another repository
// inside this one, and a file whose content a git filter keeps elsewhere.
func sendable(ctx context.Context, g gitAt, tree string) error {
	es, err := entries(ctx, g, tree)
	if err != nil {
		return err
	}
	var paths strings.Builder
	for _, e := range es {
		if e.mode == "160000" {
			return fmt.Errorf("%s is a submodule, or a repository inside this one: not sent in this version", e.path)
		}
		paths.WriteString(e.path + "\x00")
	}
	out, err := g.out(ctx, strings.NewReader(paths.String()), "check-attr", "-z", "--stdin", "filter")
	if err != nil {
		return err
	}
	live := map[string]bool{"lfs": true} // a filter that no configuration defines does nothing
	f := strings.Split(out, "\x00")
	for i := 0; i+2 < len(f); i += 3 {
		path, name := f[i], f[i+2]
		if name == "unspecified" || name == "unset" || name == "set" {
			continue
		}
		on, known := live[name]
		if !known {
			for _, k := range []string{"clean", "smudge", "process"} {
				v, _ := g.out(ctx, nil, "config", "--get", "filter."+name+"."+k)
				on = on || strings.TrimSpace(v) != ""
			}
			live[name] = on
		}
		if on {
			what := "the git filter " + name
			if name == "lfs" {
				what = "Git LFS"
			}
			return fmt.Errorf("%s uses %s: not sent in this version", path, what)
		}
	}
	return nil
}

// ignored is what git ignores in the worktree and the node does not get, the
// first few names.
func ignored(ctx context.Context, top string) (names []string, more int) {
	out, err := gitAt{top, repoEnv()}.out(ctx, nil, "ls-files", "-z", "--others", "--ignored", "--exclude-standard", "--directory")
	if err != nil {
		return nil, 0
	}
	for n := range strings.SplitSeq(out, "\x00") {
		switch {
		case n == "":
		case len(names) < 5:
			names = append(names, n)
		default:
			more++
		}
	}
	return names, more
}
