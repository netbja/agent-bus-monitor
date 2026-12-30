package busmon

import (
	"fmt"
	"slices"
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

// TestPR7OneGroupOpen: opening a group closes the one open; since uxP2 it leaves
// it open.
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
	if inForce(t, "uxP2") {
		planOnScreen(t, s, "g02 opened after g01", "g01", "g02")
		return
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

// TestPR7ClickOnGroupOpensIt: a first click on a group row opens it; since uxP2 a
// second one closes it.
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
		t.Fatalf("one click on g03 did not open it:\n%s", s.Text())
	}
	if inForce(t, "uxP2") {
		clickGroup(t, s, "g03")
		planOnScreen(t, s, "a second click on g03", "g01")
	}
}

// listEnd is the first row under the Plan's list: the rule over the inspector,
// which is below it; since uxB3 the inspector is at the right, and the list ends
// with the page, at its frame; since uxP1 the inspector is under the list again
// where the eight columns do not fit beside it.
func listEnd(t *testing.T, s *Screen) int {
	t.Helper()
	if inForce(t, "uxB3") {
		for y := s.rows - 1; y >= 0; y-- {
			if !strings.HasPrefix(strings.TrimSpace(s.Line(y)), "╰") {
				continue
			}
			for r := y - 1; r > y-5 && r > 0 && inForce(t, "uxP1"); r-- {
				if strings.HasPrefix(strings.TrimLeft(s.Line(r), "│ "), "────") {
					return r
				}
			}
			return y
		}
		t.Fatalf("no end of the Plan's page:\n%s", s.Text())
	}
	for y := s.rows - 1; y >= 0; y-- {
		if strings.HasPrefix(strings.TrimLeft(s.Line(y), "│ "), "────") {
			return y
		}
	}
	t.Fatalf("no rule under the Plan's list:\n%s", s.Text())
	return 0
}

// taskRow is where task id is drawn in the Plan's list, not in the inspector:
// over the list's end, and in the left half, where a row has its title.
func taskRow(t *testing.T, s *Screen, id string) (y int, ok bool) {
	t.Helper()
	end := listEnd(t, s)
	for y := 0; y < end; y++ {
		l := s.Line(y) + " "
		if i := strings.Index(l, "task "+id+" "); i >= 0 && cellCol(l, i) < s.cols/2 {
			return y, true
		}
	}
	return 0, false
}

// openFromEnd puts the list at its end on a plan of 12 groups of 4 (the most
// groups a plan holds, plan.MaxGroups), too tall for the screen, g01 open and
// scrolled off its top and g12, the last row, selected. It then opens a group,
// g12 by Enter or g by a click, and returns its screen rows before and after.
// (Enter opens only g12 from here: Up walks into the group above and opens it
// at its last task.)
func openFromEnd(t *testing.T, pr, g string, click bool) (s *Screen, before, after int) {
	t.Helper()
	w := NewWorld(t, forPR(t, pr))
	p, ids := planJSON(12, 4)
	w.Plan(p, ids...)
	// 27 rows: since uxB3 no strip is under the list, and on 28 it is so tall that,
	// g01 folded, it stands at its top one row before g10 is back on its own.
	s = openPlan(t, w, 120, 27)
	s.Until(5*time.Second, "the Plan opens with g01's tasks", func() bool { _, ok := taskRow(t, s, "g01-t1"); return ok })
	s.Type("\x1b[F") // End
	s.Until(3*time.Second, "End brings g12 on the list's last line, g01's row off screen", func() bool {
		_, y, ok := groupRow(s, "g12")
		_, _, top := groupRow(s, "g01")
		return ok && y == listEnd(t, s)-1 && !top
	})
	x, before, ok := groupRow(s, g)
	if !ok {
		t.Fatalf("no %s row:\n%s", g, s.Text())
	}
	switch {
	case click:
		s.Click(x, before)
	case g == "g12":
		s.Press(KeyEnter)
	default:
		t.Fatalf("openFromEnd: Enter opens g12, not %s", g)
	}
	s.Until(3*time.Second, g+" opens; g01 folds, until uxP2", func() bool {
		_, y, ok := groupRow(s, g)
		return ok && strings.ContainsAny(s.Line(y), "▼▾") && (!shown(s, "g01") || inForce(t, "uxP2"))
	})
	_, after, _ = groupRow(s, g)
	return s, before, after
}

// TestPR7OpenedRowKeepsItsScreenRow: when opening a group folds another
// above it, the opened row stays on its screen row (the scroll offset
// shrinks by the rows that folded), here with room for its first task.
func TestPR7OpenedRowKeepsItsScreenRow(t *testing.T) {
	const g = "g10" // two rows above the last: its column header and first task fit
	s, before, after := openFromEnd(t, "pr7", g, true)
	if after != before {
		t.Errorf("%s was on row %d, after opening it is on row %d: it must keep its screen row", g, before, after)
	}
	y, ok := taskRow(t, s, g+"-t1")
	if !ok || y != listEnd(t, s)-1 && !inForce(t, "uxP1") { // uxP1 may have no line over the tasks
		t.Errorf("%s's first task is not on the list's last line:\n%s", g, s.Text())
	}
}

// TestPR7bOpenedAtTheEndShowsItsFirstTask: opened too low for its first task
// to show, the group's row moves up by the least that draws it, so that task
// is on the list's last line (plan §1.5, amended 2026-12-22).
func TestPR7bOpenedAtTheEndShowsItsFirstTask(t *testing.T) {
	for _, c := range []struct {
		name, g string
		click   bool
	}{
		{"enter on the last row", "g12", false},
		{"click on the last row", "g12", true},
		{"click on the row before", "g11", true},
	} {
		t.Run(c.name, func(t *testing.T) {
			s, before, after := openFromEnd(t, "pr7b", c.g, c.click)
			y, ok := taskRow(t, s, c.g+"-t1")
			if !ok {
				t.Fatalf("%s's first task is off screen, its row went from %d to %d:\n%s", c.g, before, after, s.Text())
			}
			// The row keeps its place when its first task fits under it: since
			// uxP1 no line may come between, and g11's does.
			last := listEnd(t, s) - 1
			if want := min(before, last-(y-after)); after != want || c.g == "g12" && after >= before {
				t.Errorf("%s went from row %d to %d with its first task on row %d: want the least scroll that draws it, row %d; the list's last line is row %d",
					c.g, before, after, y, want, last)
			}
		})
	}
}

// TestPR7BarsKeepP1Counts: differential with P1. On this fixture P1 (dev at
// 0ca22c300, recorded 2026-12-21) drew "3/8 done … 1 review · 1 blocked ·
// 3 ready", g01 "2/4 merged · 1 review · 1 ready" and g02 "2/4 … 1 blocked
// · 2 ready" with 1/4 merged. The stacked bars keep those counts; since uxP1
// the columns' totals and the cells do, and only the plan has a bar.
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
	if inForce(t, "uxP1") {
		tb := awaitTable(t, s, "P1's counts", [planColN]int{colMerged: 3, colReview: 1, colBlocked: 1, colReady: 3})
		_, done, total, _, ok := planCount(s)
		if !ok || done != 3 || total != 8 {
			t.Errorf("the plan's count is %d of %d, want 3 of 8:\n%s", done, total, s.Text())
		}
		for _, c := range []struct {
			g      string
			merged int
			nums   map[planCol][]int
		}{
			{"g01", 2, map[planCol][]int{colReview: {3}, colReady: {4}}},
			{"g02", 1, map[planCol][]int{colBlocked: {2}, colReady: {3, 4}}},
		} {
			merged, of, cells, err := tb.groupCells(s, c.g)
			if err != nil {
				t.Fatalf("%v\n%s", err, s.Text())
			}
			if merged != c.merged || of != 4 {
				t.Errorf("%s says %d/%d, want %d/4", c.g, merged, of, c.merged)
			}
			for col := colMerge; col < planColN; col++ {
				if !slices.Equal(cells[col].Nums, c.nums[col]) || cells[col].More != 0 {
					t.Errorf("%s has %+v under %s, want %v", c.g, cells[col], col, c.nums[col])
				}
			}
			if _, y, _ := groupRow(s, c.g); strings.ContainsAny(s.Line(y), "█▓▒░▰") {
				t.Errorf("%s's row still has a bar: %q", c.g, s.Line(y))
			}
		}
		if y := planCountRow(s); !strings.ContainsAny(s.Line(y), "█▓▒░▰") {
			t.Errorf("the plan's own bar is gone: %q", s.Line(y))
		}
		return
	}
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
