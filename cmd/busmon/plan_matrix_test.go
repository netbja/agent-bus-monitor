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

// The Plan matrix drawn (board-plan PR E: board-plan-refinements §6.1, §6.3,
// plan-lifecycle r7 steps 8-9, §B10.1-§B10.3).

// A task in review names its reviewers and the oldest open gate's time: the
// review cell's age and the row's word (r7 §B10.2).
func TestPlanStageReviewers(t *testing.T) {
	now := shellNow
	in := nowIn(now)
	p := pmPlan(nil, []plan.Task{{ID: "x", Title: "t x", Owner: "coder", Board: "x"}})
	p.rows[0].State = plan.InReview
	in.requests = []request{tracked("x", "review", "coder", now.Add(-time.Hour))}
	in.agents["foureyes"].gates = map[string]string{msID(now.Add(-11 * time.Hour)): bus.FormatGateMeta("coder", "x", "review")}
	got := planStage(p.rows[0], p, boardCardsOf(pmBoard(in, &p)))
	if got.Stage != stageReview || !slices.Equal(got.Reviewers, []string{"foureyes"}) || got.ReviewSince.UnixMilli() != now.Add(-11*time.Hour).UnixMilli() {
		t.Fatalf("got %+v", got)
	}
	// No gate open: the age is the request's review time (r7 §B10.2), nobody named.
	in.agents["foureyes"].gates = nil
	if got := planStage(p.rows[0], p, boardCardsOf(pmBoard(in, &p))); got.Stage != stageReview || len(got.Reviewers) > 0 || got.ReviewSince.IsZero() {
		t.Fatalf("review with no gate: %+v", got)
	}
	in.agents["foureyes"].gates = map[string]string{msID(now.Add(-11 * time.Hour)): bus.FormatGateMeta("coder", "x", "review")}
	// A gate left open on a task out of review names nobody: the gate is no review.
	in.requests = []request{tracked("x", "blocked", "coder", now.Add(-time.Hour))}
	if got := planStage(p.rows[0], p, boardCardsOf(pmBoard(in, &p))); got.Stage == stageReview || len(got.Reviewers) > 0 || !got.ReviewSince.IsZero() {
		t.Fatalf("blocked with an open gate: %+v", got)
	}
}

// planSelectByKeys presses j, then k, until the Plan tab's selection is
// task id (the matrix opens the group j or k moves into).
func planSelectByKeys(t *testing.T, m Model, id string) Model {
	t.Helper()
	for _, k := range []rune{'j', 'k'} {
		for range len(m.ui.plan.nav) + 1 {
			if m.lists.plan.Selected() == planTabTask+id {
				return m
			}
			m = keys(t, m, k)
		}
	}
	if m.lists.plan.Selected() != planTabTask+id {
		t.Fatalf("j and k never reach %s: %q, order %v", id, m.lists.plan.Selected(), m.ui.plan.order)
	}
	return m
}

// §6.3: the five forms by busmon's width, at each breakpoint (they still
// choose the task rows' columns; the stage cells went in board-v3-plan P1).
func TestPlanTierBreakpoints(t *testing.T) {
	for _, c := range []struct {
		cols int
		want planTier
	}{{99, planTierNarrow}, {100, planTierCounts}, {119, planTierCounts}, {120, planTierCompact}, {159, planTierCompact},
		{160, planTierDetailed}, {179, planTierDetailed}, {180, planTierFull}} {
		if got := planTierOf(c.cols); got != c.want {
			t.Errorf("%d columns: tier %v, want %v", c.cols, got, c.want)
		}
	}
}

// r7 §B10.1, §B10.2: the summary's counts, the group lines' counts and the
// rows' stages are one computation; blocked is drawn with a blocked task,
// and not without one (board-v3-plan §5.1: a stage at 0 is not drawn).
func TestPlanHeaderCounters(t *testing.T) {
	pinLocal(t)
	for _, blocked := range []bool{false, true} {
		p := p3()
		if blocked {
			p.rows[0].State = plan.Blocked
		}
		in := nowIn(shellNow)
		if blocked {
			in.requests = []request{tracked("t1", "blocked", "coder", shellNow.Add(-time.Hour))}
			p.rows[0].Task.Board = "t1"
		}
		mx := planMatrixOf(p, boardCardsOf(pmBoard(in, &p)))
		var rows [planStages]int
		var groups planStageCounts
		for _, id := range mx.Order {
			rows[mx.Tasks[id].Stage]++
		}
		for _, g := range mx.Groups {
			for s := range planStages {
				groups.N[s] += g.Counts.N[s]
			}
		}
		if rows != mx.Counts.N || groups.N != mx.Counts.N {
			t.Fatalf("blocked %v: rows %v, groups %v, plan %v", blocked, rows, groups.N, mx.Counts.N)
		}
		if blocked != (mx.Counts.N[stageBlocked] == 1) {
			t.Fatalf("blocked %v: %v", blocked, mx.Counts.N)
		}
		summary := planSummaryLine(p, mx, 400).text()
		var groupWords string
		for _, g := range mx.Groups {
			groupWords += planGroupRow(mx, g, true, 400).text() + "\n"
		}
		for s := stageMerge; s < planStages; s++ {
			if n := mx.Counts.N[s]; n > 0 && !strings.Contains(summary, fmt.Sprintf("%d %s", n, s)) {
				t.Errorf("blocked %v: summary %q lacks %d %s", blocked, summary, n, s)
			}
			for _, g := range mx.Groups {
				if n := g.Counts.N[s]; n > 0 && !strings.Contains(groupWords, fmt.Sprintf("%d %s", n, s)) {
					t.Errorf("blocked %v: group %s lacks %d %s: %q", blocked, g.ID, n, s, groupWords)
				}
			}
		}
	}
}

// §6.2 on screen: a cycle and a missing prerequisite give the header's
// plan issues line, and the selected task's strip lists its issue.
func TestPlanIssuesDrawn(t *testing.T) {
	pinLocal(t)
	p := pmPlan([]plan.Group{{ID: "g", Title: "G"}}, []plan.Task{pmTask("a", "g", "b"), pmTask("b", "g", "a"), pmTask("c", "g", "gone"), pmTask("d", "g", "c")})
	m := keys(t, planShellWith(t, p, 160, 45, nil), '2')
	screen := m.grid().plain()
	if want := "plan issues: 3 " + GlyphNone + " g:1 on a cycle with 2 " + GlyphNone + " g:2 on a cycle with 1 " + GlyphNone + " g:3 waits on gone, not in the plan"; !strings.Contains(screen, want) {
		t.Fatalf("no %q in\n%s", want, screen)
	}
	for id, want := range map[string]string{"a": "plan issue: on a cycle with 2", "c": "plan issue: waits on gone, not in the plan"} {
		s := planSelectByKeys(t, m, id)
		if d := s.planTabDetail(s.layout.rect(PanelPlan).W - 2); !strings.Contains(d[2].text(), want) {
			t.Errorf("%s's strip: %q", id, linesText(d))
		}
	}
	if l := planIssuesLine(pmMatrix(t, p3()), 200); l != nil {
		t.Errorf("a plan with no issue: %q", l.text())
	}
}

// The review queue counts each of the task's reviewers: k1 held by
// foureyes and reviewer-codex shares reviewer-codex's queue with k2 and k3.
func TestPlanStripQueueEveryReviewer(t *testing.T) {
	pinLocal(t)
	m := keys(t, planShellWith(t, matrixPlan(), 160, 45, func(st *shared) {
		matrixSet(st)
		st.agents["foureyes"].gates = map[string]string{msID(shellNow.Add(-time.Hour)): bus.FormatGateMeta("coder", "k1", "review")}
	}), '2')
	m = planSelectByKeys(t, m, "k1")
	if d := m.planTabDetail(m.layout.rect(PanelPlan).W - 2); !strings.Contains(d[2].text(), "waits for foureyes, reviewer-codex") || !strings.Contains(d[2].text(), "3 PRs in its queue") {
		t.Errorf("k1's strip: %q", linesText(d))
	}
}

// r7 §3's vocabulary: each stage's word, ? beside it in attention when the
// task has an item.
func TestPlanStageWord(t *testing.T) {
	mx := pmMatrix(t, p3())
	for st, want := range map[planStageOf]string{stageMerged: "done", stageMerge: "merge queue", stageReview: "review " + GlyphNone + " foureyes", stageWorking: "in progress",
		stageBlocked: "blocked", stageReady: "ready", stageWaits: "waits 5 +1"} {
		x := mx.Tasks["t9"]
		x.Stage, x.Reviewers = st, []string{"foureyes"}
		if got, _, _, _ := planStageWord(mx, x); got != want {
			t.Errorf("%v: %q, want %q", st, got, want)
		}
	}
	x := mx.Tasks["t1"]
	x.Attn = []attnItem{{Key: "a"}}
	l := planTaskRow(mx0(), mx, planTabIndexOf(p3()), x, "", planRowColsOf(mx0(), mx, true, false), 100)
	if i := slices.IndexFunc(l, func(s Seg) bool { return s.Text == " ?" }); i < 0 || l[i].Role != RoleAttention {
		t.Errorf("the item's ?: %q", l.text())
	}
}

func mx0() planState { return p3() }

// planOpenRows are the group rows drawn open (▼), by their text.
func planOpenRows(m Model) []string {
	var out []string
	for _, l := range planListText(m) {
		if strings.HasPrefix(l, GlyphDown+" ") {
			out = append(out, l)
		}
	}
	return out
}

// r7 §B10.2, board-v3-plan P2: j and k follow the drawn order, group after
// group: a group's row is a stop (master, 1797754603363-0), its own group
// kept open; j from it selects that group's first task in tree order and
// opens it, folding the one it left; past the last task the UNPLANNED
// section's line, and k comes back.
func TestPlanMatrixNavigation(t *testing.T) {
	pinLocal(t)
	m := v6Shell(t, 120, 40)
	order, nav := m.ui.plan.order, m.ui.plan.nav
	groupOf := map[string]string{}
	for _, g := range planMatrixOf(m.snap.planState, boardCardsOf(m.board)).Groups {
		for _, id := range g.Tasks {
			groupOf[id] = g.Title
		}
	}
	if m.lists.plan.Selected() != planTabTask+order[0] {
		t.Fatalf("start: %q, want %s", m.lists.plan.Selected(), order[0])
	}
	start := slices.Index(nav, planTabTask+order[0])
	if start != 1 || !strings.HasPrefix(nav[0], planTabGroup) {
		t.Fatalf("nav %v: the first group's row, then its first task", nav)
	}
	open := planTabTask + order[0] // the task whose group is open
	tasks := 1
	for i := start + 1; i < len(nav); i++ {
		m = keys(t, m, 'j')
		if got := m.lists.plan.Selected(); got != nav[i] {
			t.Fatalf("j %d: %q, want %s (%v)", i, got, nav[i], nav)
		}
		if id, ok := strings.CutPrefix(nav[i], planTabTask); ok {
			open, tasks = nav[i], tasks+1
			if id != order[tasks-1] {
				t.Fatalf("j onto %s: the task order is %v", id, order)
			}
		}
		g := groupOf[strings.TrimPrefix(open, planTabTask)]
		if rows := planOpenRows(m); len(rows) != 1 || !strings.Contains(rows[0], g[:min(12, len(g))]) {
			t.Fatalf("j onto %s: open rows %q, want %q", nav[i], rows, g)
		}
	}
	if tasks != len(order) {
		t.Fatalf("j met %d tasks of %d", tasks, len(order))
	}
	for _, it := range m.lists.plan.items {
		if it.Selectable && !strings.HasPrefix(it.Key, planTabTask) && !strings.HasPrefix(it.Key, planTabUnplanned) && !strings.HasPrefix(it.Key, planTabGroup) {
			t.Errorf("a stop that is no task, group or UNPLANNED line: %q", it.Key)
		}
	}
	m = keys(t, m, 'j')
	first := m.planFirstUnplanned()
	if first == "" || m.lists.plan.Selected() != first {
		t.Fatalf("j past the last task: %q, want the UNPLANNED line %q", m.lists.plan.Selected(), first)
	}
	if m = keys(t, m, 'k'); m.lists.plan.Selected() != planTabTask+order[len(order)-1] {
		t.Fatalf("k from UNPLANNED: %q", m.lists.plan.Selected())
	}
	// k from the UNPLANNED line reached another way, the first group open:
	// the last task still, its group opening, not the open group's last row.
	m = planSelectByKeys(t, m, order[0])
	m.lists.plan.Select(first)
	if m = keys(t, m, 'k'); m.lists.plan.Selected() != planTabTask+order[len(order)-1] {
		t.Fatalf("k from UNPLANNED selected directly: %q, want %s", m.lists.plan.Selected(), order[len(order)-1])
	}
	for range nav {
		m = keys(t, m, 'k')
	}
	if m.lists.plan.Selected() != nav[0] {
		t.Fatalf("k back to the first group's row: %q", m.lists.plan.Selected())
	}
	m = keys(t, m, 'j')
	// space opens every group, and the selection stays; again, its group alone.
	if m = keys(t, m, ' '); len(planOpenRows(m)) < 4 || m.lists.plan.Selected() != planTabTask+order[0] {
		t.Fatalf("space: %d open, selection %q", len(planOpenRows(m)), m.lists.plan.Selected())
	}
	if m = keys(t, m, ' '); len(planOpenRows(m)) != 1 {
		t.Fatalf("space again: %q", planOpenRows(m))
	}
}

// r7 §B10.3: the strip's two lines, by state: where the task is, its whole
// title and its source series; its agent and state, then why (the chain a
// waiting task waits on, nobody on a ready one), Impact and unlocks now.
func TestPlanStripLines(t *testing.T) {
	pinLocal(t)
	for id, want := range map[string][2]string{
		"mr-2":  {"mq " + GlyphNone + " 3  Merge-ready step 2: popup row and busmon detail, goldens 80/120  (Merge-ready step 2)", "coder2 · waits 1 · which waits 1 is ready · Impact 2 · unlocks now 4"},
		"mr-1b": {"mq " + GlyphNone + " 1  Merge-ready step 1b: stale and rewritten approvals, branch and subject  (Merge-ready step 1b)", "coder2 · ready · nobody on it · coder2 has 1 in hand · Impact 4 · unlocks now 3, 5"},
		"cc-2":  {"cc " + GlyphNone + " 2  Concierge step 2: busmon window (Ctrl+Space, conversation)  (Concierge step 2)", "coder · waits 1 · which waits 1 is ready"},
	} {
		m := planSelectByKeys(t, v6Shell(t, 160, 45), id)
		d := m.planTabDetail(m.layout.rect(PanelPlan).W - 2)
		if len(d) != planDetailRows || strings.TrimRight(d[1].text(), " ") != want[0] || strings.TrimRight(d[2].text(), " ") != strings.ReplaceAll(want[1], "·", GlyphNone) {
			t.Errorf("%s: %q", id, linesText(d))
		}
	}
}

// matrixPlan is r7 §B10.8's fixture: the Kanban group's two title series,
// a fan-out (3 → 5, 6, 7) and a two-level chain (7 → 9), a cross-group
// dependency, a rebase-pending approved PR (merge queue), a mergeable one
// (For you's overlay), the person's task, empty stage cells and a finished
// group. matrixSet adds its requests, gates, merge queue and reviewers.
func matrixPlan() planState {
	type t struct {
		id, group, title, owner string
		st                      plan.State
		after                   []string
	}
	ts := []t{
		{"k1", "kanban", "Kanban step 1: header icons, hover and click labels, servicesLine removed", "coder", plan.InReview, nil},
		{"k2", "kanban", "Kanban step 2: boardOf over nowOf, one column per card, one For you count", "coder", plan.InReview, nil},
		{"k3", "kanban", "Kanban step 3: five columns, the strip below 184 cells, the drawer, keys", "coder", plan.InReview, nil},
		{"k4", "kanban", "busmon-future step 4: the files overlay and the worktree Health line", "coder2", plan.Upcoming, nil},
		{"k5", "kanban", "Kanban step 5: Triage removed; F2 is the Board with filter all", "coder", plan.Upcoming, []string{"k3"}},
		{"k6", "kanban", "Kanban step 6: R becomes Activity since-left, Y copies it", "coder", plan.Upcoming, []string{"k3"}},
		{"k7", "kanban", "Kanban step 7: the chat window, Enter sends (Q4)", "coder", plan.Upcoming, []string{"k3"}},
		{"k8", "kanban", "busmon-future step 8: drain from busmon (holderdrain.HostDeps moved)", "coder2", plan.Upcoming, []string{"k4"}},
		{"k9", "kanban", "Kanban step 9: master skill cross-project section", "docs", plan.Upcoming, []string{"k7"}},
		{"m1", "merge", "Merge-ready step 1: stale and rewritten approvals", "coder2", plan.InReview, nil},
		{"m2", "merge", "Merge-ready step 2: popup row and busmon detail", "coder2", plan.InReview, nil},
		{"m3", "merge", "Merge-ready step 3: m and p, merge approved", "coder2", plan.Upcoming, []string{"m1"}},
		{"f1", "follow", "Model follow step 1: well-formed ids, ProviderFamily", "coder2", plan.InProgress, nil},
		{"f2", "follow", "Model follow step 2: the proposal", "coder2", plan.Upcoming, []string{"f1", "k4"}},
		{"f3", "follow", "Pick the pin policy", plan.Person, plan.Waiting, nil},
		{"r1", "limits", "Resource limits step 1: the caps", "coder", plan.Done, nil},
		{"r2", "limits", "Resource limits step 2: the mutant caps", "coder2", plan.Done, nil},
	}
	f := plan.File{Plan: "v0.37", Groups: []plan.Group{{ID: "kanban", Title: "busmon Kanban board"}, {ID: "merge", Title: "Merge-ready"},
		{ID: "follow", Title: "Model follow"}, {ID: "limits", Title: "Resource limits"}}}
	state := map[string]plan.State{}
	for _, x := range ts {
		state[x.id] = x.st
	}
	var rows []plan.Row
	for _, x := range ts {
		task := plan.Task{ID: x.id, Title: x.title, Owner: x.owner, Group: x.group, After: x.after}
		if x.st == plan.InReview || x.st == plan.InProgress {
			task.Board = x.id
		}
		f.Tasks = append(f.Tasks, task)
		r := plan.Row{Task: task, State: x.st}
		for _, a := range x.after {
			if state[a] != plan.Done {
				r.WaitingOn = append(r.WaitingOn, a)
			}
		}
		if x.st == plan.Done {
			r.DoneAt = shellNow.Add(-48 * time.Hour).UnixMilli()
		}
		rows = append(rows, r)
	}
	return planState{loaded: true, file: f, rows: rows, in: plan.Inputs{Board: map[string]bus.BoardEntry{}},
		rec: bus.PlanRecord{LoadedAt: shellNow.UnixMilli(), Commit: "abcdef0123"}}
}

func matrixSet(st *shared) {
	ago := func(h float64) time.Time { return shellNow.Add(-time.Duration(h * float64(time.Hour))) }
	head := func(c string) string { return c + strings.Repeat("0", 39) }
	for _, id := range []string{"k1", "k2", "k3", "m1", "m2"} {
		st.requests = append(st.requests, tracked(id, "review", map[bool]string{true: "coder", false: "coder2"}[id[0] == 'k'], ago(30)))
	}
	f1 := tracked("f1", "accepted", "coder2", ago(5))
	f1.Accepted = ago(4)
	st.requests = append(st.requests, f1)
	st.agents["reviewer-codex"] = &agentState{state: "working", gates: map[string]string{
		msID(ago(11)): bus.FormatGateMeta("coder", "k1", "review"), msID(ago(9)): bus.FormatGateMeta("coder", "k2", "review"),
		msID(ago(2)): bus.FormatGateMeta("coder", "k3", "review")}}
	st.agents["foureyes"] = &agentState{state: "idle"}
	st.mergeQ = bus.MergeQueueRecord{ItemsAt: shellNow.UnixMilli(), Items: []bus.MergeItem{
		{Head: head("a"), Subjects: []string{"m1"}, Reasons: []string{"rebase pending"}},
		{Head: head("b"), Subjects: []string{"m2"}, Mergeable: true}}}
	st.mergeQRead = true
}

// matrixShell is the Plan tab on matrixPlan at w x h.
func matrixShell(t *testing.T, w, h int, ks ...any) Model {
	t.Helper()
	return keys(t, planShellWith(t, matrixPlan(), w, h, matrixSet), append([]any{'2'}, ks...)...)
}

// The fixture reads as r7 §B10.8 says: each stage where the Board puts it.
func TestMatrixFixtureStages(t *testing.T) {
	pinLocal(t)
	m := matrixShell(t, 160, 45)
	mx := planMatrixOf(m.snap.planState, boardCardsOf(m.board))
	for id, want := range map[string]planStageOf{"k1": stageReview, "k4": stageReady, "k5": stageWaits, "m1": stageMerge, "m2": stageMerge,
		"f1": stageWorking, "f3": stageReady, "r1": stageMerged} {
		if got := mx.Tasks[id].Stage; got != want {
			t.Errorf("%s: %v, want %v", id, got, want)
		}
	}
	for id, want := range map[string]bool{"m2": true, "f3": true, "m1": false, "k1": false} {
		if got := len(mx.Tasks[id].Attn) > 0; got != want {
			t.Errorf("%s in For you's overlay: %v, want %v", id, got, want)
		}
	}
	if got := mx.Tasks["k1"].Reviewers; !slices.Equal(got, []string{"reviewer-codex"}) {
		t.Errorf("k1's reviewers %v", got)
	}
	// The two-level chain: 9 waits on 7, which waits on 3, which is in review.
	// §6.2: a task with two prerequisites lists both in the strip, the chain for the first.
	f2 := planSelectByKeys(t, m, "f2")
	if d := f2.planTabDetail(f2.layout.rect(PanelPlan).W - 2); !strings.Contains(d[2].text(), "which waits kanban:4 is ready "+GlyphNone+" also waits 1") {
		t.Errorf("f2's strip: %q", linesText(d))
	}
	if got, want := planWaitChain(mx, mx.Tasks["k9"], shellNow), "which waits 7 "+GlyphArrowR+" 3 is review"; !strings.HasPrefix(got, want) {
		t.Errorf("k9's chain %q, want %q…", got, want)
	}
}
