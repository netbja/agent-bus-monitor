package busmon

import (
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"
)

// uxP1, the Plan's groups against the states (the redesign's build plan §5.1):
// one row per group, the tasks' numbers under their state.

// TestUxP1EachTaskInOneColumn: over generated plans, the columns' totals are the
// tasks in each state, and each task's number is in one cell of its group, its
// state's, whatever put it there. A merged task has no number: its group's 8/12
// counts it. Under 120 columns a cell is its count alone.
func TestUxP1EachTaskInOneColumn(t *testing.T) {
	req := forPR(t, "uxP1")
	for _, seed := range []int64{1, 2, 3, 4, 5} {
		t.Run(fmt.Sprintf("seed%d", seed), func(t *testing.T) {
			w := NewWorld(t, req)
			tasks, groups := genPlan(t, w, seed)
			s := openPlan(t, w, refCols, refRows)
			for _, cols := range []int{refCols, 160, 120, 110} {
				if cols != refCols {
					resize(t, s, cols, refRows)
				}
				tb := awaitTable(t, s, fmt.Sprintf("%d columns", cols), totalsOf(tasks))
				for _, g := range groups {
					want := map[planCol][]int{}
					n := 0
					for _, x := range tasks {
						if x.Group == g {
							n++
							want[x.Col] = append(want[x.Col], x.Step)
						}
					}
					merged, total, cells, err := tb.groupCells(s, g)
					if err != nil {
						t.Errorf("%d columns: %v", cols, err)
						continue
					}
					if merged != len(want[colMerged]) || total != n {
						t.Errorf("%d columns: %s says %d/%d, want %d/%d", cols, g, merged, total, len(want[colMerged]), n)
					}
					for c := colMerge; c < planColN; c++ {
						cell := cells[c]
						if cols < 120 {
							if n := len(want[c]); n == 0 && cell.N() != 0 || n > 0 && !slices.Equal(cell.Nums, []int{n}) {
								t.Errorf("%d columns: %s has %+v under %s, want the count %d alone", cols, g, cell, c, n)
							}
							continue
						}
						if cell.N() != len(want[c]) || !slices.Equal(cell.Nums, want[c][:min(len(cell.Nums), len(want[c]))]) {
							t.Errorf("%d columns: %s has %v and +%d under %s, want %v", cols, g, cell.Nums, cell.More, c, want[c])
						}
					}
				}
			}
			if t.Failed() {
				t.Log(s.Text())
			}
		})
	}
}

// TestUxP1AmberWaitsForYou: the numbers that wait for the person are amber, a
// merge-ready task's under merge among them, and no other number is.
func TestUxP1AmberWaitsForYou(t *testing.T) {
	w := NewWorld(t, forPR(t, "uxP1"))
	tasks, groups := genPlan(t, w, 6)
	s := openPlan(t, w, refCols, refRows)
	tb := awaitTable(t, s, "the plan", totalsOf(tasks))
	for _, g := range groups {
		_, _, cells, err := tb.groupCells(s, g)
		if err != nil {
			t.Fatal(err)
		}
		_, y, _ := groupRow(s, g)
		for c, cell := range cells {
			for i, n := range cell.Nums {
				at := slices.IndexFunc(tasks, func(x genTask) bool { return x.Group == g && x.Step == n })
				if at < 0 {
					t.Errorf("%s has no task %d", g, n)
					continue
				}
				if hue := Hue(s.Fg(cell.X[i], y)); (hue == "amber") != tasks[at].Amber {
					t.Errorf("%s's %d under %s is %s; it waits for the person: %v", g, n, planCol(c), hue, tasks[at].Amber)
				}
			}
		}
	}
}

// TestUxP1NarrowCellCountsTheRest: three states of fourteen tasks do not fit in
// 120 columns: a cell too narrow has the first numbers, then how many more.
func TestUxP1NarrowCellCountsTheRest(t *testing.T) {
	w := NewWorld(t, forPR(t, "uxP1"))
	p, ids := planJSON(1, 42)
	w.Plan(p, ids...)
	want := [planColN]int{colWorking: 14, colBlocked: 14, colReady: 14}
	for i, id := range ids {
		switch i % 3 {
		case 0:
			w.Accepted(id, ownerN(i))
		case 1:
			w.BlockedReq(id, ownerN(i), "base red")
		}
	}
	s := openPlan(t, w, 120, refRows)
	tb := awaitTable(t, s, "42 tasks", want)
	merged, total, cells, err := tb.groupCells(s, "g01")
	if err != nil {
		t.Fatalf("%v\n%s", err, s.Text())
	}
	if merged != 0 || total != 42 {
		t.Errorf("g01 says %d/%d, want 0/42", merged, total)
	}
	cut := false
	for i, c := range []planCol{colWorking, colBlocked, colReady} {
		cell := cells[c]
		cut = cut || cell.More > 0
		if cell.N() != 14 || len(cell.Nums) == 0 {
			t.Errorf("under %s: %v and +%d, want some of its 14 and the rest counted", c, cell.Nums, cell.More)
		}
		for k, n := range cell.Nums {
			if n != 3*k+i+1 {
				t.Errorf("under %s: %v, want its first numbers, %d then every third", c, cell.Nums, i+1)
				break
			}
		}
	}
	if !cut {
		t.Errorf("no cell is cut, and 42 numbers do not fit in 120 columns:\n%s", s.Text())
	}
}

// TestUxP1BesideTheChat: with the chat beside the page, at 151 columns and at
// 236, the eight columns are still there, with their totals.
func TestUxP1BesideTheChat(t *testing.T) {
	req := forPR(t, "uxP1")
	for _, cols := range []int{151, refCols} {
		t.Run(fmt.Sprint(cols), func(t *testing.T) {
			w := NewWorld(t, req)
			tasks, _ := genPlan(t, w, 7)
			s := openPlan(t, w, cols, refRows)
			s.Press("c")
			s.Until(5*time.Second, "the chat is beside the page", func() bool { return chatLeft(s) > 0 })
			tb := awaitTable(t, s, "with the chat", totalsOf(tasks))
			if last := tb.X[colWaits]; last >= chatLeft(s) {
				t.Errorf("waits is at %d, under the chat, which starts at %d", last, chatLeft(s))
			}
		})
	}
}

// TestUxP1CompactUnder100: under 100 columns the Plan keeps its compact form, a
// group's counts in words.
func TestUxP1CompactUnder100(t *testing.T) {
	w := NewWorld(t, forPR(t, "uxP1"))
	p, ids := planJSON(2, 3)
	w.Plan(p, ids...)
	w.InReview("g01-t1", "coder")
	s := openPlan(t, w, 90, 40)
	s.Until(10*time.Second, "g01's counts in words", func() bool {
		_, y, ok := groupRow(s, "g01")
		return ok && strings.Contains(s.Line(y), "0/3 merged") && strings.Contains(s.Line(y), "1 review")
	})
	if _, ok := readTable(s); ok {
		t.Errorf("the eight columns are drawn on 90 columns:\n%s", s.Text())
	}
}

// TestUxP1TheCountsWord: the plan's count says "merged" when every done task
// was merged, else "done"; it is the plan's own, and what only the Board has
// done is said beside it.
func TestUxP1TheCountsWord(t *testing.T) {
	req := forPR(t, "uxP1")
	const mine = `{"plan":"acceptance","goal":"g","groups":[{"id":"g01","title":"g01"}],"tasks":[` +
		`{"id":"g01-t1","title":"task g01-t1","owner":"coder","group":"g01"},` +
		`{"id":"g01-t2","title":"task g01-t2","owner":"person","group":"g01"},` +
		`{"id":"g01-t3","title":"task g01-t3","owner":"coder","group":"g01"}]}`
	merge := func(t *testing.T, w *World, id string, pr int) {
		w.InReview(id, "coder")
		w.PatchRequest(id, map[string]any{"$state": "done", "closed_on_merge": map[string]any{
			"head": strings.Repeat("a", 40), "base": "dev", "via": "delivery", "pr": pr, "from": "review"}})
		if err := w.Bus.PlanLink(bgCtx(), id, pr); err != nil {
			t.Fatal(err)
		}
		if err := w.Bus.PlanDone(bgCtx(), id); err != nil {
			t.Fatal(err)
		}
	}
	for _, c := range []struct {
		name  string
		seed  func(t *testing.T, w *World)
		done  int
		word  string
		board bool // one is done on the Board only
	}{
		{"every done one merged", func(t *testing.T, w *World) { merge(t, w, "g01-t1", 101) }, 1, "merged", false},
		{"one done with no merge", func(t *testing.T, w *World) {
			merge(t, w, "g01-t1", 101)
			if err := w.Bus.PlanDone(bgCtx(), "g01-t2"); err != nil {
				t.Fatal(err)
			}
		}, 2, "done", false},
		{"one done on the Board only", func(t *testing.T, w *World) {
			merge(t, w, "g01-t1", 101)
			w.InReview("g01-t3", "coder")
			w.PatchRequest("g01-t3", map[string]any{"$state": "done"})
		}, 1, "merged", true},
	} {
		t.Run(c.name, func(t *testing.T) {
			w := NewWorld(t, req)
			w.Plan(mine, "g01-t1", "g01-t2", "g01-t3")
			c.seed(t, w)
			s := openPlan(t, w, refCols, refRows)
			s.Until(10*time.Second, fmt.Sprintf("acceptance   %d of 3 %s", c.done, c.word), func() bool {
				name, done, total, word, ok := planCount(s)
				return ok && name == "acceptance" && done == c.done && total == 3 && word == c.word
			})
			if got := strings.Contains(s.Text(), "1 done on the Board, not in the plan"); got != c.board {
				t.Errorf("the Plan says that one is done on the Board only: %v, want %v\n%s", got, c.board, s.Text())
			}
		})
	}
}

// TestUxP1TopLines: over the columns, the Board's own diagnosis, then what waits
// for the person in words; with nothing for them, no such line.
func TestUxP1TopLines(t *testing.T) {
	req := forPR(t, "uxP1")
	you := func(s *Screen) string {
		for y := 2; y < s.rows; y++ {
			if l := strings.TrimLeft(s.Line(y), "│ "); strings.HasPrefix(l, "You:") {
				return l
			}
		}
		return ""
	}
	diagnosis := func(s *Screen) string { // its cause and its task, before any age
		for y := 2; y < s.rows; y++ {
			l := s.Line(y)
			for _, d := range []string{"Blocked · g01-t3: base red", "Waits on you · "} {
				if strings.Contains(l, d) {
					return d
				}
			}
		}
		return ""
	}
	t.Run("a merge and an answer", func(t *testing.T) {
		w := NewWorld(t, req)
		w.Set("waiting.popup_after", `"0"`)
		p, ids := planJSON(1, 4)
		w.Plan(p, ids...)
		w.InReview("g01-t1", "coder")
		w.MergeQueue(mergeItem(101, "g01-t1", "coder/g01-t1", true, "g01-t1"))
		w.Accepted("g01-t2", "coder2")
		d := askDef("coder2", "g01-t2", "Which way now?")
		d.Task = "g01-t2"
		w.Ask(d)
		s := openPlan(t, w, refCols, refRows)
		s.Until(10*time.Second, "You: a merge and an answer", func() bool {
			l := you(s)
			return strings.Contains(l, "merge") && strings.Contains(l, "answer")
		})
		_, y, _ := s.Find("You:")
		tb, ok := readTable(s)
		if !ok || y >= tb.Y {
			t.Errorf("what waits for the person is on row %d, want it over the columns, row %d", y, tb.Y)
		}
	})
	t.Run("nothing for the person", func(t *testing.T) {
		w := NewWorld(t, req)
		p, ids := planJSON(1, 4)
		w.Plan(p, ids...)
		w.BlockedReq("g01-t3", "coder", "base red")
		s := w.Launch(refCols, refRows)
		const want = "Blocked · g01-t3: base red"
		s.Until(10*time.Second, "the Board's diagnosis", func() bool { return diagnosis(s) == want })
		s.Press("2")
		s.Until(10*time.Second, "the same diagnosis on the Plan, over the columns", func() bool {
			_, y, ok := s.Find(want)
			tb, drawn := readTable(s)
			return ok && drawn && y < tb.Y
		})
		if l := you(s); l != "" {
			t.Errorf("nothing waits for the person and the Plan says %q", l)
		}
	})
}

// TestUxP1ClickOnANumber: a click on a number of a folded group opens the group
// and selects that task, not its neighbour in the cell.
func TestUxP1ClickOnANumber(t *testing.T) {
	w := NewWorld(t, forPR(t, "uxP1"))
	p, ids := planJSON(3, 4)
	w.Plan(p, ids...)
	w.Accepted("g02-t2", "coder")
	s := openPlan(t, w, refCols, refRows)
	awaitTable(t, s, "the plan", [planColN]int{colWorking: 1, colReady: 11})
	mark := w.LastCmdID()
	for _, c := range []struct {
		g   string
		col planCol
		i   int // the number's place in the cell
		id  string
	}{
		{"g02", colWorking, 0, "g02-t2"},
		{"g03", colReady, 2, "g03-t3"},
		{"g03", colReady, 0, "g03-t1"}, // open already
	} {
		tb, ok := readTable(s)
		if !ok {
			t.Fatalf("no columns:\n%s", s.Text())
		}
		_, _, cells, err := tb.groupCells(s, c.g)
		if err != nil || len(cells[c.col].X) <= c.i {
			t.Fatalf("%s under %s: %+v %v\n%s", c.g, c.col, cells[c.col], err, s.Text())
		}
		_, y, _ := groupRow(s, c.g)
		s.Click(cells[c.col].X[c.i], y)
		s.Until(5*time.Second, "a click on "+c.id+"'s number opens "+c.g+" and selects it", func() bool { return selectedTask(t, s) == c.id })
	}
	nothingSent(t, w, s, mark, "after the clicks on the numbers")
}
