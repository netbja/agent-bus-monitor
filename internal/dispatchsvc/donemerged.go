package dispatchsvc

import (
	"context"
	"sort"
	"time"

	"github.com/netbja/agent-bus-monitor/bus"
	"github.com/netbja/agent-bus-monitor/mergequeue"
)

// A done request's merge (plan-lifecycle §A2): this team closes its requests
// with request done before the merge, so nothing is left in review for the
// close on merge. The merge queue's pass judges the recorded commit of each
// done request, with the same Delivered test, and writes Merged on the ones
// delivered into the base (bus.FencedRequestDoneMerged). A request is judged
// when it becomes done, and again on each base move, until its commit is
// delivered or doneMergeWindow has passed; the first pass also goes back over
// the active plan's life (the backfill), newest first, at most
// doneMergeLimit.

// doneMergeWindow is how long after its done a request's commit is judged.
const doneMergeWindow = 30 * 24 * time.Hour

// doneMergeLimit bounds the requests judged in one pass.
const doneMergeLimit = 500

// doneMerge is one done request whose commit is delivered: the record to write.
type doneMerge struct {
	task, recorded, head string // recorded: the request's commit, head its full sha (G8)
	pr                   int
}

// doneMergeCand is a done request whose commit the pass may judge.
type doneMergeCand struct {
	task, head, branch string // head: the recorded commit, full or short (G8)
	at                 int64
}

// doneMergeSince is the window's start (Unix ms): doneMergeWindow back from
// now, or the plan's load (planAt, 0 none) when it is older and the
// backfill has not run.
func doneMergeSince(now time.Time, planAt int64, backfilled bool) int64 {
	since := now.Add(-doneMergeWindow).UnixMilli()
	if !backfilled && planAt > 0 && planAt < since {
		return planAt
	}
	return since
}

// doneMergeCands is the board's done requests with a recorded commit (a
// full sha, or a short one the pass resolves: G8),
// neither merged nor closed on merge, done at or after since; newest first,
// at most limit.
func doneMergeCands(board map[string]bus.BoardEntry, since int64, limit int) []doneMergeCand {
	var out []doneMergeCand
	for task, e := range board {
		r := e.Request
		if e.State != "done" || r == nil || !bus.ValidCommitID(r.Commit) || r.Merged != nil || r.ClosedOnMerge != nil || r.RespondedAt < since {
			continue
		}
		out = append(out, doneMergeCand{task: task, head: r.Commit, branch: r.Branch, at: r.RespondedAt})
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].at != out[j].at {
			return out[i].at > out[j].at
		}
		return out[i].task < out[j].task
	})
	if len(out) > limit {
		out = out[:limit]
	}
	return out
}

// branchPRs is the pull request of each branch the merge queue has seen:
// the forge's list of this pass, over the items of its last record (a PR
// merged since is in that record only).
func (c *mergeQueueChore) branchPRs(ctx context.Context, prs []mergequeue.PR) map[string]int {
	out := map[string]int{}
	if rec, err := c.b.MergeQueue(ctx); err == nil {
		for _, it := range rec.Items {
			if it.Number > 0 {
				out[it.Branch] = it.Number
			}
		}
	}
	for _, p := range prs {
		if p.Number > 0 {
			out[p.Branch] = p.Number
		}
	}
	return out
}

// doneMerged judges the done requests' commits against baseTip; a read that
// fails writes nothing (the next pass judges again). A head judged not
// delivered at this tip is not judged again until the base moves.
func (c *mergeQueueChore) doneMerged(ctx context.Context, env []string, baseTip string, now time.Time, prOf map[string]int) []doneMerge {
	if baseTip == "" {
		return nil
	}
	board, err := c.b.Board(ctx)
	if err != nil {
		return nil
	}
	// The plan's age bounds the backfill: a read that fails judges nothing
	// this pass, and the backfill is not marked done (reviewer-codex).
	planAt, err := c.planLoadedAt(ctx)
	if err != nil {
		return nil
	}
	if c.doneJudged == nil {
		c.doneJudged = map[string]string{}
	}
	var cands []doneMergeCand
	full := map[string]string{} // task -> its commit's full sha
	for _, cd := range doneMergeCands(board, doneMergeSince(now, planAt, c.doneBackfilled), doneMergeLimit) {
		if c.doneJudged[cd.task] == baseTip+" "+cd.head {
			continue
		}
		head, ok := cd.head, bus.ValidHead(cd.head)
		if !ok && c.resolveCommit != nil { // G8: a short commit, resolved here; unknown or ambiguous is not judged
			rctx, rcancel := context.WithTimeout(ctx, mergeQueueCall)
			h, found, err := c.resolveCommit(rctx, c.dir, env, cd.head)
			rcancel()
			head, ok = h, found && err == nil
		}
		if !ok {
			c.doneJudged[cd.task] = baseTip + " " + cd.head // again when the base moves
			continue
		}
		full[cd.task] = head
		cands = append(cands, cd)
	}
	if len(cands) == 0 {
		c.doneBackfilled = true
		return nil
	}
	heads := make([]string, len(cands))
	for i, cd := range cands {
		heads[i] = full[cd.task]
	}
	cctx, cancel := context.WithTimeout(ctx, mergeQueueCall)
	delivered, err := c.delivered(cctx, c.dir, env, baseTip, heads)
	cancel()
	if err != nil {
		return nil
	}
	c.doneBackfilled = true
	var out []doneMerge
	for _, cd := range cands {
		if delivered[full[cd.task]] {
			out = append(out, doneMerge{task: cd.task, recorded: cd.head, head: full[cd.task], pr: prOf[cd.branch]})
			delete(c.doneJudged, cd.task)
		} else {
			c.doneJudged[cd.task] = baseTip + " " + cd.head
		}
	}
	return out
}

// planLoadedAt is the active plan's load (Unix ms), 0 with no plan; a seam
// for tests (planRead).
func (c *mergeQueueChore) planLoadedAt(ctx context.Context) (int64, error) {
	if c.planRead != nil {
		return c.planRead(ctx)
	}
	rec, has, err := c.b.Plan(ctx)
	if err != nil || !has {
		return 0, err
	}
	return rec.LoadedAt, nil
}
