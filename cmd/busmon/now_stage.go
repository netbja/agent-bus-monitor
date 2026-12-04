package main

import (
	"time"

	"github.com/netbja/agent-bus-monitor/bus"
)

// stageLine is an In progress card's stages (work-view-polish §1):
// build › review › merge, the request's own bright, the others dim, then its
// age dim. accepted is build, review is review; a head the merge queue holds
// approved (an item, a blocked one, or an approval not delivered yet), by
// the request's branch or subject, is merge. Any other state has none.
func stageLine(r request, mq bus.MergeQueueRecord, now time.Time) (Line, bool) {
	cur := ""
	switch r.State {
	case "accepted":
		cur = "build"
	case "review":
		cur = "review"
	default:
		return nil, false
	}
	if approvedHead(r, mq) {
		cur = "merge"
	}
	l := Line{{Text: "  ", Role: RoleDim}}
	for i, s := range []string{"build", "review", "merge"} {
		if i > 0 {
			l = append(l, Seg{Text: " " + GlyphStage + " ", Role: RoleDim})
		}
		if s == cur {
			l = append(l, Seg{Text: s, Role: RoleText, Bold: true})
		} else {
			l = append(l, Seg{Text: s, Role: RoleDim})
		}
	}
	at := r.Updated
	if at.IsZero() {
		at = r.Accepted
	}
	if !at.IsZero() {
		l = append(l, Seg{Text: " " + humanAge(now.Sub(at)), Role: RoleDim})
	}
	return l, true
}

// approvedHead: the merge queue holds an approved head of r's, by its
// branch or its subject (the task, or its pr- form).
func approvedHead(r request, mq bus.MergeQueueRecord) bool {
	names := func(branch string, subjects ...string) bool {
		if r.Branch != "" && branch == r.Branch {
			return true
		}
		for _, s := range subjects {
			if r.Task != "" && (s == r.Task || s == "pr-"+r.Task) {
				return true
			}
		}
		return false
	}
	for _, it := range append(append([]bus.MergeItem(nil), mq.Items...), mq.Blocked...) {
		if names(it.Branch, it.Subjects...) {
			return true
		}
	}
	for _, u := range mq.Undelivered {
		if names(u.Branch, u.Subject) {
			return true
		}
	}
	return false
}
