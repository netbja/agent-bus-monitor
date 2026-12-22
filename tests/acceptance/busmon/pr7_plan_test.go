package busmon

import (
	"fmt"
	"strings"
	"testing"
	"time"
)

// Round 3, PR 7: the Plan (plan §1.5; §5 "PR 7").

// planJSON is a plan of groups g01…gN, each with per tasks (gNN-tM).
func planJSON(groups, per int) (string, []string) {
	var tasks, ids, gs []string
	for g := 1; g <= groups; g++ {
		gs = append(gs, fmt.Sprintf(`{"id":"g%02d","title":"g%02d"}`, g, g))
		for i := 1; i <= per; i++ {
			id := fmt.Sprintf("g%02d-t%d", g, i)
			ids = append(ids, id)
			tasks = append(tasks, fmt.Sprintf(`{"id":%q,"title":"task %s","owner":"coder","group":"g%02d"}`, id, id, g))
		}
	}
	return `{"plan":"acceptance","goal":"round 3","groups":[` + strings.Join(gs, ",") + `],"tasks":[` + strings.Join(tasks, ",") + `]}`, ids
}

// openPlan launches busmon on the Plan tab.
func openPlan(t *testing.T, w *World, cols, rows int) *Screen {
	t.Helper()
	s := w.Launch(cols, rows)
	s.Settle(300*time.Millisecond, 5*time.Second)
	s.Press("2")
	s.WaitAny(10*time.Second, "g01")
	return s
}

// groupRow is where group g's own row is drawn: the first row whose text,
// past the frame and the fold mark, starts with g.
func groupRow(s *Screen, g string) (x, y int, ok bool) {
	for y := 0; y < s.rows; y++ {
		l := s.Line(y)
		t := strings.TrimLeft(l, "│ ▼▶▸▾›")
		i := strings.Index(l, g)
		if (strings.HasPrefix(t, g+" ") || t == g) && cellCol(l, i) <= 6 { // the list's own row, not an inspector naming it
			return cellCol(l, i), y, true
		}
	}
	return 0, 0, false
}

// shown reports whether any task of group g is drawn.
func shown(s *Screen, g string) bool { return strings.Contains(s.Text(), g+"-t") }

// TestPR7OneGroupOpen: opening a group closes the one open.
func TestPR7OneGroupOpen(t *testing.T) {
	w := NewWorld(t, forPR(t, "pr7"))
	p, ids := planJSON(3, 3)
	w.Plan(p, ids...)
	s := openPlan(t, w, refCols, refRows)
	if !shown(s, "g01") { // the Plan opens with its first group open
		x, y, _ := groupRow(s, "g01")
		s.Click(x, y)
	}
	if !s.WaitFor(3*time.Second, func(string) bool { return shown(s, "g01") }) {
		t.Fatalf("g01 did not open:\n%s", s.Text())
	}
	x, y, _ := groupRow(s, "g02")
	s.Click(x, y)
	if !s.WaitFor(3*time.Second, func(string) bool { return shown(s, "g02") }) {
		t.Fatalf("g02 did not open")
	}
	if shown(s, "g01") {
		t.Errorf("g01 stayed open when g02 opened")
	}
	s.Press(KeySpace)
	n := 0
	for _, g := range []string{"g01", "g02", "g03"} {
		if shown(s, g) {
			n++
		}
	}
	if n > 1 {
		t.Errorf("space opened %d groups: open-all is removed", n)
	}
}

// TestPR7ClickOnGroupOpensIt: a first click on a group row opens it.
func TestPR7ClickOnGroupOpensIt(t *testing.T) {
	w := NewWorld(t, forPR(t, "pr7"))
	p, ids := planJSON(3, 2)
	w.Plan(p, ids...)
	s := openPlan(t, w, refCols, refRows)
	x, y, ok := groupRow(s, "g03")
	if !ok {
		t.Fatal("no g03 row")
	}
	s.Click(x, y)
	if !s.WaitFor(3*time.Second, func(string) bool { return shown(s, "g03") }) {
		t.Errorf("one click on g03 did not open it:\n%s", s.Text())
	}
}

// TestPR7OpenedRowKeepsItsScreenRow: when opening a group folds another
// above it, the opened row stays on its screen row (the scroll offset
// shrinks by the rows that folded).
func TestPR7OpenedRowKeepsItsScreenRow(t *testing.T) {
	w := NewWorld(t, forPR(t, "pr7"))
	p, ids := planJSON(12, 4) // the most groups a plan holds (plan.MaxGroups)
	w.Plan(p, ids...)
	s := openPlan(t, w, 120, 28) // too short for 12 groups and g01's tasks: the list scrolls
	if !shown(s, "g01") {        // g01 open: 4 rows above everything else
		x, y, _ := groupRow(s, "g01")
		s.Click(x, y)
	}
	if !s.WaitFor(3*time.Second, func(string) bool { return shown(s, "g01") }) {
		t.Fatal("g01 did not open")
	}
	s.Type("\x1b[F") // End: the last row, g12, scrolled into view
	_, y, ok := groupRow(s, "g12")
	if !ok {
		t.Fatalf("End did not bring g12 on screen:\n%s", s.Text())
	}
	if _, _, top := groupRow(s, "g01"); top {
		t.Fatalf("the list did not scroll: g01's row is still on screen, so this proves nothing:\n%s", s.Text())
	}
	s.Press(KeyEnter)
	if !s.WaitFor(3*time.Second, func(string) bool { return shown(s, "g12") }) {
		t.Fatalf("Enter on g12 did not open it")
	}
	_, y2, ok := groupRow(s, "g12")
	if !ok {
		_, y2, ok = groupRow(s, "g12")
	}
	if !ok || y2 != y {
		t.Errorf("g12 was on row %d, after opening it is on row %d: it must keep its screen row", y, y2)
	}
	if shown(s, "g01") {
		t.Errorf("g01 stayed open when g12 opened")
	}
}

// TestPR7BarsKeepP1Counts: differential with P1. On this fixture P1 (dev at
// 0ca22c300, recorded 2026-12-21) drew "3/8 done … 1 review · 1 blocked ·
// 3 ready", g01 "2/4 merged · 1 review · 1 ready" and g02 "2/4 … 1 blocked
// · 2 ready" with 1/4 merged. The stacked bars keep those counts.
func TestPR7BarsKeepP1Counts(t *testing.T) {
	w := NewWorld(t, forPR(t, "pr7"))
	p, ids := planJSON(2, 4)
	w.Plan(p, ids...)
	for _, id := range []string{"g01-t1", "g01-t2", "g02-t1"} {
		if err := w.Bus.PlanDone(bgCtx(), id); err != nil {
			t.Fatal(err)
		}
	}
	w.InReview("g01-t3", "coder")
	w.BlockedReq("g02-t2", "coder2", "base red")
	s := openPlan(t, w, refCols, refRows)
	s.Settle(500*time.Millisecond, 3*time.Second)
	text := s.Text()
	global := ""
	for _, l := range strings.Split(text, "\n") {
		if strings.Contains(l, "8") && strings.Contains(l, "review") && strings.Contains(l, "blocked") && strings.Contains(l, "ready") {
			global = l
			break
		}
	}
	if global == "" {
		t.Fatalf("no global bar line with the plan's counts:\n%s", text)
	}
	for _, want := range []string{"3", "1 review", "1 blocked", "3 ready"} {
		if !strings.Contains(global, want) {
			t.Errorf("the global line lacks P1's %q: %q", want, global)
		}
	}
	groupLine := func(g string) string {
		_, y, ok := groupRow(s, g)
		if !ok {
			t.Fatalf("no %s row", g)
		}
		return s.Line(y)
	}
	for g, wants := range map[string][]string{"g01": {"2/4", "1 review", "1 ready"}, "g02": {"1/4", "1 blocked", "2 ready"}} {
		l := groupLine(g)
		for _, want := range wants {
			if !strings.Contains(l, want) {
				t.Errorf("%s's row lacks P1's %q: %q", g, want, l)
			}
		}
		if !strings.Contains(l, "█") && !strings.Contains(l, "░") && !strings.Contains(l, "▰") {
			t.Errorf("%s's row has no bar: %q", g, l)
		}
	}
}
