package main

import (
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/netbja/agent-bus-monitor/internal/finedraw"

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
		for range len(m.ui.plan.order) + 1 {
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

// r7 §B10.1, §6.1: the bar holds the seven stages in the bar's order, a
// cell for each non-empty stage, none for an empty one, the total its width;
// waiting cells dim; ASCII glyphs without UTF-8.
func TestPlanStageBar(t *testing.T) {
	pinLocal(t)
	for _, c := range []struct {
		n     [planStages]int
		width int
	}{
		{[planStages]int{0, 1, 6, 2, 1, 9, 15}, 40}, // 34 tasks on 40
		{[planStages]int{2, 1, 3, 0, 0, 2, 4}, 10},  // 12 on the mini bar
		{[planStages]int{0, 0, 1, 0, 0, 1, 1}, 40},  // 3 on 40
		{[planStages]int{1, 0, 0, 0, 0, 0, 28}, 10}, // P6: 29 on ten cells
	} {
		l := planStageBar(c.n, c.width)
		if l.Width() != c.width {
			t.Errorf("%v on %d: width %d", c.n, c.width, l.Width())
		}
		text, last := l.text(), -1
		for s := range planStages {
			i := strings.Index(text, planStageGlyph(s))
			if (c.n[s] > 0) != (i >= 0) {
				t.Errorf("%v on %d: stage %v cells at %d in %q", c.n, c.width, s, i, text)
			}
			if i >= 0 && i < last {
				t.Errorf("%v: stage %v out of order in %q", c.n, s, text)
			}
			last = max(last, i)
		}
		for _, sg := range l {
			if (sg.Role == RoleDim) != strings.HasPrefix(sg.Text, planStageGlyph(stageWaits)) {
				t.Errorf("%v: %q drawn %v", c.n, sg.Text, sg.Role)
			}
		}
	}
	withRendering(t, finedraw.ModeASCII)
	if got := planStageBar([planStages]int{1, 1, 1, 1, 1, 1, 1}, 7).text(); got != "#=+-x._" {
		t.Errorf("ASCII: %q", got)
	}
}

// §6.3: the five forms by busmon's width, at each breakpoint; a form whose
// stage cells would be too narrow gives way to the next one down.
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
	if lay := planLayoutOf(planTierFull, 200); lay.tier != planTierFull || lay.title != 34 || lay.cell != 14 {
		t.Errorf("200 wide: %+v", lay)
	}
	if lay := planLayoutOf(planTierDetailed, 118); lay.tier != planTierCompact || lay.title != 26 || lay.cell < 8 {
		t.Errorf("detailed on 118 cells (the Releases column beside it): %+v", lay)
	}
	if lay := planLayoutOf(planTierCompact, 100); lay.tier != planTierCounts || lay.title != 18 {
		t.Errorf("compact on 100 cells: %+v", lay)
	}
	if lay := planLayoutOf(planTierCounts, 60); lay.tier != planTierNarrow {
		t.Errorf("counts on 60 cells: %+v", lay)
	}
}

// §6.3, P6: a long cell keeps whole tokens and counts the rest in +N, so
// every task is in the text or the count.
func TestPlanFitTokens(t *testing.T) {
	toks := []string{"5", "6", "7" + GlyphArrowL + "3", "8" + GlyphArrowL + "4", "9" + GlyphArrowL + "kanban:7", "10", "11"}
	for w := 1; w <= 40; w++ {
		got := planFitTokens(toks, w)
		if Width(got) > w {
			t.Fatalf("width %d: %q", w, got)
		}
		parts := strings.Fields(got)
		shown, more := len(parts), 0
		if n := len(parts); n > 0 && strings.HasPrefix(parts[n-1], "+") {
			shown, more = n-1, 0
			fmt.Sscanf(parts[n-1], "+%d", &more)
		}
		if got != "" && shown+more != len(toks) {
			t.Errorf("width %d: %q counts %d of %d", w, got, shown+more, len(toks))
		}
		for _, p := range parts[:shown] {
			if !slices.Contains(toks, p) {
				t.Errorf("width %d: %q split a token: %q", w, got, p)
			}
		}
	}
	if got := planFitTokens(toks, 12); got != "5 6 7"+GlyphArrowL+"3 +4" {
		t.Errorf("12: %q", got)
	}
}

// r7 §B10.2: the waits cell groups the tasks waiting on the same first
// prerequisite (`5 6 7←3`), another group's as <short>:<step>; the review
// cell's oldest age from the detailed form, bold at 8h; a finished group's
// merged cell; an empty cell a dim ·; counts below 120.
func TestPlanCells(t *testing.T) {
	mx := pmMatrix(t, p3())
	g, o := mx.Groups[0], mx.Groups[1]
	compact := planLayout{tier: planTierCompact, title: 26, cell: 14}
	if got := planCellTokens(mx, g, planCol{stage: stageWaits}, compact); !slices.Equal(got, []string{"5", "6", "7" + GlyphArrowL + "3", "9" + GlyphArrowL + "5"}) {
		t.Errorf("waits cell %q", got)
	}
	if got := planCellTokens(mx, o, planCol{stage: stageWaits}, compact); !slices.Equal(got, []string{"1" + GlyphArrowL + "g:9"}) {
		t.Errorf("another group's prerequisite: %q", got)
	}
	if got := planCell(mx, g, planCol{stage: stageMerged}, compact, shellNow); got.text() != padRight(GlyphNone, 14) || got[0].Role != RoleDim {
		t.Errorf("an empty cell: %q %v", got.text(), got[0].Role)
	}
	if got := planCell(mx, g, planCol{stage: stageWaits}, planLayout{tier: planTierCounts, cell: 3}, shellNow).text(); got != "4  " {
		t.Errorf("counts: %q", got)
	}
	done := pmMatrix(t, pmPlan([]plan.Group{{ID: "g", Title: "G"}}, []plan.Task{pmTask("a", "g"), pmTask("b", "g")}, "a", "b"))
	if got := planCell(done, done.Groups[0], planCol{stage: stageMerged}, compact, shellNow).text(); got != padRight("all merged", 14) {
		t.Errorf("a finished group: %q", got)
	}
	rv := mx
	rv.Tasks = map[string]planMatrixTask{}
	for id, t := range mx.Tasks {
		rv.Tasks[id] = t
	}
	for id, h := range map[string]time.Duration{"t1": 11 * time.Hour, "t2": 3 * time.Hour} {
		x := rv.Tasks[id]
		x.Stage, x.ReviewSince = stageReview, shellNow.Add(-h)
		rv.Tasks[id] = x
	}
	rg := rv.Groups[0]
	rg.Counts.N[stageReview] = 2
	detailed := planLayout{tier: planTierDetailed, title: 34, cell: 14}
	l := planCell(rv, rg, planCol{stage: stageReview}, detailed, shellNow)
	if got := strings.TrimRight(l.text(), " "); got != "1 2  11h" || !l[1].Bold {
		t.Errorf("review cell %q (age bold %v)", got, l[1].Bold)
	}
	if got := strings.TrimRight(planCell(rv, rg, planCol{stage: stageReview}, compact, shellNow).text(), " "); got != "1 2" {
		t.Errorf("review cell below 160: %q", got)
	}
}

// r7 §B10.1, §B10.2: the legend's counts, the column names' counts and the
// rows' stages are one computation; blocked is drawn with a blocked task
// and without one (§6.1).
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
		legend := planHeaderBar(p, mx, 200).text()
		cols := planColumnsLine(mx.Counts, planLayoutOf(planTierFull, 200), -1, 200).text()
		for _, c := range planMatrixCols {
			if !c.forYou && !strings.Contains(legend, fmt.Sprintf("%s %d %s", planStageGlyph(c.stage), mx.Counts.N[c.stage], c.stage)) {
				t.Errorf("blocked %v: legend %q lacks %v", blocked, legend, c.stage)
			}
			if !strings.Contains(cols, fmt.Sprintf("%s %d", c.label(), c.count(mx.Counts))) {
				t.Errorf("blocked %v: columns %q lack %s", blocked, cols, c.label())
			}
		}
		if want := fmt.Sprintf("%d/%d merged", mx.Counts.N[stageMerged], len(p.rows)); !strings.Contains(legend, want) {
			t.Errorf("blocked %v: %q lacks %q", blocked, legend, want)
		}
	}
}

// §6.1, r7 §B10.1: the For you line counts items: the first task asking
// and enter; none, nothing open and who the diagnosis waits on; the items
// outside the plan; the bar's ?N beside it.
func TestPlanForYouLine(t *testing.T) {
	mx := pmMatrix(t, p3())
	for _, c := range []struct {
		d    diagnosis
		want string
	}{
		{diagnosis{Cause: "Stalled", Agent: "coder"}, "; it waits on coder, not you"},
		{diagnosis{Cause: "Next to land", Detail: "1"}, "; it waits on the merge queue, not you"},
		{diagnosis{Cause: "Reviewing", Detail: "1"}, "; it waits on the reviewers, not you"}, // no gate read: the words alone
		{diagnosis{Cause: "Waits on you", Agent: "coder"}, ""},
		{diagnosis{Cause: "Moving"}, ""}, // r7: the clause alone in the moving case
	} {
		if got := strings.TrimRight(planForYouLine(mx, c.d, 0, 200).text(), " "); got != "For you · nothing · no open question in this plan"+c.want {
			t.Errorf("%s: %q", c.d.Cause, got)
		}
	}
	if got := strings.TrimRight(planForYouLine(mx, diagnosis{}, 2, 200).text(), " "); got != "For you · nothing · no open question in this plan · 2 outside this plan" {
		t.Errorf("outside: %q", got)
	}
	x := mx.Tasks["t5"]
	x.Attn = []attnItem{{Key: "a1"}, {Key: "a2"}}
	mx.Tasks["t5"] = x
	mx.Counts.Items, mx.Counts.ForYou = 2, 1
	l := planForYouLine(mx, diagnosis{}, 0, 200)
	if got := strings.TrimRight(l.text(), " "); got != "For you · 2 questions: g 5 asks t t5 · enter opens it" || l[0].Role != RoleAttention {
		t.Errorf("two items: %q %v", got, l[0].Role)
	}
	if bar := planHeaderBar(planState{}, mx, 200); !strings.Contains(bar.text(), " ?2  ") {
		t.Errorf("the bar's ?N: %q", bar.text())
	}
}

// r7 §B10.1 line 3 on what diagnose returns: a task in review with a fresh
// gate and no question names its reviewer (diagnose puts it in Detail,
// never in Agent).
func TestPlanForYouNamesTheReviewers(t *testing.T) {
	pinLocal(t)
	st := diagShared(t, "coder/review", plan.InReview)
	freshGate(st, "foureyes", "idle")
	m := fixtureShell(t, 140, 45)
	m = step(t, m, pollMsg{snap: takeSnapshot(st, shellNow), at: shellNow})
	m.now = shellNow
	if d := planDiagnosis(m.diagInputOf()); d.Cause != "Reviewing" || d.Agent != "" {
		t.Fatalf("the fixture's diagnosis: %+v", d)
	}
	m = keys(t, m, '2')
	var line string
	for _, l := range strings.Split(m.grid().plain(), "\n") {
		if i := strings.Index(l, "For you · "); i >= 0 {
			line = strings.TrimRight(l[i:], "│ ")
		}
	}
	if !strings.HasPrefix(line, "For you · nothing · no open question in this plan; it waits on foureyes, not you") {
		t.Fatalf("the For you line: %q", line)
	}
}

// A narrow cell clips the for you label and keeps its * (the help names it):
// "for…* 2" at 120 columns, never "for y… 2".
func TestPlanColumnsKeepTheForYouMark(t *testing.T) {
	var c planStageCounts
	c.ForYou = 2
	for _, cell := range []int{8, 9, 14} {
		got := planColumnsLine(c, planLayout{tier: planTierCompact, title: 26, cell: cell}, -1, 400).text()
		i := strings.Index(got, " 2")
		if i < 0 || !strings.HasSuffix(got[:i], "*") || Width(got[strings.LastIndex(got[:i], " ")+1:i])+2 > cell {
			t.Errorf("cell %d: %q", cell, got)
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

// r7 §B10.2 on screen: a task in review with no gate open shows its
// request's review age in the review cell.
func TestPlanReviewAgeWithoutGate(t *testing.T) {
	pinLocal(t)
	p := pmPlan([]plan.Group{{ID: "g", Title: "G"}}, []plan.Task{{ID: "x", Title: "t x", Owner: "coder", Group: "g", Board: "x"}})
	p.rows[0].State = plan.InReview
	m := keys(t, planShellWith(t, p, 190, 48, func(st *shared) {
		st.requests = []request{tracked("x", "review", "coder", shellNow.Add(-9*time.Hour))}
	}), '2')
	var row string
	for _, l := range strings.Split(m.grid().plain(), "\n") {
		if strings.Contains(l, GlyphDown+" G ") || strings.Contains(l, GlyphSelect+" G ") {
			row = l
		}
	}
	if !strings.Contains(row, "1  9h") {
		t.Fatalf("the group row: %q", row)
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

// r7 §B10.2: j and k follow the drawn order, group after group: j on a
// group's last task selects the next group's first task in tree order and
// opens that group, folding the one it left; group rows are no stop; past
// the last task the UNPLANNED section's first item, and k comes back.
func TestPlanMatrixNavigation(t *testing.T) {
	pinLocal(t)
	m := v6Shell(t, 120, 40)
	order := m.ui.plan.order
	groupOf := map[string]string{}
	for _, g := range planMatrixOf(m.snap.planState, boardCardsOf(m.board)).Groups {
		for _, id := range g.Tasks {
			groupOf[id] = g.Title
		}
	}
	if m.lists.plan.Selected() != planTabTask+order[0] {
		t.Fatalf("start: %q, want %s", m.lists.plan.Selected(), order[0])
	}
	for i := 1; i < len(order); i++ {
		m = keys(t, m, 'j')
		if got := m.lists.plan.Selected(); got != planTabTask+order[i] {
			t.Fatalf("j %d: %q, want %s (%v)", i, got, order[i], order)
		}
		open := planOpenRows(m)
		if len(open) != 1 || !strings.Contains(open[0], groupOf[order[i]][:min(12, len(groupOf[order[i]]))]) {
			t.Fatalf("j onto %s: open rows %q, want its group %q", order[i], open, groupOf[order[i]])
		}
	}
	for _, it := range m.lists.plan.items {
		if it.Selectable && !strings.HasPrefix(it.Key, planTabTask) && !strings.HasPrefix(it.Key, planTabUnplanned) {
			t.Errorf("a stop that is no task: %q", it.Key)
		}
	}
	m = keys(t, m, 'j')
	first := m.planFirstUnplanned()
	if first == "" || m.lists.plan.Selected() != first {
		t.Fatalf("j past the last task: %q, want the UNPLANNED item %q", m.lists.plan.Selected(), first)
	}
	if m = keys(t, m, 'k'); m.lists.plan.Selected() != planTabTask+order[len(order)-1] {
		t.Fatalf("k from UNPLANNED: %q", m.lists.plan.Selected())
	}
	// k from the UNPLANNED item reached another way, the first group open:
	// the last task still, its group opening, not the open group's last row.
	m = planSelectByKeys(t, m, order[0])
	m.lists.plan.Select(first)
	if m = keys(t, m, 'k'); m.lists.plan.Selected() != planTabTask+order[len(order)-1] {
		t.Fatalf("k from UNPLANNED selected directly: %q, want %s", m.lists.plan.Selected(), order[len(order)-1])
	}
	m = planSelectByKeys(t, m, order[len(order)-1])
	for range order {
		m = keys(t, m, 'k')
	}
	if m.lists.plan.Selected() != planTabTask+order[0] {
		t.Fatalf("k back to the first task: %q", m.lists.plan.Selected())
	}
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
