package busmon

import (
	"fmt"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"
)

// uxP2, unfolding the Plan (the redesign's build plan §5.2): several groups open,
// F for all of them, W for the same tasks by what each waits for.

// TestUxP2OpensOnTheFirstOpenTask: the tab opens with one group unfolded, the
// first that has an open task; what is merged stays hidden until d.
func TestUxP2OpensOnTheFirstOpenTask(t *testing.T) {
	w := NewWorld(t, forPR(t, "uxP2"))
	p, ids := planJSON(3, 2)
	w.Plan(p, ids...)
	for _, id := range []string{"g01-t1", "g01-t2", "g02-t1"} {
		if err := w.Bus.PlanDone(bgCtx(), id); err != nil {
			t.Fatal(err)
		}
	}
	s := openPlan(t, w, refCols, refRows)
	planOnScreen(t, s, "at the start", "g02")
	if ls := planLines(t, s); len(ls) != 1 || len(ls["g02-t2"]) != 1 {
		t.Errorf("the tasks drawn are %v, want g02-t2 alone: the others of g02 are merged", ls)
	}
	s.Press("d")
	s.Until(5*time.Second, "d shows g02's merged task", func() bool { return len(planLines(t, s)["g02-t1"]) == 1 })
}

// TestUxP2SeveralGroupsOpen: Enter and a click each open a folded group's row
// and close an open one, the other groups staying as they are, on another tab
// and back too.
func TestUxP2SeveralGroupsOpen(t *testing.T) {
	w := NewWorld(t, forPR(t, "uxP2"))
	p, ids := planJSON(3, 3)
	w.Plan(p, ids...)
	s := openPlan(t, w, refCols, refRows)
	planOnScreen(t, s, "at the start", "g01")
	clickGroup(t, s, "g03")
	planOnScreen(t, s, "a click on g03", "g01", "g03")
	clickGroup(t, s, "g02")
	planOnScreen(t, s, "a click on g02", "g01", "g02", "g03")
	clickGroup(t, s, "g03")
	planOnScreen(t, s, "a second click on g03", "g01", "g02")
	s.Press("1")
	s.Settle(300*time.Millisecond, 3*time.Second)
	s.Press("2")
	planOnScreen(t, s, "the Board and back", "g01", "g02")

	s.ClickText("task g01-t1")
	s.Until(3*time.Second, "g01-t1 is selected", func() bool { return selectedTask(t, s) == "g01-t1" })
	s.Press(KeyUp) // its group's row
	s.Press(KeyEnter)
	planOnScreen(t, s, "Enter on g01's row", "g02")
	s.Press(KeyEnter)
	planOnScreen(t, s, "Enter again", "g01", "g02")
	mark := w.LastCmdID()
	for range 12 {
		s.Press(KeyEnter)
	}
	planOnScreen(t, s, "Enter twelve times", "g01", "g02")
	nothingSent(t, w, s, mark, "Enter twelve times on a group's row")
}

// TestUxP2FOpensAndClosesAll: F opens every group when one at least is closed,
// and closes them all when all are open; twice from all closed gives back the
// same page.
func TestUxP2FOpensAndClosesAll(t *testing.T) {
	w := NewWorld(t, forPR(t, "uxP2"))
	p, ids := planJSON(3, 3)
	w.Plan(p, ids...)
	s := openPlan(t, w, refCols, refRows)
	planOnScreen(t, s, "at the start", "g01")
	s.Press("F")
	planOnScreen(t, s, "F with one open of three", "g01", "g02", "g03")
	s.Press("F")
	planOnScreen(t, s, "F with all open")
	s.Settle(300*time.Millisecond, 3*time.Second)
	closed := planPage(t, s)
	s.Press("F")
	planOnScreen(t, s, "F with all closed", "g01", "g02", "g03")
	s.Press("F")
	planOnScreen(t, s, "F again")
	if !s.WaitFor(3*time.Second, func(string) bool { return planPage(t, s) == closed }) {
		t.Errorf("F twice from every group closed does not give back the page.\nbefore:\n%s\nafter:\n%s", closed, planPage(t, s))
	}
	clickGroup(t, s, "g01")
	planOnScreen(t, s, "one open by hand", "g01") // it moves g02's row: only then is there one to click
	clickGroup(t, s, "g02")
	planOnScreen(t, s, "two open by hand", "g01", "g02")
	s.Press("F")
	planOnScreen(t, s, "F with two open of three", "g01", "g02", "g03")
}

// TestUxP2TheSelectionStays: F opens the groups over the selected task, and the
// task stays selected, on its screen row: the list can scroll.
func TestUxP2TheSelectionStays(t *testing.T) {
	w := NewWorld(t, forPR(t, "uxP2"))
	p, ids := planJSON(12, 4)
	w.Plan(p, ids...)
	s := openPlan(t, w, 120, 40)
	planOnScreen(t, s, "at the start", "g01")
	clickGroup(t, s, "g06")
	planOnScreen(t, s, "a click on g06", "g01", "g06")
	s.ClickText("task g06-t2")
	s.Until(3*time.Second, "g06-t2 is selected", func() bool { return selectedTask(t, s) == "g06-t2" })
	s.Settle(300*time.Millisecond, 3*time.Second)
	before := planLines(t, s)["g06-t2"][0].Y
	s.Press("F")
	s.Until(5*time.Second, "F opens g05, over g06", func() bool { return slices.Contains(unfolded(t, s), "g05") })
	s.Settle(300*time.Millisecond, 3*time.Second)
	if got := selectedTask(t, s); got != "g06-t2" {
		t.Fatalf("after F the task selected is %q, want g06-t2\n%s", got, s.Text())
	}
	if after := planLines(t, s)["g06-t2"][0].Y; after != before {
		t.Errorf("g06-t2 was on row %d, after F it is on row %d: it must keep its screen row\n%s", before, after, s.Text())
	}
}

// waitsHeads are W's headings, by the columns their tasks are in (the mock-up's
// 190-3c-plan-waits).
var waitsHeads = []struct {
	name string
	cols []planCol
}{
	{"Waits for you", []planCol{colForYou, colMerge}},
	{"Blocked", []planCol{colBlocked}},
	{"In progress", []planCol{colWorking}},
	{"In review", []planCol{colReview}},
	{"Can start now", []planCol{colReady}},
	{"Waits for another task", []planCol{colWaits}},
}

// TestUxP2WListsTheSameTasks: over generated plans, the groups unfolded and W
// both list every task that is not merged, once each; under W each is under what
// it waits for, counted; W again gives the groups back. By group, before W and
// after it, each task is under its own group's row.
func TestUxP2WListsTheSameTasks(t *testing.T) {
	req := forPR(t, "uxP2")
	for _, seed := range []int64{1, 2, 3} {
		t.Run(fmt.Sprintf("seed%d", seed), func(t *testing.T) {
			w := NewWorld(t, req)
			tasks, groups := genPlan(t, w, seed)
			s := openPlan(t, w, refCols, 90)
			awaitTable(t, s, "the plan", totalsOf(tasks))
			once := func(what string) {
				t.Helper()
				ls := planLines(t, s)
				for _, x := range tasks {
					want := 1
					if x.Col == colMerged {
						want = 0
					}
					if n := len(ls[x.ID]); n != want {
						t.Errorf("%s: %s, in %s, has %d lines, want %d", what, x.ID, x.Col, n, want)
					}
				}
			}
			var withOpen []string
			for _, g := range groups {
				if slices.ContainsFunc(tasks, func(x genTask) bool { return x.Group == g && x.Col != colMerged }) {
					withOpen = append(withOpen, g)
				}
			}
			ownGroup := func(what string) {
				t.Helper()
				once(what)
				ls := planLines(t, s)
				for _, x := range tasks {
					if len(ls[x.ID]) != 1 {
						continue
					}
					under, at := "", -1 // the nearest group's row over it
					for _, g := range groups {
						if _, y, ok := groupRow(s, g); ok && y < ls[x.ID][0].Y && y > at {
							under, at = g, y
						}
					}
					if under != x.Group {
						t.Errorf("%s: %s is under %q, want %s", what, x.ID, under, x.Group)
					}
				}
			}
			s.Press("F")
			planOnScreen(t, s, "F", withOpen...)
			ownGroup("by group")

			s.Press("W")
			s.Until(5*time.Second, "W lists by what each waits for", func() bool { _, _, ok := s.Find("Waits for another task"); return ok })
			s.Settle(300*time.Millisecond, 3*time.Second)
			once("W")
			ls := planLines(t, s)
			rowOf := map[string]int{} // the heading's row
			for y := range s.rows {
				l := strings.TrimLeft(s.Line(y), "│ ▶▼▸▾")
				for _, h := range waitsHeads {
					n := 0
					for _, x := range tasks {
						if slices.Contains(h.cols, x.Col) {
							n++
						}
					}
					if rest, ok := strings.CutPrefix(l, h.name+" "); ok && strings.HasPrefix(strings.TrimLeft(rest, " "), fmt.Sprint(n)) {
						rowOf[h.name] = y
					}
				}
			}
			for _, h := range waitsHeads {
				if _, ok := rowOf[h.name]; !ok {
					t.Errorf("no heading %q with its count", h.name)
				}
			}
			for _, x := range tasks {
				if x.Col == colMerged || len(ls[x.ID]) != 1 {
					continue
				}
				under, at := "", -1 // the nearest heading over it
				for name, y := range rowOf {
					if y < ls[x.ID][0].Y && y > at {
						under, at = name, y
					}
				}
				if i := slices.IndexFunc(waitsHeads, func(h struct {
					name string
					cols []planCol
				}) bool {
					return h.name == under
				}); i < 0 || !slices.Contains(waitsHeads[i].cols, x.Col) {
					t.Errorf("W has %s, in %s, under %q", x.ID, x.Col, under)
				}
			}
			s.Press("W")
			// W's own list shows a task of each group too: the groups' rows tell the redraw.
			s.Until(5*time.Second, "W again gives the groups' rows back", func() bool {
				return !slices.ContainsFunc(groups, func(g string) bool { _, _, ok := groupRow(s, g); return !ok })
			})
			planOnScreen(t, s, "W again", withOpen...)
			ownGroup("W again")
			if t.Failed() {
				t.Log(s.Text())
			}
		})
	}
}

// An age as busmon draws it: 12m, 3h, 3h05.
var (
	anAge      = regexp.MustCompile(` \d+(s|m|h\d*|d\d*)( |$)`)
	threeHours = regexp.MustCompile(` 3h\d*( |$)`)
)

// TestUxP2ALineSaysItsState: an unfolded task's line has its number, its owner,
// its state in words and, once it is taken, its age; a waiting one names the task
// it is after.
func TestUxP2ALineSaysItsState(t *testing.T) {
	w := NewWorld(t, forPR(t, "uxP2"))
	tasks, _ := genPlan(t, w, 4)
	s := openPlan(t, w, refCols, 90)
	awaitTable(t, s, "the plan", totalsOf(tasks))
	s.Press("F")
	s.Settle(500*time.Millisecond, 5*time.Second)
	words := map[planCol][]string{colReview: {"review"}, colWorking: {"in progress"}, colForYou: {"waits for you"}, colMerge: {"waits for you", "merge"},
		colBlocked: {"blocked"}, colReady: {"can start"}}
	ls := planLines(t, s)
	for _, x := range tasks {
		if x.Col == colMerged {
			continue
		}
		if len(ls[x.ID]) != 1 {
			t.Errorf("%s has %d lines, want one", x.ID, len(ls[x.ID]))
			continue
		}
		l := ls[x.ID][0]
		if head, _, _ := strings.Cut(s.Line(l.Y), "task "+x.ID); !slices.Contains(strings.Fields(head), fmt.Sprint(x.Step)) {
			t.Errorf("%s's line does not start with its number %d: %q", x.ID, x.Step, s.Line(l.Y))
		}
		want := words[x.Col]
		if x.Col == colWaits {
			want = []string{"after task " + x.After}
		}
		if f := strings.Fields(l.Text); len(f) < 3 || f[2] != x.Owner { // "task gNN-tM", then who
			t.Errorf("%s's line does not name its owner %s after its title: %q", x.ID, x.Owner, l.Text)
		}
		if x.Col == colWorking && !threeHours.MatchString(l.Text) {
			t.Errorf("%s was taken 3 h ago: its line does not say so: %q", x.ID, l.Text)
		}
		aged := x.Col == colMerge || x.Col == colReview || x.Col == colBlocked || x.Col == colForYou && x.Owner != "you"
		if aged && !anAge.MatchString(l.Text) {
			t.Errorf("%s, in %s, has no age: %q", x.ID, x.Col, l.Text)
		}
		for _, word := range want {
			if !strings.Contains(l.Text, word) {
				t.Errorf("%s, in %s: its line lacks %q: %q", x.ID, x.Col, word, l.Text)
			}
		}
	}
	if t.Failed() {
		t.Log(s.Text())
	}
}

// TestUxP2WKeepsTheSelection: W, and W again, keep the task selected.
func TestUxP2WKeepsTheSelection(t *testing.T) {
	w := NewWorld(t, forPR(t, "uxP2"))
	p, ids := planJSON(3, 3)
	w.Plan(p, ids...)
	w.Accepted("g01-t2", "coder")
	s := openPlan(t, w, refCols, refRows)
	planOnScreen(t, s, "at the start", "g01")
	s.ClickText("task g01-t2")
	s.Until(3*time.Second, "g01-t2 is selected", func() bool { return selectedTask(t, s) == "g01-t2" })
	mark := w.LastCmdID()
	s.Press("W")
	s.Until(5*time.Second, "W lists by what each waits for, g01-t2 still selected", func() bool {
		_, _, ok := s.Find("Can start now")
		return ok && selectedTask(t, s) == "g01-t2"
	})
	s.Press("W")
	s.Until(5*time.Second, "the groups again, g01-t2 still selected", func() bool {
		_, _, ok := groupRow(s, "g01")
		return ok && selectedTask(t, s) == "g01-t2" && slices.Equal(unfolded(t, s), []string{"g01"})
	})
	nothingSent(t, w, s, mark, "after W twice")
}
