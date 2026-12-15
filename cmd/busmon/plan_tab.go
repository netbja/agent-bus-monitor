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
// lower panel's second tab. A two-line plan header (the bar, then ready,
// in progress, for you and the Next task); the groups, each a header with
// its next fact that enter folds and c folds all; the rows of plan_rows.go;
// the selected row's facts and the keys in a strip under the list at every
// width but the narrow tier (the person, three-tabs Q1). f filters the list
// (§B7). p and P keep opening the drawer.

const (
	planTabTask = "plan:" // a task's row: the prefix, then its id
	planTabFold = "fold:" // a folded section's line: "done"
)

// planTabUI is the tab's own state, in busmon's memory only (§B3: never
// persisted): the groups folded or unfolded against their default, and the
// filter.
type planTabUI struct {
	all    bool   // space: every group open, else only the selected task's (r7 §B10.2)
	filter string // f on the tab (§B7)
	// last is the task selected, by id (board-plan-refinements §6.2): its
	// group is the open one; pending the one j or k moves to, which the
	// list does not hold until its group opens; order the tasks in the
	// drawn order, every group open (j and k).
	last, pending string
	order         []string
	// attach is the UNPLANNED item a is attaching, while the person picks
	// its task among the rows (§A3, step 6c); sortBusy: a sort's write is
	// on its way.
	attach   string
	sortBusy bool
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

// fillPlanTab fills the tab's list; lower is the row width (rowW of the
// lower frame).
func (m *Model) fillPlanTab(lower int) {
	s, l := &m.snap, &m.lists.plan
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
	l.SetItems(append(m.planTabItems(p, lower), planUnplannedItems(p, lower, m.ui.planDone)...)) // the UNPLANNED section under the plan (§A3)
	if sel := l.Selected(); m.ui.plan.last != "" && (sel == "" || strings.HasPrefix(sel, planTabTask)) {
		l.Select(planTabTask + m.ui.plan.last) // the task kept by id, its group now open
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
	if _, strip := planTabWidths(lower, m.layout.Tier); strip {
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
func (m *Model) planFull() bool { return m.width >= 120 }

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

// planTabItems are the tab's list (board-plan PR E): a blank row, the
// header (the segmented bar, the diagnosis, the For you line), the draft's
// banner when one waits, the stage columns' names, then one row per group
// with the open groups' tasks under it in tree order. A plan whose states
// are all unknown keeps its plain list.
func (m *Model) planTabItems(p planState, lower int) []ListItem {
	ix := planTabIndexOf(p)
	rowW, wide := lower, lower+listGutter // a row's width inside the gutter; a wide line's
	mx := planMatrixOf(p, boardCardsOf(m.board))
	diag := planDiagnosis(m.diagInputOf())
	items := []ListItem{{}, {Line: planHeaderBar(p, mx, wide), Wide: true}}
	if d := diagLine(diag, wide); d != nil { // the Board's sentence, the plan's scope (board-plan-refinements §5)
		items = append(items, ListItem{Line: d, Wide: true})
	}
	items = append(items, ListItem{Line: planForYouLine(mx, diag, planOutside(m.board, mx), wide), Wide: true})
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
		m.ui.plan.order = nil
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
	lay := planLayoutOf(planTierOf(m.width), wide)
	if lay.tier > planTierNarrow {
		items = append(items, ListItem{Line: planColumnsLine(mx.Counts, lay, planBoldCol(diag), wide), Wide: true})
	}
	cols := planRowColsOf(p, mx, m.planFull(), lay.tier == planTierFull || lay.tier == planTierDetailed && rowW >= 150)
	named := false // the task columns' names, once, over the first open group (from 120 columns)
	for _, g := range mx.Groups {
		ids := shown[g.ID]
		if !f.empty() && len(ids) == 0 {
			continue // a group with no match is hidden (§B7)
		}
		open := len(ids) > 0 && (m.ui.plan.all || slices.Contains(ids, sel))
		items = append(items, ListItem{Line: planGroupRow(mx, g, lay, open, m.now, wide), Wide: true})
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

// planOutside counts the For you items no task of this plan carries (§6.1:
// "N outside this plan").
func planOutside(b boardModel, mx planMatrix) int {
	in := map[string]bool{}
	for _, t := range mx.Tasks {
		for _, a := range t.Attn {
			in[a.Key] = true
		}
	}
	n := 0
	for _, it := range b.Cols[boardForYou] {
		for _, c := range it.Cards {
			for _, a := range c.Attn {
				if !in[a.Key] {
					n++
					in[a.Key] = true
				}
			}
		}
	}
	return n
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

// planMove is j or k on a task (r7 §B10.2): the next task in the drawn
// order, group after group, its group opening; past the last task the
// UNPLANNED section's first item, and k from there back to the last task.
// false leaves the key to the list (k on the first task: the draft's
// banner above it).
func (m *Model) planMove(down bool) bool {
	l, order := &m.lists.plan, m.ui.plan.order
	key := l.Selected()
	id, isTask := strings.CutPrefix(key, planTabTask)
	i := slices.Index(order, id)
	switch {
	case isTask && i >= 0 && down && i+1 < len(order):
		m.ui.plan.pending = order[i+1]
	case isTask && i >= 0 && down:
		for _, it := range l.items {
			if it.Selectable && strings.HasPrefix(it.Key, planTabUnplanned) {
				l.Select(it.Key)
				return true
			}
		}
		return true // the last task: j stays put
	case isTask && i > 0 && !down:
		m.ui.plan.pending = order[i-1]
	case !isTask && !down && len(order) > 0 && key == m.planFirstUnplanned():
		m.ui.plan.pending = order[len(order)-1]
	default:
		return false
	}
	m.refresh()
	m.lists.plan.Select(planTabTask + m.ui.plan.last)
	return true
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
	var lines []Line
	it, unplanned := m.planSelectedUnplanned()
	switch {
	case m.ui.plan.attach != "": // a picks the task (§A3)
		lines = []Line{m.planAttachLine(width)}
	case m.lists.plan.Selected() == planTabDraftAsk: // the draft's banner: the question it asks
		lines = []Line{FitLine(draftQuestion(m.snap.planState.draft), width)}
	case unplanned: // an UNPLANNED item: its facts and its keys (§B7)
		lines = []Line{planUnplannedFacts(m.snap.planState, it, m.now, width)}
	default: // a task: where it is, its title, its state and why, its Impact (r7 §B10.3)
		if id, ok := strings.CutPrefix(m.lists.plan.Selected(), planTabTask); ok {
			p := m.snap.planState
			lines = m.planStripLines(planMatrixOf(p, boardCardsOf(m.board)), planTabIndexOf(p), id, width)
		}
	}
	out := append([]Line{planRule(width)}, lines...)
	for len(out) < planDetailRows {
		out = append(out, nil)
	}
	return out // the keys are in the global footer (busmon-agy-p2-8); the timeline is on the task page (r7 §B10.3)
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
	return nil
}

// planKey takes a panel act on the Plan tab (§B9), done false for the
// shell's own meaning: c folds all, f its own filter, esc clears it.
func (m *Model) planKey(act Action) (tea.Cmd, bool) {
	if m.planDraftShown() || !m.snap.planState.loaded {
		return nil, false
	}
	if cmd, done := m.planUnplannedKey(act); done { // a n x z, and a's picker (§A3)
		return cmd, true
	}
	switch act {
	case ActPlanFoldAll: // space: every group open, again the selected task's alone (r7 §B10.7)
		m.ui.plan.all = !m.ui.plan.all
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
	l.Tabs, l.Agents, l.ForYou, l.AgentRows, l.ForYouRows = Rect{}, Rect{}, Rect{}, 0, 0
	l.Lower = Rect{0, top, l.Header.W, bottom - top}
	l.Active, l.Visible = PanelPlan, []PanelID{PanelPlan}
	return l
}
