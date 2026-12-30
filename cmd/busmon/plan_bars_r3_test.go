package main

import (
	"fmt"
	"strings"
	"testing"

	"github.com/netbja/agent-bus-monitor/internal/finedraw"
	"github.com/netbja/agent-bus-monitor/plan"
)

// board-plan-chat-r3 PR 7 (§1.5): the Plan's stacked bars.

// barMatrix is a plan of one group per entry, its tasks at the stages given.
func barMatrix(groups ...[planStages]int) (planState, planMatrix) {
	p := planState{loaded: true}
	mx := planMatrix{Tasks: map[string]planMatrixTask{}}
	for i, n := range groups {
		g := planMatrixGroup{ID: fmt.Sprintf("g%d", i+1), Title: fmt.Sprintf("group %d", i+1)}
		g.Counts.N = n
		for s, k := range n {
			mx.Counts.N[s] += k
			for j := range k {
				id := fmt.Sprintf("%s-%d-%d", g.ID, s, j)
				r := plan.Row{Task: plan.Task{ID: id, Group: g.ID}}
				if planStageOf(s) == stageMerged {
					r.State = plan.Done
				}
				g.Tasks, mx.Order = append(g.Tasks, id), append(mx.Order, id)
				t := planMatrixTask{Row: r, Group: g.ID}
				t.Stage = planStageOf(s)
				mx.Tasks[id] = t
				p.rows = append(p.rows, r)
			}
		}
		mx.Groups = append(mx.Groups, g)
	}
	return p, mx
}

// stageCells counts l's bar cells by role: its segments made of the bar's
// glyphs alone.
func stageCells(l Line) (cells map[Role]int, total int) {
	cells = map[Role]int{}
	for _, s := range l {
		if s.Text != "" && strings.Trim(s.Text, "█▓▒░") == "" {
			cells[s.Role] += Width(s.Text)
			total += Width(s.Text)
		}
	}
	return cells, total
}

// The plan's bar, 68 cells after its count (redesign build plan §5.1), and
// under 100 columns a group's, 20 before its counts (D§PR7): each stage its
// colour in proportion, ░ for what waits, the counts in their stage's colour.
func TestPlanStackedBars(t *testing.T) {
	_, group := barMatrix([planStages]int{stageMerged: 5, stageReview: 5, stageReady: 4, stageBlocked: 1, stageWaits: 5})
	p, mx := barMatrix([planStages]int{stageMerged: 17, stageReview: 17, stageReady: 14, stageBlocked: 3, stageWaits: 17})
	for name, c := range map[string]struct {
		l          Line
		n          map[Role]int // a task, a cell
		done       string
		role       Role
		countFirst bool
	}{
		"the plan": {planSummaryLine(p, mx, true, 200), map[Role]int{RoleOK: 17, RolePlanReview: 17, RolePlanReady: 14, RoleError: 3, RoleDim: 17}, "17 of 68 done", RoleText, true},
		"a group": {planGroupRow(group, group.Groups[0], false, planGroupColsOf(group, 200), 200),
			map[Role]int{RoleOK: 5, RolePlanReview: 5, RolePlanReady: 4, RoleError: 1, RoleDim: 5}, "5/20 merged", RoleOK, false},
	} {
		cells, total := stageCells(c.l)
		want := 0
		for r, k := range c.n {
			want += k
			if cells[r] != k {
				t.Errorf("%s: %d cells of role %v, want %d: %q", name, cells[r], r, k, c.l.text())
			}
		}
		s := c.l.text()
		if total != want {
			t.Errorf("%s: a bar of %d cells, want %d: %q", name, total, want, s)
		}
		if strings.Count(s, "░") != c.n[RoleDim] || strings.Contains(s, "%") {
			t.Errorf("%s: ░ for the waiting tasks alone, no percent: %q", name, s)
		}
		if bar, words := strings.Index(s, "█"), strings.Index(s, c.done); words < 0 || words < bar != c.countFirst {
			t.Errorf("%s: the count before the bar, %v: %q", name, c.countFirst, s)
		}
		for text, r := range map[string]Role{c.done: c.role, fmt.Sprintf("%d review", c.n[RolePlanReview]): RolePlanReview, fmt.Sprintf("%d ready", c.n[RolePlanReady]): RolePlanReady,
			fmt.Sprintf("%d blocked", c.n[RoleError]): RoleError, fmt.Sprintf("%d waiting", c.n[RoleDim]): RoleMuted} {
			if !segIn(c.l, text, r) {
				t.Errorf("%s: %q not in role %v: %q", name, text, r, c.l.text())
			}
		}
	}
}

// A stage with one task of many keeps a cell; the bars start in one column.
func TestPlanBarsKeepEveryStageAndAlign(t *testing.T) {
	_, mx := barMatrix([planStages]int{stageMerged: 48, stageBlocked: 1}, [planStages]int{stageWaits: 1})
	mx.Groups[1].Title = "a much longer title"
	cols := planGroupColsOf(mx, 200)
	a, b := planGroupRow(mx, mx.Groups[0], false, cols, 200), planGroupRow(mx, mx.Groups[1], false, cols, 200)
	if cells, _ := stageCells(a); cells[RoleError] != 1 || cells[RoleOK] != 19 {
		t.Errorf("48 done and 1 blocked: %v in %q", cells, a.text())
	}
	at := func(l Line, g string) int { return Width(l.text()[:strings.Index(l.text(), g)]) }
	if at(a, "█") != at(b, "░") {
		t.Errorf("the bars do not align:\n%s\n%s", a.text(), b.text())
	}
	_, mx = barMatrix([planStages]int{stageMerged: 3})
	done := planGroupRow(mx, mx.Groups[0], false, planGroupColsOf(mx, 200), 200)
	if cells, _ := stageCells(done); cells[RoleOK] != 20 || !strings.Contains(done.text(), GlyphDone+" all merged") {
		t.Errorf("a finished group: %q", done.text())
	}
}

// The counts come before the bar's width: on a narrow frame the bar gives
// its cells, then goes, and no count is cut.
func TestPlanBarsGiveWayToTheCounts(t *testing.T) {
	n := [planStages]int{stageMerged: 1, stageReview: 2, stageBlocked: 3, stageReady: 4, stageWaits: 5}
	p, mx := barMatrix(n, n)
	for _, w := range []int{200, 100, 78, 70} {
		for name, l := range map[string]Line{"the plan": planSummaryLine(p, mx, true, w), "a group": planGroupRow(mx, mx.Groups[0], false, planGroupColsOf(mx, w), w)} {
			if l.Width() > w || !strings.Contains(l.text(), " waiting") || strings.Contains(l.text(), "…") {
				t.Errorf("%d: %s cut: %q (%d)", w, name, l.text(), l.Width())
			}
		}
	}
}

// Titles of different lengths (foureyes on r1): a short title is not padded
// at the price of a count. At every width a row holds all its counts when its
// own title and counts fit, as before the bars; padded, the bars line up.
func TestPlanShortTitleKeepsItsCounts(t *testing.T) {
	n := [planStages]int{stageMerged: 1, stageReview: 1, stageWorking: 1, stageBlocked: 1, stageReady: 2}
	_, mx := barMatrix(n, [planStages]int{stageMerged: 1, stageWaits: 2})
	mx.Groups[0].Title, mx.Groups[1].Title = "Chat v3", "Board, Plan and Chat round 3"
	seen := false // a width where padding would cut
	for w := 58; w <= 200; w++ {
		cols := planGroupColsOf(mx, w)
		for _, g := range mx.Groups {
			title := min(Width(g.Title), max(8, w/3))
			need := 2 + title + 2 + planGroupCounts(g).Width()
			seen = seen || need <= w && need+max(8, w/3)-title > w
			if l := planGroupRow(mx, g, false, cols, w); need <= w && !strings.Contains(l.text(), planGroupCounts(g).text()) {
				t.Errorf("%d: %q lost a count: %q", w, g.Title, l.text())
			}
		}
	}
	if !seen {
		t.Fatal("fixture: no width where padding would cut a count")
	}
}

// Without colour each stage has its own cell, in blocks and in ASCII.
func TestPlanBarWithoutColour(t *testing.T) {
	n := [planStages]int{1, 1, 1, 1, 1, 1, 1}
	_, mx := barMatrix(n)
	for _, c := range []struct {
		name string
		mode finedraw.Mode
	}{{"no colour", finedraw.ModeBasic}, {"ascii", finedraw.ModeASCII}} {
		t.Run(c.name, func(t *testing.T) {
			withRendering(t, c.mode)
			saved := th
			t.Cleanup(func() { th = saved })
			th, _ = ResolveTheme("dark", "", "", true, 1<<24)
			seen := map[string]planStageOf{}
			for s := range planStages {
				if was, dup := seen[planStageGlyph(s)]; dup {
					t.Errorf("%v and %v share %q", was, s, planStageGlyph(s))
				}
				seen[planStageGlyph(s)] = s
			}
			if c.mode == finedraw.ModeASCII {
				for g := range seen {
					if g[0] > 127 {
						t.Errorf("%q is not ASCII", g)
					}
				}
			}
			if l := planGroupRow(mx, mx.Groups[0], false, planGroupColsOf(mx, 200), 200); !strings.Contains(l.text(), planStageGlyph(stageBlocked)) {
				t.Errorf("no blocked cell in %q", l.text())
			}
		})
	}
}
