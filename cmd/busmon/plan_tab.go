package main

import (
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/netbja/agent-bus-monitor/plan"
)

// The Plan tab (plan-lifecycle §B, r6; busmon-three-tabs §5, §10): the
// lower panel's second tab. The plan's count and its stacked bar; the groups,
// each a row with its tasks' numbers under their state (redesign build plan
// §5.1), one open at a time (board-plan-chat-r3 §1.5); the rows of plan_rows.go;
// the selected row's facts and the keys in a strip under the list at every
// width but the narrow tier (the person, three-tabs Q1). f filters the list
// (§B7). p and P keep opening the drawer.

const (
	planTabTask  = "plan:" // a task's row: the prefix, then its id
	planTabFold  = "fold:" // a folded section's line: "done"
	planTabGroup = "grp:"  // a group's row: the prefix, then its id (board-v3-plan P2: a stop for j and k)
)

// planTabUI is the tab's own state, in busmon's memory only (§B3: never
// persisted): the task selected, whose group is the open one, and the filter.
type planTabUI struct {
	filter string // f on the tab (§B7)
	// last is the task selected, by id (board-plan-refinements §6.2): its
	// group is the open one; pending the one j or k moves to, which the
	// list does not hold until its group opens; order the tasks in the
	// drawn order, the folded groups' too (j and k).
	last, pending string
	order         []string
	// nav is j and k's stops in the drawn order (board-v3-plan P2): each
	// group's row, then its shown tasks, open or not (a task opens its group).
	nav []string
	// numbers are the tasks' numbers on each group's row, by its key (a click
	// on one selects its task).
	numbers map[string][]planNumber
	// attach is the UNPLANNED item a is attaching, while the person picks
	// its task among the rows (§A3, step 6c); sortBusy: a sort's write is
	// on its way.
	attach   string
	sortBusy bool
	// noInspector is L (board-v3-plan §5.2): the inspector hidden, at the
	// right and under the tree alike; unplannedOpen the Unplanned fold
	// opened by enter (collapsed by default).
	noInspector, unplannedOpen bool
}

// planFilter is §B7's filter, parsed: @agent (the role, exactly), the word
// ready, and words matched against the step, id and title; ANDed.
type planFilter struct {
	agents, words []string
	ready         bool
}

func parsePlanFilter(s string) planFilter {
	var f planFilter
	for _, w := range strings.Fields(strings.ToLower(s)) {
		switch {
		case w == "ready":
			f.ready = true
		case strings.HasPrefix(w, "@") && len(w) > 1:
			f.agents = append(f.agents, w[1:])
		default:
			f.words = append(f.words, w)
		}
	}
	return f
}

func (f planFilter) empty() bool { return len(f.agents) == 0 && len(f.words) == 0 && !f.ready }

// shows says whether the filter shows tr.
func (f planFilter) shows(tr planTabRow) bool {
	if f.ready && !plan.Ready(tr.r) {
		return false
	}
	for _, a := range f.agents {
		if !strings.EqualFold(tr.r.Task.Owner, a) && !(a == "you" && tr.person) {
			return false
		}
	}
	hay := strings.ToLower(tr.step + " " + tr.r.Task.ID + " " + tr.r.Task.Title)
	for _, w := range f.words {
		if !strings.Contains(hay, w) {
			return false
		}
	}
	return true
}

// planTabFrom keeps the rows the filter shows.
func planTabFrom(rows []planTabRow, f planFilter) []planTabRow {
	if f.empty() {
		return rows
	}
	var out []planTabRow
	for _, tr := range rows {
		if f.shows(tr) {
			out = append(out, tr)
		}
	}
	return out
}

// planUnblocks is the chain of same-group open tasks that wait on id, by
// step: "2 → 3" while each has one, "2, 4" where it branches (the longest
// chain first), at most 4 named, then +N.
func planUnblocks(ix planTabIndex, rows []plan.Row, id string) string {
	kidsOf := map[string][]string{}
	kids := func(of string) []string {
		if out, ok := kidsOf[of]; ok {
			return out
		}
		var out []string
		for _, r := range rows {
			if r.State != plan.Done && ix.group[r.Task.ID] == ix.group[of] && slices.Contains(r.Task.After, of) {
				out = append(out, r.Task.ID)
			}
		}
		kidsOf[of] = out
		return out
	}
	depthOf := map[string]int{} // memoized: a task listing every earlier one has exponentially many paths (foureyes)
	var depth func(string, int) int
	depth = func(of string, n int) int {
		if d, ok := depthOf[of]; ok {
			return d
		}
		best := 0
		if n > len(rows) {
			return 0
		}
		for _, k := range kids(of) {
			best = max(best, 1+depth(k, n+1))
		}
		depthOf[of] = best
		return best
	}
	names := func(ids []string) string {
		var out []string
		for i, k := range ids {
			if i == 4 {
				out = append(out, fmt.Sprintf("+%d", len(ids)-4))
				break
			}
			out = append(out, ix.label(k))
		}
		return strings.Join(out, ", ")
	}
	first := kids(id)
	if len(first) > 1 {
		slices.SortStableFunc(first, func(a, b string) int { return depth(b, 0) - depth(a, 0) })
		return names(first)
	}
	var chain []string
	for cur := first; len(cur) == 1 && len(chain) < 4; cur = kids(cur[0]) {
		chain = append(chain, ix.label(cur[0]))
		if next := kids(cur[0]); len(next) > 1 {
			return strings.Join(chain, " "+GlyphArrowR+" ") + " " + GlyphArrowR + " " + names(next)
		}
	}
	if more := kids(id); len(chain) == 4 && len(more) == 1 {
		if tail := depth(more[0], 0) + 1 - 4; tail > 0 {
			chain = append(chain, fmt.Sprintf("+%d", tail))
		}
	}
	return strings.Join(chain, " "+GlyphArrowR+" ")
}

// planTabWidths is the list's row width, the whole of it, and whether the
// strip goes under the list: every tier but the narrow one (three-tabs
// §10, the person's Q1).
func planTabWidths(lower int, tier Tier) (list int, detail bool) {
	return lower, tier != TierNarrow
}

// inspectorWidth is the inspector's width at the right of inner cells, the
// Board's and the Plan's: a quarter (board-v3-plan §3.1).
func inspectorWidth(inner int) int { return clamp(inner*25/100, 36, 56) }

// planInspectorWidth is the inspector's width and the tree's for a Plan
// row width lower (redesign build plan §5.1): the inspector at the right, the
// Board's width, one cell of gap, the tree the rest, while that leaves the
// columns their cells; else none at the right and the tree the whole width.
func planInspectorWidth(lower int) (insp, tree int, right bool) {
	insp = inspectorWidth(lower + listGutter)
	if tree = lower - insp - 1; tree+listGutter < planTableMin {
		return 0, lower, false
	}
	return insp, tree, true
}

// fillPlanTab fills the tab's list; lower is the row width (rowW of the
// lower frame).
func (m *Model) fillPlanTab(lower int) {
	s, l := &m.snap, &m.lists.plan
	l.SetRight(0) // the inspector's columns: only beside the active plan's tree, when it is wide enough (below)
	title := Line{{Text: "Plan", Role: RoleText}}
	if !s.planState.loaded || !s.planState.draft.has {
		m.ui.planDraft = false // D's choice needs both: a draft that comes later starts on the active plan
	}
	if m.planDraftShown() || !s.planState.loaded { // nothing to attach to: the picker ends
		m.ui.plan.attach = ""
	}
	if m.planDraftShown() { // the draft alone, or over the plan after D (onboarding §12.1, §12.2)
		m.fillPlanDraft(lower)
		return
	}
	if !s.planState.loaded {
		l.SetItems([]ListItem{{Line: Line{{Text: "no plan loaded (master: agentbus plan draft, the person's yes, then plan load)", Role: RoleMuted}}}})
		l.SetFrame(m.lowerTitle(PanelPlan, title), nil)
		l.SetFooter(nil)
		return
	}
	p := s.planState
	title = append(title, Seg{Text: " " + GlyphNone + " " + Preview(p.file.Plan), Role: RoleMuted})
	if m.ui.plan.filter != "" {
		title = append(title, Seg{Text: " " + GlyphNone + " filter: " + Preview(m.ui.plan.filter), Role: RoleMuted})
	}
	insp, tree, right := planInspectorWidth(lower)
	if m.ui.plan.noInspector || m.chatBeside() { // hidden, or the chat has the right of the screen: the strip under the tree
		right = false
	}
	if right { // the tree beside the inspector (board-v3-plan §5.2)
		lower = tree
	}
	l.SetItems(append(m.planTabItems(p, lower), planUnplannedItems(p, lower, m.ui.planDone, m.ui.plan.unplannedOpen)...)) // the UNPLANNED section under the plan (§A3)
	if sel, last := l.Selected(), planTabTask+m.ui.plan.last; m.ui.plan.last != "" && sel != last && (sel == "" || strings.HasPrefix(sel, planTabTask)) {
		l.Select(last) // the task kept by id, its group now open; selected already, the scroll stays (a wheel's, a pinned row's)
	}
	if l.Selected() == "" {
		m.selectFirstPlanTask()
	}
	label := Line{{Text: Preview(p.file.Plan) + " " + GlyphDown, Role: RoleMuted}} // the release selector, V (r7 §B10.6)
	if d := p.draft; d.has {                                                       // a draft waits over it (§12.2)
		text, waiting := draftBanner(d)
		if waiting {
			text = "waiting"
		}
		draft := Line{{Text: Preview(d.rec.Plan) + " draft " + text + "  ", Role: RoleMuted}}
		if draft.Width()+label.Width() > lower/3 {
			draft = Line{{Text: Preview(d.rec.Plan) + " draft  ", Role: RoleMuted}}
		}
		label = append(draft, label...)
	}
	l.SetFrame(m.lowerTitle(PanelPlan, title), label)
	if right {
		l.SetRight(insp + 1)
		l.SetBottom(0)
		l.SetFooter(nil)
		return
	}
	if _, strip := planTabWidths(lower, m.layout.Tier); strip && !m.ui.plan.noInspector {
		l.SetBottom(m.planStripRows())
		l.SetFooter(nil)
		return
	}
	l.SetBottom(0)
	if m.ui.plan.attach != "" { // the narrow tier: the picker's line on the border
		l.SetFooter(m.planAttachLine(max(0, lower-4)))
		return
	}
	l.SetFooter(nil) // the narrow tier: the keys are in the global footer (busmon-agy-p2-8)
}

// planFull: busmon is 120 columns wide or more, where the tab draws its
// columns' names, the agent to 14 cells, the full next facts and every key
// (§B7's tiers are busmon's width).
func (m *Model) planFull() bool { return m.pageWidth() >= 120 }

// selectFirstPlanTask selects the tab's first task row, else its first
// selectable item.
func (m *Model) selectFirstPlanTask() {
	l := &m.lists.plan
	for _, it := range l.items {
		if it.Selectable && strings.HasPrefix(it.Key, planTabTask) {
			l.Select(it.Key)
			return
		}
	}
	l.First()
}

// planTabItems are the tab's list (redesign build plan §5.1): a blank row, the
// header (the count and its bar, the Board's diagnosis, what waits for the
// person), the draft's banner when one waits, the columns' names, then one row
// per group with the open group's tasks under it in tree order. A plan whose states
// are all unknown keeps its plain list.
func (m *Model) planTabItems(p planState, lower int) []ListItem {
	ix := planTabIndexOf(p)
	rowW, wide := lower, lower+listGutter // a row's width inside the gutter; a wide line's
	mx := planMatrixOf(p, boardCardsOf(m.board))
	table := m.pageWidth() >= 100 // the eight columns; under it the groups' counts in words
	items := []ListItem{{}, {Line: planSummaryLine(p, mx, !table, wide), Wide: true}}
	in := m.diagInputOf()
	diag, stall := boardDiagnosis(in), planStall(in)
	if l := diagLine(diag, wide); l != nil { // the Board's own (redesign build plan §5.1)
		items = append(items, ListItem{Line: l, Wide: true})
	}
	if d := planAttentionLine(stall, wide); d != nil && !(diag.Cause == stall.Cause && slices.Equal(diag.IDs, stall.IDs)) { // a stall the diagnosis does not say (board-v3-plan §5.2)
		items = append(items, ListItem{Line: d, Wide: true})
	}
	if l := planYouLine(mx, m.youUnread(), wide); l != nil {
		items = append(items, ListItem{Line: l, Wide: true})
	}
	if l := planIssuesLine(mx, wide); l != nil {
		items = append(items, ListItem{Line: l, Wide: true})
	}
	// No read failed: the '?' rows wait for the ledger's first read
	// (busmon-states-unknown; the drawer said it, the tab says it now, r7 §B10.5).
	catching := p.catching && slices.ContainsFunc(p.rows, func(r plan.Row) bool { return r.State == plan.Unknown })
	if catching {
		items = append(items, ListItem{Line: Line{{Text: "reading the review ledger: states known in a moment", Role: RoleMuted}}, Wide: true})
	}
	if d := p.draft; d.has { // the draft's banner under the header (onboarding §12.2), enter its ask
		items = append(items, ListItem{}, ListItem{Key: planTabDraftAsk, Line: draftOverBanner(d, lower), Selectable: true})
	}
	items = append(items, ListItem{})
	m.ui.plan.numbers = nil
	f := parsePlanFilter(m.ui.plan.filter)
	paces := ownerPaces(m.snap.requests)
	extra := func(r plan.Row) { // the lines under a task: its progress, its parallel exception
		if l, ok := planProgressLine(r, m.snap.requests, paces, m.now); ok { // progress-line §3: not a row
			items = append(items, ListItem{Line: FitLine(append(Line{{Text: "      ", Role: RoleDim}}, l...), rowW)})
		}
		if why := planParallel(r, m.snap.requests); why != "" { // sibling-enforce §3: the exception, under its task
			items = append(items, ListItem{Line: FitLine(Line{{Text: "      ", Role: RoleDim}, {Text: "parallel: " + Preview(why), Role: RoleMuted}}, rowW)})
		}
	}
	if secs, unknownOnly := planSections(p.rows); unknownOnly {
		m.ui.plan.order, m.ui.plan.nav = nil, nil
		if !catching { // a catch-up is said above, never as a failed read
			items = append(items, ListItem{Line: Line{{Text: "a read failed: states unknown", Role: RoleMuted}}})
		}
		cols := planTabColsOf(p, ix, m.planFull())
		var unknown []plan.Row
		done := 0
		for _, sec := range secs {
			if sec.name == "DONE" {
				done += len(sec.rows)
			} else {
				unknown = append(unknown, sec.rows...)
			}
		}
		for _, tr := range planTabFrom(planTabRows(p, ix, unknown), f) {
			tr.step, tr.title = "", Preview(tr.r.Task.Title) // no group names them here: the whole title
			items = append(items, ListItem{Key: planTabTask + tr.r.Task.ID, Line: planTabLine(p, tr, cols, rowW), Selectable: true})
			m.ui.plan.order = append(m.ui.plan.order, tr.r.Task.ID)
			m.ui.plan.nav = append(m.ui.plan.nav, planTabTask+tr.r.Task.ID)
			extra(tr.r)
		}
		if done > 0 && !m.ui.planDone {
			items = append(items, planDoneFold(done))
		}
		return items
	}
	// The tasks each group shows: the filter's, the merged ones only after d.
	shown := map[string][]string{}
	hidden := 0
	var order []string
	for _, g := range mx.Groups {
		for _, id := range g.Tasks {
			t := mx.Tasks[id]
			if !f.shows(planTabRow{r: t.Row, step: strconv.Itoa(t.Step), title: ix.title[id], person: t.Row.Task.Owner == plan.Person}) {
				continue
			}
			if t.Stage == stageMerged && !m.ui.planDone {
				hidden++
				continue
			}
			shown[g.ID] = append(shown[g.ID], id)
			order = append(order, id)
		}
	}
	m.ui.plan.order = order
	sel := m.planSelectedTask(order)
	tier := planTierOf(m.pageWidth())
	cols := planRowColsOf(p, mx, m.planFull(), tier == planTierFull || tier == planTierDetailed && rowW >= 150)
	groupCols := planGroupColsOf(mx, wide)
	var eight planTable
	if table {
		eight = planTableOf(mx, m.width >= 120 && wide >= planTableMin, wide)
		items = append(items, ListItem{Line: planTableHead(mx, eight, wide), Wide: true}, ListItem{Line: planRule(wide), Wide: true})
		m.ui.plan.numbers = map[string][]planNumber{}
	}
	named := false // the task columns' names, once, over the first open group (from 120 columns)
	m.ui.plan.nav = nil
	for _, g := range mx.Groups {
		ids := shown[g.ID]
		if !f.empty() && len(ids) == 0 {
			continue // a group with no match is hidden (§B7)
		}
		if len(ids) > 0 { // a group with a task shown is a stop, enter its first task (board-v3-plan P2)
			m.ui.plan.nav = append(m.ui.plan.nav, planTabGroup+g.ID)
		}
		for _, id := range ids {
			m.ui.plan.nav = append(m.ui.plan.nav, planTabTask+id)
		}
		open := slices.Contains(ids, sel) // one group open, the selected task's (board-plan-chat-r3 §1.5)
		row := ListItem{Wide: true}
		if table {
			row.Line, m.ui.plan.numbers[planTabGroup+g.ID] = planTableRow(mx, g, open, eight, wide)
		} else {
			row.Line = planGroupRow(mx, g, open, groupCols, wide)
		}
		if len(ids) > 0 {
			row.Key, row.Selectable = planTabGroup+g.ID, true
		}
		items = append(items, row)
		if !open {
			continue
		}
		if m.planFull() && !named {
			items = append(items, ListItem{Line: planRowColumnsLine(cols, rowW)})
			named = true
		}
		conns := planConnectors(mx, ids)
		for _, id := range ids {
			items = append(items, ListItem{Key: planTabTask + id, Line: planTaskRow(p, mx, ix, mx.Tasks[id], conns[id], cols, rowW), Selectable: true})
			extra(mx.Tasks[id].Row)
		}
	}
	if hidden > 0 {
		items = append(items, planDoneFold(hidden))
	}
	return items
}

// planDoneFold is the line counting the merged tasks d shows.
func planDoneFold(n int) ListItem {
	return ListItem{Key: planTabFold + "done", Wide: true,
		Line: Line{{Text: GlyphSelect + " ", Role: RoleText}, {Text: fmt.Sprintf("DONE %d", n), Role: RoleText}, {Text: "  d shows", Role: RoleDim}}}
}

// planSelectedTask is the task the matrix keeps selected, by id (§6.2):
// the one j or k moved to, else the list's, else the last one selected,
// else the first; "" when the list's selection is not a task (the draft's
// banner, an UNPLANNED item) and none was. Its group is the open one.
func (m *Model) planSelectedTask(order []string) string {
	u := &m.ui.plan
	sel := u.pending
	u.pending = ""
	if sel == "" {
		sel, _ = strings.CutPrefix(m.lists.plan.Selected(), planTabTask)
	}
	if sel == "" || !slices.Contains(order, sel) {
		sel = u.last
	}
	if !slices.Contains(order, sel) {
		sel = ""
		if len(order) > 0 {
			sel = order[0]
		}
	}
	u.last = sel
	return sel
}

// planMove is j or k on the tree (r7 §B10.2; board-v3-plan P2): the next
// stop in the drawn order, a group's row or a task, a task opening its
// group (a group's row keeps the open group open); past the last stop the
// UNPLANNED section's line, and k from there back to the last stop. false
// leaves the key to the list (k on the first stop: the draft's banner
// above it).
func (m *Model) planMove(down bool) bool {
	l, nav := &m.lists.plan, m.ui.plan.nav
	key := l.Selected()
	i := slices.Index(nav, key)
	switch {
	case i >= 0 && down && i+1 < len(nav):
		m.planGo(nav[i+1])
	case i >= 0 && down:
		if first := m.planFirstUnplanned(); first != "" {
			l.Select(first)
		}
		return true // the last stop: j stays put
	case i > 0 && !down:
		m.planGo(nav[i-1])
	case i < 0 && !down && len(nav) > 0 && key == m.planFirstUnplanned():
		m.planGo(nav[len(nav)-1])
	default:
		return false
	}
	return true
}

// planGo selects the stop key: a task through pending (its group opens on
// the refresh, its row kept on its line), a group's row directly.
func (m *Model) planGo(key string) {
	l := &m.lists.plan
	id, ok := strings.CutPrefix(key, planTabTask)
	if !ok {
		l.Select(key)
		return
	}
	row := m.planGroupStop(key)
	line, drawn := l.lineOf(row)
	m.ui.plan.pending = id
	m.refresh()
	l.Select(planTabTask + m.ui.plan.last)
	if drawn {
		l.setLine(row, line, false)
	}
}

// planGroupStop is the row of the group the task's stop key is in, "" none.
func (m *Model) planGroupStop(key string) string {
	nav := m.ui.plan.nav
	for i := slices.Index(nav, key); i >= 0; i-- {
		if strings.HasPrefix(nav[i], planTabGroup) {
			return nav[i]
		}
	}
	return ""
}

// planFirstTask is the stop of a group row's first shown task; "" when key is
// no such row.
func (m *Model) planFirstTask(key string) string {
	nav := m.ui.plan.nav
	if i := slices.Index(nav, key); i >= 0 && i+1 < len(nav) && strings.HasPrefix(key, planTabGroup) && strings.HasPrefix(nav[i+1], planTabTask) {
		return nav[i+1]
	}
	return ""
}

// planGroupFolded: key is the row of a group enter or a click would open.
func (m *Model) planGroupFolded(key string) bool {
	return m.planFirstTask(key) != "" && m.planGroupStop(planTabTask+m.ui.plan.last) != key
}

// planClickGroup is a click on the item key (board-plan-chat-r3 §1.5): a
// folded group's row opens it and is selected, held in place (planHoldOpened); false
// for anything else, the open group's row included.
func (m *Model) planClickGroup(key string) bool {
	if !m.planGroupFolded(key) {
		return false
	}
	l := &m.lists.plan
	line, _ := l.lineOf(key)
	l.Select(key)
	first := m.planFirstTask(key)
	m.ui.plan.pending = strings.TrimPrefix(first, planTabTask)
	m.refresh()
	m.planHoldOpened(key, first, line)
	return true
}

// planClickNumber is a click on the group row key, x cells from the list's
// first: on a task's number it selects that task and opens its group, the row
// held; false anywhere else, and on a number whose task the filter hides.
func (m *Model) planClickNumber(key string, x int) bool {
	for _, n := range m.ui.plan.numbers[key] {
		if x >= n.x && x < n.x+n.w && slices.Contains(m.ui.plan.order, n.task) {
			m.planGo(planTabTask + n.task)
			return true
		}
	}
	return false
}

// planHoldOpened keeps the row of a group just opened, first its first task's
// stop, on line, where it was before: moved only by the least that brings
// that task on screen with it (r3 plan §1.5, amended). A list too short for
// both keeps the row.
func (m *Model) planHoldOpened(key, first string, line int) {
	l := &m.lists.plan
	below := l.index(first) - l.index(key) // the column header may come between
	l.setLine(key, max(0, min(line, l.rows()-1-below)), true)
}

// planFirstUnplanned is the UNPLANNED section's first selectable item's
// key, "" none.
func (m *Model) planFirstUnplanned() string {
	for _, it := range m.lists.plan.items {
		if it.Selectable && strings.HasPrefix(it.Key, planTabUnplanned) {
			return it.Key
		}
	}
	return ""
}

// planDraftKey is D's word on the tab (§12.2): the other plan it shows.
func planDraftKey(p planState) string {
	if p.draft.has && p.loaded {
		return "D draft " + Preview(p.draft.rec.Plan)
	}
	return ""
}

// planTabDetail is the strip under the tab's list, width cells wide: a
// rule, the selected row's facts, the keys; nil at the narrow tier. View
// reads it, so it follows the selection between two fills.
func (m *Model) planTabDetail(width int) []Line {
	if _, wide := planTabWidths(width, m.layout.Tier); wide && m.planDraftShown() {
		task, isTask := strings.CutPrefix(m.lists.plan.Selected(), planTabTask)
		if !isTask {
			task = "" // the banner: its question
		}
		return draftStrip(m.snap.planState.draft, task, width)
	}
	if _, wide := planTabWidths(width, m.layout.Tier); !wide || !m.snap.planState.loaded {
		return nil
	}
	lines := m.planInspectorLines(width)
	lines = lines[:min(len(lines), planDetailRows-1)] // the inspector's first lines: one model, two layouts (board-v3-plan §5.2)
	out := append([]Line{planRule(width)}, lines...)
	for len(out) < planDetailRows {
		out = append(out, nil)
	}
	return out // the keys are in the global footer (busmon-agy-p2-8); the timeline is on the task page (r7 §B10.3)
}

// planInspectorLines are the inspector's lines for the selection, each cut
// to width: at the right of the tree when it is wide enough, its first ones in the
// strip under it below (board-v3-plan §5.2, one model, two layouts). The
// picker, the draft's banner and an UNPLANNED item keep their own line.
func (m *Model) planInspectorLines(width int) []Line {
	it, unplanned := m.planSelectedUnplanned()
	switch {
	case m.ui.plan.attach != "": // a picks the task (§A3)
		return []Line{m.planAttachLine(width)}
	case m.lists.plan.Selected() == planTabDraftAsk: // the draft's banner: the question it asks
		return []Line{FitLine(draftQuestion(m.snap.planState.draft), width)}
	case unplanned: // an UNPLANNED item: its facts and its keys (§B7)
		return []Line{planUnplannedFacts(m.snap.planState, it, m.now, width)}
	}
	var out []Line
	for _, l := range m.planInspectorModel() {
		out = append(out, FitLine(l, width))
	}
	return out
}

// planInspectorModel is the inspector's lines, whole (board-v3-plan §5.2,
// Q3 A; master's Q1 A, 1797754603363-0): a task's two strip lines (where
// it is and its title; its agent, state, why, plan issues and Impact), then
// one line each for what it depends on, what it unblocks (planUnblocks),
// its Board column, done, whether a fact recorded it, and the paths it
// declares (claude-bp §5); a group's title,
// its counts and its blocked tasks. A field with no source draws no line.
func (m *Model) planInspectorModel() []Line {
	p := m.snap.planState
	if !p.loaded || m.planDraftShown() {
		return nil
	}
	sel := m.lists.plan.Selected()
	cards := boardCardsOf(m.board)
	mx := planMatrixOf(p, cards)
	if g, ok := strings.CutPrefix(sel, planTabGroup); ok {
		return planGroupInspector(mx, g)
	}
	id, ok := strings.CutPrefix(sel, planTabTask)
	if !ok {
		return nil
	}
	ix := planTabIndexOf(p)
	out := m.planStripLines(mx, ix, id)
	if out == nil {
		return nil
	}
	t := mx.Tasks[id]
	field := func(name, value string) Line {
		return Line{{Text: name + " ", Role: RoleMuted}, {Text: value, Role: RoleText}}
	}
	if after := t.Row.Task.After; len(after) > 0 {
		var names []string
		for _, dep := range after {
			names = append(names, planTaskLabel(mx, t.Group, dep))
		}
		out = append(out, field("depends on", strings.Join(names, ", ")))
	}
	if u := planUnblocks(ix, p.rows, id); u != "" {
		out = append(out, field("unblocks", u))
	}
	if col := planBoardColumn(t.Row, p, cards); col != "" {
		out = append(out, field("Board:", col))
	}
	if t.Row.State == plan.Done {
		rec := "derived, no fact recorded"
		if t.Row.Recorded {
			rec = "recorded"
		}
		out = append(out, field("done:", rec))
	}
	if paths := t.Row.Task.Paths; len(paths) > 0 { // the files it declares (claude-bp §5, request send --paths)
		out = append(out, field("paths", strings.Join(paths, ", ")))
	}
	return out
}

// planGroupInspector is a group's inspector: its title, its counts in words
// (its row's), and its blocked tasks when it has any.
func planGroupInspector(mx planMatrix, id string) []Line {
	i := slices.IndexFunc(mx.Groups, func(g planMatrixGroup) bool { return g.ID == id })
	if i < 0 {
		return nil
	}
	g := mx.Groups[i]
	counts := Line{{Text: fmt.Sprintf("%d/%d merged", g.Counts.N[stageMerged], len(g.Tasks)), Role: planStageRole(stageMerged)}}
	out := []Line{{{Text: Preview(g.Title), Role: RoleText, Bold: true}}, append(counts, planStageWords(g.Counts.N, " "+GlyphNone+" ")...)}
	var blocked []string
	for _, t := range g.Tasks {
		if mx.Tasks[t].Stage == stageBlocked {
			blocked = append(blocked, planTaskLabel(mx, g.ID, t))
		}
	}
	if len(blocked) > 0 {
		out = append(out, Line{{Text: "blocked ", Role: RoleText, Bold: true}, {Text: strings.Join(blocked, ", "), Role: RoleText}})
	}
	return out
}

// planBoardColumn is the Board column of the task's first card in
// planStage's order (board-v3-plan §6.1: the lowest boardPlace), "" when no
// card carries it.
func planBoardColumn(r plan.Row, p planState, cards map[string]boardCard) string {
	best := placeNone
	for _, k := range planCardKeys(r, p) {
		if cd, ok := cards[k]; ok {
			p := cd.Stage
			if cd.waits() { // drawn where its entry puts it
				p = cd.entryPlace()
			}
			best = min(best, p)
		}
	}
	switch best {
	case placeBlocked:
		return boardBlocked.String()
	case placeMerge:
		return boardMerge.String()
	case placeReview:
		return boardReview.String()
	case placeInProgress, placeOther:
		return boardInProgress.String()
	case placeQueued:
		return "Queue"
	case placeDone:
		return boardDone.String()
	}
	return ""
}

// planStripRows is the strip's height at every width: its rule and two
// lines (r7 §B10.3; busmon-agy-p2-8: no keys line, the footer has them).
func (m *Model) planStripRows() int { return planDetailRows }

// planTimelineLines is a timeline as n lines, width cells (§B7): one event
// a line, newest at the bottom, each with its age dim; "… N earlier" first
// when they do not fit; the wait on the person in attention, with how
// long; "no event yet" when there is none.
func planTimelineLines(evs []plan.Event, now time.Time, width, n int) []Line {
	out := make([]Line, n)
	if n == 0 {
		return out
	}
	if len(evs) == 0 {
		out[0] = Line{{Text: "no event yet", Role: RoleDim}}
		return out
	}
	var lines []Line
	if len(evs) > n {
		lines = append(lines, Line{{Text: fmt.Sprintf("%s %d earlier", GlyphEllipsis, len(evs)-(n-1)), Role: RoleDim}})
		evs = evs[len(evs)-(n-1):]
	}
	for _, e := range evs {
		age := plan.Age(e.At, now)
		if e.Kind == plan.EventWaiting { // §B2.1's exception (Q7): the one line in attention
			lines = append(lines, Line{{Text: "! " + planEventWords(e) + " " + age, Role: RoleAttention}})
			continue
		}
		lines = append(lines, Line{{Text: planEventGlyph(e.Kind) + " " + planEventWords(e), Role: RoleText}, {Text: "  " + age, Role: RoleDim}})
	}
	for i, l := range lines {
		out[i] = FitLine(l, width)
	}
	return out
}

// planEventGlyph is an event's mark (§B7): ◦ requested, ● accepted, ◇ PR
// opened, ◐ review asked, ✓ or ✗ a verdict, ■ merged, ● done; CI is in
// words, its mark a dot.
func planEventGlyph(k plan.EventKind) string {
	switch k {
	case plan.EventRequested:
		return GlyphSmallDot
	case plan.EventAccepted, plan.EventDone:
		return GlyphDotFull
	case plan.EventPR:
		return GlyphIdea
	case plan.EventReview:
		return GlyphHalfDot
	case plan.EventApproved:
		return GlyphDone
	case plan.EventRejected:
		return GlyphCross
	case plan.EventMerged:
		return GlyphSquare
	}
	return GlyphNone
}

// openPlanRow is enter on the tab: a task's page, a group folded or
// unfolded, the done rows shown, or the draft's ask.
func (m *Model) openPlanRow(key string) tea.Cmd {
	if task, ok := strings.CutPrefix(key, planTabTask); ok {
		if m.ui.plan.attach != "" && !m.planDraftShown() { // a's picker: enter attaches the item to this task (§A3)
			return m.planAttachTo(task)
		}
		if m.planDraftShown() { // a proposed task's page, never the active task of that id (onboarding §12.2)
			task = planDraftPage + task
		}
		return m.push(page{kind: ovPlanTask, key: task})
	}
	if key == planTabDraftAsk { // the draft's banner: its ask (onboarding §12.1)
		return m.pushAsk(m.snap.planState.draft.rec.Ask)
	}
	if key == planTabFold+"done" {
		m.ui.planDone = true
		m.refresh()
	}
	if first := m.planFirstTask(key); first != "" { // a group's row: its first shown task (board-v3-plan P2)
		folded := m.planGroupFolded(key)
		line, _ := m.lists.plan.lineOf(key)
		m.planGo(first)
		if folded { // it opened: its row stays where it was entered, its first task in view (board-plan-chat-r3 §1.5)
			m.planHoldOpened(key, first, line)
		}
	}
	if key == planTabUnplanned+planUnplannedFoldKey { // the Unplanned fold (board-v3-plan §5.2)
		m.ui.plan.unplannedOpen = !m.ui.plan.unplannedOpen
		m.refresh()
	}
	return nil
}

// planKey takes a panel act on the Plan tab (§B9), done false for the
// shell's own meaning: f its own filter, esc clears it.
func (m *Model) planKey(act Action) (tea.Cmd, bool) {
	if m.planDraftShown() || !m.snap.planState.loaded {
		return nil, false
	}
	if cmd, done := m.planUnplannedKey(act); done { // a n x z, and a's picker (§A3)
		return cmd, true
	}
	switch act {
	case ActPlanInspector: // L: the inspector hidden or shown (board-v3-plan §5.2)
		m.ui.plan.noInspector = !m.ui.plan.noInspector
		m.refresh()
		return nil, true
	case ActUp, ActDown: // the drawn order, group after group (r7 §B10.2)
		if m.planMove(act == ActDown) {
			return nil, true
		}
	case ActFilter:
		m.openLine(linePlanFilter, m.ui.plan.filter)
		return nil, true
	case ActEscape:
		if m.ui.plan.filter != "" {
			m.ui.plan.filter = ""
			m.refresh()
			return nil, true
		}
	}
	return nil, false
}

// togglePlanFull is P (and p): the Plan tab's renderer over the whole body,
// the Agents frame and the tabs gone, the tab it came from kept for esc;
// again, or esc, returns there (plan-lifecycle r7 §B10.5, §B10.7). No plan
// loaded: the flash says how to load one.
func (m *Model) togglePlanFull() {
	if m.ui.planFull {
		m.ui.planFull = false
		m.focusPanel(m.ui.planBack)
		m.refresh()
		return
	}
	if !m.snap.planState.loaded {
		m.ui.flash, m.ui.flashErr = "no plan loaded (master: agentbus plan draft, the person's yes, then plan load)", false
		return
	}
	m.ui.planBack = m.ui.focus
	if m.ui.planBack == PanelReleases {
		m.ui.planBack = PanelPlan
	}
	m.focusTab(PanelPlan)
	m.ui.planFull = true
	m.refresh()
}

// planFullLayout is l with the Plan in the whole body: from under the
// header (and its banner) to the input line, or the footer when none.
func planFullLayout(l shellLayout) shellLayout {
	if l.Tier == TierTooSmall {
		return l
	}
	top, bottom := l.belowHeader(), l.Footer.Y
	if l.Input.H > 0 {
		bottom = l.Input.Y
	}
	l.Tabs, l.Agents, l.AgentRows = Rect{}, Rect{}, 0
	l.Lower = Rect{0, top, l.Header.W, bottom - top}
	l.Active, l.Visible = PanelPlan, []PanelID{PanelPlan}
	return l
}
