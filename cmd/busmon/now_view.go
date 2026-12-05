package main

import (
	"cmp"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/netbja/agent-bus-monitor/bus"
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
	return nowInput{workInput: m.workInput(), asks: s.asks, merge: s.mergeQ, personGates: s.personGates, cmds: s.cmdHistory,
		self: m.cfg.self, acl: s.acl, noAccept: m.cfg.settings.NoAcceptAfter, noReply: m.cfg.settings.NoReplyAfter}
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

// nowCols are the columns a width keeps (§4.3, now-tab-readability): the
// state is never cut, the plain words take what is left; stage goes first,
// then the action keys, before the subject is cut; no prio column when no
// row has a priority, a glyph below 130 columns.
type nowCols struct {
	subject, owner, state, phrase, act, stage, prio, age int
}

const (
	nowOwnerW, nowStageW, nowAgeW = 11, 24, 5
	nowNarrowCols                 = 130 // §4.3, the directive's 130
	nowSubjectMin, nowPhraseMin   = 16, 24
)

// nowWidths are what the visible rows need: the widest subject, state,
// phrase and action keys, and whether any has a priority.
type nowWidths struct {
	subject, state, phrase, act int
	prio                        bool
}

// nowColsFor fits the columns to the list's width, on a terminal screen
// columns wide (the directive's 130 is the screen's: prio is a glyph below).
func nowColsFor(width, screen int, need nowWidths) nowCols {
	c := nowCols{owner: nowOwnerW, state: max(need.state, 5) + 1, stage: nowStageW, age: nowAgeW}
	if need.act > 0 {
		c.act = need.act + 3 // "→ " and a space
	}
	if need.prio {
		c.prio = 6
		if screen < nowNarrowCols {
			c.prio = 3
		}
	}
	fixed := func() int { return listGutter + c.owner + c.state + c.stage + c.act + c.prio + c.age }
	room := func() int { return width - fixed() - min(need.phrase+1, nowPhraseMin) }
	if room() < max(need.subject, nowSubjectMin) {
		c.stage = 0
	}
	if room() < max(need.subject, nowSubjectMin) {
		c.act = 0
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

// nowActions is a row's action keys as its column shows them: an "i …"
// acts in the drawer, so a closed row says enter first (i on a closed row
// is the input line).
func nowActions(r nowRow, open bool) string {
	if len(r.Actions) == 0 {
		return ""
	}
	a := strings.Join(r.Actions, " "+GlyphNone+" ")
	if !open && strings.HasPrefix(a, "i ") {
		a = "enter, " + a
	}
	return GlyphArrowR + " " + a
}

// nowLine is one row, exactly width cells, with the gutter left to the list.
func nowLine(r nowRow, c nowCols, mq bus.MergeQueueRecord, now time.Time, narrow, open bool) Line {
	role := nowSectionRole[r.Section]
	subject := Seg{Text: Fit(nowSectionGlyph[r.Section]+" "+Preview(nowScrub(r.Subject)), c.subject-1) + " ", Role: RoleText}
	l := Line{subject, col(r.Owner, c.owner, RoleMuted), col(r.State, c.state, role)}
	if c.phrase > 0 {
		l = append(l, col(Preview(r.Phrase), c.phrase, RoleText))
	}
	if c.act > 0 {
		l = append(l, col(nowActions(r, open), c.act, RoleAccent))
	}
	if c.stage > 0 {
		l = append(l, nowStage(r, mq, c.stage)...)
	}
	if c.prio > 0 {
		l = append(l, col(nowPrio(r.Prio, narrow), c.prio, RoleAttention))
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
	l := Line{{Text: "  ", Role: RoleDim}, col("subject", c.subject, RoleDim), col("owner", c.owner, RoleDim), col("state", c.state, RoleDim)}
	if c.phrase > 0 {
		l = append(l, col("what", c.phrase, RoleDim))
	}
	if c.act > 0 {
		l = append(l, col("next", c.act, RoleDim))
	}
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

// nowBanner is the health line over the list (the person: system alerts
// leave the task list): each system alert's words and age, "" none.
func nowBanner(rows []nowRow, now time.Time) string {
	var parts []string
	for _, r := range rows {
		if !r.System {
			continue
		}
		p := nowScrub(r.Subject)
		if r.Key != "master:down" && !r.At.IsZero() {
			p += " (" + humanAge(now.Sub(r.At)) + ")"
		}
		parts = append(parts, p)
	}
	return strings.Join(parts, " "+GlyphNone+" ")
}

// fillNow lays the Now list out: the health banner, its header, sections
// (Waiting's tasks grouped by blocker) and drawer.
func (m *Model) fillNow(width int) {
	l := &m.lists.now
	f := parseNowFilter(m.ui.now.filter)
	bySec := map[nowSection][]nowRow{}
	var need nowWidths
	for _, r := range m.nowM.Rows {
		if r.System || !f.shows(r) {
			continue
		}
		if r.Section == nowDone && !m.ui.now.done && !f.done {
			continue
		}
		bySec[r.Section] = append(bySec[r.Section], r)
	}
	// The columns fit the rows drawn: a folded section's or group's long
	// titles do not cut the plain words of the rows on screen.
	grouped := map[string]int{}
	for _, r := range bySec[nowWaiting] {
		if r.Blocker != "" {
			grouped[r.Blocker]++
		}
	}
	for sec, rows := range bySec {
		if m.ui.now.folded(sec) {
			continue
		}
		for _, r := range rows {
			if sec == nowWaiting && grouped[r.Blocker] >= 2 && !m.ui.now.groups[r.Blocker] {
				continue
			}
			need.subject = max(need.subject, Width(Preview(nowScrub(r.Subject)))+3)
			need.state = max(need.state, Width(r.State))
			need.phrase = max(need.phrase, Width(Preview(r.Phrase)))
			need.act = max(need.act, Width(nowActions(r, false))-2)
			need.prio = need.prio || r.Prio != ""
		}
	}
	c := nowColsFor(width, m.width, need)
	narrow := m.width < nowNarrowCols
	var items []ListItem
	if b := nowBanner(m.nowM.Rows, m.now); b != "" {
		items = append(items, ListItem{Key: nowBannerKey, Line: FitLine(Line{{Text: GlyphDotFull + " " + b, Role: RoleError, Bold: true}}, width-listGutter)})
	}
	open, drawerRows := 0, 0
	addRow := func(r nowRow) {
		items = append(items, ListItem{Key: r.Key, Selectable: true, Line: nowLine(r, c, m.snap.mergeQ, m.now, narrow, m.ui.now.drawer == r.Key),
			Expanded: m.ui.now.drawer == r.Key, Page: m.nowHasPage(r)})
		if m.ui.now.drawer == r.Key {
			for i, dl := range m.nowDrawer(r, width) {
				items = append(items, ListItem{Key: fmt.Sprintf("%s%s:%d", nowDrawerKey, r.Key, i), Line: dl})
				drawerRows++
			}
		}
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
		mark := GlyphDown
		if folded {
			mark = GlyphChoiceR
		}
		// Wide: the heading carries its own fold mark from the gutter's cell
		// (as the Plan's headers do); Expanded says it is open (the row hint).
		items = append(items, ListItem{Key: nowSecKey + s.String(), Selectable: true, Expanded: !folded, Wide: true, Line: Line{
			{Text: mark + " " + s.String(), Role: nowSectionRole[s], Bold: true}, {Text: fmt.Sprintf("  %d", len(rows)), Role: RoleMuted}}})
		if folded {
			continue
		}
		if s != nowWaiting {
			for _, r := range rows {
				addRow(r)
			}
			continue
		}
		// Waiting: the tasks of a blocker with two or more under one folded
		// line, "3 after cleaning-5", at the place of its first task.
		count := map[string]int{}
		for _, r := range rows {
			if r.Blocker != "" {
				count[r.Blocker]++
			}
		}
		drawn := map[string]bool{}
		for _, r := range rows {
			if count[r.Blocker] < 2 {
				addRow(r)
				continue
			}
			if !drawn[r.Blocker] {
				drawn[r.Blocker] = true
				opened := m.ui.now.groups[r.Blocker]
				gm := GlyphChoiceR
				if opened {
					gm = GlyphDown
				}
				items = append(items, ListItem{Key: nowGroupKey + r.Blocker, Selectable: true, Expanded: opened, Line: Line{
					{Text: gm + " " + strconv.Itoa(count[r.Blocker]) + " after " + r.Blocker, Role: RoleMuted}}})
			}
			if m.ui.now.groups[r.Blocker] {
				addRow(r)
			}
		}
	}
	if len(items) == 0 {
		items = []ListItem{{Line: Line{{Text: "nothing open", Role: RoleMuted}}}}
	}
	l.SetHeader(nowHeader(c))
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

// nowDrawer is the drawer's lines under r, at most three (the person,
// now-tab-readability): the last directive (else the sender's own idea, or
// the row's first record), the last reply (else the progress line, or the
// review's count), then the reply box with the keys. Enter on the row again
// opens its page, the whole history.
func (m *Model) nowDrawer(r nowRow, width int) []Line {
	in := width - listGutter - 2
	line := func(role Role, s string) Line {
		return Line{{Text: "  ", Role: RoleDim}, {Text: Fit(Preview(nowScrub(s)), in), Role: role}}
	}
	say := func(e bus.Event) string {
		first, _, _ := strings.Cut(e.Message, "\n")
		return fmt.Sprintf("%s %s%s%s: %s", humanAge(m.now.Sub(bus.IDTime(e.ID))), e.From, GlyphArrowR, e.Target, first)
	}
	// the last directive (a challenge only when the thread has none), then
	// the newest other entry not from its sender: the last reply
	var dir, rep *bus.Event
	thread := m.nowThread(r)
	for _, typ := range []string{"directive", bus.CmdChallenge} {
		for i := len(thread) - 1; i >= 0 && dir == nil; i-- {
			if thread[i].Type == typ {
				dir = &thread[i]
			}
		}
	}
	for i := len(thread) - 1; i >= 0 && rep == nil; i-- {
		if e := &thread[i]; e != dir && (dir == nil || e.From != dir.From) {
			rep = e
		}
	}
	var out []Line
	q := r.request
	switch {
	case r.Key == aclNowKey: // the drift's lines, escaped (acl-sync S5): two, else one and how many more
		t := aclText(m.snap.acl.Rep)
		if len(t) > 2 {
			t = []string{t[0], fmt.Sprintf("%s %d more lines: v opens its box", GlyphEllipsis, len(t)-1)}
		}
		for _, l := range t {
			out = append(out, Line{{Text: "  ", Role: RoleDim}, {Text: Fit(Preview(l), in), Role: RoleText}})
		}
		return append(out, m.nowBox(r, in))
	case dir != nil:
		out = append(out, line(RoleText, say(*dir)))
	case q != nil && q.Own != "": // status-summary §4.3: the sender's own idea (§9)
		out = append(out, line(RoleMuted, "own: "+q.Own))
	case q != nil && q.Tracked && q.Availability == "missing":
		out = append(out, line(RoleMuted, "body not retained"))
	case len(r.Records) > 0 && r.Records[0].Note != "" && r.Records[0].Note != r.Phrase:
		out = append(out, line(RoleMuted, r.Records[0].Note))
	}
	switch {
	case rep != nil:
		out = append(out, line(RoleText, say(*rep)))
	case q != nil && q.Tracked && q.State == "accepted": // progress-line §3 (§9)
		if l, ok := progressLine(*q, m.lists.reqView.paces[reqOwner(*q)], m.now); ok {
			out = append(out, append(Line{{Text: "  ", Role: RoleDim}}, l...))
		}
	case r.ReviewLine != "": // the model's words: the view never reads the count (§4.3, Q6)
		out = append(out, line(RoleText, r.ReviewLine))
	}
	return append(out, m.nowBox(r, in))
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

// nowBox is the reply box's line: the text while it has the cursor, else
// what i does on this row.
func (m *Model) nowBox(r nowRow, w int) Line {
	if m.ui.line == lineNowReply && m.ui.now.drawer == r.Key {
		s, cur := m.ui.edit, m.lineCur()
		return Line{{Text: "  " + GlyphPrompt + " ", Role: RoleAccent}, {Text: Fit(s[:cur]+"▏"+s[cur:], w-2), Role: RoleText}}
	}
	hint := "i reply to " + cmp.Or(r.Owner, "master") + " " + GlyphNone + " enter the whole history"
	if len(r.Actions) > 0 && strings.HasPrefix(r.Actions[0], "i ") {
		hint = r.Actions[0] + " " + GlyphNone + " enter the whole history"
	}
	switch {
	case nowMerge(r):
		hint = "a merge is not answered here: v opens it " + GlyphNone + " the typed yes merges"
	case r.Key == aclNowKey && r.Section == nowNeedsYou:
		hint = "the broker ACL is not answered here: v opens its box " + GlyphNone + " the typed yes applies the lines"
	case r.Key == aclNowKey:
		hint = "nothing here takes your yes: F5's Broker ACL row says what blocks it"
	case nowAsk(r) != "":
		hint = "i answer in your words " + GlyphNone + " ! picks an option " + GlyphNone + " enter the whole history"
	}
	return Line{{Text: "  " + GlyphPrompt + " ", Role: RoleDim}, {Text: Fit(hint, w-2), Role: RoleDim}}
}
