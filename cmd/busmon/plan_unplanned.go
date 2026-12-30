package main

import (
	"cmp"
	"context"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/netbja/agent-bus-monitor/bus"
	"github.com/netbja/agent-bus-monitor/internal/agentcaller"
	"github.com/netbja/agent-bus-monitor/plan"
)

// The Plan tab's UNPLANNED section (plan-lifecycle §A3, §B8; step 6c): the
// work merged while the plan was active that belongs to no task, as the
// dispatcher's merge-queue pass judged it ({p}:plan:unplanned), newest
// first, under the plan. The person sorts an item: a attaches it to a task
// picked among the plan's own rows (enter attaches, esc cancels), n adds it
// to the next plan, x marks it not plan work, z undoes its sort. Each writes
// bus.SortUnplanned as the person, who master never overrides; busmon keeps
// no copy, the next poll reads the item again. A sorted item folds away
// until d shows it, as the done rows do. Its title, branch and the pass's
// notice are agent or forge text: Preview, and every line fit to its width.

// planTabUnplanned keys an item's row: the prefix, then the item's key
// (pr:<n> or req:<task>).
const planTabUnplanned = "unp:"

// planUnplannedFoldKey is the Unplanned fold line's key after
// planTabUnplanned (no item's key: theirs are pr:<n> and req:<task>).
const planUnplannedFoldKey = "fold"

// planSortDone: the sort stands (attach, next, ignore); an undo leaves the
// item unsorted again, its record kept.
func planSortDone(s *bus.UnplannedSort) bool {
	return s != nil && (s.Action == bus.SortAttach || s.Action == bus.SortNext || s.Action == bus.SortIgnore)
}

// planSortWords says a sort: "attached to mr-2 by master".
func planSortWords(s *bus.UnplannedSort) string {
	var what string
	switch s.Action {
	case bus.SortAttach:
		what = "attached to " + Preview(s.Task)
	case bus.SortNext:
		what = "in the next plan"
	case bus.SortIgnore:
		what = "not plan work"
	case bus.SortUnattach:
		what = "detached from " + Preview(s.Task)
	case bus.SortUnnext:
		what = "dropped from the next plan"
	case bus.SortUnignore:
		what = "plan work again"
	default:
		what = Preview(s.Action)
	}
	return what + " by " + Preview(s.By)
}

// planUnplannedSplit is the items as the section lists them, newest first:
// those still to sort, then the sorted ones.
func planUnplannedSplit(u bus.Unplanned) (open, sorted []bus.UnplannedItem) {
	items := slices.Clone(u.Items)
	slices.SortStableFunc(items, func(a, b bus.UnplannedItem) int {
		return cmp.Or(cmp.Compare(b.MergedAt, a.MergedAt), cmp.Compare(a.Key, b.Key))
	})
	for _, it := range items {
		if planSortDone(it.Sort) {
			sorted = append(sorted, it)
		} else {
			open = append(open, it)
		}
	}
	return open, sorted
}

// planUnplannedName is an item's name on its row and in the picker: its PR
// (#835), else its request's task.
func planUnplannedName(it bus.UnplannedItem) string {
	if it.PR > 0 {
		return "#" + strconv.Itoa(it.PR)
	}
	return Preview(it.Task)
}

// planUnplannedItems are the section's rows: a blank line, the header with
// its counts, the pass's notice, then the items; none with no item and no
// notice. d (shown) lists the sorted ones too.
func planUnplannedItems(p planState, rowW int, shown, unfolded bool) []ListItem {
	u := p.unplanned
	if len(u.Items) == 0 && u.Notice == "" {
		return nil
	}
	open, sorted := planUnplannedSplit(u)
	mark := GlyphSelect
	if unfolded {
		mark = GlyphDown
	}
	// One line, collapsed by default (board-v3-plan §5.2): the to-sort
	// count in the Attention role, so the fold never hides the person's sort.
	head := Line{{Text: mark + " ", Role: RoleText}, {Text: "Unplanned", Role: RoleText, Bold: true},
		{Text: fmt.Sprintf(" %s %d merged outside plan", GlyphNone, len(u.Items)), Role: RoleText}}
	if n := len(open); n > 0 {
		head = append(head, Seg{Text: " " + GlyphNone + " ", Role: RoleDim}, Seg{Text: fmt.Sprintf("%d to sort", n), Role: RoleAttention})
	}
	if n := len(sorted); n > 0 && unfolded {
		word := "d shows"
		if shown {
			word = "d folds"
		}
		head = append(head, Seg{Text: fmt.Sprintf(" %s %d sorted, %s", GlyphNone, n, word), Role: RoleDim})
	}
	if p.unplannedKept {
		head = append(head, Seg{Text: " " + GlyphNone + " a read failed: kept", Role: RoleMuted})
	}
	items := []ListItem{{}, {Key: planTabUnplanned + planUnplannedFoldKey, Line: FitLine(head, rowW), Wide: true, Selectable: true, Expanded: unfolded}}
	if u.Notice != "" {
		items = append(items, ListItem{Line: FitLine(Line{{Text: "  " + Preview(u.Notice), Role: RoleMuted}}, rowW)})
	}
	if !unfolded {
		return items
	}
	row := func(it bus.UnplannedItem) {
		l := Line{{Text: "  " + planUnplannedName(it), Role: RoleText, Bold: true}}
		switch {
		case it.Source == bus.UnplannedOffBus:
			if it.Title != "" {
				l = append(l, Seg{Text: " " + Preview(it.Title), Role: RoleText})
			}
			l = append(l, Seg{Text: "  off-bus", Role: RoleMuted})
		default:
			if it.PR > 0 {
				l = append(l, Seg{Text: " " + Preview(it.Task), Role: RoleText})
			}
			if e, ok := p.in.Board[it.Task]; ok && e.Owner != "" {
				l = append(l, Seg{Text: " (" + Preview(e.Owner) + ")", Role: RoleMuted})
			}
		}
		if it.Sort != nil {
			l = append(l, Seg{Text: " " + GlyphNone + " " + planSortWords(it.Sort), Role: RoleDim})
		}
		items = append(items, ListItem{Key: planTabUnplanned + it.Key, Line: FitLine(l, rowW), Selectable: true})
	}
	for _, it := range open {
		row(it)
	}
	if shown {
		for _, it := range sorted {
			row(it)
		}
	}
	return items
}

// planUnplannedOf is the item keyed key (pr:<n> or req:<task>).
func planUnplannedOf(p planState, key string) (bus.UnplannedItem, bool) {
	for _, it := range p.unplanned.Items {
		if it.Key == key {
			return it, true
		}
	}
	return bus.UnplannedItem{}, false
}

// planSelectedUnplanned is the selected row's item, when it is one.
func (m *Model) planSelectedUnplanned() (bus.UnplannedItem, bool) {
	key, ok := strings.CutPrefix(m.lists.plan.Selected(), planTabUnplanned)
	if !ok {
		return bus.UnplannedItem{}, false
	}
	return planUnplannedOf(m.snap.planState, key)
}

// planUnplannedFacts is the strip's line for a selected item (§B7): its
// PR, the request's branch or the off-bus head, when it merged, and its
// sort's record.
func planUnplannedFacts(p planState, it bus.UnplannedItem, now time.Time, width int) Line {
	sep := Seg{Text: " " + GlyphNone + " ", Role: RoleMuted}
	l := Line{{Text: planUnplannedName(it), Role: RoleText, Bold: true}}
	if it.Source == bus.UnplannedOffBus {
		l = append(l, sep, Seg{Text: "off-bus", Role: RoleText})
		if it.Head != "" {
			l = append(l, sep, Seg{Text: "head " + Preview(shortSHA(it.Head)), Role: RoleText})
		}
	} else {
		branch := ""
		if e, ok := p.in.Board[it.Task]; ok {
			branch = e.Branch
			if r := e.Request; branch == "" && r != nil {
				branch = r.Branch
			}
		}
		if it.PR > 0 {
			l = append(l, sep, Seg{Text: Preview(it.Task), Role: RoleText})
		}
		if branch != "" {
			l = append(l, sep, Seg{Text: Preview(branch), Role: RoleText})
		}
	}
	if it.MergedAt > 0 {
		l = append(l, sep, Seg{Text: "merged " + plan.Age(it.MergedAt, now) + " ago", Role: RoleText})
	}
	if s := it.Sort; s != nil {
		rec := planSortWords(s)
		if s.At > 0 {
			rec += " " + plan.Age(s.At, now) + " ago"
		}
		if s.Reason != "" {
			rec += ": " + Preview(s.Reason)
		}
		l = append(l, sep, Seg{Text: rec, Role: RoleText})
	}
	return FitLine(l, width)
}

// shortSHA is a head's first 7 characters.
func shortSHA(h string) string {
	if len(h) > 7 {
		return h[:7]
	}
	return h
}

// planAttachLine is the strip's line while a picks a task: what enter
// attaches to what, or that a task is to be picked.
func (m *Model) planAttachLine(width int) Line {
	it, _ := planUnplannedOf(m.snap.planState, m.ui.plan.attach)
	name := planUnplannedName(it)
	if it.Key == "" {
		name = Preview(m.ui.plan.attach)
	}
	text := "attach " + name + ": pick its task, enter attaches"
	if task, ok := strings.CutPrefix(m.lists.plan.Selected(), planTabTask); ok {
		text = "attach " + name + " to " + Preview(task) + "? enter attaches"
	}
	return FitLine(Line{{Text: text, Role: RoleText, Bold: true}, {Text: "  esc cancels", Role: RoleDim}}, width)
}

// planUnplannedKey takes a n x z, and enter and esc while a picks a task;
// done false leaves the key to the tab.
func (m *Model) planUnplannedKey(act Action) (tea.Cmd, bool) {
	if m.ui.plan.attach != "" {
		switch act {
		case ActEscape:
			m.ui.plan.attach = ""
			m.ui.flash, m.ui.flashErr = "attach cancelled", false
			return nil, true
		case ActPlanAttach, ActPlanNext, ActPlanIgnore, ActPlanUndo:
			m.ui.flash, m.ui.flashErr = "pick the task: enter attaches, esc cancels", false
			return nil, true
		}
		return nil, false
	}
	switch act {
	case ActPlanAttach, ActPlanNext, ActPlanIgnore, ActPlanUndo:
	default:
		return nil, false
	}
	it, ok := m.planSelectedUnplanned()
	if !ok {
		m.ui.flash, m.ui.flashErr = "a, n, x and z sort an UNPLANNED item: select one under the plan", false
		return nil, true
	}
	switch act {
	case ActPlanAttach:
		if why := m.planSortRefusal(); why != "" {
			m.ui.flash, m.ui.flashErr = why, true
			return nil, true
		}
		m.ui.plan.attach = it.Key
		m.planShowATask()
		m.selectFirstPlanTask()
		m.refresh()
		return nil, true
	case ActPlanNext:
		return m.sortUnplanned(bus.Sort{Action: bus.SortNext, Item: it.Key}, planUnplannedName(it)), true
	case ActPlanIgnore:
		return m.sortUnplanned(bus.Sort{Action: bus.SortIgnore, Item: it.Key}, planUnplannedName(it)), true
	}
	if !planSortDone(it.Sort) {
		m.ui.flash, m.ui.flashErr = planUnplannedName(it)+": not sorted, nothing to undo", false
		return nil, true
	}
	undo := bus.Sort{Item: it.Key}
	switch it.Sort.Action {
	case bus.SortAttach:
		undo.Action, undo.Task = bus.SortUnattach, it.Sort.Task
	case bus.SortNext:
		undo.Action = bus.SortUnnext
	default:
		undo.Action = bus.SortUnignore
	}
	return m.sortUnplanned(undo, planUnplannedName(it)), true
}

// planAttachTo is enter on a task row while a picks one: the attach.
func (m *Model) planAttachTo(task string) tea.Cmd {
	item := m.ui.plan.attach
	m.ui.plan.attach = ""
	name := Preview(item)
	if it, ok := planUnplannedOf(m.snap.planState, item); ok {
		name = planUnplannedName(it)
	}
	return m.sortUnplanned(bus.Sort{Action: bus.SortAttach, Item: item, Task: task}, name)
}

// planSortRefusal is why this busmon may not sort as the person: a stopped
// project, or an agent runs it (the sort carries the person's mark, which
// master may not change).
func (m *Model) planSortRefusal() string {
	if m.readOnly() {
		return readOnlyLine
	}
	return agentcaller.Refuse(context.Background(), m.env, m.cfg.ancestor, "sorting unplanned work", "busmon")
}

// sortMsg is the writer's answer to a sort.
type sortMsg struct {
	name    string
	s       bus.Sort
	changed bool
	err     error
}

// sortUnplanned writes s as the person, in a command; the outcome is said.
func (m *Model) sortUnplanned(s bus.Sort, name string) tea.Cmd {
	if why := m.planSortRefusal(); why != "" {
		m.ui.flash, m.ui.flashErr = why, true
		return nil
	}
	if m.ui.plan.sortBusy {
		m.ui.flash, m.ui.flashErr = "a sort is on its way: press again once it is said", false
		return nil
	}
	w, ctx := m.cfg.w, m.cfg.ctx
	if w == nil {
		return nil
	}
	if ctx == nil {
		ctx = context.Background()
	}
	s.By, s.Person = m.cfg.self, true
	m.ui.plan.sortBusy = true
	return func() tea.Msg {
		cc, cancel := context.WithTimeout(ctx, pollBudget)
		defer cancel()
		changed, err := w.SortUnplanned(cc, s)
		return sortMsg{name: name, s: s, changed: changed, err: err}
	}
}

// gotSort says a sort's outcome; the next poll shows it.
func (m *Model) gotSort(msg sortMsg) {
	m.ui.plan.sortBusy = false
	if msg.err != nil {
		m.ui.flash, m.ui.flashErr = msg.name+": "+Preview(msg.err.Error()), true
		return
	}
	what := planSortWords(&bus.UnplannedSort{Action: msg.s.Action, Task: msg.s.Task, By: "you"})
	if !msg.changed {
		what = "already " + what
	}
	m.ui.flash, m.ui.flashErr = msg.name+": "+what, false
}
