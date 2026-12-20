package main

import (
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/netbja/agent-bus-monitor/internal/textfmt"
)

// One diagnosis for the Board and the Plan (board-plan-refinements §5):
// a pure function of a scope's tasks, the Board's (the project) or the
// Plan's (the release), drawn by one formatter, so equal input gives the
// same sentence. The first cause that holds:
//
//  1. a human dependency: Waits on you · <agent> needs <need> · <jump>
//  2. a blocker or a stall: Blocked · <task>: <reason> · w nudge <agent>
//     Stalled · <task> no progress for 9h · last activity <agent> 20m ago · w nudge <agent>
//  3. no eligible reviewer: No eligible reviewer · <task> waits for <reviewer> (<why>), … · w nudge <agent>;
//     a task with no gate at all (undispatched): <task>: review asked, no reviewer dispatched
//  4. neutral: Reviewing · N with <reviewers>, oldest Xh; Next to land · N;
//     Moving · P in progress · R ready; Waiting only; Done; "" when empty.
//
// Nothing is stored: a warning clears when its cause does. It replaces the
// "Stuck on" line's rules (§1.4 conflict 4).

// diagStage is a task's workflow stage, as the diagnosis counts it.
type diagStage int

const (
	dsReady    diagStage = iota // a plan task whose dependencies are done
	dsProgress                  // accepted, working
	dsReview
	dsMerge // approved, in the merge queue
	dsBlocked
	dsWaiting // requested, queued behind another, or answered
	dsDone
)

// Why a reviewer cannot take a review now (§5.1 cause 3); "" eligible.
const (
	whyBusy     = "busy"
	whyAwaiting = "awaiting approval"
	whyUnknown  = "unknown"
)

// diagReviewer is an expected reviewer of a task in review, and why it is
// not eligible ("" when it is).
type diagReviewer struct{ Name, Why string }

// diagTask is one task of a scope: everything the causes read, from the
// Board's card or the Plan's row (diagTasksOf).
type diagTask struct {
	ID        string // the plan task's id, else the card's key: what After names
	Name      string // drawn
	Agent     string // its owner
	Stage     diagStage
	Need      *attnItem // the human dependency, nil none (its oldest item)
	Reason    string    // a blocked task's reason
	Since     time.Time // in its stage since: Reviewing's oldest
	Progress  time.Time // its last progress (§5.2); zero unknown, never a stall
	Activity  time.Time // its agent's own last activity: shown, never a stall
	Reviewers []diagReviewer
	After     []string // the tasks it waits on: Impact's graph
	Hidden    bool     // under the Board's filter: counted in total, not in visible
}

// diagScope is what diagnose reads: a scope's tasks, its name ("" the
// project, not printed), the stall threshold (board.stall_after, 0 off),
// and whether a filter hides some of its tasks (counts read visible/total).
type diagScope struct {
	Name       string
	Tasks      []diagTask
	StallAfter time.Duration
	Filtered   bool
}

// diagnosis is the scope's first cause (§5.1): its lead words, the rest of
// the sentence, the agent concerned, the explicit action, the cause's
// tasks, the oldest age, and the unfinished tasks behind them.
type diagnosis struct {
	Cause, Scope, Agent, Action string
	Detail                      string
	IDs                         []string
	Oldest                      time.Duration
	Impact                      int
}

// diagNeedWords are an attention item's Need in the sentence.
var diagNeedWords = map[string]string{"ask": "an answer", "merge": "a merge", "wait": "you in its terminal", "review": "a review", "decide": "a decision"}

// diagnose is s's diagnosis at now.
func diagnose(s diagScope, now time.Time) diagnosis {
	d := diagnosis{Scope: s.Name}
	byOldest := diagByOldest
	var need, blocked, stalled, noReviewer []diagTask
	for _, t := range s.Tasks {
		switch {
		case t.Stage == dsDone:
		case t.Need != nil:
			need = append(need, t)
		case t.Stage == dsBlocked:
			blocked = append(blocked, t)
		case diagStalled(s, t, now):
			stalled = append(stalled, t)
		case t.Stage == dsReview && !diagEligible(t.Reviewers):
			noReviewer = append(noReviewer, t)
		}
	}
	switch {
	case len(need) > 0: // 1. a human dependency
		t := byOldest(need, func(t diagTask) time.Time { return t.Need.Since })[0]
		w := diagNeedWords[t.Need.Need]
		if w == "" {
			w = t.Need.Need
		}
		who := t.Need.Agent
		if who == "" {
			who = t.Agent
		}
		d.Cause, d.Agent, d.Action = "Waits on you", who, t.Need.Jump
		d.Detail = Preview(who) + " needs " + w
		d.IDs = []string{t.ID}
		if !t.Need.Since.IsZero() {
			d.Oldest = now.Sub(t.Need.Since)
		}
	case len(blocked) > 0: // 2. an explicit blocker
		t := byOldest(blocked, func(t diagTask) time.Time { return t.Since })[0]
		d.Cause, d.Agent, d.Action, d.IDs = "Blocked", t.Agent, diagNudge(t.Agent), []string{t.ID}
		d.Detail = Preview(t.Name)
		if t.Reason != "" {
			d.Detail += ": " + Preview(textfmt.OneLine(t.Reason))
		}
	case len(stalled) > 0: // 2. a stall: progress, not activity (§5.2)
		d = diagStallOf(s, stalled, now)
	case len(noReviewer) > 0: // 3. no eligible reviewer
		t := byOldest(noReviewer, func(t diagTask) time.Time { return t.Since })[0]
		d.Cause, d.IDs = "No eligible reviewer", []string{t.ID}
		if len(t.Reviewers) == 0 {
			d.Agent, d.Action = t.Agent, diagNudge(t.Agent)
			d.Detail = Preview(t.Name) + ": review asked, no reviewer dispatched"
			break
		}
		var ws []string
		for _, r := range t.Reviewers {
			ws = append(ws, Preview(r.Name)+" ("+r.Why+")")
		}
		d.Agent = t.Reviewers[0].Name
		d.Action = diagNudge(d.Agent)
		d.Detail = Preview(t.Name) + " waits for " + strings.Join(ws, ", ")
	default: // 4. neutral
		return diagNeutral(s, now)
	}
	d.Impact = diagImpact(s.Tasks, d.IDs)
	return d
}

// diagByOldest sorts ts by at, oldest first, an unknown time last, ties by id.
func diagByOldest(ts []diagTask, at func(diagTask) time.Time) []diagTask {
	slices.SortStableFunc(ts, func(a, b diagTask) int {
		x, y := at(a), at(b)
		switch {
		case x.Equal(y):
			return strings.Compare(a.ID, b.ID)
		case x.IsZero():
			return 1
		case y.IsZero():
			return -1
		case x.Before(y):
			return -1
		}
		return 1
	})
	return ts
}

// diagStalled: t has made no progress past the threshold (§5.2). Only a
// task its agent moves: in progress or in review, a queued merge waits on CI
// or the person, not its agent; a task waiting on the person is not stalled.
func diagStalled(s diagScope, t diagTask, now time.Time) bool {
	return t.Need == nil && s.StallAfter > 0 && (t.Stage == dsProgress || t.Stage == dsReview) &&
		!t.Progress.IsZero() && now.Sub(t.Progress) > s.StallAfter
}

// diagStallOf is the Stalled diagnosis of the oldest of stalled.
func diagStallOf(s diagScope, stalled []diagTask, now time.Time) diagnosis {
	t := diagByOldest(stalled, func(t diagTask) time.Time { return t.Progress })[0]
	d := diagnosis{Scope: s.Name, Cause: "Stalled", Agent: t.Agent, Action: diagNudge(t.Agent), IDs: []string{t.ID}}
	d.Oldest = now.Sub(t.Progress)
	d.Detail = Preview(t.Name) + " no progress for " + humanAge(d.Oldest)
	if !t.Activity.IsZero() && t.Agent != "" {
		d.Detail += " · last activity " + Preview(t.Agent) + " " + humanAge(now.Sub(t.Activity)) + " ago"
	}
	return d
}

// diagStall is s's stall whatever outranks it in diagnose (a need, a
// blocked task): the Plan's banner reads it (board-v3-plan §5.2, foureyes
// on board-v3-p1 r1); no stall, the zero diagnosis.
func diagStall(s diagScope, now time.Time) diagnosis {
	var stalled []diagTask
	for _, t := range s.Tasks {
		if diagStalled(s, t, now) {
			stalled = append(stalled, t)
		}
	}
	if len(stalled) == 0 {
		return diagnosis{}
	}
	d := diagStallOf(s, stalled, now)
	d.Impact = diagImpact(s.Tasks, d.IDs)
	return d
}

// diagEligible: one expected reviewer at least can take the review now.
func diagEligible(rs []diagReviewer) bool {
	for _, r := range rs {
		if r.Why == "" {
			return true
		}
	}
	return false
}

// diagNudge is w's action on an agent, "" when the card names none.
func diagNudge(agent string) string {
	if agent == "" {
		return ""
	}
	return "w nudge " + Preview(agent)
}

// diagNeutral is cause 4: what moves, nothing to act on. It never names an
// agent who could take a task.
func diagNeutral(s diagScope, now time.Time) diagnosis {
	d := diagnosis{Scope: s.Name}
	count := map[diagStage][2]int{} // visible, total
	reviewers := map[string]bool{}
	var oldest time.Time
	var review []string
	any := false
	for _, t := range s.Tasks {
		any = true
		c := count[t.Stage]
		c[1]++
		if !t.Hidden {
			c[0]++
		}
		count[t.Stage] = c
		if t.Stage == dsReview {
			review = append(review, t.ID)
			for _, r := range t.Reviewers {
				reviewers[r.Name] = true
			}
			if !t.Since.IsZero() && (oldest.IsZero() || t.Since.Before(oldest)) {
				oldest = t.Since
			}
		}
	}
	n := func(st diagStage) string {
		c := count[st]
		if s.Filtered && c[0] != c[1] {
			return fmt.Sprintf("%d/%d", c[0], c[1])
		}
		return fmt.Sprint(c[1])
	}
	switch {
	case !any:
		return d
	case count[dsReview][1] > 0:
		d.Cause, d.IDs = "Reviewing", review
		d.Detail = n(dsReview)
		if names := slices.Sorted(maps.Keys(reviewers)); len(names) > 0 {
			d.Detail += " with " + Preview(strings.Join(names, ", "))
		}
		if !oldest.IsZero() {
			d.Oldest = now.Sub(oldest)
			d.Detail += ", oldest " + humanAge(d.Oldest)
		}
		d.Impact = diagImpact(s.Tasks, review)
	case count[dsMerge][1] > 0:
		d.Cause, d.Detail = "Next to land", n(dsMerge)
	case count[dsProgress][1]+count[dsReady][1] > 0:
		d.Cause, d.Detail = "Moving", n(dsProgress)+" in progress · "+n(dsReady)+" ready"
	case count[dsWaiting][1]+count[dsBlocked][1] > 0:
		d.Cause = "Waiting only"
	default:
		d.Cause = "Done"
	}
	return d
}

// diagImpact is the count of distinct unfinished tasks waiting, at any
// depth and across groups, on the given ones; those not counted.
func diagImpact(ts []diagTask, ids []string) int {
	waiters := map[string][]string{}
	open := map[string]bool{}
	for _, t := range ts {
		open[t.ID] = t.Stage != dsDone
		for _, on := range t.After {
			waiters[on] = append(waiters[on], t.ID)
		}
	}
	cause := map[string]bool{}
	for _, id := range ids {
		cause[id] = true
	}
	seen := map[string]bool{}
	queue := slices.Clone(ids)
	for len(queue) > 0 {
		id := queue[0]
		queue = queue[1:]
		for _, w := range waiters[id] {
			if !seen[w] && !cause[w] {
				seen[w] = true
				queue = append(queue, w)
			}
		}
	}
	n := 0
	for id := range seen {
		if open[id] {
			n++
		}
	}
	return n
}

// diagText is d's sentence: its scope when it is not the project, the
// cause, the detail, the tasks behind, the action; "" when there is none.
func diagText(d diagnosis) string {
	if d.Cause == "" {
		return ""
	}
	parts := []string{d.Cause}
	if d.Scope != "" {
		parts[0] = Preview(d.Scope) + " · " + d.Cause
	}
	if d.Detail != "" {
		parts = append(parts, d.Detail)
	}
	if d.Impact > 0 {
		them := "them"
		if len(d.IDs) == 1 {
			them = "it"
		}
		parts = append(parts, textfmt.Count(d.Impact, "task")+" wait behind "+them)
	}
	if d.Action != "" {
		parts = append(parts, d.Action)
	}
	return strings.Join(parts, " · ")
}

// diagLine is d drawn at width: its lead words bold, the rest muted; nil
// when there is no diagnosis. The Board and the Plan both draw it.
func diagLine(d diagnosis, width int) Line {
	s := diagText(d)
	if s == "" {
		return nil
	}
	lead := d.Cause
	if d.Scope != "" {
		lead = Preview(d.Scope) + " · " + d.Cause
	}
	l := Line{{Text: lead, Role: RoleText, Bold: true}}
	if rest := strings.TrimPrefix(s, lead); rest != "" {
		l = append(l, Seg{Text: rest, Role: RoleMuted})
	}
	return FitLine(l, width)
}
