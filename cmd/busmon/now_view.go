package main

import (
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/netbja/agent-bus-monitor/bus"
	"github.com/netbja/agent-bus-monitor/internal/textfmt"
)

// The Now tab on screen (busmon-three-tabs §4.3-§4.7): the sections of
// nowOf's rows, one line each, a heading per section, an inline drawer under
// the selected row, and a filter of its own.

// nowUI is the Now tab's state: none of it is a setting (§8.4).
type nowUI struct {
	drawer  string              // the row whose drawer is open, "" none
	toggled map[nowSection]bool // a section folded or unfolded against its default (space)
	done    bool                // d: the Done section shown
	filter  string              // f: the tab's filter (§4.6)
	groups  map[string]bool     // Waiting's groups opened, by blocker (now-tab-readability: folded by default)
}

// nowFoldedByDefault: Waiting and Other open start folded (§4.2).
func nowFoldedByDefault(s nowSection) bool { return s == nowWaiting || s == nowOther }

// folded: a section's default, then space or enter on its heading against
// it; a filter opens every section by default (§4.6: r lands on every
// thread), and its heading still folds it.
func (u nowUI) folded(s nowSection) bool {
	return (nowFoldedByDefault(s) && u.filter == "") != u.toggled[s]
}

// setFilter is f's (and r's) filter; the folds start again from the
// defaults it gives.
func (u *nowUI) setFilter(f string) {
	u.filter, u.toggled = f, nil
}

// Now's list keys: a section heading, a drawer line, a Waiting group's
// heading, the health banner.
const (
	nowSecKey    = "sec:"
	nowDrawerKey = "drw:"
	nowGroupKey  = "grp:"
	nowBannerKey = "health"
)

// nowSectionGlyph is a row's mark by its section (§4.3).
var nowSectionGlyph = map[nowSection]string{
	nowNeedsYou: "!", nowAttention: GlyphDotFull, nowInProgress: GlyphHalfDot, nowWaiting: GlyphDotEmpty,
	nowOther: GlyphNone, nowDone: GlyphDone,
}

var nowSectionRole = map[nowSection]Role{
	nowNeedsYou: RoleAttention, nowAttention: RoleError, nowInProgress: RoleAccent, nowWaiting: RoleMuted,
	nowOther: RoleMuted, nowDone: RoleDone,
}

// nowInput is the snapshot's facts for nowOf: no read of its own (§8.4).
func (m *Model) nowInput() nowInput {
	s := m.snap
	in := nowInput{workInput: m.workInput(), asks: s.asks, merge: s.mergeQ, personGates: s.personGates, cmds: s.cmdHistory,
		self: m.cfg.self, acl: s.acl, noAccept: m.cfg.settings.NoAcceptAfter, noReply: m.cfg.settings.NoReplyAfter}
	in.promote = s.promote
	if o := s.baseOffer; o != nil && m.cfg.project != "" {
		in.baseOffer = o.Text()
	}
	if d := s.planState.draft; d.has {
		if _, waiting := draftBanner(d); waiting { // the draft waits the person's typed yes (busmon-future §4.2)
			in.draft = &d.rec
		}
	}
	return in
}

// nowFilter is §4.6's filter, parsed: its words and the rest of Activity's
// syntax (@agent, words, ANDed).
type nowFilter struct {
	all, between, done, notices bool
	agents, words               []string
}

func parseNowFilter(s string) nowFilter {
	var f nowFilter
	for _, w := range strings.Fields(strings.ToLower(s)) {
		switch {
		case w == "all":
			f.all = true
		case w == "between":
			f.between = true
		case w == "done":
			f.done = true
		case w == "notices":
			f.notices = true
		case strings.HasPrefix(w, "@") && len(w) > 1:
			f.agents = append(f.agents, w[1:])
		default:
			f.words = append(f.words, w)
		}
	}
	return f
}

// shows says whether the filter shows r.
func (f nowFilter) shows(r nowRow) bool {
	switch {
	case r.Notice && !f.notices:
		return false
	case r.Hidden && !f.all && !f.between && !f.notices:
		return false
	case f.between && !r.Between:
		return false
	case f.done && r.Section != nowDone:
		return false
	}
	for _, a := range f.agents {
		hit := strings.EqualFold(r.Owner, a)
		for _, rec := range r.Records {
			hit = hit || strings.EqualFold(rec.From, a) || strings.EqualFold(rec.To, a)
		}
		if !hit {
			return false
		}
	}
	text := strings.ToLower(strings.Join([]string{r.Key, r.Subject, r.Owner, r.State, r.Note}, " "))
	for _, w := range f.words {
		if !strings.Contains(text, w) {
			return false
		}
	}
	return true
}

// nowCols are the columns a width keeps (§4.3, busmon-future step 1b's
// order: task · state · detail · owner · age, then stage and prio when
// there is room): the state is never cut, the detail takes what is left;
// stage goes first before the task is cut; no prio column when no row has
// a priority, a glyph below 130 columns.
type nowCols struct {
	subject, state, phrase, owner, stage, prio, age int
}

const (
	nowOwnerW, nowStageW, nowAgeW = 11, 24, 5
	nowNarrowCols                 = 130 // §4.3, the directive's 130
	nowSubjectMin, nowPhraseMin   = 16, 24
)

// nowWidths are what the visible rows need: the widest task, state and
// detail, and whether any has a priority.
type nowWidths struct {
	subject, state, phrase int
	prio                   bool
}

// nowColsFor fits the columns to the list's width, on a terminal screen
// columns wide (the directive's 130 is the screen's: prio is a glyph below).
func nowColsFor(width, screen int, need nowWidths) nowCols {
	c := nowCols{owner: nowOwnerW, state: max(need.state, 5) + 1, stage: nowStageW, age: nowAgeW}
	if need.prio {
		c.prio = 6
		if screen < nowNarrowCols {
			c.prio = 3
		}
	}
	fixed := func() int { return listGutter + c.owner + c.state + c.stage + c.prio + c.age }
	room := func() int { return width - fixed() - min(need.phrase+1, nowPhraseMin) }
	if room() < max(need.subject, nowSubjectMin) {
		c.stage = 0
	}
	rest := width - fixed()
	c.subject = max(1, min(need.subject, rest-min(need.phrase+1, nowPhraseMin)))
	if c.subject < nowSubjectMin {
		c.subject = max(1, min(nowSubjectMin, rest))
	}
	c.phrase = max(0, rest-c.subject)
	return c
}

func nowPrio(p string, narrow bool) string {
	switch {
	case p == "high" && narrow:
		return GlyphUp
	case p == "low" && narrow:
		return GlyphDownArrow
	}
	return p
}

// nowActions is a row's action keys in words, joined (the drawer's keys
// line says them, with enter close).
func nowActions(r nowRow) string { return strings.Join(r.Actions, " "+GlyphNone+" ") }

// nowStateRole is a state word's colour (the person's rule, step 1b §7):
// orange only for what waits on him (Needs you), dim for a state that waits
// on someone else, ink otherwise, in every section; never blue, never the
// frame's violet (reviewer-codex).
func nowStateRole(r nowRow) Role {
	word, _, _ := strings.Cut(r.State, " ")
	switch {
	case r.Section == nowNeedsYou:
		return RoleAttention
	case word == "review", strings.HasPrefix(word, "wait"), word == "queued":
		return RoleDim
	}
	return RoleText
}

// phraseRestates says the row's words only repeat its state (step 1b §6):
// the detail column is then empty.
func phraseRestates(state, phrase string) bool { return nowDetail(state, phrase) == "" }

// nowRestate is the words a state already says: a phrase equal to one is
// empty, one starting with one keeps the rest.
var nowRestate = []struct{ state, words string }{
	{"review", "in review"}, {"accepted", "working"}, {"blocked", "blocked"}, {"ask", "asks you"},
	{"wait", "waits on you"}, {"merge", "ready to merge"}, {"queued", "queued"}, {nowUnclosed, "unclosed review"},
	{"failed", "dispatch failing"}, // busmon-agy-p1 item 4: the state says failed
}

// nowDetail is the detail column: the phrase, less what the state says.
// A merge row's bare "ready to merge" is "ready", the word the person reads
// in green.
func nowDetail(state, phrase string) string {
	word, _, _ := strings.Cut(state, " ") // "review 1/2" is review
	for _, r := range nowRestate {
		if r.state != word {
			continue
		}
		switch {
		case word == "merge" && phrase == r.words:
			return "ready"
		case phrase == r.words:
			return ""
		case strings.HasPrefix(phrase, r.words+", "):
			return strings.TrimPrefix(phrase, r.words+", ")
		case strings.HasPrefix(phrase, r.words+": "):
			return strings.TrimPrefix(phrase, r.words+": ")
		case strings.HasPrefix(phrase, r.words+" ") && word == "queued":
			return strings.TrimPrefix(phrase, r.words+" ")
		}
	}
	return phrase
}

// nowDetailLine is the detail cell, the word "ready" in green.
func nowDetailLine(detail string, w int) Line {
	before, after, ok := strings.Cut(Preview(detail), "ready")
	if !ok {
		return Line{col(Preview(detail), w, RoleText)}
	}
	l := Line{{Text: before, Role: RoleText}, {Text: "ready", Role: RoleOK}, {Text: after, Role: RoleText}}
	return cell(FitLine(l, max(0, w-1)), w)
}

// nowLine is one row, exactly width cells, with the gutter left to the list.
func nowLine(r nowRow, c nowCols, mq bus.MergeQueueRecord, now time.Time, narrow bool) Line {
	subject := Seg{Text: Fit(nowSectionGlyph[r.Section]+" "+Preview(nowScrub(r.Subject)), c.subject-1) + " ", Role: RoleText}
	l := Line{subject, col(r.State, c.state, nowStateRole(r))}
	if c.phrase > 0 {
		l = append(l, nowDetailLine(nowDetail(r.State, r.Phrase), c.phrase)...)
	}
	l = append(l, col(r.Owner, c.owner, RoleMuted))
	if c.stage > 0 {
		l = append(l, nowStage(r, mq, c.stage)...)
	}
	if c.prio > 0 {
		l = append(l, col(nowPrio(r.Prio, narrow), c.prio, RoleMuted))
	}
	age := ""
	if !r.At.IsZero() {
		age = humanAge(now.Sub(r.At))
	}
	return append(l, col(age, c.age, RoleDim))
}

// nowStage is the stage column: stageLine's build › review › merge, the
// request's own bright, without its age (the row has one); blank for a row
// with no stage.
func nowStage(r nowRow, mq bus.MergeQueueRecord, w int) Line {
	var l Line
	if r.request != nil {
		if sl, ok := stageLine(*r.request, mq, time.Time{}); ok {
			for _, seg := range sl {
				if seg.Text == "  " {
					continue
				}
				if l.Width() >= Width("build "+GlyphStage+" review "+GlyphStage+" merge") {
					break // the age follows the stages
				}
				l = append(l, seg)
			}
		}
	}
	return cell(append(l, Seg{Text: " "}), w)
}

// nowHeader is the column header for c.
func nowHeader(c nowCols) Line {
	l := Line{{Text: "  ", Role: RoleDim}, col("task", c.subject, RoleDim), col("state", c.state, RoleDim)}
	if c.phrase > 0 {
		l = append(l, col("detail", c.phrase, RoleDim))
	}
	l = append(l, col("owner", c.owner, RoleDim))
	if c.stage > 0 {
		l = append(l, col("stage", c.stage, RoleDim))
	}
	if c.prio > 0 {
		prio := "prio"
		if c.prio < 5 {
			prio = GlyphUp + GlyphDownArrow
		}
		l = append(l, col(prio, c.prio, RoleDim))
	}
	return append(l, col("age", c.age, RoleDim))
}

// nowHeadingLine is a section's heading (step 1b §3): bold, its fold mark,
// Needs you orange (it waits on the person), the others ink, a folded
// Waiting or Other open dim; the count dim, in the age column. width is the
// whole inner width (a Wide item).
func nowHeadingLine(s nowSection, n int, folded bool, width int) Line {
	mark, role := GlyphDown, RoleText
	if folded {
		mark = GlyphChoiceR
	}
	switch {
	case s == nowNeedsYou:
		role = RoleAttention
	case folded && (s == nowWaiting || s == nowOther):
		role = RoleDim
	}
	head := Seg{Text: mark + " " + s.String(), Role: role, Bold: true}
	count := strconv.Itoa(n)
	pad := max(2, width-nowAgeW-Width(head.Text)) // in the age column, where the rows' ages start
	return Line{head, {Text: strings.Repeat(" ", pad)}, {Text: count, Role: RoleDim}}
}

// attentionGroup is a Needs attention group's key (step 1b §5): its owner
// and its cause, the phrase up to its first ":".
func attentionGroup(owner, cause string) string { return "att:" + owner + "|" + cause }

// nowCause is a row's cause: its phrase up to the first ":".
func nowCause(r nowRow) string {
	cause, _, _ := strings.Cut(r.Phrase, ":")
	return strings.TrimSpace(cause)
}

// nowGroupOf is the group a row folds under, "" none: Waiting's blocker,
// or Needs attention's owner and cause.
func nowGroupOf(r nowRow) string {
	switch r.Section {
	case nowWaiting:
		return r.Blocker
	case nowAttention:
		if bus.ValidName(r.Owner) && nowCause(r) != "" {
			return attentionGroup(r.Owner, nowCause(r))
		}
	}
	return ""
}

// fillNow lays the Now list out: a blank line before each section heading,
// the sections (Waiting's tasks by blocker, Needs attention's by owner and
// cause, two or more under one line), the drawer under its row; the blank
// lines go first when the list does not fit (step 1b §2).
func (m *Model) fillNow(width int) {
	l := &m.lists.now
	f := parseNowFilter(m.ui.now.filter)
	bySec := map[nowSection][]nowRow{}
	for _, r := range m.nowM.Rows {
		if r.System || !f.shows(r) {
			continue
		}
		if r.Section == nowDone && !m.ui.now.done && !f.done {
			continue
		}
		bySec[r.Section] = append(bySec[r.Section], r)
	}
	count := map[string]int{}
	for _, s := range []nowSection{nowWaiting, nowAttention} {
		for _, r := range bySec[s] {
			if g := nowGroupOf(r); g != "" {
				count[g]++
			}
		}
	}
	grouped := func(r nowRow) string {
		if g := nowGroupOf(r); g != "" && count[g] >= 2 {
			return g
		}
		return ""
	}
	// The columns fit the rows drawn: a folded section's or group's long
	// titles do not cut the words of the rows on screen.
	var need nowWidths
	for sec, rows := range bySec {
		if m.ui.now.folded(sec) {
			continue
		}
		for _, r := range rows {
			if g := grouped(r); g != "" && !m.ui.now.groups[g] {
				continue
			}
			need.subject = max(need.subject, Width(Preview(nowScrub(r.Subject)))+3)
			need.state = max(need.state, Width(r.State))
			need.phrase = max(need.phrase, Width(Preview(nowDetail(r.State, r.Phrase))))
			need.prio = need.prio || r.Prio != ""
		}
	}
	c := nowColsFor(width, m.width, need)
	narrow := m.width < nowNarrowCols
	var items []ListItem
	open, drawerRows := 0, 0
	addRow := func(r nowRow) {
		items = append(items, ListItem{Key: r.Key, Selectable: true, Line: nowLine(r, c, m.snap.mergeQ, m.now, narrow),
			Expanded: m.ui.now.drawer == r.Key, Page: m.nowHasPage(r)})
		if m.ui.now.drawer == r.Key {
			for i, dl := range m.nowDrawer(r, width) {
				items = append(items, ListItem{Key: fmt.Sprintf("%s%s:%d", nowDrawerKey, r.Key, i), Line: dl})
				drawerRows++
			}
		}
	}
	groupLine := func(s nowSection, g string, rows []nowRow) Line {
		mark := GlyphChoiceR
		if m.ui.now.groups[g] {
			mark = GlyphDown
		}
		if s == nowWaiting {
			return Line{{Text: mark + " " + strconv.Itoa(len(rows)) + " after " + g, Role: RoleMuted}}
		}
		// Needs attention: owner · N items, then the newest row's state,
		// cause and the rest of its words, owner and age (step 1b §5).
		newest := rows[0]
		for _, r := range rows {
			if r.At.After(newest.At) {
				newest = r
			}
		}
		head := newest
		head.Subject = newest.Owner + " " + GlyphNone + " " + textfmt.Count(len(rows), "item")
		cause := nowCause(newest)
		if _, tail, ok := strings.Cut(newest.Phrase, ":"); ok && strings.TrimSpace(tail) != "" {
			cause += " " + GlyphNone + " " + strings.TrimSpace(tail)
		}
		head.Phrase = cause
		l := nowLine(head, c, m.snap.mergeQ, m.now, narrow)
		l[0].Text = strings.Replace(l[0].Text, nowSectionGlyph[s], mark, 1)
		return l
	}
	for s := nowNeedsYou; s <= nowDone; s++ {
		rows := bySec[s]
		if len(rows) == 0 {
			continue
		}
		if s != nowDone {
			open += len(rows)
		}
		folded := m.ui.now.folded(s)
		items = append(items, ListItem{}) // room to breathe (step 1b §2): never selected, dropped first
		// Wide: the heading carries its own fold mark from the gutter's cell
		// (as the Plan's headers do); Expanded says it is open (the row hint).
		items = append(items, ListItem{Key: nowSecKey + s.String(), Selectable: true, Expanded: !folded, Wide: true,
			Line: nowHeadingLine(s, len(rows), folded, width+listGutter)})
		if folded {
			continue
		}
		byGroup := map[string][]nowRow{}
		for _, r := range rows {
			if g := grouped(r); g != "" {
				byGroup[g] = append(byGroup[g], r)
			}
		}
		drawn := map[string]bool{}
		for _, r := range rows {
			g := grouped(r)
			if g == "" {
				addRow(r)
				continue
			}
			if !drawn[g] {
				drawn[g] = true
				items = append(items, ListItem{Key: nowGroupKey + g, Selectable: true, Expanded: m.ui.now.groups[g], Line: groupLine(s, g, byGroup[g])})
			}
			if m.ui.now.groups[g] {
				addRow(r)
			}
		}
	}
	if len(items) == 0 {
		items = []ListItem{{Line: Line{{Text: "nothing open", Role: RoleMuted}}}}
	}
	l.SetHeader(nowHeader(c))
	if len(items) > l.rows() { // the list does not fit: every blank line goes before anything scrolls
		kept := items[:0]
		for _, it := range items {
			if it.Selectable || it.Line.text() != "" {
				kept = append(kept, it)
			} else if strings.HasPrefix(it.Key, nowDrawerKey) {
				drawerRows--
			}
		}
		items = kept
	}
	l.keep = 0
	if m.ui.now.drawer != "" && l.Selected() == m.ui.now.drawer { // the open drawer stays in view under its row
		l.keep = drawerRows
	}
	l.SetItemsKeepLine(items)
	title := Line{{Text: "Now", Role: RoleText}}
	if m.ui.now.filter != "" {
		title = append(title, Seg{Text: " " + GlyphNone + " filter: " + m.ui.now.filter, Role: RoleAccent})
	}
	l.SetFrame(m.lowerTitle(PanelNow, title), Line{{Text: fmt.Sprintf("%d open", open), Role: RoleMuted}})
}

// nowRowByKey is the model's row keyed key.
func (m *Model) nowRowByKey(key string) (nowRow, bool) {
	for _, r := range m.nowM.Rows {
		if r.Key == key {
			return r, true
		}
	}
	return nowRow{}, false
}

// nowDrawer is the open row's drawer (step 1b §4), indented under the task
// column: at most 3 entries of its thread, each a dim header "from → to ·
// age" (the person is "you") and its text wrapped to 2 lines; with no
// thread, what the row knows (its own idea, a note, its progress, its
// review); then the row's keys, then a blank line.
func (m *Model) nowDrawer(r nowRow, width int) []Line {
	const indent = "    "
	in := max(10, width-listGutter-Width(indent))
	plain := func(role Role, s string) Line {
		return Line{{Text: indent}, {Text: Fit(Preview(nowScrub(s)), in), Role: role}}
	}
	var out []Line
	q := r.request
	if r.Key == aclNowKey { // the drift's lines, escaped (acl-sync S5): two, else one and how many more
		t := aclText(m.snap.acl.Rep)
		if len(t) > 2 {
			t = []string{t[0], fmt.Sprintf("%s %d more lines: v opens its box", GlyphEllipsis, len(t)-1)}
		}
		for _, l := range t {
			out = append(out, Line{{Text: indent}, {Text: Fit(Preview(l), in), Role: RoleText}})
		}
		return append(out, m.nowKeysLine(r, indent), nil)
	}
	thread := m.nowThread(r)
	// The last directive (a challenge only when the thread has none) first,
	// then the newest entries after it, three in all, oldest first.
	var picked []bus.Event
	dir := -1
	for _, typ := range []string{"directive", bus.CmdChallenge} {
		for i := len(thread) - 1; i >= 0 && dir < 0; i-- {
			if thread[i].Type == typ {
				dir = i
			}
		}
	}
	if dir >= 0 {
		picked = append(picked, thread[dir])
	}
	var rest []bus.Event
	for i := len(thread) - 1; i >= 0 && len(rest) < 3-len(picked); i-- {
		if i != dir && (dir < 0 || i > dir) {
			rest = append([]bus.Event{thread[i]}, rest...)
		}
	}
	picked = append(picked, rest...)
	for _, e := range picked {
		head := drawerFrom(e.From, m.cfg.self) + " " + GlyphArrowR + " " + drawerFrom(e.Target, m.cfg.self) + " " + GlyphNone + " " + humanAge(m.now.Sub(bus.IDTime(e.ID)))
		out = append(out, Line{{Text: indent}, {Text: Fit(Preview(head), in), Role: RoleDim}})
		text := wrapPlain(nowScrub(e.Message), in, RoleText, false)
		if len(text) > 2 {
			text = text[:2]
			text[1] = FitLine(append(text[1], Seg{Text: " " + GlyphEllipsis, Role: RoleDim}), in)
		}
		for _, tl := range text {
			out = append(out, append(Line{{Text: indent}}, tl...))
		}
	}
	if len(picked) == 0 {
		switch {
		case q != nil && q.Own != "": // status-summary §4.3: the sender's own idea (§9)
			out = append(out, plain(RoleMuted, "own: "+q.Own))
		case q != nil && q.Tracked && q.Availability == "missing":
			out = append(out, plain(RoleMuted, "body not retained"))
		case len(r.Records) > 0 && r.Records[0].Note != "" && r.Records[0].Note != r.Phrase:
			out = append(out, plain(RoleMuted, r.Records[0].Note))
		}
		switch {
		case q != nil && q.Tracked && q.State == "accepted": // progress-line §3 (§9)
			if l, ok := progressLine(*q, m.lists.reqView.paces[reqOwner(*q)], m.now); ok {
				out = append(out, append(Line{{Text: indent}}, l...))
			}
		case r.ReviewLine != "": // the model's words: the view never reads the count (§4.3, Q6)
			out = append(out, plain(RoleText, r.ReviewLine))
		}
	}
	return append(out, m.nowKeysLine(r, indent), nil)
}

// drawerFrom is a party's name in a drawer header: the person is "you".
func drawerFrom(name, self string) string {
	if name != "" && name == self {
		return "you"
	}
	return name
}

// nowKeysLine is the drawer's last line: the keys that act on the row, the
// key letters in the accent, the words dim, enter close last; while the
// person types a reply (i), the box.
func (m *Model) nowKeysLine(r nowRow, indent string) Line {
	if m.ui.line == lineNowReply && m.ui.now.drawer == r.Key {
		s, cur := m.ui.edit, m.lineCur()
		return Line{{Text: indent + GlyphPrompt + " ", Role: RoleAccent}, {Text: s[:cur] + "▏" + s[cur:], Role: RoleText}}
	}
	var ks [][2]string
	switch {
	case nowAsk(r) != "":
		ks = append(ks, [2]string{"!", "answer"})
	case nowMerge(r):
		ks = append(ks, [2]string{"m", "merge"})
	case r.Key == aclNowKey:
		ks = append(ks, [2]string{"v", "open its box"})
	case nowPromote(r):
		ks = append(ks, [2]string{"v", "type yes to promote"})
	}
	if nowWithAgent(r) {
		if r.Section == nowAttention {
			ks = append(ks, [2]string{"w", "nudge"})
		}
		ks = append(ks, [2]string{"c", "reply"}, [2]string{"i", "reply here"})
	}
	if r.Key != aclNowKey && !nowPromote(r) && m.nowHasPage(r) {
		ks = append(ks, [2]string{"v", "page"})
	}
	ks = append(ks, [2]string{"enter", "close"})
	l := Line{{Text: indent}}
	for i, k := range ks {
		if i > 0 {
			l = append(l, Seg{Text: " " + GlyphNone + " ", Role: RoleDim})
		}
		l = append(l, Seg{Text: k[0], Role: RoleAccent}, Seg{Text: " " + k[1], Role: RoleDim})
	}
	return l
}

// requestFacts are a tracked request's diagnostics, as its page says them
// (tracking.go): what it waits on, its delivery, its attempts, its body.
func requestFacts(r request, now time.Time) []string {
	next, _ := nextAction(r, now)
	facts := []string{next}
	if r.Own != "" { // status-summary §4.3: the sender's own idea, in plain sight (§9: the Requests row's)
		facts = append(facts, "own: "+Preview(r.Own))
	}
	facts = append(facts, deliveryWords(r.Delivery))
	if r.Attempts > 1 {
		facts = append(facts, fmt.Sprintf("%d delivery attempts", r.Attempts))
	}
	if av := availabilityWords(r.Availability); av != "" {
		facts = append(facts, av)
	}
	return facts
}

func cmpList(xs []string) string {
	if len(xs) == 0 {
		return "none"
	}
	return strings.Join(xs, ", ")
}

// nowThread is the cmd entries of r's thread, oldest first: its request's
// thread, its threads' ids (busmon's retained cmd stream, §4.4).
func (m *Model) nowThread(r nowRow) []bus.Event {
	ids := map[string]bool{}
	if r.request != nil && r.request.Thread != "" {
		ids[r.request.Thread] = true
	}
	for _, rec := range r.Records {
		if rec.Kind == "thread" || rec.Kind == "gate" {
			ids[rec.ID] = true
		}
	}
	var out []bus.Event
	for _, e := range m.snap.cmdHistory {
		if e.Kind == "cmd" && (ids[e.ID] || ids[e.Ref]) {
			out = append(out, e)
		}
	}
	return out
}

// nowAsk is r's open ask, "" none.
func nowAsk(r nowRow) string {
	for _, rec := range r.Records {
		if rec.Kind == "ask" {
			return rec.ID
		}
	}
	return ""
}

func nowMerge(r nowRow) bool {
	return slices.ContainsFunc(r.Records, func(rec nowRecord) bool { return rec.Kind == "merge" })
}
