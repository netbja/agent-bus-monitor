package dispatchsvc

import (
	"context"
	"errors"
	"fmt"
	"slices"

	"github.com/netbja/agent-bus-monitor/bus"
	"github.com/netbja/agent-bus-monitor/mergequeue"
)

// ParkWork is what an agent could lose by parking (cleaning-up-agents §4.2
// check 3): its directory's or a held worktree's uncommitted changes, its
// held branches not on their remote, the stashes naming it.
type ParkWork struct {
	Dirty    []string // working trees with uncommitted changes
	Unpushed []string // held branches whose local tip is not on the remote
	Stashes  []string // stash messages naming the role
}

// Empty: nothing to lose.
func (w ParkWork) Empty() bool { return len(w.Dirty)+len(w.Unpushed)+len(w.Stashes) == 0 }

// ParkWorkOf is check 3 for role, run by the agent itself in its own
// directory (the dispatcher never runs git status), with the merge queue's
// readers and hardened git environment.
func ParkWorkOf(ctx context.Context, b *bus.Bus, getenv func(string) string, role string) (ParkWork, error) {
	c := serviceMergeQueueChore(b, getenv)
	if c == nil {
		return ParkWork{}, errors.New("no working directory")
	}
	return c.parkWork(ctx, role)
}

// parkWork: in a repository (git's own answer, mergequeue.InWorkTree), the pass's own judgement of role's losable work
// (judgeLosable) and the uncommitted changes of c.dir and of each worktree
// whose branch role holds open on the board; outside one, the dispatcher's
// fresh {p}:losable record, and no working tree to read. Any read that fails
// is an error: never "nothing to lose".
func (c *mergeQueueChore) parkWork(ctx context.Context, role string) (ParkWork, error) {
	env := mergeQueueEnv(c.environ())
	cctx, cancel := context.WithTimeout(ctx, mergeQueueCall)
	inRepo, err := c.inWorkTree(cctx, c.dir, env)
	cancel()
	if err != nil { // no answer is not "no repository" (reviewer-codex on 5b2)
		return ParkWork{}, fmt.Errorf("losable work unknown: whether %s is a git repository could not be read: %w", c.dir, err)
	}
	if !inRepo { // git's own answer: not a repository; the dispatcher's pass, when fresh
		rec, rerr := c.b.LosableRecord(ctx)
		now, nerr := c.b.ServerTime(ctx)
		l, ok := bus.FreshLosable(rec, role, now)
		if rerr != nil || nerr != nil || !ok {
			return ParkWork{}, fmt.Errorf("losable work unknown: %s is not a git repository and the dispatcher's record of %s is absent or older than %s", c.dir, role, bus.LosableFresh)
		}
		return ParkWork{Unpushed: l.Branches, Stashes: l.Stashes}, nil
	}
	found, ok := c.judgeLosable(ctx)
	if !ok {
		return ParkWork{}, errors.New("losable work unknown: a git or bus read failed")
	}
	w := ParkWork{Unpushed: found[role].Branches, Stashes: found[role].Stashes}
	board, err := c.b.Board(ctx)
	if err != nil {
		return ParkWork{}, err
	}
	var held []string
	for _, h := range mergequeue.HeldBranches(board) {
		if h.Role == role {
			held = append(held, h.Branch)
		}
	}
	cctx, cancel = context.WithTimeout(ctx, mergeQueueCall)
	wts, err := c.worktrees(cctx, c.dir, env)
	cancel()
	if err != nil {
		return ParkWork{}, fmt.Errorf("git worktree list: %w", err)
	}
	dirs := []string{c.dir}
	for _, wt := range wts {
		if wt.Branch != "" && slices.Contains(held, wt.Branch) && !slices.Contains(dirs, wt.Path) {
			dirs = append(dirs, wt.Path)
		}
	}
	for _, d := range dirs {
		cctx, cancel = context.WithTimeout(ctx, mergeQueueCall)
		out, err := c.porcelain(cctx, d, env)
		cancel()
		if err != nil {
			return ParkWork{}, fmt.Errorf("git status in %s: %w", d, err)
		}
		if out != "" {
			w.Dirty = append(w.Dirty, d)
		}
	}
	return w, nil
}
