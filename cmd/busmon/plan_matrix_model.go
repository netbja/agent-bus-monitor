package main

import (
	"slices"
	"time"

	"github.com/netbja/agent-bus-monitor/plan"
)

// The Plan matrix's model (board-plan-refinements §6.2, plan-lifecycle r7
// step 7, §B10.2-§B10.5): each task's workflow stage from the Board's
// placement (planStage), what waits for the person as an overlay beside it (§6.1), stable
// step numbers, the tree order, Impact and unlocks now, the plan's issues,
// and the counts. No drawing: PR E draws it. Every traversal keeps a
// visited set, so a cycle or a missing parent never recurses unbounded.

// planStageOf is a task's workflow stage, in the bar's order (§6.1). For
// you is not one: it is the overlay planStaged.Attn carries.
type planStageOf int

const (
	stageMerged planStageOf = iota
	stageMerge
	stageReview
	stageWorking
	stageBlocked
	stageReady
	stageWaits
	planStages // the count
)

func (s planStageOf) String() string {
	if s < 0 || s >= planStages {
		return "?"
	}
	return [...]string{"merged", "merge", "review", "working", "blocked", "ready", "waiting"}[s] // "waiting" as the mock-up (board-v3-plan §5.1)
}

// planStaged is a task's stage and the attention items its rows carry: a
// task with an item waits for the person too.
type planStaged struct {
	Stage planStageOf
	Attn  []attnItem
	// Reviewers hold an open gate on its review cards (their gate records'
	// To), sorted; ReviewSince the oldest of those gates (the review cell's age, r7 §B10.2).
	Reviewers   []string
	ReviewSince time.Time
}

// boardCardsOf indexes b's cards by row key: its columns, a group's members
// included, In progress's two folds, and the cards with an item that have
// no stage. A row placed off the board with no item has no
// card, and its task reads from its plan row.
func boardCardsOf(b boardModel) map[string]boardCard {
	out := map[string]boardCard{}
	for c := range b.Cols {
		for _, it := range b.Cols[c] {
			for _, cd := range it.Cards {
				out[cd.Row.Key] = cd
			}
		}
	}
	for _, cd := range append(slices.Clone(b.Queued), b.Other...) {
		out[cd.Row.Key] = cd
	}
	for _, cd := range b.You { // an item with no stage has no Board card (board-redesign §3.1): the overlay still reads it (§7)
		if _, ok := out[cd.Row.Key]; !ok {
			out[cd.Row.Key] = cd
		}
	}
	return out
}

// planStage is r7 §B10.5's resolver, amended by §6.1: the most urgent
// workflow stage among the cards that carry the task's work (its own row,
// task:<board> or plan:<id>, and the row of every board entry plan.Links
// finds), in the boardPlace order; queued, other, off, none or no card read
// from the plan row. The cards' items are its For you overlay.
func planStage(r plan.Row, p planState, cards map[string]boardCard) planStaged {
	keys := planCardKeys(r, p)
	best := placeNone
	var out planStaged
	seen := map[string]bool{} // a link to the task's own row is that row once
	var reqAt time.Time       // with no gate open, the request's review time (r7 §B10.2)
	for _, k := range keys {
		cd, ok := cards[k]
		if !ok || seen[k] {
			continue
		}
		seen[k] = true
		best = min(best, cd.Stage)
		out.Attn = append(out.Attn, cd.Attn...)
		for _, rec := range cd.Row.Records { // its open gates (r7 §B10.9: the gate records' To)
			if cd.Stage == placeReview && rec.Kind == "request" && !rec.At.IsZero() && (reqAt.IsZero() || rec.At.Before(reqAt)) {
				reqAt = rec.At
			}
			if rec.Kind != "gate" || cd.Stage != placeReview {
				continue
			}
			if rec.To != "" && !slices.Contains(out.Reviewers, rec.To) {
				out.Reviewers = append(out.Reviewers, rec.To)
			}
			if !rec.At.IsZero() && (out.ReviewSince.IsZero() || rec.At.Before(out.ReviewSince)) {
				out.ReviewSince = rec.At
			}
		}
	}
	slices.Sort(out.Reviewers)
	if out.ReviewSince.IsZero() {
		out.ReviewSince = reqAt
	}
	switch best {
	case placeBlocked:
		out.Stage = stageBlocked
	case placeMerge:
		out.Stage = stageMerge
	case placeReview:
		out.Stage = stageReview
	case placeInProgress:
		out.Stage = stageWorking
	case placeDone:
		out.Stage = stageMerged
	default: // queued, other, off, none, no card: the plan row
		switch {
		case r.State == plan.Done:
			out.Stage = stageMerged
		case len(r.WaitingOn) == 0:
			out.Stage = stageReady
		default:
			out.Stage = stageWaits
		}
	}
	return out
}

// planStageCounts are a group's or the plan's stages, each task counted
// once; ForYou the tasks in the overlay, Items their attention items.
type planStageCounts struct {
	N             [planStages]int
	ForYou, Items int
}

// planColumn is one of the Plan's columns, in the drawn order (redesign build
// plan §5.1): the stages, and what waits for the person.
type planColumn int

const (
	columnMerged planColumn = iota
	columnMerge
	columnReview
	columnWorking
	columnForYou
	columnBlocked
	columnReady
	columnWaits
	planColumns // the count
)

func (c planColumn) String() string {
	return [...]string{"merged", "merge", "review", "working", "for you", "blocked", "ready", "waits"}[c]
}

// entry says the task has an item that waits for the person, of kind when it
// is not "" (attnItem.entry: master's chat reply is none).
func (s planStaged) entry(kind string) bool {
	return slices.ContainsFunc(s.Attn, func(a attnItem) bool { return a.entry() && (kind == "" || a.Kind == kind) })
}

// column is the one column the task is under: a merged one stays there, its
// question open or not; a merge-ready one under merge; any other with an entry
// is for the person; else its stage's.
func (s planStaged) column() planColumn {
	switch {
	case s.Stage == stageMerged:
		return columnMerged
	case s.entry("merge"):
		return columnMerge
	case s.entry(""):
		return columnForYou
	}
	return [planStages]planColumn{stageMerge: columnMerge, stageReview: columnReview, stageWorking: columnWorking,
		stageBlocked: columnBlocked, stageReady: columnReady, stageWaits: columnWaits}[s.Stage]
}

// waitsForYou says the task's number is amber: it is not merged, and waits for
// the person.
func (s planStaged) waitsForYou() bool { return s.Stage != stageMerged && s.entry("") }

func (c *planStageCounts) add(s planStaged) {
	c.N[s.Stage]++
	if len(s.Attn) > 0 {
		c.ForYou++
		c.Items += len(s.Attn)
	}
}

// planIssue is a dependency the plan cannot honour: a cycle through On, or
// On missing from the plan. "plan issues: N" counts them.
type planIssue struct {
	Task, Kind, On string
}

// planMatrixTask is one task as the matrix reads it.
type planMatrixTask struct {
	Row   plan.Row
	Group string // its group's id, "" for Other
	Step  int    // its stable position in its group, from 1 (r7 §B10.4)
	planStaged
	Parent     string   // the in-group task it hangs under, "" a root
	Depth      int      // its tree level, 0 a root
	Unresolved []string // every prerequisite still open, any group, file order; a missing one last
	Impact     int      // distinct unfinished descendants, any group, self excluded
	UnlocksNow []string // the tasks whose last unresolved prerequisite is this one, file order
}

// planMatrixGroup is one matrix row: its tasks in tree order, its counts.
type planMatrixGroup struct {
	ID, Title string
	Tasks     []string
	Counts    planStageCounts
	Cells     [planColumns][]string // its tasks by column, by step
}

// planMatrix is the matrix's model: groups in planGroupsOf's order, every
// task once, Order the selection's order (group after group, tree order).
type planMatrix struct {
	Groups []planMatrixGroup
	Tasks  map[string]planMatrixTask
	Order  []string
	Counts planStageCounts
	Issues []planIssue
}

// planMatrixOf is p's matrix, each task staged against the board's cards.
func planMatrixOf(p planState, cards map[string]boardCard) planMatrix {
	m := planMatrix{Tasks: map[string]planMatrixTask{}}
	if !p.loaded {
		return m
	}
	fileIdx := map[string]int{}
	for i, r := range p.rows {
		fileIdx[r.Task.ID] = i
	}
	for _, r := range p.rows {
		m.Tasks[r.Task.ID] = planMatrixTask{Row: r, Group: r.Task.Group, planStaged: planStage(r, p, cards)}
	}
	m.Issues = planIssuesOf(p.rows, fileIdx)
	troubled := map[string]bool{} // groups with an issue: steps and tree in file order
	for _, is := range m.Issues {
		troubled[m.Tasks[is.Task].Group] = true
	}
	for _, g := range planGroupsOf(p) {
		rows := append(slices.Clone(g.open), g.done...)
		slices.SortStableFunc(rows, func(a, b plan.Row) int { return fileIdx[a.Task.ID] - fileIdx[b.Task.ID] })
		mg := planMatrixGroup{ID: g.id, Title: g.title}
		planSteps(rows, m.Tasks, troubled[g.id])
		mg.Tasks = planTree(rows, m.Tasks, fileIdx, troubled[g.id])
		for _, id := range mg.Tasks {
			mg.Counts.add(m.Tasks[id].planStaged)
			m.Counts.add(m.Tasks[id].planStaged)
			c := m.Tasks[id].column()
			mg.Cells[c] = append(mg.Cells[c], id)
		}
		for _, ids := range mg.Cells {
			slices.SortFunc(ids, func(a, b string) int { return m.Tasks[a].Step - m.Tasks[b].Step })
		}
		m.Order = append(m.Order, mg.Tasks...)
		m.Groups = append(m.Groups, mg)
	}
	planReach(p.rows, m.Tasks, fileIdx)
	return m
}

// planIssuesOf lists each task's missing prerequisites and, for a task on a
// cycle, its first prerequisite on that cycle; in file order.
func planIssuesOf(rows []plan.Row, fileIdx map[string]int) []planIssue {
	comp := planSCC(rows, fileIdx)
	size := map[int]int{}
	for _, c := range comp {
		size[c]++
	}
	var out []planIssue
	for _, r := range rows {
		id := r.Task.ID
		for _, a := range r.Task.After {
			if _, ok := fileIdx[a]; ok && comp[a] == comp[id] && (size[comp[id]] > 1 || a == id) {
				out = append(out, planIssue{Task: id, Kind: "cycle", On: a})
				break
			}
		}
		for _, a := range r.Task.After {
			if _, ok := fileIdx[a]; !ok {
				out = append(out, planIssue{Task: id, Kind: "missing", On: a})
			}
		}
	}
	return out // rows are in file order
}

// planSCC is each task's strongly connected component over the after
// edges (Tarjan): recursion is bounded by the task count, each task visited
// once.
func planSCC(rows []plan.Row, fileIdx map[string]int) map[string]int {
	index, low, comp := map[string]int{}, map[string]int{}, map[string]int{}
	onStack := map[string]bool{}
	var stack []string
	next, nComp := 0, 0
	after := map[string][]string{}
	for _, r := range rows {
		after[r.Task.ID] = r.Task.After
	}
	var visit func(string)
	visit = func(v string) {
		index[v], low[v] = next, next
		next++
		stack, onStack[v] = append(stack, v), true
		for _, w := range after[v] {
			if _, ok := fileIdx[w]; !ok {
				continue
			}
			if _, seen := index[w]; !seen {
				visit(w)
				low[v] = min(low[v], low[w])
			} else if onStack[w] {
				low[v] = min(low[v], index[w])
			}
		}
		if low[v] == index[v] {
			for {
				w := stack[len(stack)-1]
				stack, onStack[w] = stack[:len(stack)-1], false
				comp[w] = nComp
				if w == v {
					break
				}
			}
			nComp++
		}
	}
	for _, r := range rows {
		if _, seen := index[r.Task.ID]; !seen {
			visit(r.Task.ID)
		}
	}
	return comp
}

// planSteps numbers a group's rows (file order) from 1 (r7 §B10.4): a
// topological order of the in-group after edges, the first free task in
// file order next. From the plan file alone, so a state change never moves
// one. A group with an issue is numbered in file order.
func planSteps(rows []plan.Row, tasks map[string]planMatrixTask, fileOrder bool) {
	in := map[string]bool{}
	for _, r := range rows {
		in[r.Task.ID] = true
	}
	placed := map[string]bool{}
	for n := 1; n <= len(rows); n++ {
		pick := ""
		for _, r := range rows {
			if placed[r.Task.ID] {
				continue
			}
			if pick == "" && fileOrder {
				pick = r.Task.ID
			}
			free := true
			for _, a := range r.Task.After {
				if in[a] && !placed[a] {
					free = false
				}
			}
			if free && !fileOrder {
				pick = r.Task.ID
				break
			}
		}
		if pick == "" { // unreachable: a cycle makes the group fileOrder
			for _, r := range rows {
				if !placed[r.Task.ID] {
					pick = r.Task.ID
					break
				}
			}
		}
		placed[pick] = true
		t := tasks[pick]
		t.Step = n
		tasks[pick] = t
	}
}

// planTree is a group's tasks in tree order (r7 §B10.2): its roots (no open
// in-group prerequisite) in §B2.3's order, each followed by its in-group
// dependents depth first, a task under its first open in-group
// prerequisite in file order. A group with an issue is flat, in file order.
func planTree(rows []plan.Row, tasks map[string]planMatrixTask, fileIdx map[string]int, fileOrder bool) []string {
	var out []string
	if fileOrder {
		for _, r := range rows {
			out = append(out, r.Task.ID)
		}
		return out
	}
	in := map[string]bool{}
	for _, r := range rows {
		in[r.Task.ID] = true
	}
	children := map[string][]plan.Row{}
	var roots []plan.Row
	for _, r := range rows {
		parent := ""
		for _, d := range r.WaitingOn { // file order: the first open in-group one
			if in[d] && (parent == "" || fileIdx[d] < fileIdx[parent]) {
				parent = d
			}
		}
		t := tasks[r.Task.ID]
		t.Parent = parent
		tasks[r.Task.ID] = t
		if parent == "" {
			roots = append(roots, r)
		} else {
			children[parent] = append(children[parent], r)
		}
	}
	seen := map[string]bool{}
	var walk func(r plan.Row, depth int)
	walk = func(r plan.Row, depth int) {
		if seen[r.Task.ID] {
			return
		}
		seen[r.Task.ID] = true
		t := tasks[r.Task.ID]
		t.Depth = depth
		tasks[r.Task.ID] = t
		out = append(out, r.Task.ID)
		kids := children[r.Task.ID]
		planTreeSort(kids, fileIdx)
		for _, k := range kids {
			walk(k, depth+1)
		}
	}
	planTreeSort(roots, fileIdx)
	for _, r := range roots { // every task is reached: a parent chain ends at a root, a cycle made the group flat
		walk(r, 0)
	}
	return out
}

// planTreeSort is §B2.3's order among siblings: in hand, for you, blocked;
// ready by priority; waiting; unknown; then file order.
func planTreeSort(rows []plan.Row, fileIdx map[string]int) {
	slices.SortStableFunc(rows, func(a, b plan.Row) int {
		if ca, cb := planOrderClass(a), planOrderClass(b); ca != cb {
			return ca - cb
		}
		if planOrderClass(a) == 3 {
			if d := plan.PrioRank(a.Task) - plan.PrioRank(b.Task); d != 0 {
				return d
			}
		}
		return fileIdx[a.Task.ID] - fileIdx[b.Task.ID]
	})
}

// planReach fills each task's Unresolved, Impact and UnlocksNow (§6.2),
// across groups. Unresolved is its open prerequisites (derive's WaitingOn)
// and its missing ones; unfinished is a stage other than merged.
func planReach(rows []plan.Row, tasks map[string]planMatrixTask, fileIdx map[string]int) {
	dependents := map[string][]string{}
	for _, r := range rows {
		for _, a := range r.Task.After {
			if _, ok := fileIdx[a]; ok {
				dependents[a] = append(dependents[a], r.Task.ID)
			}
		}
	}
	for _, r := range rows {
		t := tasks[r.Task.ID]
		var un []string
		for _, d := range r.WaitingOn {
			if _, ok := fileIdx[d]; ok {
				un = append(un, d)
			}
		}
		slices.SortStableFunc(un, func(a, b string) int { return fileIdx[a] - fileIdx[b] })
		for _, a := range r.Task.After {
			if _, ok := fileIdx[a]; !ok {
				un = append(un, a)
			}
		}
		t.Unresolved = un
		tasks[r.Task.ID] = t
	}
	for _, r := range rows {
		id := r.Task.ID
		t := tasks[id]
		seen := map[string]bool{id: true}
		queue := []string{id}
		for len(queue) > 0 {
			v := queue[0]
			queue = queue[1:]
			for _, w := range dependents[v] {
				if seen[w] {
					continue
				}
				seen[w] = true
				queue = append(queue, w)
				if tasks[w].Stage != stageMerged {
					t.Impact++
				}
			}
		}
		t.UnlocksNow = nil
		for _, w := range dependents[id] {
			if u := tasks[w].Unresolved; len(u) == 1 && u[0] == id && tasks[w].Stage != stageMerged {
				t.UnlocksNow = append(t.UnlocksNow, w)
			}
		}
		slices.SortStableFunc(t.UnlocksNow, func(a, b string) int { return fileIdx[a] - fileIdx[b] })
		tasks[id] = t
	}
}
