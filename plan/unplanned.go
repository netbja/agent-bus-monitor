package plan

import (
	"sort"
	"strconv"
	"strings"

	"github.com/netbja/agent-bus-monitor/bus"
	"github.com/netbja/agent-bus-monitor/mergequeue"
)

// Unplanned is the plan's unplanned work (plan-lifecycle §A3): what merged
// into the base after the load (loadedAt, Unix ms) and belongs to no task.
//   - A request closed on merge (or recorded Merged) whose provenance is no
//     task of the plan, attached to none, and matching no task by its board
//     field or id.
//   - An off-bus PR (merged, from the forge's read; nil when not read) that
//     no request references by number, branch, head or merge commit, and
//     that is attached to no task.
//
// A PR in ignored is never listed, nor a request whose PR is. Sorted by key.
func Unplanned(f File, in Inputs, loadedAt int64, ignored map[int]bool, merged []mergequeue.MergedPR) []bus.UnplannedItem {
	planned := map[string]bool{} // board keys some task links, any rule
	attachedPR := map[int]bool{}
	tasks := map[string]bool{}
	for _, t := range f.Tasks {
		tasks[t.ID] = true
		planned[t.ID] = true
		if t.Board != "" {
			planned[t.Board] = true
		}
		for _, a := range in.Facts[t.ID].Attached {
			if l, ok := attachmentLink(a.Item); ok {
				if l.PR > 0 {
					attachedPR[l.PR] = true
				} else {
					planned[l.Task] = true
				}
			}
		}
	}
	refPR, refBranch, refCommit := map[int]bool{}, map[string]bool{}, map[string]bool{}
	var out []bus.UnplannedItem
	for key, e := range in.Board {
		r := e.Request
		if r == nil {
			continue
		}
		for _, b := range []string{e.Branch, r.Branch, r.WorkBranch} {
			if b != "" {
				refBranch[b] = true
			}
		}
		if r.Commit != "" {
			refCommit[r.Commit] = true
		}
		var pr int
		var head string
		var at int64
		switch {
		case r.Merged != nil:
			pr, head, at = r.Merged.PR, r.Merged.Head, r.Merged.At
		case r.ClosedOnMerge != nil:
			pr, head, at = r.ClosedOnMerge.PR, r.ClosedOnMerge.Head, e.Updated*1000
		default:
			continue
		}
		if pr > 0 {
			refPR[pr] = true
		}
		if head != "" {
			refCommit[head] = true
		}
		if at < loadedAt || planned[key] || ignored[pr] && pr > 0 {
			continue
		}
		if task, ok := strings.CutPrefix(r.Provenance, "plan:"); ok && tasks[task] {
			continue
		}
		out = append(out, bus.UnplannedItem{Key: "req:" + key, Source: bus.UnplannedRequest, Task: key, PR: pr, Head: head, MergedAt: at})
	}
	for _, p := range merged {
		if p.MergedAt < loadedAt || ignored[p.Number] || attachedPR[p.Number] || refPR[p.Number] || refBranch[p.Branch] ||
			refCommit[p.Head] || (p.MergeCommit != "" && refCommit[p.MergeCommit]) {
			continue
		}
		out = append(out, bus.UnplannedItem{Key: "pr:" + strconv.Itoa(p.Number), Source: bus.UnplannedOffBus, PR: p.Number, Title: p.Title,
			Head: p.Head, URL: p.URL, MergedAt: p.MergedAt})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Key < out[j].Key })
	return out
}
