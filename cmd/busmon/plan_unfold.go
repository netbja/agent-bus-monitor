package main

import (
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/netbja/agent-bus-monitor/plan"
)

// The Plan unfolded (redesign build plan §5.2): the groups open, a set kept
// apart from the selection and in busmon's memory only; a task's line; F, every
// group at once; W, the same tasks under what each waits for.

// planOpenGroups are the groups open on plan p. Until the person opens or folds
// one, it is the first with a task to do, chosen again when that one has
// nothing left to show.
func (m *Model) planOpenGroups(p planState, mx planMatrix) []string {
	u := &m.ui.plan
	if u.openOf != p.file.Plan {
		u.openOf, u.open, u.openTouched = p.file.Plan, nil, false
	}
	if u.openTouched {
		return u.open
	}
	toDo := func(g planMatrixGroup) bool { return !planGroupDone(g) }
	if m.ui.planDone && len(u.open) > 0 || slices.ContainsFunc(mx.Groups, func(g planMatrixGroup) bool { return slices.Contains(u.open, g.ID) && toDo(g) }) {
		return u.open
	}
	u.open = nil
	if i := slices.IndexFunc(mx.Groups, toDo); i >= 0 {
		u.open = []string{mx.Groups[i].ID}
	}
	return u.open
}

// setOpen opens or folds the groups ids; the slice is replaced, never written:
// copies of the model share it.
func (u *planTabUI) setOpen(open bool, ids ...string) {
	next := slices.DeleteFunc(slices.Clone(u.open), func(g string) bool { return slices.Contains(ids, g) })
	if open {
		next = append(next, ids...)
	}
	u.open, u.openTouched = next, true
}

// planFoldable are the groups whose row can open or fold: those drawn with a
// task to show, in the drawn order; nil with W on.
func (m *Model) planFoldable() []string {
	var out []string
	if m.planDraftShown() {
		return nil
	}
	for _, it := range m.lists.plan.items {
		if g, ok := strings.CutPrefix(it.Key, planTabGroup); ok {
			out = append(out, g)
		}
	}
	return out
}

// planAllOpen: every group that can be is open, F's next press folds them.
func (m *Model) planAllOpen() bool {
	return !slices.ContainsFunc(m.planFoldable(), func(g string) bool { return !slices.Contains(m.ui.plan.open, g) })
}

// planGroupOf is the group of the plan's task id; false when the plan has no
// such task.
func (m *Model) planGroupOf(id string) (string, bool) {
	mx := planMatrixOf(m.snap.planState, nil)
	if i := slices.IndexFunc(mx.Groups, func(g planMatrixGroup) bool { return slices.Contains(g.Tasks, id) }); i >= 0 {
		return mx.Groups[i].ID, true
	}
	return "", false
}

// planToggleGroup opens or folds the group whose row is key, that row selected
// and held in place; false when key is no such row.
func (m *Model) planToggleGroup(key string) bool {
	g, ok := strings.CutPrefix(key, planTabGroup)
	if !ok || !slices.Contains(m.planFoldable(), g) {
		return false
	}
	l, open := &m.lists.plan, !slices.Contains(m.ui.plan.open, g)
	line, _ := l.lineOf(key)
	l.Select(key)
	m.ui.plan.setOpen(open, g)
	m.refresh()
	first := ""
	if i := l.index(key) + 1; open && i < len(l.items) {
		first = l.items[i].Key
	}
	m.planHoldOpened(key, first, line)
	return true
}

// planToggleAll is F: every group opens when one at least is folded, else they
// all fold, a task selected giving way to its group's row.
func (m *Model) planToggleAll() {
	gs := m.planFoldable()
	if len(gs) == 0 {
		return
	}
	open := !m.planAllOpen()
	if id, ok := strings.CutPrefix(m.lists.plan.Selected(), planTabTask); ok && !open {
		if g, ok := m.planGroupOf(id); ok {
			m.lists.plan.Select(planTabGroup + g)
		}
	}
	m.planRelist(func() { m.ui.plan.setOpen(open, gs...) })
}

// planToggleWaits is W: the tasks under what each waits for, or the groups
// again. The task selected stays selected, its group opening for it; a group's
// row gives way to its first task, and comes back when that one is still
// selected.
func (m *Model) planToggleWaits() {
	u, l := &m.ui.plan, &m.lists.plan
	if !u.byWait && len(m.planFoldable()) == 0 {
		return
	}
	sel := l.Selected()
	if g, ok := strings.CutPrefix(sel, planTabGroup); ok {
		i := slices.IndexFunc(u.order, func(id string) bool { of, _ := m.planGroupOf(id); return of == g })
		u.waitsFrom, u.waitsTask = sel, planTabTask+u.order[i]
		m.planRelist(func() { u.byWait, u.pending = true, u.waitsTask })
		return
	}
	if !u.byWait {
		u.waitsFrom, u.waitsTask = "", ""
	}
	m.planRelist(func() {
		u.byWait = !u.byWait
		id, isTask := strings.CutPrefix(sel, planTabTask)
		switch {
		case u.byWait || !isTask:
		case u.waitsFrom != "" && sel == u.waitsTask:
			u.pending = u.waitsFrom
		default:
			if g, ok := m.planGroupOf(id); ok && !slices.Contains(u.open, g) {
				u.setOpen(true, g)
			}
		}
	})
}

// planRelist runs change, which lists the tab's rows anew, the selection held on
// its screen row while the list can scroll, or brought on screen.
func (m *Model) planRelist(change func()) {
	l := &m.lists.plan
	line, ok := l.lineOf(l.Selected())
	change()
	m.refresh()
	if ok {
		m.planHoldOpened(l.Selected(), "", line)
	}
}

// planShowATask unfolds the first group with a task shown when no task is
// drawn: a filter's matches, or what a picks from.
func (m *Model) planShowATask() {
	if slices.ContainsFunc(m.lists.plan.items, func(it ListItem) bool { return strings.HasPrefix(it.Key, planTabTask) }) {
		return
	}
	if gs := m.planFoldable(); len(gs) > 0 {
		m.ui.plan.setOpen(true, gs[0])
		m.refresh()
	}
}

// setPlanFilter is the filter the person typed: a match on screen, and the first
// one selected when the filter hides what was.
func (m *Model) setPlanFilter(f string) {
	sel := m.lists.plan.Selected()
	m.ui.plan.filter = f
	m.refresh()
	if f != "" {
		m.planShowATask()
	}
	if m.lists.plan.Selected() != sel {
		m.selectFirstPlanTask()
	}
}

// planWait is what a task waits for, W's headings in their order.
type planWait int

const (
	waitYou planWait = iota
	waitBlocked
	waitWorking
	waitReview
	waitStart
	waitTask
	waitUnknown // a read failed: neither ready nor waiting is known
	waitNothing // merged, shown after d
	planWaits   // the count
)

func (w planWait) String() string {
	return [...]string{"Waits for you", "Blocked", "In progress", "In review", "Can start now", "Waits for another task", "State unknown", "Merged"}[w]
}

// planWaitOf is what t waits for. A merge the person cannot do yet is with its
// reviewers' work, never under Waits for you.
func planWaitOf(t planMatrixTask) planWait {
	switch {
	case t.waitsForYou():
		return waitYou
	case t.Row.State == plan.Unknown && (t.Stage == stageReady || t.Stage == stageWaits):
		return waitUnknown
	}
	return [planStages]planWait{stageMerged: waitNothing, stageMerge: waitReview, stageReview: waitReview, stageWorking: waitWorking,
		stageBlocked: waitBlocked, stageReady: waitStart, stageWaits: waitTask}[t.Stage]
}

// planWaitHead is a heading with its count.
func planWaitHead(w planWait, n, width int) Line {
	role := RoleText
	switch w {
	case waitYou:
		role = RoleAttention
	case waitStart:
		role = planColumnRole(columnReady)
	}
	return FitLine(Line{{Text: w.String(), Role: role, Bold: true}, {Text: fmt.Sprintf("  %d", n), Role: RoleMuted}}, width)
}

// planLineState is a task's state in words: what it is, a detail after sep, and
// how many more it leaves out ("" none): "waits for you: question", "blocked ·
// base red", "after Rehearse the move +1".
type planLineState struct {
	word, sep, detail, more string
	role                    Role
}

// planAskWord names what an entry wants of the person.
func planAskWord(a attnItem) string {
	switch w := attnWord(a); w {
	case "ask":
		return "question"
	case "yours":
		return "your task"
	default:
		return w
	}
}

func planLineStateOf(p planState, ix planTabIndex, t planMatrixTask) planLineState {
	s := planLineState{sep: " " + GlyphNone + " ", role: planColumnRole(t.column())}
	more := func(n int) string {
		if n > 1 {
			return fmt.Sprintf(" +%d", n-1)
		}
		return ""
	}
	switch planWaitOf(t) {
	case waitYou:
		var asks []attnItem
		for _, a := range t.Attn {
			if a.entry() {
				asks = append(asks, a)
			}
		}
		first := asks[0]
		if i := slices.IndexFunc(asks, func(a attnItem) bool { return a.Kind == "merge" }); i >= 0 { // the column it is under
			first = asks[i]
		}
		s.word, s.sep, s.detail, s.more, s.role = "waits for you", ": ", planAskWord(first), more(len(asks)), RoleAttention
	case waitBlocked:
		s.word, s.detail = "blocked", Preview(nowScrub(t.Reason))
	case waitWorking:
		s.word = "in progress"
	case waitReview:
		if s.word = "merge queue"; t.Stage == stageReview {
			s.word, s.detail = "in review", strings.Join(t.Reviewers, ", ")
		}
	case waitStart:
		s.word = "can start"
	case waitTask:
		s.word, s.role = "waits", RoleMuted
		if len(t.Unresolved) > 0 {
			dep := t.Unresolved[0]
			title, ok := ix.title[dep]
			if !ok {
				title = Preview(dep) + ", not in the plan"
			}
			s.word, s.more = "after "+title, more(len(t.Unresolved))
		}
	case waitUnknown:
		s.word, s.role = "? state unknown", RoleMuted
	case waitNothing:
		if s.word, s.role = "done", RoleMuted; plan.WasMerged(t.Row, p.in) {
			s.word = "merged"
		}
	}
	return s
}

// planLineAge is since when t is in its state, in one unit; "" when nothing says
// it, or nobody has taken it yet.
func planLineAge(t planMatrixTask, now time.Time) string {
	at := t.Since
	switch planWaitOf(t) {
	case waitYou:
		var oldest time.Time
		for _, a := range t.Attn {
			if a.entry() && !a.Since.IsZero() && (oldest.IsZero() || a.Since.Before(oldest)) {
				oldest = a.Since
			}
		}
		if at = oldest; at.IsZero() {
			at = t.Since
		}
	case waitReview:
		if !t.ReviewSince.IsZero() {
			at = t.ReviewSince
		}
	case waitStart, waitTask, waitUnknown, waitNothing:
		return ""
	}
	if at.IsZero() {
		return ""
	}
	return humanAge(now.Sub(at))
}

// planTaskLine is one task's line before it is laid out; tail follows the state,
// never cut.
type planTaskLine struct {
	number, title, owner, state, age string
	role, text                       Role
	tail                             Line
	mark                             Seg // the draft's
}

// planTaskLineOf is t's line: under its group, or, group its group's title,
// under what it waits for, which the heading says already.
func planTaskLineOf(p planState, ix planTabIndex, t planMatrixTask, byWait bool, group string, now time.Time) planTaskLine {
	id, s := t.Row.Task.ID, planLineStateOf(p, ix, t)
	l := planTaskLine{number: strconv.Itoa(t.Step), title: ix.title[id], owner: planAgent(t.Row), age: planLineAge(t, now), role: s.role, text: RoleText}
	switch w := planWaitOf(t); {
	case !byWait && s.detail == "", w == waitTask, w == waitUnknown:
		l.state = s.word
	case !byWait:
		l.state = s.word + s.sep + s.detail
	case t.Stage == stageMerge && w == waitReview: // the heading does not say it
		l.state = s.word + " " + GlyphNone + " " + group
	case s.detail != "":
		l.state = s.detail + " " + GlyphNone + " " + group
	default:
		l.state = group
	}
	if byWait {
		l.number = "" // a number is its place in its group
	}
	if t.Stage == stageMerged {
		l.text = RoleMuted
	}
	if s.more != "" {
		l.tail = append(l.tail, Seg{Text: s.more, Role: s.role})
	}
	if len(t.Attn) > 0 && !t.waitsForYou() {
		l.tail = append(l.tail, Seg{Text: " ?", Role: RoleAttention}) // master's reply to read, or a question left on a merged one
	}
	if p.kept(t.Row) {
		l.tail = append(l.tail, Seg{Text: " ?", Role: RoleMuted}) // derived from a value kept after a failed read
	}
	if arrow := planPrioArrow(t.Row.Task.Priority); arrow != "" {
		l.tail = append(l.tail, Seg{Text: arrow, Role: RoleDim})
	}
	l.mark, _ = draftMark(p, id)
	return l
}

// planLineCols are the task lines' columns, the same for every group.
type planLineCols struct{ title, owner, clip, state, mark, age int }

const (
	planNumberW   = 6 // the number, right, and the two cells after it
	planLineGap   = 2 // between two columns
	planOwnerClip = 14
)

// planLineColsOf sizes them over lines, in width cells: the state its words and
// up to nearly half the room, the title what is left.
func planLineColsOf(lines map[string]planTaskLine, clipTo, width int) planLineCols {
	c := planLineCols{clip: clipTo}
	title := 0
	for _, l := range lines {
		title = max(title, Width(l.title))
		c.owner = max(c.owner, Width(clip(l.owner, clipTo)))
		c.state = max(c.state, Width(l.state)+l.tail.Width())
		c.mark = max(c.mark, Width(l.mark.Text))
		c.age = max(c.age, Width(l.age))
	}
	room := width - planNumberW - planLineGap - c.owner - planLineGap
	for _, w := range []int{c.mark, c.age} {
		if w > 0 {
			room -= planLineGap + w
		}
	}
	room = max(room, 0)
	c.state = min(c.state, max(room-title, room*9/20))
	c.title = room - c.state
	return c
}

// draw is l in width cells: its number, title, owner, state in its column's
// colour, the draft's mark, its age at the right.
func (l planTaskLine) draw(c planLineCols, width int) Line {
	gap := strings.Repeat(" ", planLineGap)
	state := strings.TrimRight(Truncate(l.state, max(0, c.state-l.tail.Width())), " ")
	out := Line{{Text: padLeft(l.number, planNumberW-planLineGap) + gap, Role: RoleMuted},
		{Text: padRight(Truncate(l.title, c.title), c.title), Role: l.text},
		{Text: gap + padRight(clip(l.owner, c.clip), c.owner) + gap, Role: l.text},
		{Text: state, Role: l.role}}
	out = append(out, l.tail...)
	pad := strings.Repeat(" ", max(0, c.state-Width(state)-l.tail.Width()))
	if c.mark > 0 {
		out = append(out, Seg{Text: pad + gap, Role: RoleText}, Seg{Text: padRight(l.mark.Text, c.mark), Role: l.mark.Role})
		pad = ""
	}
	if c.age > 0 {
		out = append(out, Seg{Text: pad + gap + padLeft(l.age, c.age), Role: RoleMuted})
	}
	return FitLine(out, width)
}
