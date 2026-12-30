package busmon

import (
	"encoding/json"
	"fmt"
	"math/rand"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"
	"unicode"

	"github.com/netbja/agent-bus-monitor/bus"
)

// The redesigned Plan (docs/superpowers/specs/2026-12-28-busmon-redesign-build-plan.md
// §5): what its tests read on the screen, and the plans they draw.

// planCol is one of the Plan's columns, in the drawn order.
type planCol int

const (
	colMerged planCol = iota
	colMerge
	colReview
	colWorking
	colForYou
	colBlocked
	colReady
	colWaits
	planColN
)

var planColNames = [planColN]string{"merged", "merge", "review", "working", "for you", "blocked", "ready", "waits"}

func (c planCol) String() string { return planColNames[c] }

// planTable is the columns' line as drawn: "merged 21  merge 1  review 2 …".
type planTable struct {
	Y      int
	X      [planColN]int // the first cell of each name
	Totals [planColN]int
}

// planCell is what a group's row has under one state.
type planCell struct {
	Nums []int // the tasks' numbers, in the drawn order
	X    []int // the first cell of each
	More int   // "+n"
}

// N is how many tasks the cell stands for.
func (c planCell) N() int { return len(c.Nums) + c.More }

var planTableRe = func() *regexp.Regexp {
	var parts []string
	for _, n := range planColNames {
		parts = append(parts, n+` +(\d+)`)
	}
	return regexp.MustCompile(strings.Join(parts, ` +`))
}()

// readTable reads the columns' line; ok false when it is not drawn.
func readTable(s *Screen) (tb planTable, ok bool) {
	for y := 2; y < s.rows; y++ {
		l := s.Line(y)
		m := planTableRe.FindStringSubmatchIndex(l)
		if m == nil {
			continue
		}
		tb.Y = y
		for c := range planColN {
			a, b := m[2*(c+1)], m[2*(c+1)+1]
			tb.Totals[c], _ = strconv.Atoi(l[a:b])
			tb.X[c] = cellCol(l, strings.LastIndex(l[:a], planColNames[c]))
		}
		return tb, true
	}
	return tb, false
}

var planMergedRe = regexp.MustCompile(`^(\d+)/(\d+)$`)

// groupCells reads group g's row under tb's columns: merged is its "8/12", the
// other cells its tasks' numbers or "·". A cell is under its column's name: it
// starts at the name's first cell and ends before the next name.
func (tb planTable) groupCells(s *Screen, g string) (merged, total int, cells [planColN]planCell, err error) {
	_, y, ok := groupRow(s, g)
	if !ok {
		return 0, 0, cells, fmt.Errorf("no row for %s", g)
	}
	r := []rune(s.Line(y))
	for c := range planColN {
		from, to := tb.X[c], len(r)
		if c+1 < planColN {
			to = min(to, tb.X[c+1])
		}
		if from >= to {
			return 0, 0, cells, fmt.Errorf("%s has nothing under %s: %q", g, c, string(r))
		}
		var words []string
		var at []int
		for x, gap := from, 0; x < to; {
			if r[x] == ' ' {
				gap++
				x++
				if c == planColN-1 && len(words) > 0 && gap > 2 {
					break // what is at the right of the last column
				}
				continue
			}
			gap = 0
			x0 := x
			for x < to && r[x] != ' ' {
				x++
			}
			words, at = append(words, string(r[x0:x])), append(at, x0)
		}
		if len(words) > 0 && at[0] != from {
			return 0, 0, cells, fmt.Errorf("%s has %q %d cells after the start of %s", g, words, at[0]-from, c)
		}
		if c == colMerged {
			if len(words) != 1 || !planMergedRe.MatchString(words[0]) {
				return 0, 0, cells, fmt.Errorf("%s has %q under merged, want its count, as 8/12", g, words)
			}
			m := planMergedRe.FindStringSubmatch(words[0])
			merged, _ = strconv.Atoi(m[1])
			total, _ = strconv.Atoi(m[2])
			continue
		}
		if len(words) == 0 {
			return 0, 0, cells, fmt.Errorf("%s has an empty cell under %s, want a number or ·: %q", g, c, string(r))
		}
		for i, w := range words {
			more := strings.HasPrefix(w, "+")
			n, e := strconv.Atoi(strings.TrimPrefix(w, "+"))
			switch {
			case w == "·" && len(words) == 1:
			case e != nil || more && i != len(words)-1:
				return 0, 0, cells, fmt.Errorf("%s has %q under %s, want numbers, then +n", g, words, c)
			case more:
				cells[c].More = n
			default:
				cells[c].Nums, cells[c].X = append(cells[c].Nums, n), append(cells[c].X, at[i])
			}
		}
	}
	return merged, total, cells, nil
}

var (
	planCountRe = regexp.MustCompile(`([^\s│]+) +(\d+) of (\d+) (merged|done)\b`)
	planTaskRe  = regexp.MustCompile(`task (g\d\d-t\d+)\b`)
)

// planCount is the Plan's first line: "v0.37   21 of 34 merged".
func planCount(s *Screen) (name string, done, total int, word string, ok bool) {
	for y := 2; y < s.rows; y++ {
		if m := planCountRe.FindStringSubmatch(s.Line(y)); m != nil {
			done, _ = strconv.Atoi(m[2])
			total, _ = strconv.Atoi(m[3])
			return m[1], done, total, m[4], true
		}
	}
	return "", 0, 0, "", false
}

// planCountRow is that line's row, 0 when it is not drawn.
func planCountRow(s *Screen) int {
	for y := 2; y < s.rows; y++ {
		if planCountRe.MatchString(s.Line(y)) {
			return y
		}
	}
	return 0
}

// planLine is one task's line in the Plan's list.
type planLine struct {
	Y        int
	Text     string // from the task's title on
	Selected bool   // it has the selection's mark
}

// planLines are the tasks' lines in the Plan's list, by task id: a line is the
// task's whose title it starts with, not one a waiting task names. The
// inspector's, at the right, are none.
func planLines(t testing.TB, s *Screen) map[string][]planLine {
	t.Helper()
	out := map[string][]planLine{}
	for y := 4; y < s.rows; y++ {
		l := s.Line(y)
		m := planTaskRe.FindStringSubmatchIndex(l)
		if m == nil {
			continue
		}
		head := strings.TrimPrefix(l[:m[0]], "│")
		if strings.ContainsFunc(head, unicode.IsLetter) {
			continue
		}
		id := l[m[2]:m[3]]
		out[id] = append(out[id], planLine{y, l[m[0]:], strings.HasPrefix(strings.TrimSpace(head), "▶")})
	}
	return out
}

// unfolded are the groups with a task drawn under their row, sorted.
func unfolded(t testing.TB, s *Screen) []string {
	t.Helper()
	var out []string
	for id := range planLines(t, s) {
		if g, _, _ := strings.Cut(id, "-"); !slices.Contains(out, g) {
			out = append(out, g)
		}
	}
	slices.Sort(out)
	return out
}

// selectedTask is the task whose line has the selection's mark, "" when none has.
func selectedTask(t testing.TB, s *Screen) string {
	t.Helper()
	for id, ls := range planLines(t, s) {
		if slices.ContainsFunc(ls, func(l planLine) bool { return l.Selected }) {
			return id
		}
	}
	return ""
}

// planOnScreen waits until exactly the groups gs are unfolded.
func planOnScreen(t *testing.T, s *Screen, what string, gs ...string) {
	t.Helper()
	s.Until(5*time.Second, fmt.Sprintf("%s: unfolded are %v", what, gs), func() bool { return slices.Equal(unfolded(t, s), gs) })
}

// clickGroup clicks group g's row.
func clickGroup(t *testing.T, s *Screen, g string) {
	t.Helper()
	x, y, ok := groupRow(s, g)
	if !ok {
		t.Fatalf("no %s row:\n%s", g, s.Text())
	}
	s.Click(x, y)
}

// planPage is the screen from the columns' line down to the list's end: neither
// the header's clock nor the keys' line, which may name what F does next.
func planPage(t *testing.T, s *Screen) string {
	t.Helper()
	tb, ok := readTable(s)
	if !ok {
		t.Fatalf("no line of the Plan's columns:\n%s", s.Text())
	}
	return s.textIn(Rect{0, tb.Y, s.cols - 1, listEnd(t, s) - 1})
}

// genTask is a task of a generated plan.
type genTask struct {
	ID, Group string
	Owner     string // as its line names it: "you" for the person
	Step      int    // its number: its place in its group, which its after never contradict
	Col       planCol
	After     string // the first task it waits on, for a waiting one
	Amber     bool   // it waits for the person
}

// genPlan loads a plan drawn from seed, every state in it: groups g01…gN with
// the tasks gNN-tM, "task gNN-tM" their titles. Each task has a state by a record
// of its own: all the ways into "for you" are there, and a merge that also asks.
func genPlan(t *testing.T, w *World, seed int64) (tasks []genTask, groups []string) {
	t.Helper()
	r := rand.New(rand.NewSource(seed))
	w.Set("waiting.popup_after", `"0"`)
	kinds := []string{"done", "done", "boarddone", "merge", "mergeask", "review", "working", "asked", "held", "revask", "norec", "mine", "blocked", "ready", "ready2", "queued", "waits", "waits", "minewaits", "waitsask", "doneask"}
	at := map[string]planCol{"done": colMerged, "boarddone": colMerged, "merge": colMerge, "mergeask": colMerge, "review": colReview,
		"working": colWorking, "asked": colForYou, "held": colForYou, "revask": colForYou, "norec": colForYou, "mine": colForYou,
		"blocked": colBlocked, "ready": colReady, "ready2": colReady, "queued": colReady, "waits": colWaits, "minewaits": colWaits,
		"waitsask": colForYou, "doneask": colMerged}
	// Every kind once, some twice, in a random order; the first task is one that
	// is not done, for the waiting ones to wait on.
	order := slices.Clone(kinds)
	for range r.Intn(8) {
		order = append(order, kinds[r.Intn(len(kinds))])
	}
	r.Shuffle(len(order), func(i, j int) { order[i], order[j] = order[j], order[i] })
	order = append([]string{"working"}, order...)

	type task struct {
		ID    string   `json:"id"`
		Title string   `json:"title"`
		Owner string   `json:"owner"`
		Group string   `json:"group"`
		After []string `json:"after,omitempty"`
	}
	type group struct {
		ID    string `json:"id"`
		Title string `json:"title"`
	}
	var file struct {
		Plan   string  `json:"plan"`
		Goal   string  `json:"goal"`
		Groups []group `json:"groups"`
		Tasks  []task  `json:"tasks"`
	}
	file.Plan, file.Goal = "acceptance", "the redesigned Plan"
	n := 2 + r.Intn(4)
	for g := 1; g <= n; g++ {
		id := fmt.Sprintf("g%02d", g)
		groups = append(groups, id)
		title := id
		if r.Intn(3) == 0 {
			title += " the longest title a group may have"
		}
		file.Groups = append(file.Groups, group{id, title})
	}
	var ids, done, open []string
	in := map[string]int{}
	kindOf := map[string]string{}
	for i, k := range order {
		g := groups[r.Intn(n)]
		if i < n {
			g = groups[i] // no group is empty
		}
		in[g]++
		x := genTask{ID: fmt.Sprintf("%s-t%d", g, in[g]), Group: g, Owner: ownerN(i), Step: in[g], Col: at[k]}
		x.Amber = x.Col == colForYou || x.Col == colMerge
		ft := task{ID: x.ID, Title: "task " + x.ID, Owner: ownerN(i), Group: g}
		switch k {
		case "mine": // it can start: an entry, ◆ yours, with no record of its own (§4.1)
			ft.Owner, x.Owner = "person", "you"
		case "waits", "waitsask", "minewaits": // the person's too: no entry before it can start
			if k == "minewaits" {
				ft.Owner, x.Owner = "person", "you"
			}
			x.After = open[r.Intn(len(open))]
			ft.After = []string{x.After}
		case "ready2": // what it was after is done
			if len(done) > 0 {
				ft.After = []string{done[r.Intn(len(done))]}
			}
		}
		if k == "done" || k == "doneask" {
			done = append(done, x.ID)
		} else {
			open = append(open, x.ID)
		}
		file.Tasks = append(file.Tasks, ft)
		ids, kindOf[x.ID] = append(ids, x.ID), k
		tasks = append(tasks, x)
	}
	raw, err := json.Marshal(file)
	if err != nil {
		t.Fatal(err)
	}
	w.Plan(string(raw), ids...)
	var items []bus.MergeItem
	for i, x := range tasks {
		o, id := ownerN(i), x.ID
		ask := func() {
			d := askDef(o, id, "Which way now?")
			d.Task = id
			apart()
			w.Ask(d)
		}
		switch kindOf[id] {
		case "done", "doneask": // merged, a question left open: it stays under merged
			if err := w.Bus.PlanDone(bgCtx(), id); err != nil {
				t.Fatal(err)
			}
			if kindOf[id] == "doneask" { // with its record on the Board, as a merged task has
				w.InReview(id, o)
				w.PatchRequest(id, map[string]any{"$state": "done"})
				ask()
			}
		case "boarddone": // done on the Board, which the plan has not taken in
			w.InReview(id, o)
			w.PatchRequest(id, map[string]any{"$state": "done"})
		case "merge", "mergeask":
			w.InReview(id, o)
			items = append(items, mergeItem(101+i, id, o+"/"+id, true, id))
			if kindOf[id] == "mergeask" {
				ask()
			}
		case "review":
			w.InReview(id, o)
		case "working":
			w.Accepted(id, o)
			w.Backdate(id, 3*time.Hour)
		case "asked":
			w.Accepted(id, o)
			ask()
		case "held":
			w.BlockedReq(id, o, "needs a decision")
			ask()
		case "revask":
			w.InReview(id, o)
			ask()
		case "norec", "waitsask":
			ask()
		case "blocked":
			w.BlockedReq(id, o, "base red")
		case "queued":
			w.Request(id, o, id)
		}
	}
	w.MergeQueue(items...)
	return tasks, groups
}

// totalsOf are the columns' totals tasks should have.
func totalsOf(tasks []genTask) (n [planColN]int) {
	for _, x := range tasks {
		n[x.Col]++
	}
	return n
}

// awaitTable waits until the columns' line has the totals want.
func awaitTable(t *testing.T, s *Screen, what string, want [planColN]int) planTable {
	t.Helper()
	var tb planTable
	if !s.WaitFor(15*time.Second, func(string) bool {
		var ok bool
		tb, ok = readTable(s)
		return ok && tb.Totals == want
	}) {
		t.Fatalf("%s: the columns %v have the totals %v, want %v\n%s", what, planColNames, tb.Totals, want, s.Text())
	}
	return tb
}
