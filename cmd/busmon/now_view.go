package main

import (
	"cmp"
	"fmt"
	"slices"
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

// Now's list keys: a section heading, a drawer line.
const (
	nowSecKey    = "sec:"
	nowDrawerKey = "drw:"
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

// nowCols are the columns a width keeps (§4.3): stage goes first, then note,
// before the subject is cut; below 130 columns prio is a glyph.
type nowCols struct {
	subject, owner, state, stage, note, prio, age int
}

const (
	nowOwnerW, nowStateW, nowStageW, nowNoteW, nowAgeW = 11, 13, 24, 26, 5
	nowNarrowCols                                      = 130 // §4.3, the directive's 130
	nowSubjectMin                                      = 16
)

// nowColsFor fits the columns to the list's width for subjects needing
// need cells, on a terminal screen columns wide (the directive's 130 is the
// screen's: prio is a glyph below it).
func nowColsFor(width, screen, need int) nowCols {
	c := nowCols{owner: nowOwnerW, state: nowStateW, stage: nowStageW, note: nowNoteW, prio: 6, age: nowAgeW}
	if screen < nowNarrowCols {
		c.prio = 3
	}
	fixed := func() int { return listGutter + c.owner + c.state + c.stage + c.note + c.prio + c.age }
	if width-fixed() < max(need, nowSubjectMin) {
		c.stage = 0
	}
	if width-fixed() < max(need, nowSubjectMin) {
		c.note = 0
	}
	c.subject = max(1, width-fixed())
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

// nowLine is one row, exactly width cells, with the gutter left to the list.
func nowLine(r nowRow, c nowCols, mq bus.MergeQueueRecord, now time.Time, narrow bool) Line {
	role := nowSectionRole[r.Section]
	subject := Seg{Text: Fit(nowSectionGlyph[r.Section]+" "+Preview(r.Subject), c.subject-1) + " ", Role: RoleText}
	l := Line{subject, col(r.Owner, c.owner, RoleMuted), col(r.State, c.state, role)}
	if c.stage > 0 {
		l = append(l, nowStage(r, mq, c.stage)...)
	}
	if c.note > 0 {
		l = append(l, col(Preview(r.Note), c.note, RoleMuted))
	}
	age := ""
	if !r.At.IsZero() {
		age = humanAge(now.Sub(r.At))
	}
	l = append(l, col(nowPrio(r.Prio, narrow), c.prio, RoleAttention), col(age, c.age, RoleDim))
	return l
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
	if c.stage > 0 {
		l = append(l, col("stage", c.stage, RoleDim))
	}
	if c.note > 0 {
		l = append(l, col("note", c.note, RoleDim))
	}
	prio := "prio"
	if c.prio < 5 {
		prio = GlyphUp + GlyphDownArrow
	}
	return append(l, col(prio, c.prio, RoleDim), col("age", c.age, RoleDim))
}

// fillNow lays the Now list out: its header, sections and drawer.
func (m *Model) fillNow(width int) {
	l := &m.lists.now
	f := parseNowFilter(m.ui.now.filter)
	bySec := map[nowSection][]nowRow{}
	need := 0
	for _, r := range m.nowM.Rows {
		if !f.shows(r) {
			continue
		}
		if r.Section == nowDone && !m.ui.now.done && !f.done {
			continue
		}
		bySec[r.Section] = append(bySec[r.Section], r)
		need = max(need, Width(Preview(r.Subject))+3)
	}
	c := nowColsFor(width, m.width, need)
	narrow := m.width < nowNarrowCols
	var items []ListItem
	open, drawerRows := 0, 0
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
		for _, r := range rows {
			items = append(items, ListItem{Key: r.Key, Selectable: true, Line: nowLine(r, c, m.snap.mergeQ, m.now, narrow),
				Expanded: m.ui.now.drawer == r.Key})
			if m.ui.now.drawer == r.Key {
				for i, dl := range m.nowDrawer(r, width) {
					items = append(items, ListItem{Key: fmt.Sprintf("%s%s:%d", nowDrawerKey, r.Key, i), Line: dl})
					drawerRows++
				}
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

// nowThreadMax bounds the drawer's thread (§4.4).
const nowThreadMax = 6

// nowDrawer is the drawer's lines under r (§4.4): its records, its thread,
// its review count and verdicts, then the reply box.
func (m *Model) nowDrawer(r nowRow, width int) []Line {
	in := width - listGutter - 2
	line := func(role Role, s string) Line {
		return Line{{Text: "  ", Role: RoleDim}, {Text: Fit(Preview(s), in), Role: role}}
	}
	var out []Line
	for _, rec := range r.Records {
		s := rec.Kind + " " + rec.ID + ": " + rec.Word
		if rec.Note != "" {
			s += " " + GlyphNone + " " + rec.Note
		}
		if rec.Kind == "request" && r.request != nil {
			s += " " + GlyphNone + " " + strings.Join(requestFacts(*r.request, m.now), " "+GlyphNone+" ")
		}
		out = append(out, line(RoleMuted, s))
	}
	if q := r.request; q != nil && q.Tracked && q.State == "accepted" { // progress-line §3 (§9: the line under a Requests row)
		if l, ok := progressLine(*q, m.lists.reqView.paces[reqOwner(*q)], m.now); ok {
			out = append(out, append(Line{{Text: "  ", Role: RoleDim}}, l...))
		}
	}
	if r.Key == aclNowKey { // the drift's lines, escaped (acl-sync S5)
		for _, l := range aclText(m.snap.acl.Rep) {
			out = append(out, line(RoleText, l))
		}
	}
	thread := m.nowThread(r)
	if n := len(thread) - nowThreadMax; n > 0 {
		out = append(out, line(RoleDim, fmt.Sprintf("%s %d earlier (v opens the page)", GlyphEllipsis, n)))
		thread = thread[n:]
	}
	for _, e := range thread {
		out = append(out, line(RoleText, fmt.Sprintf("%s %s%s%s %s: %s", humanAge(m.now.Sub(bus.IDTime(e.ID))), e.From, GlyphArrowR, e.Target, e.Type, e.Message)))
	}
	if r.request != nil && r.request.Tracked && r.request.Availability == "missing" {
		out = append(out, line(RoleMuted, "body not retained"))
	}
	if rv := r.Review; rv != nil {
		switch {
		case rv.NoLedger:
			out = append(out, line(RoleMuted, "review count needs the verdict ledger, read with a loaded plan"))
		default:
			out = append(out, line(RoleText, fmt.Sprintf("%s at %s: approved by %s; asked %s", rv.word(), shortHead(rv.Head),
				cmpList(rv.Approvers), cmpList(rv.Asked))))
			for _, ref := range rv.Unplaced {
				out = append(out, line(RoleAttention, "gate "+ref+": head not named"))
			}
		}
	}
	out = append(out, m.nowBox(r, in))
	return out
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
	hint := "i reply to " + cmp.Or(r.Owner, "master") + " " + GlyphNone + " v the page"
	switch {
	case nowMerge(r):
		hint = "a merge is not answered here: v opens it " + GlyphNone + " the typed yes merges"
	case r.Key == aclNowKey && r.Section == nowNeedsYou:
		hint = "the broker ACL is not answered here: v opens its box " + GlyphNone + " the typed yes applies the lines"
	case r.Key == aclNowKey:
		hint = "nothing here takes your yes: F5's Broker ACL row says what blocks it"
	case nowAsk(r) != "":
		hint = "i answer in your words " + GlyphNone + " ! picks an option " + GlyphNone + " v the page"
	}
	return Line{{Text: "  " + GlyphPrompt + " ", Role: RoleDim}, {Text: Fit(hint, w-2), Role: RoleDim}}
}
