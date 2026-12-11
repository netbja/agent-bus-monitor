package main

import (
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/netbja/agent-bus-monitor/bus"
	"github.com/netbja/agent-bus-monitor/internal/finedraw"
	"github.com/netbja/agent-bus-monitor/plan"
)

// The Plan tab (plan-lifecycle §B, r6, step 6): Plan is the lower panel's
// second tab; p and P keep opening the drawer.

func TestPlanTabKeys(t *testing.T) {
	pinLocal(t)
	bar := tabText(tabBarNotes(lowerTabs, PanelActivity, 200, true, nil))
	if !strings.Contains(bar, " 2 Plan ") {
		t.Fatalf("tab bar %q lacks 2 Plan", bar)
	}
	m := keys(t, planShell(t, 140, 40), '2')
	if m.rd.open() || m.ui.focus != PanelPlan || m.layout.Active != PanelPlan {
		t.Fatalf("2: reader %v focus %v active %v, want the Plan tab", m.rd.open(), m.ui.focus, m.layout.Active)
	}
	if nb := tabText(tabBarNotes(narrowPanels, PanelForYou, 200, true, nil)); !strings.Contains(nb, "2 Pln") && !strings.Contains(nb, "2 Plan") {
		t.Fatalf("narrow bar %q lacks 2 Plan", nb)
	}
	m = keys(t, planShell(t, 60, 24), '2')
	if m.rd.open() || m.layout.Active != PanelPlan {
		t.Fatalf("2 at narrow: reader %v active %v", m.rd.open(), m.layout.Active)
	}
	// p and P keep the drawer, from the tab too.
	for _, k := range []rune{'p', 'P'} {
		if p := keys(t, planShell(t, 140, 40), '2', k).rd.top(); p == nil || p.kind != ovPlan || !p.drawer {
			t.Fatalf("%c on the tab: %+v, want the drawer", k, p)
		}
	}
	// The arrows step the tabs from Plan and Activity (on the Board they
	// move its columns, busmon-kanban §5): ← from Plan is the Board.
	if m = keys(t, planShell(t, 140, 40), '2', kLeft); m.ui.focus != PanelNow {
		t.Fatalf("← from Plan: %v", m.ui.focus)
	}
	if m = keys(t, m, '2'); m.ui.focus != PanelPlan {
		t.Fatalf("2: %v", m.ui.focus)
	}
	if m = keys(t, m, kRight); m.ui.focus != PanelActivity {
		t.Fatalf("→ from Plan: %v, want Activity (wrap)", m.ui.focus)
	}
	if m = keys(t, m, kLeft); m.ui.focus != PanelPlan {
		t.Fatalf("← from Activity: %v", m.ui.focus)
	}
}

// v6Plan is plan-lifecycle §B's step 6 fixture: prefixed and unprefixed
// titles, one prefixed with its group's title, a cross-group dependency
// and a branching chain, the Concierge low-priority pair, a group to fold
// and a finished one, a person task waiting for the person.
func v6Plan() planState {
	type t struct {
		id, group, title, owner string
		st                      plan.State
		prio                    string
		after                   []string
	}
	ts := []t{
		{"plan-2", "pl", "Plan lifecycle: unplanned work, plan next add, the sort records", "coder2", plan.Done, "", nil},
		{"mr-1b", "mq", "Merge-ready step 1b: stale and rewritten approvals, branch and subject", "coder2", plan.Upcoming, "", nil},
		{"mr-out", "mq", "output: sections, dropped summary, conflict (i30)", "architect", plan.Upcoming, "", nil},
		{"mr-2", "mq", "Merge-ready step 2: popup row and busmon detail, goldens 80/120", "coder2", plan.Upcoming, "", []string{"mr-1b"}},
		{"mr-3", "mq", "Merge-ready step 3: m and p, TypedMergeApproval, merge approved", "coder2", plan.Upcoming, "", []string{"mr-2"}},
		{"mr-4", "mq", "Merge-ready step 4: the queue's notice line", "coder2", plan.Upcoming, "", []string{"mr-1b"}},
		{"plan-5", "pl", "Plan lifecycle step 5: a person task's command", plan.Person, plan.Waiting, "", nil},
		{"plan-6", "pl", "Plan lifecycle step 6: the Plan tab (rows, detail, releases, timeline)", "coder", plan.Upcoming, "", []string{"mr-3"}},
		{"plan-3", "pl", "Plan lifecycle step 3: release draft and internal load", "coder2", plan.InReview, "", nil},
		{"cc-2", "cc", "Concierge step 2: busmon window (Ctrl+Space, conversation)", "coder", plan.Upcoming, bus.PriorityLow, []string{"cc-1"}},
		{"cc-1", "cc", "Concierge step 1: role, skill, host project, ACL user, person kinds", "coder", plan.Upcoming, bus.PriorityLow, nil},
		{"ca-5", "ca", "Cleaning up agents step 5: the park record", "coder", plan.InProgress, "", nil},
		{"ca-6", "ca", "Cleaning up agents step 6: the retire page", "coder", plan.Upcoming, bus.PriorityHigh, []string{"ca-5"}},
		{"rl-1", "rl", "Resource limits step 1: the caps", "coder", plan.Done, "", nil},
		{"rl-2", "rl", "Resource limits step 2: the mutant caps", "coder2", plan.Done, "", nil},
	}
	f := plan.File{Plan: "v0.36", Goal: "the plan's lifecycle", Groups: []plan.Group{
		{ID: "mq", Title: "Merge queue and merge-ready"}, {ID: "pl", Title: "Plan lifecycle"}, {ID: "cc", Title: "Concierge"},
		{ID: "ca", Title: "Cleaning up agents"}, {ID: "rl", Title: "Resource limits"}}}
	state := map[string]plan.State{}
	for _, x := range ts {
		state[x.id] = x.st
	}
	var rows []plan.Row
	for i, x := range ts {
		task := plan.Task{ID: x.id, Title: x.title, Owner: x.owner, Group: x.group, Priority: x.prio, After: x.after}
		f.Tasks = append(f.Tasks, task)
		r := plan.Row{Task: task, State: x.st}
		for _, a := range x.after {
			if state[a] != plan.Done {
				r.WaitingOn = append(r.WaitingOn, a)
			}
		}
		if x.st == plan.Done {
			r.DoneAt = shellNow.Add(-48*3600e9).UnixMilli() + int64(i)
		}
		if x.id == "plan-3" {
			r.Verdict = plan.Approved
		}
		rows = append(rows, r)
	}
	// The timeline's facts (6b): plan-3's request, PR and verdicts, and
	// plan-5's ask; the rows above stay as drawn.
	at := func(h float64) int64 { return shellNow.Add(-time.Duration(h * float64(time.Hour))).UnixMilli() }
	in := plan.Inputs{Facts: map[string]plan.Fact{"plan-3": {PR: 40, Linked: at(6)}},
		Board: map[string]bus.BoardEntry{"plan-3-impl": {Owner: "coder2", State: "review", Updated: at(5) / 1000,
			Request: &bus.RequestInfo{Provenance: "plan:plan-3", From: "master", Target: "coder2", CreatedAt: at(30), AcceptedAt: at(29)}}},
		Verdicts: map[string][]bus.Verdict{"pr:40": {
			{ID: "1-0", Subject: "pr:40", Reviewer: "reviewer-codex", Decision: "reject", TS: at(4)},
			{ID: "2-0", Subject: "pr:40", Reviewer: "foureyes", Decision: "approve", TS: at(2)}}},
		Asks: []bus.Ask{{ID: "q1", Task: "plan-5", State: "open", CreatedAt: at(20)}}}
	// The UNPLANNED section (6c): an off-bus PR, a request merged with no
	// task, and master's sort of a third, folded until d.
	in.Board["wip-limit"] = bus.BoardEntry{Owner: "coder", State: "done", Branch: "coder/wip-limit",
		Request: &bus.RequestInfo{From: "master", Target: "coder"}}
	return planState{loaded: true, file: f, rows: rows, in: in, rec: bus.PlanRecord{LoadedAt: shellNow.UnixMilli(), Commit: "abcdef0123"},
		unplanned: unplannedFixture()}
}

// v6Shell is the tab on v6Plan at w x h, the releases fixture beside it.
func v6Shell(t *testing.T, w, h int, ks ...any) Model {
	t.Helper()
	return keys(t, planShellWith(t, v6Plan(), w, h, releasesFixture), append([]any{'2'}, ks...)...)
}

// planListText is the tab's list, one item per line, without the gutter.
func planListText(m Model) []string {
	var out []string
	for _, it := range m.lists.plan.items {
		out = append(out, strings.TrimRight(it.Line.text(), " "))
	}
	return out
}

// planItemLine is the list line of the item keyed key.
func planItemLine(t *testing.T, m Model, key string) string {
	t.Helper()
	for _, it := range m.lists.plan.items {
		if it.Key == key {
			return it.Line.text()
		}
	}
	t.Fatalf("no item %q in %q", key, planListText(m))
	return ""
}

// planTaskOrder is the task rows' ids, in drawing order.
func planTaskOrder(m Model) []string {
	var out []string
	for _, it := range m.lists.plan.items {
		if id, ok := strings.CutPrefix(it.Key, planTabTask); ok {
			out = append(out, id)
		}
	}
	return out
}

// §B2.2: the step and the title shown, the three cases; a step clipped past
// 4 cells; a title whose group's title is no prefix.
func TestPlanStepTitle(t *testing.T) {
	for _, c := range []struct{ title, group, step, shown string }{
		{"Merge-ready step 1b: stale and rewritten approvals", "Merge queue", "1b", "stale and rewritten approvals"},
		{"plan lifecycle STEP 6:the Plan tab", "", "6", "the Plan tab"},
		{"Plan lifecycle: unplanned work", "Plan lifecycle", "", "unplanned work"},
		{"Concierge window", "Plan lifecycle", "", "Concierge window"},
		{"output: sections", "Merge queue", "", "output: sections"},
		{"Plan lifecycle:", "Plan lifecycle", "", "Plan lifecycle:"},
	} {
		if step, shown := planStepTitle(c.title, c.group); step != c.step || shown != c.shown {
			t.Errorf("%q in %q: (%q, %q), want (%q, %q)", c.title, c.group, step, shown, c.step, c.shown)
		}
	}
	if got := planStepCell("12345"); got != "123"+GlyphEllipsis {
		t.Errorf("a long step: %q", got)
	}
	if got := planStepCell("1b"); got != "1b" {
		t.Errorf("a short step: %q", got)
	}
}

// §B2.3: Concierge's low pair draws 1 then 2 in a group, and in a plan with
// no groups NEXT (1) comes before LATER (2); a chain of three in reverse
// file order draws in dependency order; in hand, for you, blocked first.
func TestPlanTabOrder(t *testing.T) {
	pinLocal(t)
	order := planTaskOrder(v6Shell(t, 120, 40))
	before := func(a, b string) {
		t.Helper()
		if i, j := slices.Index(order, a), slices.Index(order, b); i < 0 || j < 0 || i > j {
			t.Errorf("%s not before %s: %v", a, b, order)
		}
	}
	before("cc-1", "cc-2")
	before("mr-1b", "mr-2")
	before("mr-2", "mr-3")
	before("plan-3", "plan-5") // in hand, then for you
	before("plan-5", "plan-6")

	low := func(r plan.Row) plan.Row { r.Task.Priority = bus.PriorityLow; return r }
	c2 := low(boardRow("c2", plan.Upcoming, "coder", "c1"))
	c2.Task.After = []string{"c1"}
	flat := boardPlan(c2, low(boardRow("c1", plan.Upcoming, "coder")), boardRow("n", plan.Upcoming, "coder"))
	m := keys(t, planShellOf(t, flat, 120, 40), '2')
	text := strings.Join(planListText(m), "\n")
	next, later := strings.Index(text, "NEXT"), strings.Index(text, "LATER")
	if next < 0 || later < 0 || next > strings.Index(text, "title c1") || strings.Index(text, "title c1") > later || later > strings.Index(text, "title c2") {
		t.Errorf("no groups: c1 not in NEXT, c2 not in LATER:\n%s", text)
	}
	if o := planTaskOrder(m); slices.Index(o, "n") > slices.Index(o, "c1") {
		t.Errorf("normal not before low in NEXT: %v", o)
	}

	ix := planTabIndex{fileIdx: map[string]int{"z3": 0, "z2": 1, "z1": 2, "x": 3}}
	chain := func(id string, after string, st plan.State) plan.Row {
		r := boardRow(id, st, "coder")
		r.Task.After, r.WaitingOn = []string{after}, []string{after}
		return r
	}
	rows := []plan.Row{chain("z3", "z2", plan.Upcoming), chain("z2", "z1", plan.Upcoming), chain("z1", "x", plan.Upcoming), boardRow("x", plan.Blocked, "coder")}
	var got []string
	for _, r := range planTabOrder(ix, rows) {
		got = append(got, r.Task.ID)
	}
	if strings.Join(got, " ") != "x z1 z2 z3" {
		t.Errorf("reverse chain drawn %v, want x z1 z2 z3", got)
	}
	hand := []plan.Row{boardRow("b", plan.Blocked, "coder"), boardRow("w", plan.Waiting, plan.Person), boardRow("a", plan.Answered, "coder"),
		boardRow("r", plan.Upcoming, "coder"), boardRow("u", plan.Unknown, "coder")}
	ix.fileIdx = map[string]int{"b": 0, "w": 1, "a": 2, "r": 3, "u": 4}
	got = nil
	for _, r := range planTabOrder(ix, hand) {
		got = append(got, r.Task.ID)
	}
	if strings.Join(got, " ") != "a w b r u" {
		t.Errorf("rule 1 drawn %v, want a w b r u", got)
	}
}

// §B2.2: waits <step> within a group, <group id>:<step> across groups, the
// id (clipped to 12) with no step, +N with several; the whole row muted.
func TestPlanTabWaitWords(t *testing.T) {
	p := v6Plan()
	ix := planTabIndexOf(p)
	word := func(id string) string {
		w, _, _, _ := planTabWord(ix, ix.rows[id])
		return w
	}
	for id, want := range map[string]string{"mr-2": "waits 1b", "mr-3": "waits 2", "plan-6": "waits mq:3", "cc-2": "waits 1", "mr-1b": "ready", "plan-5": "for you", "plan-3": "approved", "ca-5": "in progress"} {
		if got := word(id); got != want {
			t.Errorf("%s: %q, want %q", id, got, want)
		}
	}
	nostep := boardRow("t", plan.Upcoming, "coder", "a-very-long-task-id", "b")
	flat := planTabIndexOf(boardPlan(boardRow("a-very-long-task-id", plan.InProgress, "coder"), boardRow("b", plan.InProgress, "coder"), nostep))
	if w, role, _, muted := planTabWord(flat, nostep); w != "waits a-very-long-"+GlyphEllipsis+" +1" || role != RoleMuted || !muted {
		t.Errorf("no step, two deps: %q %v muted %v", w, role, muted)
	}
	if w, _, bold, _ := planTabWord(flat, boardRow("x", plan.Blocked, "coder")); w != "blocked" || !bold {
		t.Errorf("blocked: %q bold %v", w, bold)
	}
	if w, role, _, _ := planTabWord(flat, boardRow("x", plan.Unknown, "coder")); w != "unknown" || role != RoleMuted {
		t.Errorf("unknown: %q %v", w, role)
	}
}

// §B2.2: ├─ inside a run, └─ on its last row; none for a dependency in
// another group or drawn below; |- and `- with no UTF-8.
func TestPlanTabConnectors(t *testing.T) {
	pinLocal(t)
	for _, c := range []struct {
		mode      finedraw.Mode
		mid, last string
	}{{finedraw.ModeFine, "├─ ", "└─ "}, {finedraw.ModeASCII, "|- ", "`- "}} {
		withRendering(t, c.mode)
		m := v6Shell(t, 120, 40)
		for id, want := range map[string]string{"mr-2": c.mid, "mr-3": c.mid, "mr-4": c.last, "cc-2": c.last, "ca-6": c.last} {
			if l := planItemLine(t, m, planTabTask+id); !strings.Contains(l, want) {
				t.Errorf("%v %s: no %q in %q", c.mode, id, want, l)
			}
		}
		for _, id := range []string{"plan-6", "mr-1b", "mr-out", "cc-1"} {
			if l := planItemLine(t, m, planTabTask+id); strings.Contains(l, c.mid) || strings.Contains(l, c.last) {
				t.Errorf("%v %s: a connector in %q", c.mode, id, l)
			}
		}
	}
	withRendering(t, finedraw.ModeFine)
	run := boardRow("b", plan.Upcoming, "coder", "a") // a run that ends before a row with no chain
	run.Task.After = []string{"a"}
	q := boardPlan(boardRow("a", plan.InProgress, "coder"), run, boardRow("u", plan.Unknown, "coder"))
	if trs := planTabRows(q, planTabIndexOf(q), planTabOrder(planTabIndexOf(q), q.rows)); trs[1].conn != "└─ " || trs[2].conn != "" {
		t.Errorf("a run's last row before an unchained one: %q %q", trs[1].conn, trs[2].conn)
	}
	below := boardRow("w", plan.Upcoming, "coder", "u") // its dependency unknown: drawn below it
	below.Task.After = []string{"u"}
	p := boardPlan(below, boardRow("u", plan.Unknown, "coder"), boardRow("x", plan.InProgress, "coder"))
	trs := planTabRows(p, planTabIndexOf(p), planTabOrder(planTabIndexOf(p), p.rows))
	for _, tr := range trs {
		if tr.conn != "" {
			t.Errorf("%s: connector %q to a dependency drawn below", tr.r.Task.ID, tr.conn)
		}
	}
}

// A read failed and every open state is unknown: the list is flat, with no
// group header, so each row keeps its full title (foureyes: bare "2", "3"
// from three groups side by side).
func TestPlanTabUnknownOnlyFullTitles(t *testing.T) {
	pinLocal(t)
	p := v6Plan()
	for i := range p.rows {
		if p.rows[i].State != plan.Done {
			p.rows[i].State, p.rows[i].WaitingOn = plan.Unknown, nil
		}
	}
	m := keys(t, planShellOf(t, p, 120, 40), '2')
	text := strings.Join(planListText(m), "\n")
	for _, want := range []string{"a read failed: states unknown", "Merge-ready step 2: popup row", "Plan lifecycle step 6: the Plan tab"} {
		if !strings.Contains(text, want) {
			t.Errorf("unknown-only: no %q in\n%s", want, text)
		}
	}
}

// §B1 through the tab: a group with 2 of 3 done reads in progress.
func TestPlanTabGroupState(t *testing.T) {
	p := v6Plan()
	for _, g := range planTabGroupsOf(p, planTabIndexOf(p)) {
		want := map[string]string{"mq": plan.GroupTodo, "pl": plan.GroupForYou, "cc": plan.GroupTodo, "ca": plan.GroupInProgress, "rl": plan.GroupDone}[g.id]
		if g.state != want {
			t.Errorf("group %s: %q, want %q", g.id, g.state, want)
		}
	}
}

// §B3: a group header's next fact, one case per rule, and the short form.
func TestPlanGroupFact(t *testing.T) {
	pinLocal(t)
	p := v6Plan()
	ix := planTabIndexOf(p)
	groups := map[string]planTabGroup{}
	for _, g := range planTabGroupsOf(p, ix) {
		groups[g.id] = g
	}
	for _, c := range []struct {
		id          string
		full, short string
	}{
		{"pl", "for you: 5 a person task's command", "for you: 5"},
		{"ca", "5 in progress (coder)", "5 in progress"},
		{"cc", "1 ready (coder)", "1 ready"},
		{"mq", "2 ready", "2 ready"}, // ready rows of two agents
		{"rl", "done 2026-10-24", "done 2026-10-24"},
	} {
		if got := planGroupFact(ix, groups[c.id], shellNow, false); got != c.full {
			t.Errorf("%s: %q, want %q", c.id, got, c.full)
		}
		if got := planGroupFact(ix, groups[c.id], shellNow, true); got != c.short {
			t.Errorf("%s short: %q, want %q", c.id, got, c.short)
		}
	}
	// Rule 4: every open row waits on another group.
	a := plan.Task{ID: "a", Title: "A step 1: a", Owner: "coder", Group: "ga"}
	b := plan.Task{ID: "b", Title: "B step 2: b", Owner: "coder", Group: "gb", After: []string{"a"}}
	f := plan.File{Plan: "v1", Groups: []plan.Group{{ID: "ga", Title: "A"}, {ID: "gb", Title: "B"}}, Tasks: []plan.Task{a, b}}
	q := planState{loaded: true, file: f, rows: []plan.Row{{Task: a, State: plan.InProgress}, {Task: b, State: plan.Upcoming, WaitingOn: []string{"a"}}}}
	qix := planTabIndexOf(q)
	for _, g := range planTabGroupsOf(q, qix) {
		if g.id == "gb" {
			if got := planGroupFact(qix, g, shellNow, false); got != "waits ga:1" {
				t.Errorf("rule 4: %q, want waits ga:1", got)
			}
		}
	}
	// A blocked task is no fact of §B3: a ready one beside it is named
	// (reviewer-codex); a group with only blocked work has none.
	blk := func(rows ...plan.Row) string {
		p := boardPlan(rows...)
		for i := range p.rows {
			p.rows[i].Task.Group, p.file.Tasks[i].Group = "g", "g"
		}
		p.file.Groups = []plan.Group{{ID: "g", Title: "G"}}
		gix := planTabIndexOf(p)
		return planGroupFact(gix, planTabGroupsOf(p, gix)[0], shellNow, false)
	}
	if got := blk(boardRow("b1", plan.Blocked, "coder"), boardRow("r2", plan.Upcoming, "coder")); got != "r2 ready (coder)" {
		t.Errorf("blocked and ready: %q, want r2 ready (coder)", got)
	}
	if got := blk(boardRow("b1", plan.Blocked, "coder"), boardRow("w2", plan.Upcoming, "coder", "b1")); got != "" {
		t.Errorf("blocked only: %q, want no fact", got)
	}
	if got := blk(boardRow("b1", plan.Blocked, "coder"), boardRow("p2", plan.InProgress, "coder2")); got != "p2 in progress (coder2)" {
		t.Errorf("blocked and in progress: %q", got)
	}
	// The header at 80 columns carries the short form.
	m := v6Shell(t, 80, 40)
	if l := planItemLine(t, m, planTabGroupKey+"ca"); !strings.Contains(l, GlyphArrowR+" 5 in progress") || strings.Contains(l, "(coder)") {
		t.Errorf("80 columns: %q", l)
	}
}

// §B3: the shared scale: a 3-task group's bar is shorter than an 11-task
// one's, at one cell per task at least.
func TestPlanGroupScale(t *testing.T) {
	g3, g11 := planTabGroup{total: 3, doneN: 1}, planTabGroup{total: 11, doneN: 5}
	per := planGroupScale([]planTabGroup{g3, g11})
	if per != 1 {
		t.Fatalf("per %d, want 1", per)
	}
	if w3, w11 := planTabGroupBar(g3, per).Width(), planTabGroupBar(g11, per).Width(); w3 != 3 || w11 != 11 {
		t.Errorf("bars %d and %d cells, want 3 and 11", w3, w11)
	}
	if per := planGroupScale([]planTabGroup{g3, {total: 4}}); per != 3 || planTabGroupBar(g3, per).Width() != 9 {
		t.Errorf("3 and 4 tasks: per %d", per)
	}
	if l := planTabGroupBar(planTabGroup{total: 20}, 1); l.Width() != planTabBarW || !strings.HasSuffix(l.text(), GlyphEllipsis) {
		t.Errorf("a group too big: %q", l.text())
	}
}

// §B3: enter on a header folds and unfolds it; c folds all, then unfolds
// all; a finished group starts folded; the fold is not persisted.
func TestPlanGroupFolding(t *testing.T) {
	pinLocal(t)
	m := v6Shell(t, 120, 40)
	shown := func(m Model, id string) bool { return slices.Contains(planTaskOrder(m), id) }
	if shown(m, "rl-1") || !shown(m, "mr-2") {
		t.Fatalf("start: finished group open or open group folded: %v", planTaskOrder(m))
	}
	if l := planItemLine(t, m, planTabGroupKey+"rl"); !strings.HasPrefix(l, GlyphSelect) {
		t.Errorf("a folded header: %q", l)
	}
	m.lists.plan.Select(planTabGroupKey + "mq")
	if m = keys(t, m, kEnter); shown(m, "mr-2") || m.rd.open() {
		t.Fatalf("enter did not fold mq: %v", planTaskOrder(m))
	}
	if m = keys(t, m, kEnter); !shown(m, "mr-2") {
		t.Fatalf("enter again did not unfold mq")
	}
	m.lists.plan.Select(planTabGroupKey + "rl")
	if m = keys(t, m, kEnter); !shown(m, "rl-1") {
		t.Fatalf("enter did not open the finished group")
	}
	// space on a group title folds them all (the person's Q2: c is the chat)
	if m = keys(t, m, ' '); len(planTaskOrder(m)) != 0 {
		t.Fatalf("space left rows: %v", planTaskOrder(m))
	}
	if m = keys(t, m, ' '); !shown(m, "mr-2") || !shown(m, "rl-1") {
		t.Fatalf("space again did not unfold all: %v", planTaskOrder(m))
	}
	if n := v6Shell(t, 120, 40); shown(n, "rl-1") || !shown(n, "mr-2") {
		t.Fatalf("a new model kept the folds: %v", planTaskOrder(n))
	}
}

// §B7: f ready, f @coder2, f @coder ready (coder, not coder2); a group with
// no match hidden; the header's counts unchanged; esc clears; Activity's
// filter untouched.
func TestPlanTabFilter(t *testing.T) {
	pinLocal(t)
	filter := func(f string) Model {
		m := v6Shell(t, 120, 40, 'f')
		if m.ui.line != linePlanFilter {
			t.Fatalf("f on Plan opened line %v", m.ui.line)
		}
		var ks []any
		for _, r := range f {
			ks = append(ks, r)
		}
		return keys(t, m, append(ks, kEnter)...)
	}
	for _, c := range []struct {
		f    string
		want []string
	}{
		{"ready", []string{"mr-1b", "mr-out", "cc-1"}},
		{"@coder2", []string{"plan-3", "mr-1b", "mr-2", "mr-3", "mr-4"}},
		{"@coder ready", []string{"cc-1"}},
		{"@you", []string{"plan-5"}}, // the person's tasks: their agent column reads you
		{"retire", []string{"ca-6"}},
	} {
		m := filter(c.f)
		got := planTaskOrder(m)
		slices.Sort(got)
		want := slices.Clone(c.want)
		slices.Sort(want)
		if !slices.Equal(got, want) {
			t.Errorf("f %s: %v, want %v", c.f, got, want)
		}
		if m.ui.filter.raw != "" {
			t.Errorf("f %s set Activity's filter %q", c.f, m.ui.filter.raw)
		}
		screen := m.grid().plain()
		if !strings.Contains(screen, "3 ready "+GlyphNone+" 2 in progress "+GlyphNone+" 1 for you") || !strings.Contains(screen, "filter: "+c.f) {
			t.Errorf("f %s: header counts or title:\n%s", c.f, screen)
		}
	}
	m := filter("@coder ready")
	for _, id := range []string{"mq", "pl", "ca", "rl"} {
		for _, it := range m.lists.plan.items {
			if it.Key == planTabGroupKey+id {
				t.Errorf("group %s shown with no match", id)
			}
		}
	}
	if m = keys(t, m, kEsc); m.ui.plan.filter != "" || !slices.Contains(planTaskOrder(m), "mr-2") {
		t.Errorf("esc did not clear: %q %v", m.ui.plan.filter, planTaskOrder(m))
	}
	a := keys(t, v6Shell(t, 120, 40), '3', 'f')
	if a.ui.line != lineFilter {
		t.Errorf("f on Activity opened line %v", a.ui.line)
	}
}

// §B7: the strip's facts: unblocks 2 → 3 along a chain, 2, 4 where it
// branches (the longest chain first), a group header's fact, the person's
// command on a task waiting for the person.
func TestPlanTabStrip(t *testing.T) {
	pinLocal(t)
	p := v6Plan()
	ix := planTabIndexOf(p)
	if got := planUnblocks(ix, p.rows, "mr-1b"); got != "2, 4" {
		t.Errorf("1b: %q, want 2, 4", got)
	}
	if got := planUnblocks(ix, p.rows, "mr-2"); got != "3" {
		t.Errorf("2: %q, want 3", got)
	}
	if got := planUnblocks(ix, p.rows, "cc-1"); got != "2" {
		t.Errorf("cc-1: %q", got)
	}
	if got := planUnblocks(ix, p.rows, "mr-3"); got != "" { // plan-6 is in another group
		t.Errorf("3: %q, want none (another group)", got)
	}
	var rows []plan.Row
	for i, id := range []string{"a", "b", "c", "d", "e", "f"} {
		r := boardRow(id, plan.Upcoming, "coder")
		if i > 0 {
			r.Task.After = []string{rows[i-1].Task.ID}
		}
		rows = append(rows, r)
	}
	q := boardPlan(rows...)
	if got := planUnblocks(planTabIndexOf(q), q.rows, "a"); got != "b "+GlyphArrowR+" c "+GlyphArrowR+" d "+GlyphArrowR+" e "+GlyphArrowR+" +1" {
		t.Errorf("a long chain: %q", got)
	}
	// A chain where each task lists every earlier one (valid: Validate takes
	// redundant edges) at 50 tasks, the plan's limit: the strip answers at
	// once (foureyes: the depth unmemoized took minutes from 26).
	var fan []plan.Row
	for i := 0; i < 50; i++ {
		r := boardRow(fmt.Sprintf("f%02d", i), plan.Upcoming, "coder")
		for _, e := range fan {
			r.Task.After = append(r.Task.After, e.Task.ID)
		}
		fan = append(fan, r)
	}
	fp := boardPlan(fan...)
	done := make(chan string, 1)
	go func() { done <- planUnblocks(planTabIndexOf(fp), fp.rows, "f00") }()
	select {
	case got := <-done:
		if !strings.HasPrefix(got, "f01, ") {
			t.Errorf("the fan: %q", got)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("planUnblocks on a 50-task fan took over 5 s")
	}
	m := v6Shell(t, 120, 40)
	m.lists.plan.Select(planTabTask + "mr-2")
	if d := detailAt(m.grid().plain(), m.layout.rect(PanelPlan)); d[1] != "2 "+GlyphNone+" coder2 "+GlyphNone+" waits 1b "+GlyphNone+" unblocks 3" {
		t.Errorf("strip on 2: %q", d[1])
	}
	m.lists.plan.Select(planTabGroupKey + "cc")
	if d := detailAt(m.grid().plain(), m.layout.rect(PanelPlan)); d[1] != "Concierge "+GlyphNone+" 1 ready (coder)" {
		t.Errorf("strip on a header: %q", d[1])
	}
}

// §B3, §B6: the header's two lines: ready and for you even at 0, in
// progress left out at 0, the Next task, and none free.
func TestPlanTabHeader(t *testing.T) {
	p := v6Plan()
	h := planHeaderLines(p, planTabIndexOf(p), 120)
	if got := strings.TrimSpace(h[1].text()); got != "3 ready "+GlyphNone+" 2 in progress "+GlyphNone+" 1 for you "+GlyphNone+" Next: 1b "+GlyphArrowR+" coder2" {
		t.Errorf("second line %q", got)
	}
	if !strings.HasPrefix(h[0].text(), "v0.36  ") || !strings.HasSuffix(strings.TrimSpace(h[0].text()), "3/15") {
		t.Errorf("first line %q", h[0].text())
	}
	w := boardRow("w", plan.Upcoming, "coder", "x")
	w.Task.After = []string{"x"}
	q := boardPlan(boardRow("x", plan.Blocked, "coder"), w)
	h = planHeaderLines(q, planTabIndexOf(q), 120)
	if got := strings.TrimSpace(h[1].text()); got != "0 ready "+GlyphNone+" 1 in progress "+GlyphNone+" 0 for you "+GlyphNone+" Next: none free (w waits on x)" {
		t.Errorf("none free: %q", got)
	}
	r := boardPlan(boardRow("d", plan.Done, "coder"))
	if got := strings.TrimSpace(planHeaderLines(r, planTabIndexOf(r), 120)[1].text()); got != "0 ready "+GlyphNone+" 0 for you "+GlyphNone+" Next: none" {
		t.Errorf("all done: %q", got)
	}
}

// §B2.1: the palette rule, on every segment the tab draws at each tier:
// text, muted or dim anywhere; OK only on the word ready; attention only on
// for you; accent never (the list draws the selection's mark, the frame the
// active tab).
func TestPlanTabPalette(t *testing.T) {
	pinLocal(t)
	for _, w := range []int{80, 120, 160} {
		m := v6Shell(t, w, 45)
		var lines []Line
		for _, it := range m.lists.plan.items {
			lines = append(lines, it.Line)
		}
		for _, sel := range []string{planTabTask + "plan-5", planTabTask + "mr-1b", planTabGroupKey + "pl"} {
			m.lists.plan.Select(sel)
			lines = append(lines, m.planTabDetail(w-4)...)
		}
		b := keys(t, planShellOf(t, boardPlan(boardRow("x", plan.Blocked, "coder"), boardRow("u", plan.Unknown, "coder")), w, 45), '2') // the states the fixture lacks
		for _, it := range b.lists.plan.items {
			lines = append(lines, it.Line)
		}
		lines = append(lines, b.planTabDetail(w-4)...)
		for _, l := range lines {
			for _, s := range l {
				text := strings.TrimSpace(s.Text)
				switch s.Role {
				case RoleText, RoleMuted, RoleDim:
				case RoleOK:
					if text != "ready" {
						t.Errorf("%d: OK on %q", w, s.Text)
					}
				case RoleAttention:
					if text != "for you" && !strings.HasPrefix(text, "! waiting on you ") { // and the timeline's wait (§B7, Q7)
						t.Errorf("%d: attention on %q", w, s.Text)
					}
				default:
					t.Errorf("%d: role %v on %q in %q", w, s.Role, s.Text, l.text())
				}
			}
		}
	}
}

// §B9: every binding of the table on the Plan panel; c and the Plan's f
// scope do nothing on Activity.
func TestPlanTabKeyTable(t *testing.T) {
	r := func(c rune) Key { return Key{Code: keyRune, Rune: c} }
	for _, tier := range []Tier{TierWide, TierMedium, TierNarrow} {
		for k, want := range map[Key]Action{r(' '): ActPlanFoldAll, r('c'): ActChat, r('f'): ActFilter, r('+'): ActPriorityUp, r('-'): ActPriorityDown,
			r('d'): ActShowDone, r('D'): ActPlanDraft, r('V'): ActReleases, {Code: keyEnter}: ActOpen} {
			if a := lookup(ModeShell, PanelPlan, tier, k); a != want {
				t.Errorf("%v %+v on Plan: %v, want %v", tier, k, a, want)
			}
		}
		if a := lookup(ModeShell, PanelActivity, tier, r('c')); a == ActPlanFoldAll {
			t.Errorf("%v: c folds on Activity", tier)
		}
	}
	pinLocal(t)
	m := v6Shell(t, 120, 40, '3', 'c', '2')
	if !slices.Contains(planTaskOrder(m), "mr-2") {
		t.Errorf("c on Activity folded the Plan's groups")
	}
}

// No plan loaded: the tab says how to load one.
func TestPlanTabNoPlan(t *testing.T) {
	pinLocal(t)
	m := keys(t, planShellOf(t, planState{}, 140, 40), '2')
	if m.ui.focus != PanelPlan || !strings.Contains(m.grid().plain(), "no plan loaded") {
		t.Fatalf("no plan: focus %v\n%s", m.ui.focus, m.grid().plain())
	}
}

// The goldens of step 6 (§B8): one fixture at 80x34, 120x40 and 160x45,
// a filter at 120, and the monochrome one under NO_COLOR at 120, where the
// selection, ready, waiting rows and folded groups stay told apart by the
// mark, the words, the chains and bold.
func TestPlanTabGoldens(t *testing.T) {
	pinLocal(t)
	frame := func(m Model) string {
		r := m.layout.rect(PanelPlan)
		w := r.W + m.layout.Side.W // the Releases column too, from 130 columns
		lines := strings.Split(m.grid().plain(), "\n")
		var out []string
		for y := r.Y; y < r.Y+r.H && y < len(lines); y++ {
			out = append(out, strings.TrimRight(string([]rune(lines[y])[r.X:r.X+w]), " "))
		}
		return strings.Join(out, "\n") + "\n"
	}
	for _, c := range []struct {
		name string
		w, h int
		ks   []any
	}{
		{"plan-tab-80x34.txt", 80, 34, nil},
		{"plan-tab-120x40.txt", 120, 40, nil},
		{"plan-tab-160x45.txt", 160, 45, nil},
		{"plan-tab-filter-120x40.txt", 120, 40, []any{'f', '@', 'c', 'o', 'd', 'e', 'r', '2', kEnter}},
	} {
		m := v6Shell(t, c.w, c.h, c.ks...)
		if m.ui.focus != PanelPlan {
			t.Fatalf("%s: focus %v", c.name, m.ui.focus)
		}
		checkGolden(t, c.name, frame(m))
	}
	withPalette(t, "dark", true, 1<<24)
	m := v6Shell(t, 120, 40)
	m.paint = newPainter(th)
	checkGolden(t, "plan-tab-nocolor-120x40.ansi", m.View().Content+"\n")
}

// busmon-agy-p2-8: a task's priority is an arrow right after its state
// word (as Now's narrow prio), not a column of its own that sits empty
// against the scrollbar when no row in view has one.
func TestPlanPrioInlineArrow(t *testing.T) {
	m := v6Shell(t, 160, 45)
	for _, l := range planListText(m) {
		if strings.HasSuffix(l, " prio") || strings.HasSuffix(l, " high") || strings.HasSuffix(l, " low") {
			t.Errorf("a prio column: %q", l)
		}
	}
	state := func(key string) string {
		l := planItemLine(t, m, planTabTask+key)
		f := strings.Fields(l)
		return strings.Join(f[len(f)-2:], " ")
	}
	if got := state("ca-6"); !strings.HasSuffix(got, " "+GlyphUp) {
		t.Errorf("ca-6 (high): %q, want its state then %s", got, GlyphUp)
	}
	if got := state("cc-1"); !strings.HasSuffix(got, " "+GlyphDownArrow) {
		t.Errorf("cc-1 (low): %q, want its state then %s", got, GlyphDownArrow)
	}
	for _, k := range []string{"plan-3", "ca-6", "cc-1"} {
		if l := planItemLine(t, m, planTabTask+k); strings.Count(l, GlyphUp)+strings.Count(l, GlyphDownArrow) > 1 || (k == "plan-3" && strings.ContainsAny(l, GlyphUp+GlyphDownArrow)) {
			t.Errorf("%s: %q", k, l)
		}
	}
}

// busmon-agy-p2-8: the Plan tab's keys are in the global footer, as Now's
// and Activity's: its strip under the list holds the rule and the facts
// (the timeline from 160 columns), no keys line, and the footer offers
// Plan's own keys first, in its room. a n x z only on an UNPLANNED item.
func TestPlanKeysInFooter(t *testing.T) {
	pinLocal(t)
	m := v6Shell(t, 160, 45)
	m.lists.plan.Select(planTabTask + "plan-3")
	screen := strings.Split(m.grid().plain(), "\n")
	footer := screen[len(screen)-1]
	for _, d := range m.planTabDetail(m.layout.rect(PanelPlan).W - 2) {
		for _, k := range []string{"enter page", "fold all", "releases", "d done"} {
			if strings.Contains(d.text(), k) {
				t.Errorf("the strip still has keys: %q", d.text())
			}
		}
	}
	for _, want := range []string{"enter task", "+ - priority", "d done", "space fold all", "V releases", "F1 help"} {
		if !strings.Contains(footer, want) {
			t.Errorf("the footer at 160 lacks %q: %q", want, footer)
		}
	}
	for _, not := range []string{"a attach", "n next plan", "x not plan work", "z undo", "D draft", "c fold"} {
		if strings.Contains(footerText(m), not) {
			t.Errorf("a task row's footer offers %q: %q", not, footerText(m))
		}
	}
	if got := len(m.planTabDetail(160)); got != m.planStripRows() || got != planDetailRows-1+planTimelineRows {
		t.Errorf("the strip: %d lines, %d rows", got, m.planStripRows())
	}
}

// The state column holds its widest word with that word's arrow: a high
// task in progress keeps the columns aligned (busmon-agy-p2-8).
func TestPlanPrioArrowInStateWidth(t *testing.T) {
	hi := boardRow("hi", plan.InProgress, "coder")
	hi.Task.Priority = bus.PriorityHigh
	p := boardPlan(hi, boardRow("lo", plan.Upcoming, "coder"))
	ix := planTabIndexOf(p)
	c := planTabColsOf(p, ix, true)
	word, _, _, _ := planTabWord(ix, hi)
	if want := Width(word + " " + GlyphUp); c.state < want {
		t.Fatalf("state column %d, %q with its arrow is %d", c.state, word, want)
	}
}

// The footer's Plan words follow the Plan tab's focus: an UNPLANNED item
// selected there leaves Now's d its own word (busmon-agy-p2-8).
func TestPlanKeyWordsOnlyOnPlan(t *testing.T) {
	pinLocal(t)
	m, _ := unplannedShell(t, 160, 45, unplannedFixture())
	m.lists.plan.Select(planTabUnplanned + "pr:835")
	if !footerHas(m, "d sorted") {
		t.Fatalf("Plan: %q", footerText(m))
	}
	m = keys(t, m, '1')
	if f := footerText(m); strings.Contains(f, "d sorted") || !strings.Contains(f, "d done") {
		t.Fatalf("Now: %q", f)
	}
}
