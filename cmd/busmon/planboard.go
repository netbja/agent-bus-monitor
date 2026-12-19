package main

import (
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/netbja/agent-bus-monitor/bus"
	"github.com/netbja/agent-bus-monitor/plan"
)

// The plan's shared pieces (home-inbox-drawer §4): the sections, the
// progress, a task's facts and links. The drawer renderer that drew them as
// the plan's page (p, P) is gone: P shows the Plan tab's own renderer full
// screen (plan-lifecycle r7 §B10.5).

// planDetailRows is the selected task's detail under the list, inside the
// frame (views-redesign §4.1 point 2): a rule naming it, then two rows of
// its facts.
const planDetailRows = 3

// planSection is one section's rows, in the order they are drawn.
type planSection struct {
	name string
	rows []plan.Row
}

// planApproved says the task has the needed approvals, waiting for its
// delivery or the person's merge: APPROVED's (views-redesign §4, Q3).
func planApproved(r plan.Row) bool {
	return r.State != plan.Done && r.Verdict == plan.Approved && r.Task.Owner != plan.Person &&
		(r.State == plan.InReview || r.State == plan.Waiting)
}

// planPrioRank orders by priority: high, normal, low.
func planPrioRank(t plan.Task) int {
	switch t.Priority {
	case bus.PriorityHigh:
		return 0
	case bus.PriorityLow:
		return 2
	}
	return 1
}

// planSections splits the rows into the roadmap (views-redesign §4): NOW is
// in hand (in progress, in review, answered, blocked); APPROVED is what both
// reviewers approved, waiting for delivery or the merge; NEXT is not started
// and unblocked, the person's decisions among them; LATER is blocked by
// another task, then the low-priority tasks, blocked or not, then the
// unknown; DONE last. NOW and NEXT sort by priority, then file order.
// unknownOnly: a read failed and every row not done is Unknown, so the board
// draws no sections but those tasks, in file order, under one muted line.
func planSections(rows []plan.Row) (secs []planSection, unknownOnly bool) {
	var now, approved, next, waits, low, unknown, done []plan.Row
	for _, r := range rows {
		switch {
		case r.State == plan.Done:
			done = append(done, r)
		case r.State == plan.Unknown:
			unknown = append(unknown, r)
		case planApproved(r):
			approved = append(approved, r)
		case r.State == plan.Upcoming && len(r.WaitingOn) > 0:
			waits = append(waits, r)
		case (r.State == plan.Upcoming || r.State == plan.Waiting && r.Task.Owner == plan.Person) && r.Task.Priority == bus.PriorityLow:
			low = append(low, r)
		case r.State == plan.Upcoming, r.State == plan.Waiting && r.Task.Owner == plan.Person:
			next = append(next, r)
		default: // in progress, in review, answered, blocked, an agent's waiting
			now = append(now, r)
		}
	}
	if len(unknown) > 0 && len(unknown)+len(done) == len(rows) {
		return []planSection{{"", unknown}, {"DONE", done}}, true
	}
	byPrio := func(rs []plan.Row) {
		slices.SortStableFunc(rs, func(a, b plan.Row) int { return planPrioRank(a.Task) - planPrioRank(b.Task) })
	}
	byPrio(now)
	byPrio(next)
	later := append(append(waits, low...), unknown...)
	return []planSection{{"NOW", now}, {"APPROVED", approved}, {"NEXT", next}, {"LATER", later}, {"DONE", done}}, false
}

// planInHand is the plan's task in hand and the first upcoming one
// (plan.NowNext); ok says a plan is loaded. The idle view's next frame, the
// Plan header and its highlight read it (progress-line §2.3).
func planInHand(p planState) (now, next *plan.Row, ok bool) {
	if !p.loaded {
		return nil, nil, false
	}
	now, next = plan.NowNext(p.rows)
	return now, next, true
}

// planProgress is the line above the sections: the plan, "N of M done", a
// bar of thin cells (never animated), the share, then the task in hand and
// the next one (progress-line §2.3), next dropped first, then now, when the
// width is short; narrow: "6/11 55%" only.
func planProgress(p planState, width int, tier Tier) Line {
	done, total := plan.Count(p.rows)
	pct := 0
	if total > 0 {
		pct = done * 100 / total
	}
	count := fmt.Sprintf("%d/%d", done, total)
	if p.partial {
		count += "?"
	}
	if tier == TierNarrow {
		return Line{{Text: fmt.Sprintf("%s %d%%", count, pct), Role: RoleMuted}}
	}
	count = fmt.Sprintf("%d of %d", done, total)
	if p.partial {
		count += "?"
	}
	l := Line{{Text: Preview(p.file.Plan), Role: RoleText}, {Text: "  " + count + " done  ", Role: RoleMuted}}
	barW := clamp(width/6, 6, 20)
	fill := 0
	if total > 0 {
		fill = done * barW / total
	}
	l = append(l, Seg{Text: strings.Repeat(GlyphThinBar, fill), Role: RoleDone}, Seg{Text: strings.Repeat(GlyphThinBar, barW-fill), Role: RoleMuted}) // the gauges' thin cells
	l = append(l, Seg{Text: fmt.Sprintf("  %d%%", pct), Role: RoleMuted})
	sep := Seg{Text: "  " + GlyphNone + "  ", Role: RoleMuted}
	now, next, _ := planInHand(p)
	if now == nil && next == nil && total > 0 && done == total {
		return append(l, sep, Seg{Text: "every task is done", Role: RoleMuted})
	}
	var parts []Line
	if now != nil {
		parts = append(parts, Line{{Text: "now: ", Role: RoleMuted}, {Text: Preview(now.Task.Title), Role: RoleText}, {Text: inHandOwner(*now), Role: RoleMuted}})
	}
	if next != nil {
		parts = append(parts, Line{{Text: "next: ", Role: RoleMuted}, {Text: Preview(next.Task.Title), Role: RoleMuted}})
	}
	for n := len(parts); n >= 0; n-- { // too wide: next goes first, then now
		try := append(Line(nil), l...)
		for _, part := range parts[:n] {
			try = append(append(try, sep), part...)
		}
		if try.Width() <= width {
			return try
		}
	}
	return l
}

// inHandOwner is " (owner)", or "" with no owner.
func inHandOwner(r plan.Row) string {
	if r.Task.Owner == "" {
		return ""
	}
	return " (" + Preview(r.Task.Owner) + ")"
}

// drawPlanDetail draws the detail's rows from (x, y), w cells wide.
func drawPlanDetail(g cellSink, x, y, w int, detail []Line) {
	for i, l := range detail {
		drawLine(g, x, y+i, w, l, false)
	}
}

// planLink is the plan task that names a board task (its board field).
type planLink struct {
	id, title string
	state     plan.State
}

// planLinks maps each board task a plan task names to that plan task
// (progress-line §2.2); empty without a plan.
func planLinks(p planState) map[string]planLink {
	out := map[string]planLink{}
	if !p.loaded {
		return out
	}
	for _, r := range p.rows {
		if r.Task.Board != "" {
			out[r.Task.Board] = planLink{id: r.Task.ID, title: r.Task.Title, state: r.State}
		}
	}
	return out
}

// planLinkLine is a request page's plan line: "plan  #t4 the title (in
// progress)"; ok false when no plan task names the request.
func planLinkLine(links map[string]planLink, task string) (Line, bool) {
	pl, ok := links[task]
	if !ok {
		return nil, false
	}
	return Line{S(RoleMuted, "plan  "), S(RoleText, "#"+Preview(pl.id)+" "+Preview(pl.title)), S(RoleMuted, " ("+plan.Label(pl.state)+")")}, true
}

// planParallel is the parallel exception's reason of r's board request
// (its board field), "" none.
func planParallel(r plan.Row, reqs []request) string {
	if r.Task.Board == "" {
		return ""
	}
	for _, q := range reqs {
		if q.Task == r.Task.Board && q.Tracked {
			return q.Parallel
		}
	}
	return ""
}

// planProgressLine is the progress line under a task in progress whose
// board request (its board field) was accepted.
func planProgressLine(r plan.Row, reqs []request, paces map[string]pace, now time.Time) (Line, bool) {
	if r.State != plan.InProgress || r.Task.Board == "" {
		return nil, false
	}
	for _, q := range reqs {
		if q.Task == r.Task.Board && q.Tracked && q.State == "accepted" {
			return progressLine(q, paces[reqOwner(q)], now)
		}
	}
	return nil, false
}
