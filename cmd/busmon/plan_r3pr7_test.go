package main

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"

	"github.com/netbja/agent-bus-monitor/plan"
)

// board-plan-chat-r3 PR 7 (§1.5): the Plan's stacked bars, the open groups,
// the opened row held on its screen row, a click that opens.

// twelve is a plan of 12 groups g01…g12 of 4 tasks (gNN-tM), more rows than
// a 30-line screen shows.
func twelve() planState {
	var gs []plan.Group
	var ts []plan.Task
	for g := 1; g <= 12; g++ {
		id := fmt.Sprintf("g%02d", g)
		gs = append(gs, plan.Group{ID: id, Title: "group " + id})
		for i := 1; i <= 4; i++ {
			ts = append(ts, pmTask(fmt.Sprintf("%s-t%d", id, i), id))
		}
	}
	return pmPlan(gs, ts)
}

func twelveShell(t *testing.T) Model {
	t.Helper()
	return keys(t, planShellOf(t, twelve(), 130, 27), '2')
}

// screenRowOf is the screen row of the list's item key, drawn; -1 when it is
// not in the viewport.
func screenRowOf(m Model, key string) int {
	m.grid()
	l := &m.lists.plan
	_, y, _, h := l.inner()
	i := l.index(key)
	if i < l.top || i >= l.top+h {
		return -1
	}
	return y + i - l.top
}

// clickPlanRow clicks the list's item key.
func clickPlanRow(t *testing.T, m Model, key string) Model {
	t.Helper()
	y := screenRowOf(m, key)
	if y < 0 {
		t.Fatalf("%s is not on screen:\n%s", key, m.grid().plain())
	}
	x, _, _, _ := m.lists.plan.inner()
	return clickAt(t, m, x+4, y)
}

// openGroups are the groups drawn open, by the tasks in the list.
func openGroups(m Model) []string {
	var out []string
	for _, it := range m.lists.plan.items {
		if id, ok := strings.CutPrefix(it.Key, planTabTask); ok {
			if g := m.snap.planState.rows[slices.IndexFunc(m.snap.planState.rows, func(r plan.Row) bool { return r.Task.ID == id })].Task.Group; !slices.Contains(out, g) {
				out = append(out, g)
			}
		}
	}
	return out
}

// everyGroup is m with every group open.
func everyGroup(t *testing.T, m Model) Model {
	t.Helper()
	if m.planAllOpen() {
		return m
	}
	return keys(t, m, 'F')
}

func wantOpen(t *testing.T, m Model, what string, gs ...string) {
	t.Helper()
	if got := openGroups(m); !slices.Equal(got, gs) {
		t.Fatalf("%s: open %v, want %v", what, got, gs)
	}
}

// A click on a group's row opens it, or folds it when it is open, the row
// selected; the others stay as they are.
func TestPlanClickOpensAGroup(t *testing.T) {
	pinLocal(t)
	m := keys(t, planShellOf(t, twelve(), 130, 40), '2')
	wantOpen(t, m, "at start", "g01")
	for _, c := range []struct {
		g    string
		open []string
	}{{"g03", []string{"g01", "g03"}}, {"g02", []string{"g01", "g02", "g03"}}, {"g03", []string{"g01", "g02"}}, {"g01", []string{"g02"}}} {
		m = clickPlanRow(t, m, planTabGroup+c.g)
		wantOpen(t, m, "a click on "+c.g, c.open...)
		if sel := m.lists.plan.Selected(); sel != planTabGroup+c.g {
			t.Fatalf("a click on %s selected %q", c.g, sel)
		}
	}
	if m = keys(t, m, 'j', 'j'); m.lists.plan.Selected() != planTabTask+"g02-t1" {
		t.Fatalf("j twice from g01's row, folded: %q", m.lists.plan.Selected())
	}
}

// The opened row stays on its screen row, whatever opens it, unless its first task would be off screen: then it moves
// up by the least that draws that task, on the list's last line (r3 plan
// §1.5, amended). It stays there after the next poll.
func TestPlanOpenedRowStaysOrMovesByTheLeast(t *testing.T) {
	pinLocal(t)
	endOf := func(t *testing.T, w, h int) Model { // g12, the list's last row, scrolled into view, g01 open above
		m := keys(t, planShellOf(t, twelve(), w, h), '2')
		m = keys(t, m, kEnd)
		if m.lists.plan.top == 0 || m.lists.plan.Selected() != planTabGroup+"g12" {
			t.Fatalf("fixture: top %d, selected %q", m.lists.plan.top, m.lists.plan.Selected())
		}
		wantOpen(t, m, "fixture", "g01")
		return m
	}
	end := func(t *testing.T) Model { return endOf(t, 130, 27) }
	narrow := func(t *testing.T) Model { return endOf(t, 100, 26) }
	click := func(g string) func(t *testing.T, m Model) Model {
		return func(t *testing.T, m Model) Model { return clickPlanRow(t, m, planTabGroup+g) }
	}
	enter := func(t *testing.T, m Model) Model { return keys(t, m, kEnter) }
	for _, c := range []struct {
		name, group string
		from        func(t *testing.T) Model
		open        func(t *testing.T, m Model) Model
		sel         string
		up          int
	}{
		{"a click, the list scrolled", "g09", end, click("g09"), planTabGroup + "g09", 0},
		{"a click high in a short list", "g08", func(t *testing.T) Model { return endOf(t, 130, 21) }, click("g08"), planTabGroup + "g08", 0},
		{"a click two rows above the last", "g10", end, click("g10"), planTabGroup + "g10", 0},
		{"a click on the row before the last", "g11", end, click("g11"), planTabGroup + "g11", 0},
		{"a click on the last row", "g12", end, click("g12"), planTabGroup + "g12", 1},
		{"enter on the last row", "g12", end, enter, planTabGroup + "g12", 1},
		{"narrow, a click on the row before the last", "g11", narrow, click("g11"), planTabGroup + "g11", 0},
		{"narrow, a click on the last row", "g12", narrow, click("g12"), planTabGroup + "g12", 1},
		{"narrow, enter on the last row", "g12", narrow, enter, planTabGroup + "g12", 1},
	} {
		t.Run(c.name, func(t *testing.T) {
			m := c.from(t)
			before := screenRowOf(m, planTabGroup+c.group)
			if before < 0 {
				t.Fatalf("fixture: %s is not on screen", c.group)
			}
			m = c.open(t, m)
			wantOpen(t, m, c.name, "g01", c.group)
			for _, when := range []string{"once open", "after a poll"} {
				if got := screenRowOf(m, planTabGroup+c.group); got != before-c.up {
					t.Fatalf("%s: %s on screen row %d, was %d, want %d up\n%s", when, c.group, got, before, c.up, m.grid().plain())
				}
				_, y, _, h := m.lists.plan.inner()
				if got := screenRowOf(m, planTabTask+c.group+"-t1"); got < 0 || c.up > 0 && got != y+h-1 {
					t.Fatalf("%s: %s's first task on screen row %d, the list's last is %d\n%s", when, c.group, got, y+h-1, m.grid().plain())
				}
				if m.lists.plan.Selected() != c.sel {
					t.Fatalf("%s: selected %q, want %q", when, m.lists.plan.Selected(), c.sel)
				}
				m = step(t, m, pollMsg{snap: m.snap, at: m.now})
			}
		})
	}
}

// A list too short for the group's row, the column header and the first task
// keeps the group's row; one just tall enough shows both.
func TestPlanOpenedRowInAShortList(t *testing.T) {
	pinLocal(t)
	for name, open := range map[string]func(t *testing.T, m Model) Model{
		"click": func(t *testing.T, m Model) Model { return clickPlanRow(t, m, planTabGroup+"g12") },
		"enter": func(t *testing.T, m Model) Model { return keys(t, m, kEnter) },
	} {
		seen := map[int]bool{}
		for h := 30; h > 8; h-- {
			m := keys(t, planShellOf(t, twelve(), 130, h), '2', kEnd)
			m.grid()
			rows := m.lists.plan.rows()
			if rows < 1 || rows > 3 || screenRowOf(m, planTabGroup+"g12") < 0 {
				continue
			}
			seen[rows] = true
			m = open(t, m)
			if screenRowOf(m, planTabGroup+"g12") < 0 {
				t.Errorf("%s, %d rows: the opened row left the screen\n%s", name, rows, m.grid().plain())
			}
			if rows == 3 && screenRowOf(m, planTabTask+"g12-t1") < 0 {
				t.Errorf("%s, 3 rows: the first task is off screen\n%s", name, m.grid().plain())
			}
		}
		if !seen[2] || !seen[3] {
			t.Fatalf("fixture: %s saw lists of %v rows, want 2 and 3", name, seen)
		}
	}
}

// Enter on a group's row the wheel took off the top: opened, the row and its
// first task are on screen.
func TestPlanEnterOnARowScrolledAway(t *testing.T) {
	pinLocal(t)
	m := planSelectByKeys(t, keys(t, planShellOf(t, twelve(), 130, 21), '2'), "g01-t4")
	m = keys(t, m, 'j') // g02's row
	for range 20 {
		m = wheelAt(t, m, m.lists.plan.rect.X+4, m.lists.plan.rect.Y+4, false)
	}
	if m.lists.plan.Selected() != planTabGroup+"g02" || screenRowOf(m, planTabGroup+"g02") >= 0 {
		t.Fatalf("fixture: %q selected, on row %d", m.lists.plan.Selected(), screenRowOf(m, planTabGroup+"g02"))
	}
	m = keys(t, m, kEnter)
	wantOpen(t, m, "enter", "g01", "g02")
	if screenRowOf(m, planTabGroup+"g02") < 0 || screenRowOf(m, planTabTask+"g02-t1") < 0 {
		t.Fatalf("g02 or its first task is off screen:\n%s", m.grid().plain())
	}
}

// Held, never hidden: a shorter screen keeps the opened row in view, and the
// next move shows its selection.
func TestPlanHeldRowStaysInView(t *testing.T) {
	pinLocal(t)
	m := keys(t, twelveShell(t), kEnd, kEnter)
	small := step(t, m, tea.WindowSizeMsg{Width: 130, Height: 24})
	if screenRowOf(small, planTabGroup+"g12") < 0 {
		t.Fatalf("the opened row left the screen:\n%s", small.grid().plain())
	}
	if m = keys(t, m, 'j', 'j'); m.lists.plan.Selected() != planTabTask+"g12-t2" || screenRowOf(m, planTabTask+"g12-t2") < 0 {
		t.Fatalf("j after it: %q, on row %d", m.lists.plan.Selected(), screenRowOf(m, m.lists.plan.Selected()))
	}
}

// The wheel's scroll survives a poll with a task selected (the fill selected
// it again, which brought the list back to it).
func TestPlanWheelSurvivesAPoll(t *testing.T) {
	pinLocal(t)
	m := keys(t, planShellOf(t, twelve(), 130, 26), '2')
	r := m.lists.plan.rect
	for range 20 {
		m = wheelAt(t, m, r.X+4, r.Y+4, false)
	}
	m.grid()
	top := m.lists.plan.top
	if screenRowOf(m, planTabTask+"g01-t1") >= 0 {
		t.Fatal("fixture: the wheel did not scroll the selection away")
	}
	m = step(t, m, pollMsg{snap: m.snap, at: m.now})
	if m.grid(); m.lists.plan.top != top {
		t.Fatalf("top %d after a poll, was %d", m.lists.plan.top, top)
	}
}

// space opens no group, whatever the row selected.
func TestPlanSpaceOpensNothing(t *testing.T) {
	pinLocal(t)
	m := twelveShell(t)
	wantOpen(t, keys(t, m, ' '), "space on a task", "g01")
	m = keys(t, m, kEnd, ' ')
	wantOpen(t, m, "space on a folded group's row", "g01")
}
