package main

import (
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/netbja/agent-bus-monitor/bus"
	"github.com/netbja/agent-bus-monitor/plan"
)

// redesign build plan §5.2: the Plan's groups unfolded, F and W.

// polled is m after a poll that found p.
func polled(t *testing.T, m Model, p planState) Model {
	t.Helper()
	s := m.snap
	s.planState = p
	return step(t, m, pollMsg{snap: s, at: m.now})
}

// finished is twelve with every task of the groups gs done.
func finished(gs ...string) planState {
	p := twelve()
	var done []string
	for _, r := range p.rows {
		if slices.Contains(gs, r.Task.Group) {
			done = append(done, r.Task.ID)
		}
	}
	return pmPlan(p.file.Groups, p.file.Tasks, done...)
}

// planRowsText are the list's rows, as text, each with its key.
func planRowsText(m Model) string {
	var b strings.Builder
	for _, it := range m.lists.plan.items {
		fmt.Fprintf(&b, "%s|%s\n", it.Key, it.Line.text())
	}
	return b.String()
}

// The group open at first is the first with a task to do, until the person
// opens or folds one; another plan starts again.
func TestPlanFirstOpenGroup(t *testing.T) {
	pinLocal(t)
	m := keys(t, planShellOf(t, twelve(), 130, 45), '2')
	m = polled(t, m, finished("g01"))
	wantOpen(t, m, "g01 finished", "g02")
	m = clickPlanRow(t, m, planTabGroup+"g04")
	wantOpen(t, m, "a click on g04", "g02", "g04")
	m = polled(t, m, finished("g01", "g02"))
	wantOpen(t, m, "g02 finished after a click", "g04")
	m = clickPlanRow(t, m, planTabGroup+"g04")
	wantOpen(t, m, "every group folded")
	m = polled(t, m, finished("g01", "g02"))
	wantOpen(t, m, "folded, a poll later")
	next := twelve()
	next.file.Plan = "v9.9"
	m = polled(t, m, next)
	wantOpen(t, m, "another plan", "g01")
}

// A task that leaves the list hands the selection to its neighbour, not to the
// plan's first task.
func TestPlanSelectionAfterItsTaskMerges(t *testing.T) {
	pinLocal(t)
	m := keys(t, twelveShell(t), 'F')
	m.lists.plan.Select(planTabTask + "g03-t2")
	p := twelve()
	m = polled(t, m, pmPlan(p.file.Groups, p.file.Tasks, "g03-t2"))
	if got := m.lists.plan.Selected(); got != planTabTask+"g03-t3" {
		t.Fatalf("g03-t2 merged: selected %q, want g03-t3", got)
	}
}

// A plan that cannot be read for a poll comes back on the task that was
// selected.
func TestPlanSelectionAfterThePlanComesBack(t *testing.T) {
	pinLocal(t)
	m := keys(t, twelveShell(t), 'j', 'j')
	sel := m.lists.plan.Selected()
	if sel != planTabTask+"g01-t3" {
		t.Fatalf("j twice selected %q", sel)
	}
	m = polled(t, m, planState{})
	if got := m.lists.plan.Selected(); got != "" {
		t.Fatalf("no plan: selected %q", got)
	}
	if m = polled(t, m, twelve()); m.lists.plan.Selected() != sel {
		t.Fatalf("the plan is back: selected %q, want %q", m.lists.plan.Selected(), sel)
	}
}

// F with a task selected folds its group under it: the group's row is selected.
// Two copies of the model never share the set.
func TestPlanFoldAllSelectsTheGroupsRow(t *testing.T) {
	pinLocal(t)
	m := keys(t, twelveShell(t), 'F')
	m.lists.plan.Select(planTabTask + "g07-t3")
	f := keys(t, m, 'F')
	wantOpen(t, f, "F")
	if got := f.lists.plan.Selected(); got != planTabGroup+"g07" || screenRowOf(f, got) < 0 {
		t.Fatalf("F selected %q, on row %d", got, screenRowOf(f, got))
	}
	if got := m.ui.plan.open; len(got) != 12 || slices.Contains(got, "") {
		t.Fatalf("the model F was pressed on has %q open, had 12 groups", got)
	}
}

// Under a filter F opens and folds the groups it shows, and leaves the others.
func TestPlanFUnderAFilter(t *testing.T) {
	pinLocal(t)
	m := keys(t, twelveShell(t), 'f', 'g', '0', '3', kEnter)
	wantOpen(t, m, "the filter, its matches in a folded group", "g03")
	if got := m.lists.plan.Selected(); got != planTabTask+"g03-t1" {
		t.Fatalf("the filter selected %q, want its first match", got)
	}
	m = keys(t, m, 'F')
	wantOpen(t, m, "F, all it shows open")
	m = keys(t, m, kEsc)
	wantOpen(t, m, "the filter cleared", "g01")
}

// F, W and d hold the selected row on its screen row, on a list that can
// scroll.
func TestPlanSelectionHeld(t *testing.T) {
	pinLocal(t)
	p := twelve()
	start := func(t *testing.T) Model {
		m := keys(t, planShellOf(t, pmPlan(p.file.Groups, p.file.Tasks, "g05-t1", "g06-t1"), 130, 27), '2')
		m.ui.plan.setOpen(true, "g06")
		m.refresh()
		m.lists.plan.Select(planTabTask + "g06-t3")
		m.lists.plan.viewport()
		return m
	}
	for _, c := range []struct {
		name string
		ks   []any
	}{{"F", []any{'F'}}, {"d", []any{'d'}}, {"W", []any{'W'}}, {"W twice", []any{'W', 'W'}}, {"up, d", []any{'d'}}} {
		t.Run(c.name, func(t *testing.T) {
			m := start(t)
			if c.name == "up, d" { // off the last line, where the list alone would hold it
				m = keys(t, m, 'k')
			}
			sel := m.lists.plan.Selected()
			before := screenRowOf(m, sel)
			m = keys(t, m, c.ks...)
			for _, when := range []string{"at once", "after a poll"} {
				if got := m.lists.plan.Selected(); got != sel || screenRowOf(m, sel) != before {
					t.Fatalf("%s: selected %q on row %d, was %q on %d\n%s", when, got, screenRowOf(m, got), sel, before, m.grid().plain())
				}
				m = step(t, m, pollMsg{snap: m.snap, at: m.now})
			}
		})
	}
}

// W pressed on a group's row: its first task is selected, and W again gives the
// same page back; with another task selected there, that task's group opens.
func TestPlanWaitsFromAGroupsRow(t *testing.T) {
	pinLocal(t)
	onG04 := func() Model { // the copies of a model share its lists: each path starts anew
		m := keys(t, twelveShell(t), kHome, kEnter)
		wantOpen(t, m, "every group folded")
		m.lists.plan.Select(planTabGroup + "g04")
		return m
	}
	before := planRowsText(onG04())
	w := keys(t, onG04(), 'W')
	if got := w.lists.plan.Selected(); got != planTabTask+"g04-t1" {
		t.Fatalf("W on g04's row selected %q", got)
	}
	back := keys(t, w, 'W')
	if got := planRowsText(back); got != before || back.lists.plan.Selected() != planTabGroup+"g04" {
		t.Fatalf("W twice: selected %q\n%s\nwas\n%s", back.lists.plan.Selected(), got, before)
	}
	moved := keys(t, onG04(), 'W', 'j', 'W')
	wantOpen(t, moved, "W again on another task", "g04")
	if got := moved.lists.plan.Selected(); got != planTabTask+"g04-t2" {
		t.Fatalf("W again on another task: %q", got)
	}
	// The row W left once is forgotten: from the task itself, W and back stay on it.
	later := keys(t, onG04(), 'W', 'W', kEnter, 'j', 'W', 'W')
	if got := later.lists.plan.Selected(); got != planTabTask+"g04-t1" {
		t.Fatalf("W and back from g04's first task: %q", got)
	}
}

// Where no group's row can fold, F and W do nothing and the footer offers
// neither; W's list has no F.
func TestPlanFoldKeysOffered(t *testing.T) {
	pinLocal(t)
	unknown := twelve()
	for i := range unknown.rows {
		unknown.rows[i].State = plan.Unknown
	}
	for _, c := range []struct {
		name string
		m    Model
		f, w string
	}{
		{"one group open", twelveShell(t), "open all", ""},
		{"all open", keys(t, twelveShell(t), 'F'), "fold all", ""},
		{"by what waits", keys(t, twelveShell(t), 'W'), rowNoPair, "by group"},
		{"states unknown", keys(t, planShellOf(t, unknown, 130, 27), '2'), rowNoPair, rowNoPair},
		{"a draft shown", keys(t, overShell(t, draftAsk("", ""), 140, 40), '2', 'D'), rowNoPair, rowNoPair},
		{"no plan", keys(t, planShellOf(t, planState{}, 130, 27), '2'), rowNoPair, rowNoPair},
	} {
		if f, w := c.m.shellHint(ActPlanGroups), c.m.shellHint(ActPlanWaits); f != c.f || w != c.w {
			t.Errorf("%s: F %q, W %q; want %q, %q", c.name, f, w, c.f, c.w)
		}
		if c.w == rowNoPair {
			before := planRowsText(c.m)
			if a := keys(t, c.m, 'F', 'W'); planRowsText(a) != before || a.ui.plan.byWait {
				t.Errorf("%s: F or W changed the list", c.name)
			}
		}
	}
}

// a's picker has a task to pick, whatever is folded.
func TestPlanAttachWithEveryGroupFolded(t *testing.T) {
	pinLocal(t)
	m, _ := unplannedShell(t, 120, 60, unplannedFixture())
	for !m.planAllOpen() || len(openGroups(m)) == 0 {
		m = keys(t, m, 'F')
	}
	m = keys(t, m, 'F')
	wantOpen(t, m, "fixture")
	m.lists.plan.Select(planTabUnplanned + "pr:835")
	if m = unplannedPress(t, m, 'a'); !strings.HasPrefix(m.lists.plan.Selected(), planTabTask) {
		t.Fatalf("a selected %q, want a task", m.lists.plan.Selected())
	}
}

// waitTasks is a plan's model with one task per state, and what each says.
func waitTasks() (planState, planMatrix, map[string][2]string) {
	groups := []plan.Group{{ID: "g", Title: "Stability"}, {ID: "o", Title: "Other work"}}
	var tasks []plan.Task
	for _, id := range []string{"ask", "merge", "both", "yours", "queue", "review", "work", "blocked", "bare", "ready", "unknown", "after", "gone", "done", "asked"} {
		tasks = append(tasks, pmTask(id, "g"))
	}
	p := pmPlan(groups, append(tasks, pmTask("far", "o")))
	mx := planMatrixOf(p, nil)
	entry := func(kinds ...string) (out []attnItem) {
		for i, k := range kinds {
			out = append(out, attnItem{Key: k, Kind: k, Since: shellNow.Add(-time.Duration(i+1) * time.Hour)})
		}
		return out
	}
	set := func(id string, st planStageOf, f func(t *planMatrixTask)) {
		x := mx.Tasks[id]
		x.Stage, x.Since = st, shellNow.Add(-3*time.Hour)
		if f != nil {
			f(&x)
		}
		mx.Tasks[id] = x
	}
	set("ask", stageBlocked, func(t *planMatrixTask) { t.Attn = entry("ask") })
	set("merge", stageMerge, func(t *planMatrixTask) { t.Attn = entry("merge") })
	set("both", stageMerge, func(t *planMatrixTask) { t.Attn = entry("ask", "merge") })
	set("yours", stageReady, func(t *planMatrixTask) { t.Attn, t.Since = []attnItem{{Kind: "plan"}}, time.Time{} })
	set("queue", stageMerge, nil)
	set("review", stageReview, func(t *planMatrixTask) {
		t.Reviewers, t.ReviewSince = []string{"foureyes", "reviewer-codex"}, shellNow.Add(-2*time.Hour)
	})
	set("work", stageWorking, nil)
	set("blocked", stageBlocked, func(t *planMatrixTask) { t.Reason = "base red" })
	set("bare", stageBlocked, func(t *planMatrixTask) { t.Since = time.Time{} })
	set("ready", stageReady, nil)
	set("unknown", stageReady, func(t *planMatrixTask) { t.Row.State = plan.Unknown })
	set("after", stageWaits, func(t *planMatrixTask) { t.Unresolved = []string{"far", "work"} })
	set("gone", stageWaits, func(t *planMatrixTask) { t.Unresolved = []string{"nowhere"} })
	set("done", stageMerged, func(t *planMatrixTask) { t.Row.State = plan.Done })
	set("asked", stageMerged, func(t *planMatrixTask) { t.Row.State, t.Row.PR, t.Attn = plan.Done, 12, entry("ask") })
	far := planTabIndexOf(p).title["far"]
	return p, mx, map[string][2]string{ // under its group, under what it waits for
		"ask":     {"waits for you: question 1h", "question · Stability 1h"},
		"merge":   {"waits for you: merge 1h", "merge · Stability 1h"},
		"both":    {"waits for you: merge +1 2h", "merge · Stability +1 2h"},
		"yours":   {"waits for you: your task ", "your task · Stability "},
		"queue":   {"merge queue 3h", "merge queue · Stability 3h"},
		"review":  {"in review · foureyes, reviewer-codex 2h", "foureyes, reviewer-codex · Stability 2h"},
		"work":    {"in progress 3h", "Stability 3h"},
		"blocked": {"blocked · base red 3h", "base red · Stability 3h"},
		"bare":    {"blocked ", "Stability "},
		"ready":   {"can start ", "Stability "},
		"unknown": {"? state unknown ", "? state unknown "},
		"after":   {"after " + far + " +1 ", "after " + far + " +1 "},
		"gone":    {"after nowhere, not in the plan ", "after nowhere, not in the plan "},
		"done":    {"done ", "Stability "},
		"asked":   {"merged ? ", "Stability ? "},
	}
}

// A task's line says its state in words and since when.
func TestPlanLineWords(t *testing.T) {
	pinLocal(t)
	p, mx, want := waitTasks()
	ix := planTabIndexOf(p)
	for id, w := range want {
		for i, byWait := range []bool{false, true} {
			l := planTaskLineOf(p, ix, mx.Tasks[id], byWait, "Stability", shellNow)
			if got := l.state + l.tail.text() + " " + l.age; got != w[i] {
				t.Errorf("%s, by wait %v: %q, want %q", id, byWait, got, w[i])
			}
			if (l.number == "") != byWait {
				t.Errorf("%s, by wait %v: number %q", id, byWait, l.number)
			}
		}
	}
}

// Each task is under what it waits for: a merge the person cannot do yet with
// the reviews, a state no read gave under neither ready nor waiting.
func TestPlanWaitOf(t *testing.T) {
	_, mx, _ := waitTasks()
	for id, want := range map[string]planWait{"ask": waitYou, "merge": waitYou, "both": waitYou, "yours": waitYou, "queue": waitReview, "review": waitReview,
		"work": waitWorking, "blocked": waitBlocked, "ready": waitStart, "unknown": waitUnknown, "after": waitTask, "done": waitNothing, "asked": waitNothing} {
		if got := planWaitOf(mx.Tasks[id]); got != want {
			t.Errorf("%s is under %q, want %q", id, got, want)
		}
	}
}

// At any width a line fits it, and its marks and age are not cut before its
// words.
func TestPlanLineFits(t *testing.T) {
	pinLocal(t)
	p, mx, want := waitTasks()
	ix := planTabIndexOf(p)
	lines := map[string]planTaskLine{}
	for id := range want {
		x := mx.Tasks[id]
		x.Row.Task.Priority = bus.PriorityHigh
		lines[id] = planTaskLineOf(p, ix, x, false, "Stability", shellNow)
	}
	for w := 1; w <= 200; w++ {
		cols := planLineColsOf(lines, 14, w)
		for id, l := range lines {
			d := l.draw(cols, w)
			if d.Width() > w {
				t.Fatalf("%s at %d is %d wide: %q", id, w, d.Width(), d.text())
			}
			if s := d.text(); w >= 60 && (!strings.Contains(s, GlyphUp) || !strings.HasSuffix(strings.TrimRight(s, " "), l.age)) {
				t.Errorf("%s at %d lost its mark or its age: %q", id, w, s)
			}
		}
	}
}

// The model reads a blocked task's reason and since when from its request.
func TestPlanStageSinceAndReason(t *testing.T) {
	p := pmPlan(nil, []plan.Task{{ID: "x", Title: "t x", Owner: "coder", Board: "x"}})
	in := nowIn(shellNow)
	q := tracked("x", "blocked", "coder", shellNow.Add(-5*time.Hour))
	q.BlockedReason = "base red"
	in.requests = []request{q}
	got := planStage(p.rows[0], p, boardCardsOf(pmBoard(in, &p)))
	if got.Stage != stageBlocked || got.Reason != "base red" || !got.Since.Equal(shellNow.Add(-5*time.Hour)) {
		t.Fatalf("%+v", got)
	}
	in.requests = nil
	if got := planStage(p.rows[0], p, boardCardsOf(pmBoard(in, &p))); !got.Since.IsZero() || got.Reason != "" {
		t.Fatalf("no request: %+v", got)
	}
}

// With two cards for a task, since when it is in its state is read from the card
// that gives the state, not from one less urgent, whichever is older.
func TestPlanSinceIsTheStagesCard(t *testing.T) {
	for _, other := range []time.Duration{time.Hour, 9 * time.Hour} {
		p := pmPlan(nil, []plan.Task{{ID: "x", Title: "t x", Owner: "coder", Board: "x"}})
		p.in.Facts["x"] = plan.Fact{Attached: []bus.PlanAttachment{{Item: "req:y"}}}
		in := nowIn(shellNow)
		in.requests = []request{tracked("x", "blocked", "coder", shellNow.Add(-5*time.Hour)), tracked("y", "accepted", "coder", shellNow.Add(-other))}
		in.requests[1].Accepted = shellNow.Add(-other)
		got := planStage(p.rows[0], p, boardCardsOf(pmBoard(in, &p)))
		if got.Stage != stageBlocked || !got.Since.Equal(shellNow.Add(-5*time.Hour)) {
			t.Errorf("another card %s old: stage %v since %s", other, got.Stage, shellNow.Sub(got.Since))
		}
	}
}

// d under W lists the merged tasks under their own heading; the line counting
// them goes.
func TestPlanWaitsShowsMerged(t *testing.T) {
	pinLocal(t)
	m := keys(t, planShellOf(t, finished("g02"), 130, 27), '2', 'W')
	if s := planRowsText(m); strings.Contains(s, "|Merged") || !strings.Contains(s, "DONE 4") || !strings.Contains(s, "|Can start now  44") {
		t.Fatalf("W:\n%s", s)
	}
	m = keys(t, m, 'd')
	if s := planRowsText(m); !strings.Contains(s, "|Merged  4") || strings.Contains(s, "DONE") || strings.Count(s, "\n"+planTabTask) != 48 {
		t.Fatalf("W and d:\n%s", s)
	}
}
