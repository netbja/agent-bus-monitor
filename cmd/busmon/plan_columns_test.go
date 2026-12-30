package main

import (
	"fmt"
	"math/rand"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/netbja/agent-bus-monitor/plan"
)

// The Plan's columns (redesign build plan §5.1, uxP1).

// Every way into a column: a merged task stays there whatever is asked, a
// merge the person can do wins over its stage and any other entry, an entry
// wins over the stage, master's chat reply is none.
func TestPlanColumnOfATask(t *testing.T) {
	ask, merge, chat, own := attnItem{Kind: "ask"}, attnItem{Kind: "merge"}, attnItem{Kind: "chat"}, attnItem{Kind: "plan"}
	for _, c := range []struct {
		stage planStageOf
		attn  []attnItem
		want  planColumn
		amber bool
	}{
		{stageMerged, nil, columnMerged, false},
		{stageMerged, []attnItem{ask}, columnMerged, false},
		{stageMerged, []attnItem{merge}, columnMerged, false},
		{stageMerge, nil, columnMerge, false}, // approved, not mergeable yet
		{stageMerge, []attnItem{merge}, columnMerge, true},
		{stageMerge, []attnItem{ask, merge}, columnMerge, true},
		{stageMerge, []attnItem{ask}, columnForYou, true},
		{stageBlocked, []attnItem{merge}, columnMerge, true},
		{stageReview, nil, columnReview, false},
		{stageReview, []attnItem{ask}, columnForYou, true},
		{stageReview, []attnItem{chat}, columnReview, false},
		{stageWorking, nil, columnWorking, false},
		{stageWorking, []attnItem{chat, ask}, columnForYou, true},
		{stageBlocked, nil, columnBlocked, false},
		{stageBlocked, []attnItem{ask}, columnForYou, true},
		{stageReady, nil, columnReady, false},
		{stageReady, []attnItem{own}, columnForYou, true},
		{stageWaits, nil, columnWaits, false},
		{stageWaits, []attnItem{ask}, columnForYou, true},
	} {
		s := planStaged{Stage: c.stage, Attn: c.attn}
		if got := s.column(); got != c.want || s.waitsForYou() != c.amber {
			t.Errorf("%v with %v: under %v, amber %v; want %v, %v", c.stage, c.attn, got, s.waitsForYou(), c.want, c.amber)
		}
	}
}

// columnMatrix is a random plan's matrix: total tasks over groups, any stage.
func columnMatrix(r *rand.Rand, groups, total int) planMatrix {
	mx := planMatrix{Tasks: map[string]planMatrixTask{}}
	for g := range groups {
		mx.Groups = append(mx.Groups, planMatrixGroup{ID: fmt.Sprintf("g%d", g), Title: strings.Repeat("title ", 1+r.Intn(8))})
	}
	for i := range total {
		g := &mx.Groups[r.Intn(groups)]
		x := planMatrixTask{Group: g.ID, Step: len(g.Tasks) + 1, planStaged: planStaged{Stage: planStageOf(r.Intn(int(planStages)))}}
		if r.Intn(4) == 0 {
			x.Attn = []attnItem{{Kind: "ask"}}
		}
		id := fmt.Sprintf("t%d", i)
		mx.Tasks[id], g.Tasks = x, append(g.Tasks, id)
		g.Cells[x.column()] = append(g.Cells[x.column()], id)
	}
	return mx
}

// At every width and for any plan: the names are whole and one cell apart at
// least, a cell starts under its name and ends before the next one, its numbers
// and its +n are its tasks, and what a click finds is where a number is drawn.
func TestPlanTableAtEveryWidth(t *testing.T) {
	r := rand.New(rand.NewSource(1))
	cut := 0
	for w := 98; w <= 236; w += 3 {
		for range 12 {
			mx := columnMatrix(r, 1+r.Intn(plan.MaxGroups), plan.MaxTasks)
			numbers := w >= planTableMin
			tb := planTableOf(mx, numbers, w)
			head := planTableHead(mx, tb, w).text()
			end := 0
			for c := range planColumns {
				name := fmt.Sprintf("%s %d", c, planTotals(mx)[c])
				if tb.x[c]+len(name) > w || head[tb.x[c]:tb.x[c]+len(name)] != name || c > 0 && tb.x[c] <= end {
					t.Fatalf("%d: %q is not at %d, after %d:\n%s", w, name, tb.x[c], end, head)
				}
				end = tb.x[c] + tb.w[c]
			}
			if tb.title < 7 && slices.ContainsFunc(mx.Groups, func(g planMatrixGroup) bool { return Width(g.Title) > tb.title }) {
				t.Fatalf("%d: a title of %d cells", w, tb.title)
			}
			for _, g := range mx.Groups {
				l, at := planTableRow(mx, g, false, tb, w)
				row := []rune(l.text())
				if len(row) > w {
					t.Fatalf("%d: a row of %d cells", w, len(row))
				}
				for c := columnMerge; c < planColumns; c++ {
					to := len(row)
					if c+1 < planColumns {
						to = tb.x[c+1]
					}
					cell, ids := string(row[tb.x[c]:to]), g.Cells[c]
					if to < len(row) && !strings.HasSuffix(cell, " ") {
						t.Fatalf("%d: %q under %v runs into the next column", w, cell, c)
					}
					f := strings.Fields(cell)
					switch {
					case len(ids) == 0:
						if !slices.Equal(f, []string{GlyphNone}) {
							t.Fatalf("%d: %q under %v, want none", w, cell, c)
						}
					case !numbers:
						if !slices.Equal(f, []string{strconv.Itoa(len(ids))}) {
							t.Fatalf("%d: %q under %v, want the count %d alone", w, cell, c, len(ids))
						}
					default:
						rest := 0
						if last := f[len(f)-1]; last[0] == '+' {
							rest, _ = strconv.Atoi(last[1:])
							f = f[:len(f)-1]
							cut++
						}
						if len(f) == 0 || len(f)+rest != len(ids) {
							t.Fatalf("%d: %q under %v, want its %d tasks", w, cell, c, len(ids))
						}
						for i, s := range f {
							if s != strconv.Itoa(mx.Tasks[ids[i]].Step) {
								t.Fatalf("%d: %q under %v, want the steps of %v in order", w, cell, c, ids)
							}
						}
					}
				}
				for _, n := range at {
					if got := string(row[n.x : n.x+n.w]); got != strconv.Itoa(mx.Tasks[n.task].Step) {
						t.Fatalf("%d: a click at %d finds %s, the row has %q there", w, n.x, n.task, got)
					}
				}
				if !numbers && len(at) > 0 {
					t.Fatalf("%d: a count is a click's number", w)
				}
			}
		}
	}
	if cut == 0 {
		t.Fatal("fixture: no cell is cut")
	}
}

// A cut cell whose hidden tasks wait for the person says so: its +n is amber.
func TestPlanCutCellKeepsTheAmber(t *testing.T) {
	mx := planMatrix{Tasks: map[string]planMatrixTask{}, Groups: []planMatrixGroup{{ID: "g", Title: "g"}}}
	g := &mx.Groups[0]
	for i := range 30 {
		id := fmt.Sprintf("t%d", i)
		mx.Tasks[id] = planMatrixTask{Step: i + 1, planStaged: planStaged{Stage: stageMerge}}
		g.Tasks, g.Cells[columnMerge] = append(g.Tasks, id), append(g.Cells[columnMerge], id)
	}
	last := mx.Tasks["t29"]
	last.Attn = []attnItem{{Kind: "merge"}}
	more := func() Seg {
		l, _ := planTableRow(mx, *g, false, planTableOf(mx, true, 112), 112)
		i := slices.IndexFunc(l, func(s Seg) bool { return strings.Contains(s.Text, "+") })
		if i < 0 {
			t.Fatalf("no +n in %q", l.text())
		}
		return l[i]
	}
	if s := more(); s.Role == RoleAttention {
		t.Errorf("nothing waits and %q is amber", s.Text)
	}
	mx.Tasks["t29"] = last
	if s := more(); s.Role != RoleAttention {
		t.Errorf("a hidden task waits for the person and %q is not amber", s.Text)
	}
}

// What waits for the person in words: each amber task once, by what it wants.
func TestPlanYouLine(t *testing.T) {
	kinds := map[string][]attnItem{"merge": {{Kind: "merge"}}, "both": {{Kind: "ask"}, {Kind: "merge"}}, "ask": {{Kind: "ask"}},
		"own": {{Kind: "plan"}}, "ownask": {{Kind: "plan"}, {Kind: "ask"}}, "chat": {{Kind: "chat"}}}
	for _, c := range []struct {
		n      map[string]int
		unread []string
		want   string
	}{
		{map[string]int{"chat": 3}, []string{"merges"}, ""},
		{map[string]int{"merge": 1}, nil, "You: one merge"},
		{map[string]int{"both": 1, "ask": 2, "own": 1}, nil, "You: one merge, two answers and one task of yours"},
		{map[string]int{"ownask": 1, "own": 2}, nil, "You: one answer and two tasks of yours"},
		{map[string]int{"ask": 12}, nil, "You: twelve answers"},
		{map[string]int{"ask": 13}, []string{"merges"}, "You: 13 answers  ? merges"},
	} {
		mx := planMatrix{Tasks: map[string]planMatrixTask{"done": {planStaged: planStaged{Stage: stageMerged, Attn: kinds["ask"]}}}}
		for k, n := range c.n {
			for i := range n {
				mx.Tasks[fmt.Sprint(k, i)] = planMatrixTask{planStaged: planStaged{Stage: stageWorking, Attn: kinds[k]}}
			}
		}
		if got := strings.TrimRight(planYouLine(mx, c.unread, 100).text(), " "); got != c.want {
			t.Errorf("%v: %q, want %q", c.n, got, c.want)
		}
	}
}

// The stages' counts are in words only where no column has them.
func TestPlanSummaryWordsWithoutColumns(t *testing.T) {
	p, mx := barMatrix([planStages]int{stageReview: 2, stageWaits: 1})
	if s := planSummaryLine(p, mx, true, 98).text(); !strings.Contains(s, "2 review") || !strings.Contains(s, "1 waiting") {
		t.Errorf("no words under 100 columns: %q", s)
	}
	if s := planSummaryLine(p, mx, false, 98).text(); strings.Contains(s, "review") || strings.Contains(s, "waiting") {
		t.Errorf("the columns' totals twice: %q", s)
	}
}

// clickNumber clicks task's number on its group's row.
func clickNumber(t *testing.T, m Model, group, task string) Model {
	t.Helper()
	key := planTabGroup + group
	y := screenRowOf(m, key)
	i := slices.IndexFunc(m.ui.plan.numbers[key], func(n planNumber) bool { return n.task == task })
	if y < 0 || i < 0 {
		t.Fatalf("%s's number is not on screen:\n%s", task, m.grid().plain())
	}
	x, _, _, _ := m.lists.plan.inner()
	n := m.ui.plan.numbers[key][i]
	return clickAt(t, m, x+n.x+n.w-1, y)
}

// A click on a number selects its task, on screen, its group open and its row
// where it was; between two numbers, or on one the filter hides, it is a click
// on the row.
func TestPlanClickOnANumber(t *testing.T) {
	pinLocal(t)
	m := keys(t, planShellOf(t, twelve(), 130, 30), '2')
	m = clickNumber(t, m, "g03", "g03-t4")
	wantOpen(t, m, "a click on a number", "g01", "g03")
	if sel := m.lists.plan.Selected(); sel != planTabTask+"g03-t4" || screenRowOf(m, sel) < 0 {
		t.Fatalf("selected %q, on row %d:\n%s", sel, screenRowOf(m, sel), m.grid().plain())
	}
	if len(m.rd.pages) != 0 {
		t.Fatal("a click on a number opened a page")
	}
	m = clickNumber(t, m, "g03", "g03-t2") // its group is open already: it stays open
	wantOpen(t, m, "a click on a second number", "g01", "g03")
	if sel := m.lists.plan.Selected(); sel != planTabTask+"g03-t2" {
		t.Fatalf("a second number selected %q", sel)
	}

	m = keys(t, planShellOf(t, twelve(), 130, 30), '2')
	key := planTabGroup + "g02"
	n := m.ui.plan.numbers[key][0]
	x, _, _, _ := m.lists.plan.inner()
	m = clickAt(t, m, x+n.x+n.w, screenRowOf(m, key)) // the space after the first number
	if m.lists.plan.Selected() != key {
		t.Fatalf("between two numbers: selected %q, want the row", m.lists.plan.Selected())
	}

	m = keys(t, planShellOf(t, twelve(), 130, 30), '2', 'f', 'g', '0', '2', '-', 't', '2', kEnter)
	m = clickNumber(t, m, "g02", "g02-t1")
	if sel := m.lists.plan.Selected(); sel != planTabGroup+"g02" {
		t.Fatalf("a click on the number of a task the filter hides selected %q, want its group's row", sel)
	}
}

// The row of a group opened by a number stays where it was when its task fits
// under it.
func TestPlanClickOnANumberHoldsTheRow(t *testing.T) {
	pinLocal(t)
	m := keys(t, planShellOf(t, twelve(), 130, 60), '2')
	y := screenRowOf(m, planTabGroup+"g02")
	if m = clickNumber(t, m, "g02", "g02-t2"); screenRowOf(m, planTabGroup+"g02") != y {
		t.Fatalf("g02 went to row %d from %d", screenRowOf(m, planTabGroup+"g02"), y)
	}
	z := keys(t, planShellOf(t, twelve(), 130, 27), '2', kEnd)
	key := planTabGroup + "g10"
	before := screenRowOf(z, key)
	if z = clickNumber(t, z, "g10", "g10-t1"); screenRowOf(z, key) != before {
		t.Fatalf("g10 went from row %d to %d", before, screenRowOf(z, key))
	}
}

// Under 120 columns a cell is its count, even where the numbers would fit;
// under 100 there is no column.
func TestPlanColumnsByWidth(t *testing.T) {
	pinLocal(t)
	for _, c := range []struct {
		w               int
		columns, clicks bool
	}{{99, false, false}, {100, true, false}, {119, true, false}, {120, true, true}} {
		m := keys(t, planShellOf(t, twelve(), c.w, 40), '2')
		head := slices.ContainsFunc(planListText(m), func(s string) bool { return strings.Contains(s, "merged 0") && strings.Contains(s, "waits 0") })
		if clicks := len(m.ui.plan.numbers[planTabGroup+"g02"]) > 0; head != c.columns || clicks != c.clicks {
			t.Errorf("%d: columns %v, numbers %v; want %v, %v", c.w, head, clicks, c.columns, c.clicks)
		}
	}
}

// The Plan's word is the summary's on the release list too.
func TestPlanDoneWord(t *testing.T) {
	p := boardPlan(boardRow("a", plan.Done, "coder"), boardRow("b", plan.Upcoming, "coder"))
	if w := planDoneWord(p); w != "done" {
		t.Errorf("done with no merge: %q", w)
	}
	p.rows[0].PR = 12
	if w := planDoneWord(p); w != "merged" {
		t.Errorf("every done one merged: %q", w)
	}
	p.rows[1].State = plan.Done
	if w := planDoneWord(p); w != "done" {
		t.Errorf("one of two merged: %q", w)
	}
}
