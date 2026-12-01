package dispatchsvc

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/netbja/agent-bus-monitor/mergequeue"
)

// parkChore is losChore with worktrees: the agent's directory (c.dir), a
// worktree on coder/new and one on coder2/p, each dirty as dirty says.
func parkChore(t *testing.T, dirty map[string]bool) *mergeQueueChore {
	t.Helper()
	c, _ := losChore(t, "git@github.com:o/r.git")
	c.inWorkTree = func(context.Context, string, []string) (bool, error) { return true, nil }
	c.worktrees = func(context.Context, string, []string) ([]mergequeue.Worktree, error) {
		return []mergequeue.Worktree{{Path: c.dir, Branch: "dev"}, {Path: "/wt/new", Branch: "coder/new"}, {Path: "/wt/p", Branch: "coder2/p"}, {Path: "/wt/detached"}}, nil
	}
	c.porcelain = func(_ context.Context, dir string, _ []string) (string, error) {
		if dirty[dir] {
			return "?? x", nil
		}
		return "", nil
	}
	return c
}

// cleaning-up-agents §4.2 check 3, run in the agent's own directory: its
// unpushed held branches and the stashes naming it (the pass's judgement),
// and the uncommitted changes of its directory and of each worktree whose
// branch it holds on the board; another role's worktree is not its own.
func TestParkWork(t *testing.T) {
	ctx := context.Background()
	c := parkChore(t, map[string]bool{"/wt/new": true, "/wt/p": true})
	w, err := c.parkWork(ctx, "coder")
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(w.Unpushed, []string{"coder/far", "coder/new"}) || !slices.Equal(w.Stashes, []string{"On coder/new: wip"}) || !slices.Equal(w.Dirty, []string{"/wt/new"}) || w.Empty() {
		t.Fatalf("coder: %+v", w)
	}
	if w, err := c.parkWork(ctx, "docs"); err != nil || !w.Empty() {
		t.Fatalf("docs: %+v %v", w, err)
	}
	c = parkChore(t, nil)
	c.porcelain = func(_ context.Context, dir string, _ []string) (string, error) {
		if dir == c.dir {
			return " M f", nil
		}
		return "", nil
	}
	if w, err := c.parkWork(ctx, "docs"); err != nil || !slices.Equal(w.Dirty, []string{c.dir}) {
		t.Fatalf("its own directory dirty: %+v %v", w, err)
	}
}

// A read that fails refuses (never "nothing to lose"); outside a repository
// the dispatcher's fresh record answers, and none fresh refuses.
func TestParkWorkUnknown(t *testing.T) {
	ctx := context.Background()
	for name, set := range map[string]func(c *mergeQueueChore){
		"git status": func(c *mergeQueueChore) {
			c.porcelain = func(context.Context, string, []string) (string, error) { return "", errors.New("boom") }
		},
		"worktrees": func(c *mergeQueueChore) {
			c.worktrees = func(context.Context, string, []string) ([]mergequeue.Worktree, error) { return nil, errors.New("boom") }
		},
		"stash list": func(c *mergeQueueChore) {
			c.stashes = func(context.Context, string, []string) ([]string, error) { return nil, errors.New("boom") }
		},
	} {
		c := parkChore(t, nil)
		set(c)
		if _, err := c.parkWork(ctx, "coder"); err == nil {
			t.Errorf("%s failed: no error", name)
		}
	}
	c := parkChore(t, nil)
	c.inWorkTree = func(context.Context, string, []string) (bool, error) { return false, nil }
	if _, err := c.parkWork(ctx, "coder"); err == nil || !strings.Contains(err.Error(), "unknown") {
		t.Fatalf("no repository, no record: %v", err)
	}
	if err := c.losablePass(ctx, "mq"); err != nil {
		t.Fatal(err)
	}
	w, err := c.parkWork(ctx, "coder")
	if err != nil || !slices.Equal(w.Unpushed, []string{"coder/far", "coder/new"}) || len(w.Stashes) != 1 || len(w.Dirty) != 0 {
		t.Fatalf("no repository, the pass's record: %+v %v", w, err)
	}
	// reviewer-codex on 5b2: a repository check that failed (git missing, a
	// timeout, an unreadable folder) is no answer: refused, even with that
	// fresh record, and the working tree is never assumed clean.
	c.inWorkTree = func(context.Context, string, []string) (bool, error) { return false, errors.New("git is not on PATH") }
	if _, err := c.parkWork(ctx, "coder"); err == nil || !strings.Contains(err.Error(), "git is not on PATH") {
		t.Fatalf("repository check failed: %v", err)
	}
}
