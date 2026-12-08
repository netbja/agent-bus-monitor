package main

import (
	"fmt"
	"slices"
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
	planTabTask     = "plan:" // a task's row: the prefix, then its id
	planTabFold     = "fold:" // a folded section's line: "done"
	planTabGroupKey = "grp:"  // a group's header: the prefix, then its id ("" Other)
)

// planTabUI is the tab's own state, in busmon's memory only (§B3: never
// persisted): the groups folded or unfolded against their default, and the
// filter.
type planTabUI struct {
	toggled map[string]bool // a group's header key, folded against its default
	filter  string          // f on the tab (§B7)
	// attach is the UNPLANNED item a is attaching, while the person picks
	// its task among the rows (§A3, step 6c); sortBusy: a sort's write is
	// on its way.
	attach   string
	sortBusy bool
}

// folded: a finished group starts folded, every other open; enter on its
// header turns it the other way.
func (u planTabUI) folded(g planTabGroup) bool {
	return (g.state == plan.GroupDone) != u.toggled[g.key]
}

// setFolded folds or unfolds g.
func (u *planTabUI) setFolded(g planTabGroup, folded bool) {
	if u.toggled == nil {
		u.toggled = map[string]bool{}
	}
	u.toggled[g.key] = folded != (g.state == plan.GroupDone)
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

// planHeaderLines are the plan header's two lines (§B3): the plan, its
// bar (plain over the dim track), done/total and its stale or partial
// marks; then the ready, in-progress and for-you counts (ready and for you
// even at 0) and the Next line (§B6).
func planHeaderLines(p planState, ix planTabIndex, width int) []Line {
	done, total := plan.Count(p.rows)
	count := fmt.Sprintf("%d/%d", done, total)
	if p.partial {
		count += "?"
	}
	var marks []string
	if p.stale {
		marks = append(marks, "stale: master asks the drafter")
	}
	if p.partial {
		marks = append(marks, "a read failed: values kept")
	}
	name := Seg{Text: Truncate(Preview(p.file.Plan), max(4, width/3)), Role: RoleText, Bold: true}
	tail := Line{{Text: "  " + count, Role: RoleText}}
	if len(marks) > 0 {
		tail = append(tail, Seg{Text: "   " + strings.Join(marks, " "+GlyphNone+" "), Role: RoleMuted})
	}
	pct := 0.0
	if total > 0 {
		pct = float64(done) * 100 / float64(total)
	}
	indent := Width(name.Text) + 2
	barW := max(4, width-indent-tail.Width())
	first := append(append(Line{name, {Text: "  ", Role: RoleText}}, planBar(pct, barW, RoleText)...), tail...)
	ready, inHand, forYou := 0, 0, 0
	for _, r := range p.rows {
		switch {
		case plan.Ready(r):
			ready++
		case r.State == plan.Waiting:
			forYou++
		case plan.InHand(r):
			inHand++
		}
	}
	sep := Seg{Text: " " + GlyphNone + " ", Role: RoleMuted}
	second := Line{{Text: strings.Repeat(" ", indent), Role: RoleText}, {Text: fmt.Sprintf("%d ready", ready), Role: RoleText}}
	if inHand > 0 {
		second = append(second, sep, Seg{Text: fmt.Sprintf("%d in progress", inHand), Role: RoleText})
	}
	fy := Seg{Text: "for you", Role: RoleText}
	if forYou > 0 {
		fy.Role = RoleAttention
	}
	second = append(second, sep, Seg{Text: fmt.Sprintf("%d ", forYou), Role: RoleText}, fy, sep, Seg{Text: planNextText(ix, p.rows), Role: RoleText})
	return []Line{FitLine(first, width), FitLine(second, width)}
}

// planNextText is §B6's Next: the next free task and its owner; none free,
// the first upcoming task and what it waits on.
func planNextText(ix planTabIndex, rows []plan.Row) string {
	if r := plan.NextFree(rows); r != nil {
		return "Next: " + ix.label(r.Task.ID) + " " + GlyphArrowR + " " + planAgent(*r)
	}
	for _, r := range rows {
		if r.State == plan.Upcoming && len(r.WaitingOn) > 0 {
			return "Next: none free (" + ix.label(r.Task.ID) + " waits on " + ix.label(ix.openDeps(r)[0]) + ")"
		}
	}
	return "Next: none"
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

// planStripKeysV6 is the strip's keys (§B9), width cells: below 120
// columns of busmon (full false) enter, f, c and V; still too wide, V,
// then c, then f go, in that order. D's word stays while a draft waits.
func planStripKeysV6(p planState, width int, full bool) Line {
	type key struct{ k, what string }
	keys := []key{{"enter", "page"}, {"+ -", "priority"}, {"d", "done"}, {"f", "filter (@agent, ready)"}, {"c", "fold all"}, {"V", "releases"}}
	if !full {
		keys = []key{{"enter", "page"}, {"f", "filter"}, {"c", "fold all"}, {"V", "releases"}}
	}
	var draft []key
	if k := planDraftKey(p); k != "" {
		draft = []key{{"D", strings.TrimPrefix(k, "D ")}}
	}
	build := func(ks []key) Line {
		var l Line
		for i, k := range ks {
			if i > 0 {
				l = append(l, Seg{Text: "  ", Role: RoleDim})
			}
			l = append(l, Seg{Text: k.k, Role: RoleText, Bold: true}, Seg{Text: " " + k.what, Role: RoleDim})
		}
		return l
	}
	n := len(keys)
	for n > 1 && build(append(slices.Clone(keys[:n]), draft...)).Width() > width {
		n--
	}
	return FitLine(build(append(slices.Clone(keys[:n]), draft...)), width)
}

// planStripFacts is the strip's first line (§B7): a task's step, agent,
// state and what it unblocks, then the command when it waits for the
// person (§A6); a group header's next fact.
func (m *Model) planStripFacts(ix planTabIndex, width int) Line {
	p := m.snap.planState
	sel := m.lists.plan.Selected()
	sep := Seg{Text: " " + GlyphNone + " ", Role: RoleMuted}
	if id, ok := strings.CutPrefix(sel, planTabTask); ok {
		r, ok := ix.rows[id]
		if !ok {
			return nil
		}
		word, role, bold, _ := planTabWord(ix, r)
		l := Line{{Text: ix.label(id), Role: RoleText, Bold: true}, sep, {Text: planAgent(r), Role: RoleText}, sep, {Text: word, Role: role, Bold: bold}}
		if u := planUnblocks(ix, p.rows, id); u != "" {
			l = append(l, sep, Seg{Text: "unblocks " + u, Role: RoleText})
		}
		if cmd := plan.PersonCommand(r, p.forge); len(cmd) > 0 {
			l = append(l, sep, Seg{Text: "run: " + Preview(cmd[0]), Role: RoleText})
		}
		return FitLine(l, width)
	}
	if key, ok := strings.CutPrefix(sel, planTabGroupKey); ok {
		for _, g := range planTabGroupsOf(p, ix) {
			if g.id == key {
				f := planGroupFact(ix, g, m.now, false)
				return FitLine(Line{{Text: Preview(g.title), Role: RoleText, Bold: true}, sep, {Text: f, Role: RoleText}}, width)
			}
		}
	}
	return nil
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
	if l.Selected() == "" {                                                                      // the first task selected, not the first group header
		m.selectFirstPlanTask()
	}
	var label Line
	if d := p.draft; d.has { // a draft waits over it (§12.2)
		text, waiting := draftBanner(d)
		if waiting {
			text = "waiting"
		}
		label = Line{{Text: Preview(d.rec.Plan) + " draft " + text, Role: RoleMuted}}
		if label.Width() > lower/3 {
			label = Line{{Text: Preview(d.rec.Plan) + " draft", Role: RoleMuted}}
		}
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
	l.SetFooter(planStripKeysV6(p, max(0, lower-4), false)) // the narrow tier: the keys on the frame's border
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

// planTabItems are the tab's list: a blank row, the plan header, the
// draft's banner when one waits, the columns' names (from 120 columns),
// then the groups (or a plan's sections when it has none) with their rows.
func (m *Model) planTabItems(p planState, lower int) []ListItem {
	ix := planTabIndexOf(p)
	rowW := lower // a row's width inside the gutter
	items := []ListItem{{}}
	for _, h := range planHeaderLines(p, ix, lower+listGutter) {
		items = append(items, ListItem{Line: h, Wide: true})
	}
	if d := p.draft; d.has { // the draft's banner under the header (onboarding §12.2), enter its ask
		items = append(items, ListItem{}, ListItem{Key: planTabDraftAsk, Line: draftOverBanner(d, lower), Selectable: true})
	}
	items = append(items, ListItem{})
	full := m.planFull()
	cols := planTabColsOf(p, ix, full)
	if full {
		items = append(items, ListItem{Line: planTabColumnsLine(cols, rowW)})
	}
	f := parsePlanFilter(m.ui.plan.filter)
	paces := ownerPaces(m.snap.requests)
	row := func(tr planTabRow) {
		items = append(items, ListItem{Key: planTabTask + tr.r.Task.ID, Line: planTabLine(p, tr, cols, rowW), Selectable: true})
		if l, ok := planProgressLine(tr.r, m.snap.requests, paces, m.now); ok { // progress-line §3: not a row
			items = append(items, ListItem{Line: FitLine(append(Line{{Text: "      ", Role: RoleDim}}, l...), rowW)})
		}
		if why := planParallel(tr.r, m.snap.requests); why != "" { // sibling-enforce §3: the exception, under its task
			items = append(items, ListItem{Line: FitLine(Line{{Text: "      ", Role: RoleDim}, {Text: "parallel: " + Preview(why), Role: RoleMuted}}, rowW)})
		}
	}
	doneFold := func(n int) {
		if n > 0 && !m.ui.planDone {
			items = append(items, ListItem{Key: planTabFold + "done", Selectable: true, Wide: true,
				Line: Line{{Text: GlyphSelect + " ", Role: RoleText}, {Text: fmt.Sprintf("DONE %d", n), Role: RoleText}, {Text: "  d shows", Role: RoleDim}}})
		}
	}
	secs, unknownOnly := planSections(p.rows)
	if unknownOnly {
		items = append(items, ListItem{Line: Line{{Text: "a read failed: states unknown", Role: RoleMuted}}})
		var unknown, done []plan.Row
		for _, sec := range secs {
			if sec.name == "DONE" {
				done = sec.rows
			} else {
				unknown = append(unknown, sec.rows...)
			}
		}
		for _, tr := range planTabFrom(planTabRows(p, ix, unknown), f) {
			tr.step, tr.title = "", Preview(tr.r.Task.Title) // no group header names them here: the whole title
			row(tr)
		}
		doneFold(len(done))
		return items
	}
	if len(p.file.Groups) == 0 { // the sections, DONE folded until d shows it
		for _, sec := range planTabSections(ix, p.rows) {
			trs := planTabFrom(planTabRows(p, ix, sec.rows), f)
			if len(trs) == 0 {
				continue
			}
			if sec.name == "DONE" && !m.ui.planDone {
				doneFold(len(trs))
				continue
			}
			items = append(items, ListItem{Line: Line{{Text: fmt.Sprintf("%s %s  %d", GlyphDown, sec.name, len(trs)), Role: RoleText, Bold: true}}, Wide: true})
			for _, tr := range trs {
				row(tr)
			}
		}
		return items
	}
	groups := planTabGroupsOf(p, ix)
	per := planGroupScale(groups)
	titleW := 0
	for _, g := range groups {
		titleW = max(titleW, Width(Preview(g.title)))
	}
	titleW = min(titleW, max(8, lower/3))
	hidden := 0 // done rows of shown groups, folded under DONE
	for _, g := range groups {
		open, done := planTabFrom(g.open, f), planTabFrom(g.done, f)
		if !f.empty() && len(open)+len(done) == 0 {
			continue // a group with no match is hidden (§B7)
		}
		folded := m.ui.plan.folded(g)
		items = append(items, ListItem{Key: g.key, Line: planGroupHeader(ix, g, folded, per, titleW, lower+listGutter, full, m.now), Selectable: true, Wide: true})
		if folded {
			continue
		}
		for _, tr := range open {
			row(tr)
		}
		if g.state == plan.GroupDone || m.ui.planDone { // an unfolded finished group shows its tasks; a filter keeps d's choice
			for _, tr := range done {
				row(tr)
			}
		} else {
			hidden += len(done)
		}
	}
	doneFold(hidden)
	return items
}

// planTabSections splits a plan with no groups (§B2.3): NOW in hand, for
// you, blocked; APPROVED unchanged; NEXT the ready tasks, low priority
// last; LATER the waiting ones in dependency order, then unknown; DONE.
func planTabSections(ix planTabIndex, rows []plan.Row) []planSection {
	var now, approved, next, later, done []plan.Row
	for _, r := range rows {
		switch c := planOrderClass(r); {
		case r.State == plan.Done:
			done = append(done, r)
		case planApproved(r):
			approved = append(approved, r)
		case c <= 2:
			now = append(now, r)
		case c == 3:
			next = append(next, r)
		default:
			later = append(later, r)
		}
	}
	return []planSection{{"NOW", planTabOrder(ix, now)}, {"APPROVED", planTabOrder(ix, approved)}, {"NEXT", planTabOrder(ix, next)},
		{"LATER", planTabOrder(ix, later)}, {"DONE", done}}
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
	facts := m.planStripFacts(planTabIndexOf(m.snap.planState), width)
	keys := planStripKeysV6(m.snap.planState, width, m.planFull())
	it, unplanned := m.planSelectedUnplanned()
	switch {
	case m.ui.plan.attach != "": // a picks the task (§A3)
		facts = m.planAttachLine(width)
	case m.lists.plan.Selected() == planTabDraftAsk: // the draft's banner: the question it asks
		facts = FitLine(draftQuestion(m.snap.planState.draft), width)
	case unplanned: // an UNPLANNED item: its facts and its keys (§B7)
		facts, keys = planUnplannedFacts(m.snap.planState, it, m.now, width), planUnplannedKeys(it, width)
	}
	out := []Line{planRule(width), facts}
	if m.planTimelineShown() { // from 160 columns: the selected task's timeline (§B7, three-tabs §10)
		out = append(out, m.planStripTimeline(width)...)
	}
	return append(out, keys)
}

// planTimelineRows is the timeline's height in the strip from 160 columns:
// the strip's 6 lines less its rule, facts and keys.
const planTimelineRows = 3

// planTimelineShown: busmon is 160 columns wide or more, where the strip
// holds the selected task's timeline (three-tabs §10, the person's Q1).
func (m *Model) planTimelineShown() bool { return m.width >= 160 }

// planStripRows is the strip's height: 6 lines from 160 columns, else 3.
func (m *Model) planStripRows() int {
	if m.planTimelineShown() {
		return planDetailRows + planTimelineRows
	}
	return planDetailRows
}

// planStripTimeline is the selected task's timeline, planTimelineRows
// lines; blank for a group header, or with no plan's facts.
func (m *Model) planStripTimeline(width int) []Line {
	id, ok := strings.CutPrefix(m.lists.plan.Selected(), planTabTask)
	if !ok {
		return make([]Line, planTimelineRows)
	}
	for _, r := range m.snap.planState.rows {
		if r.Task.ID == id {
			return planTimelineLines(planTimeline(m.snap.planState, r), m.now, width, planTimelineRows)
		}
	}
	return make([]Line, planTimelineRows)
}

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
	if id, ok := strings.CutPrefix(key, planTabGroupKey); ok {
		for _, g := range planTabGroupsOf(m.snap.planState, planTabIndexOf(m.snap.planState)) {
			if g.id == id {
				m.ui.plan.setFolded(g, !m.ui.plan.folded(g))
			}
		}
		m.refresh()
		return nil
	}
	if key == planTabFold+"done" {
		m.ui.planDone = true
		m.refresh()
	}
	return nil
}

// planFoldAll is space on a group title (§B3; c until busmon-future Q2): every group folded, or every group unfolded
// when all are folded already.
func (m *Model) planFoldAll() {
	groups := planTabGroupsOf(m.snap.planState, planTabIndexOf(m.snap.planState))
	all := true
	for _, g := range groups {
		all = all && m.ui.plan.folded(g)
	}
	for _, g := range groups {
		m.ui.plan.setFolded(g, !all)
	}
	m.refresh()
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
	case ActPlanFoldAll: // space on a group title (the person's Q2: c is the chat)
		if !strings.HasPrefix(m.lists.plan.Selected(), planTabGroupKey) {
			m.ui.flash, m.ui.flashErr = "space on a group title folds every group", false
			return nil, true
		}
		m.planFoldAll()
		return nil, true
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
