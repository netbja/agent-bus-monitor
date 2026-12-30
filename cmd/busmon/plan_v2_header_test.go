package main

import (
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/netbja/agent-bus-monitor/plan"
)

// board-v3-plan step P1: the Plan's summary line and its two counters
// (§2.5), the group lines in words (§5.1), the For you line gone and the
// attention banner (§5.2).

// p1Matrix is p3 with the rows' states and their Board requests set: each
// state[id] the row's derived state (recorded when rec[id]), each req[id] a
// tracked request in that state, the row's Board link.
func p1Matrix(t *testing.T, state map[string]plan.State, rec map[string]bool, req map[string]string) (planState, planMatrix) {
	t.Helper()
	p := p3()
	in := nowIn(shellNow)
	for i := range p.rows {
		id := p.rows[i].Task.ID
		if st, ok := state[id]; ok {
			p.rows[i].State, p.rows[i].Recorded = st, rec[id]
		}
		if s, ok := req[id]; ok {
			p.rows[i].Task.Board = id
			in.requests = append(in.requests, tracked(id, s, "coder", shellNow.Add(-time.Hour)))
		}
	}
	return p, planMatrixOf(p, boardCardsOf(pmBoard(in, &p)))
}

// summaryDone is the summary line's "N of M".
func summaryDone(l Line) string {
	n, rest, _ := strings.Cut(strings.TrimSpace(l.text()), " of ")
	m, _, _ := strings.Cut(rest, " ")
	return n[strings.LastIndex(n, " ")+1:] + "/" + m
}

// N is plan.Count, the header item's count, row by row; K the rows the
// Board has in Done that the plan has not derived Done. Three rows: one done
// on the Board only (in K), one with a recorded fact (in N), and
// reviewer-codex's case, Done with no fact and its card in Done (in N, not K).
func TestPlanSummaryCountsRowByRow(t *testing.T) {
	p, mx := p1Matrix(t,
		map[string]plan.State{"t1": plan.Upcoming, "t2": plan.Done, "t3": plan.Done},
		map[string]bool{"t2": true},
		map[string]string{"t1": "done", "t3": "done"})
	if mx.Tasks["t1"].Stage != stageMerged || mx.Tasks["t3"].Stage != stageMerged || mx.Tasks["t2"].Stage != stageMerged {
		t.Fatalf("fixture stages: t1 %v t2 %v t3 %v", mx.Tasks["t1"].Stage, mx.Tasks["t2"].Stage, mx.Tasks["t3"].Stage)
	}
	sum, _ := p.summary(shellNow)
	l := planSummaryLine(p, mx, true, 200)
	if got, want := summaryDone(l), fmt.Sprintf("%d/%d", sum.done, sum.total); got != want || want != "2/10" {
		t.Errorf("N/M %q, the header item's %q (want 2/10): %q", got, want, l.text())
	}
	if k := planDoneOnBoard(mx); k != 1 {
		t.Errorf("K = %d, want 1 (t1)", k)
	}
	if !strings.Contains(l.text(), "1 done on the Board, not in the plan") {
		t.Errorf("no K clause: %q", l.text())
	}
	if strings.Contains(l.text(), "merged") { // t2 and t3 are done, by no merge
		t.Errorf("the summary claims a merge: %q", l.text())
	}
}

// Totals equal, K still 1: a row in K and another Done in the plan whose
// card is not in Done (row by row, never the difference of the totals).
func TestPlanSummaryKIsNotADifference(t *testing.T) {
	p, mx := p1Matrix(t,
		map[string]plan.State{"t1": plan.Upcoming, "t2": plan.Done},
		nil,
		map[string]string{"t1": "done", "t2": "review"})
	if mx.Counts.N[stageMerged] != 1 || mx.Tasks["t2"].Stage == stageMerged {
		t.Fatalf("fixture: merged %d, t2 %v", mx.Counts.N[stageMerged], mx.Tasks["t2"].Stage)
	}
	if n, _ := plan.Count(p.rows); n != 1 {
		t.Fatalf("fixture: plan done %d, want 1", n)
	}
	if k := planDoneOnBoard(mx); k != 1 {
		t.Errorf("K = %d, want 1", k)
	}
}

// K at 0 is not drawn; a stage at 0 is not drawn; merge-ready is drawn when
// not 0; review is drawn in RolePlanReview.
func TestPlanSummaryStages(t *testing.T) {
	p, mx := p1Matrix(t, map[string]plan.State{"t1": plan.Done}, map[string]bool{"t1": true},
		map[string]string{"t2": "review"})
	mx.Counts.N[stageMerge], mx.Counts.N[stageReady] = 1, mx.Counts.N[stageReady]-1 // a merge-ready task: placed from a mergeable PR (plan_matrix_model_test covers how)
	l := planSummaryLine(p, mx, true, 200)
	s := l.text()
	if strings.Contains(s, "on the Board") {
		t.Errorf("K is 0 and drawn: %q", s)
	}
	if strings.Contains(s, "blocked") || strings.Contains(s, "working") {
		t.Errorf("a stage at 0 is drawn: %q", s)
	}
	if mx.Counts.N[stageMerge] == 0 || !strings.Contains(s, fmt.Sprintf("%d %s", mx.Counts.N[stageMerge], stageMerge)) {
		t.Errorf("merge-ready (%d) not drawn: %q", mx.Counts.N[stageMerge], s)
	}
	if !segIn(l, fmt.Sprintf("%d review", mx.Counts.N[stageReview]), RolePlanReview) {
		t.Errorf("review not in RolePlanReview: %q", s)
	}
	if !strings.Contains(s, fmt.Sprintf("%d %s", mx.Counts.N[stageWaits], stageWaits)) {
		t.Errorf("waiting not drawn: %q", s)
	}
}

// segIn: a segment of l holds text in role r.
func segIn(l Line, text string, r Role) bool {
	for _, s := range l {
		if strings.Contains(s.Text, text) && s.Role == r {
			return true
		}
	}
	return false
}

// A group's line keeps its counts in words, review in RolePlanReview; no
// matrix cell is left.
func TestPlanGroupLineInWords(t *testing.T) {
	_, mx := p1Matrix(t, map[string]plan.State{"t1": plan.Done}, map[string]bool{"t1": true},
		map[string]string{"t2": "review"})
	g := mx.Groups[0]
	l := planGroupRow(mx, g, false, planGroupColsOf(mx, 200), 200)
	want := fmt.Sprintf("%d/%d merged", g.Counts.N[stageMerged], len(g.Tasks))
	if !strings.Contains(l.text(), want) || !segIn(l, "1 review", RolePlanReview) {
		t.Errorf("group line %q, want %q and 1 review in RolePlanReview", l.text(), want)
	}
	if strings.Contains(l.text(), GlyphNone+"  ") || strings.Contains(l.text(), "for you") {
		t.Errorf("a matrix cell is left: %q", l.text())
	}
}

// planScreen is the Plan tab's screen.
func planScreen(t *testing.T, m Model) string {
	t.Helper()
	return keys(t, m, '2').grid().plain()
}

// The For you line is gone from Plan: with open cards, the header's chip
// is drawn there and says inboxStrip's count.
func TestPlanHasNoForYouLine(t *testing.T) {
	m := keys(t, inboxAway(t), '2')
	if s := m.grid().plain(); strings.Contains(s, "For you ·") || strings.Contains(s, "outside this plan") {
		t.Fatalf("the Plan draws a For you line:\n%s", s)
	}
	q := m.inboxStrip(0)
	n := q.decide + q.merge
	if n == 0 || !hasHeaderChip(m) {
		t.Fatalf("count %d, chip %v", n, hasHeaderChip(m))
	}
	if !strings.Contains(m.grid().plain(), fmt.Sprintf("%s %d", GlyphGate, n)) {
		t.Errorf("the chip does not say %d", n)
	}
}

// The attention banner: a stalled task draws one amber line; a plan that
// is not stalled draws none, and never a line saying nothing waits.
func TestPlanAttentionBanner(t *testing.T) {
	stalled := diagnosis{Cause: "Stalled", Agent: "coder", Detail: "t1 no progress for 6d"}
	l := planAttentionLine(stalled, 200)
	if l == nil || l[0].Role != RoleAttention || !strings.Contains(l.text(), "Stalled") || !strings.Contains(l.text(), "6d") {
		t.Fatalf("stalled: %q", l.text())
	}
	for _, d := range []diagnosis{{Cause: "Reviewing", Detail: "1"}, {Cause: "Moving"}, {Cause: "Waits on you"}, {}} {
		if l := planAttentionLine(d, 200); l != nil {
			t.Errorf("%s: a banner %q", d.Cause, l.text())
		}
	}
}

// The release overlay's current row says the summary's "N of M done", the same
// metric labelled the same (board-v3-plan §2.5): no bare count to read as
// merged.
func TestReleaseOverlaySaysDone(t *testing.T) {
	m := keys(t, planShellWith(t, shortPlan(), 160, 40, releasesFixture), '2', 'V')
	cur := m.lists.releases.items[slices.IndexFunc(m.lists.releases.items, func(it ListItem) bool { return it.Key == releaseCurrent })]
	sum, _ := m.snap.planState.summary(m.now)
	if want := fmt.Sprintf("%d of %d done", sum.done, sum.total); !strings.Contains(cur.Line.text(), want) || !strings.Contains(m.grid().plain(), want+"  ") {
		t.Fatalf("the current release %q, want %q, as the summary", cur.Line.text(), want)
	}
}

// Kept from the old header bar, after the new one: a count from a kept value ends in ?, and
// the read marks follow; a group's line is ▼ open, ▶ folded.
func TestPlanSummaryKeepsTheMarks(t *testing.T) {
	p, mx := p1Matrix(t, nil, nil, nil)
	p.partial, p.stale = true, true
	s := planSummaryLine(p, mx, true, 300).text()
	if !strings.Contains(s, "0? of 10 merged") || !strings.Contains(s, "a read failed: values kept") || !strings.Contains(s, "stale: master asks the drafter") {
		t.Errorf("marks: %q", s)
	}
	g := mx.Groups[0]
	if open, folded := planGroupRow(mx, g, true, planGroupColsOf(mx, 100), 100).text(), planGroupRow(mx, g, false, planGroupColsOf(mx, 100), 100).text(); !strings.HasPrefix(open, GlyphDown+" ") || !strings.HasPrefix(folded, GlyphSelect+" ") {
		t.Errorf("fold marks: %q, %q", open, folded)
	}
}

// foureyes on r1: the banner reads the plan's stalled tasks, not the one
// ranked cause, which puts a person's need and a blocked task first. Each
// path: a stall alone, a stall beside a need, a stall beside a blocked
// task, and no stall.
func TestPlanStallBannerBehindAHigherCause(t *testing.T) {
	now := shellNow
	stall := diagTask{ID: "s", Name: "slow task", Agent: "coder", Stage: dsProgress, Progress: now.Add(-6 * time.Hour)}
	need := diagTask{ID: "n", Name: "asks", Agent: "coder2", Stage: dsProgress, Need: &attnItem{Key: "a1", Need: "ask"}, Progress: now}
	blocked := diagTask{ID: "b", Name: "stuck", Agent: "coder2", Stage: dsBlocked}
	fresh := diagTask{ID: "f", Name: "moving", Agent: "coder", Stage: dsProgress, Progress: now.Add(-time.Minute)}
	for _, c := range []struct {
		name  string
		tasks []diagTask
		cause string // diagnose's ranked cause, unchanged
		stall bool
	}{
		{"stall alone", []diagTask{stall}, "Stalled", true},
		{"stall and a need", []diagTask{stall, need}, "Waits on you", true},
		{"stall and a blocked task", []diagTask{stall, blocked}, "Blocked", true},
		{"no stall", []diagTask{fresh, need}, "Waits on you", false},
	} {
		s := diagScope{Name: "v0.29", Tasks: c.tasks, StallAfter: 2 * time.Hour}
		if d := diagnose(s, now); d.Cause != c.cause {
			t.Errorf("%s: diagnose %q, want %q (the Board's line is unchanged)", c.name, d.Cause, c.cause)
		}
		l := planAttentionLine(diagStall(s, now), 200)
		if (l != nil) != c.stall {
			t.Errorf("%s: banner %q, want one %v", c.name, l.text(), c.stall)
		}
		if c.stall && (!strings.Contains(l.text(), "Stalled") || !strings.Contains(l.text(), "slow task no progress for 6h")) {
			t.Errorf("%s: banner %q", c.name, l.text())
		}
	}
}

// On screen, foureyes's case: a stalled plan task beside a blocked one. The
// Board's line says Blocked (the ranked cause, unchanged), the Plan still
// draws the stall's banner.
func TestPlanStallBannerOnScreenBehindABlockedTask(t *testing.T) {
	pinLocal(t)
	st := diagShared(t, "coder/accepted", plan.InProgress)
	st.agents["coder"] = &agentState{state: "working", lastSeen: shellNow.Add(-20 * time.Minute), registered: true}
	for i := range st.plan.rows {
		if r := &st.plan.rows[i]; r.Task.ID == "free" {
			r.State, r.Task.Board = plan.Blocked, "free"
		}
	}
	st.requests = append(st.requests, tracked("free", "blocked", "coder2", shellNow.Add(-time.Hour)))
	board, _ := diagLines(t, st, shellNow, 2*time.Hour)
	if !strings.HasPrefix(board, "Blocked · ") {
		t.Fatalf("fixture: the Board's line %q, want Blocked first", board)
	}
	m := fixtureShell(t, 140, 45)
	m.cfg.settings.StallAfter = 2 * time.Hour
	m = step(t, m, pollMsg{snap: takeSnapshot(st, shellNow), at: shellNow})
	m.now = shellNow
	if s := keys(t, m, '2').grid().plain(); !strings.Contains(s, GlyphWarn+" v0.29 · Stalled · ta title ta no progress for 3h") {
		t.Fatalf("no stall banner behind a blocked task:\n%s", s)
	}
}
