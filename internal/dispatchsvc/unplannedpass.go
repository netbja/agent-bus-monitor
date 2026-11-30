package dispatchsvc

import (
	"context"
	"time"

	"github.com/netbja/agent-bus-monitor/bus"
	"github.com/netbja/agent-bus-monitor/forge"
	"github.com/netbja/agent-bus-monitor/mergequeue"
	"github.com/netbja/agent-bus-monitor/plan"
)

// The plan's unplanned work in the merge queue's pass (plan-lifecycle §A3,
// step 2a): judged after the queue, written fenced with the pass's other
// writes. No git history is parsed.

// unplannedPass is one pass's unplanned items, for the plan loaded at
// loadedAt; forgeRead says the forge's merged PRs were read.
type unplannedPass struct {
	loadedAt  int64
	items     []bus.UnplannedItem
	forgeRead bool
	notice    string
}

// unplanned judges the active plan's unplanned work; nil (nothing written)
// with no plan, or when the plan, the board, its facts or the ignored PRs
// cannot be read: the previous items stand. The forge's merged PRs are read
// only from GitHub with gh (the merge queue's own reader); another forge,
// or no gh, gives the board's requests only and a notice.
func (c *mergeQueueChore) unplanned(ctx context.Context, env []string, kind forge.Kind, gh bool, base string) *unplannedPass {
	act, ok, err := plan.Load(ctx, c.b)
	if err != nil || !ok {
		return nil
	}
	board, err := c.b.Board(ctx)
	if err != nil {
		return nil
	}
	facts, err := c.b.PlanFacts(ctx)
	if err != nil {
		return nil
	}
	ignored, err := c.b.PlanIgnored(ctx)
	if err != nil {
		return nil
	}
	u := &unplannedPass{loadedAt: act.Record.LoadedAt}
	var merged []mergequeue.MergedPR
	switch {
	case kind == forge.GitHub && gh && c.githubMerged != nil:
		cctx, cancel := context.WithTimeout(ctx, mergeQueueCall)
		m, err := c.githubMerged(cctx, c.dir, env, base, time.UnixMilli(u.loadedAt))
		cancel()
		if err != nil { // a failed or cut read: the previous off-bus items stay (the script keeps them)
			u.notice = "off-bus PRs not read this pass: " + err.Error()
		} else {
			merged, u.forgeRead = m, true
		}
	case kind == forge.GitHub:
		u.notice = "off-bus PRs not read: no forge reader for github (gh missing)"
	default:
		u.notice = "off-bus PRs not read: no forge reader for " + string(kind)
	}
	u.items = plan.Unplanned(act.File, plan.Inputs{Board: board, Facts: facts}, u.loadedAt, ignored, merged)
	return u
}
