package main

import (
	"cmp"
	"slices"
	"strings"
	"time"

	"github.com/netbja/agent-bus-monitor/bus"
	guardian "github.com/netbja/agent-bus-monitor/health"
	"github.com/netbja/agent-bus-monitor/internal/textfmt"
)

// The shell's lines around Now (busmon-future §3, §4.1): the one alert line
// under the header, and master's line over every lower tab.

// alerts are §3's candidates, most urgent first, each one unfitted line:
// the pause or stopped-project banner, master down, the holder draining (or the
// row of the agents' update in its place),
// the stall guard's two, an escalation joined to no row. Agent-written or
// dispatcher-written text is drawn through Preview (security N5).
func (m Model) alerts() []Line {
	out, _ := m.alertsDrain()
	return out
}

// drainAlertFirst: the alert line shows the holder draining's, or the update's
// row in its place, which a click opens /drain from.
func (m Model) drainAlertFirst() bool {
	_, at := m.alertsDrain()
	return at == 0
}

// alertsDrain is alerts, and how many of them are more urgent than the holder
// draining's, which is out[at]; -1 when there is none. While the update of the
// agents has its row (drain_row.go) that row is in this alert's place: the alert is
// not in out, and at is where the row stands.
func (m Model) alertsDrain() (out []Line, at int) {
	at = -1
	sep := " " + GlyphNone + " "
	// Quiet (step 1b §1): the glyph alone carries the colour, amber for a
	// warning and red for a failure; the words in ink; hints dim.
	warn := func(text string, role Role, hint ...string) Line {
		l := Line{{Text: " " + GlyphWarn + " ", Role: role}, {Text: text, Role: RoleText}}
		for _, h := range hint {
			l = append(l, Seg{Text: sep + h, Role: RoleDim})
		}
		return l
	}
	loud := func(text string, role Role) Line { // master down keeps its look
		return Line{{Text: " " + GlyphWarn + " " + text, Role: role, Bold: true}}
	}
	now := m.snap.guardianNow
	if now.IsZero() {
		now = m.now
	}
	age := func(at time.Time) string {
		if at.IsZero() {
			return ""
		}
		return sep + humanAge(now.Sub(at))
	}
	if text, ok := m.brokerAlert(); ok { // all the rest is as last read
		out = append(out, warn(text, RoleError, "agentbus broker status"))
	}
	switch {
	case m.snap.pause != nil:
		out = append(out, m.pauseBannerSegs())
	case m.servicesDown(): // reached by a switch (read-only) or opened directly: S either way
		out = append(out, m.stoppedBannerSegs())
	}
	if text, ok := m.missionsAlert(); ok {
		role := RoleAttention
		if missionsState(m.snap.missions, false, nil).role == RoleError {
			role = RoleError
		}
		out = append(out, warn(text, role, "F3"))
	}
	if m.teamDeclined() { // team-start-proposal: after Not now, the command as text
		out = append(out, warn("team down: no agent has a terminal", RoleAttention, m.teamStartCommand()))
	}
	for _, r := range m.nowM.Rows {
		if r.Key == "master:down" {
			out = append(out, loud(Preview(nowScrub(r.Subject)), RoleError))
		}
	}
	if _, row := m.drainRow(); row {
		at = len(out)
	} else if rec, ok := m.snap.guardianHealth["holder-draining"]; ok && !m.drainStaleAlert(rec.ObservedAt) {
		if d, ok := guardian.ByID(rec.ID); ok {
			if st := guardian.EffectiveStatus(rec, now.UnixMilli(), d.Interval); st == guardian.Warn || st == guardian.Fail {
				role := RoleAttention
				if st == guardian.Fail {
					role = RoleError
				}
				var since time.Time
				if rec.Since > 0 {
					since = time.UnixMilli(rec.Since)
				}
				// The record has no build or count field: its Detail, the
				// dispatcher's, is shown as it is; nothing is parsed from it.
				at = len(out)
				out = append(out, warn(Preview(nowFirstLine(rec.Detail))+age(since), role, "/drain", "F5"))
			}
		}
	}
	for _, it := range stallItems(m.snap.guardianHealth, now) {
		out = append(out, warn(it.Agent+sep+Preview(nowFirstLine(it.Text))+age(it.At), RoleAttention))
	}
	for _, r := range m.nowM.Rows {
		if strings.HasPrefix(r.Key, "esc:") {
			out = append(out, warn(Preview(nowScrub(r.Subject))+age(r.At), RoleError))
		}
	}
	for _, it := range m.forYou { // the merge queue unread: For you's row before (busmon-future §4.3), no task's
		if it.Key == mergeUnknownKey {
			out = append(out, warn(Preview(nowFirstLine(it.Text)), RoleAttention))
		}
	}
	return out, at
}

// alertLine is the most urgent alert, then how many more (F5 lists them). The
// update's row has the place of its alert: it counts those after it, and those
// before it keep a line of their own (updateLine).
func (m Model) alertLine(width int) Line {
	lines, at := m.alertsDrain()
	if r, ok := m.drainRow(); ok {
		if at == 0 {
			return r.line(width, len(lines))
		}
		lines = lines[:at]
	}
	if len(lines) == 0 {
		return nil
	}
	l := lines[0]
	if n := len(lines) - 1; n > 0 {
		last := l[len(l)-1]
		l = append(l, Seg{Text: " " + GlyphNone + " +" + textfmt.Count(n, "alert") + " (F5)", Role: RoleDim, Pill: last.Pill})
	}
	return FillLine(l, width) // a pause's is a band
}

// updateLine is the update's row under an alert more urgent than it, nil when
// there is none: alone, it is the alert line.
func (m Model) updateLine(width int) Line {
	lines, at := m.alertsDrain()
	r, ok := m.drainRow()
	if !ok || at == 0 {
		return nil
	}
	return r.line(width, len(lines)-at)
}

// masterName is the pilot, master by default.
func (m Model) masterName() string { return cmp.Or(m.snap.pilot, "master") }

// masterLast is master's newest Activity line for the person: a reply or
// a cmd to them, an ask, a report --to them or its notice.
func (m Model) masterLast() (feedLine, bool) {
	name := m.masterName()
	for i := len(m.feed.feed) - 1; i >= 0; i-- {
		fl := m.feed.feed[i]
		if fl.sep || sender(fl.ev) != name {
			continue
		}
		if personEntry(fl.ev, m.cfg.self) || fl.toPerson || len(fl.personNotices) > 0 {
			return fl, true
		}
	}
	return feedLine{}, false
}

// masterWords is masterLast's one line, safe to draw, and whether it is
// unread: a report's headline, a notice's preview, never its envelope or a
// "## Done".
func (m Model) masterWords() (msg string, unread, ok bool) {
	fl, ok := m.masterLast()
	if !ok {
		return "", false, false
	}
	msg = fl.ev.Message
	if fl.ev.Kind == "report" {
		if h := bus.ReportHeadline(reportFullText(fl.ev)); h != "" { // its lines, not the preview that joins them
			msg = h
		}
	} else {
		msg, _ = reportText(nowFirstLine(msg))
	}
	msg = headingStripped(msg) // a "## Fait" reads "Fait" (busmon-agy-p2-6)
	return Preview(nowFirstLine(msg)), fl.mark == markUnread, true
}

// masterQuote is how many cells of master's words the line shows (step 1b
// §8): cut on a word, the rest behind c.
const masterQuote = 80

// masterLine is §4.1's line: master's last words to the person, its dot
// while unread, then, right-aligned, the open questions and c, the chat on
// every tab (busmon-future-2). Orange only for
// the dot and the count, the accent only for c (step 1b §7).
func (m Model) masterLine(width int) Line {
	name := m.masterName()
	var tail Line
	if n := len(openAsks(m.snap.asks)); n > 0 {
		tail = append(tail, Seg{Text: textfmt.Count(n, "question"), Role: RoleAttention})
	}
	if len(tail) > 0 {
		tail = append(tail, Seg{Text: " " + GlyphNone + " ", Role: RoleDim})
	}
	if m.chatBeside() { // open already
		tail = tail[:max(0, len(tail)-1)]
	} else {
		tail = append(tail, Seg{Text: "c", Role: RoleAccent, Bold: true}, Seg{Text: " chat", Role: RoleDim})
	}
	head := Line{{Text: name, Role: RoleText, Bold: true}}
	var body Line
	msg, unread, ok := m.masterWords()
	switch {
	case masterDown(m.snap.agents, name):
		head = Line{{Text: "master down", Role: RoleError, Bold: true}}
	case ok:
		dot := Seg{Text: "   ", Role: RoleDim}
		if unread {
			dot = Seg{Text: " " + GlyphUnread + " ", Role: RoleAttention}
		}
		body = Line{dot, {Text: `"` + cutOnWord(msg, masterQuote) + `"`, Role: RoleText}}
	default:
		body = Line{{Text: "   nothing from master yet", Role: RoleDim}}
	}
	room := width - head.Width() - tail.Width() - 2
	if body.Width() > room {
		body = FitLine(body, max(0, room))
	}
	left := append(head, body...)
	pad := max(1, width-left.Width()-tail.Width())
	return FitLine(append(append(left, Seg{Text: strings.Repeat(" ", pad)}), tail...), width)
}

// headingStripped is s without a leading markdown heading mark: one to six
// #, then a space ("#1076" stays).
func headingStripped(s string) string {
	h := strings.TrimLeft(s, "#")
	if n := len(s) - len(h); n == 0 || n > 6 || !strings.HasPrefix(h, " ") {
		return s
	}
	return strings.TrimSpace(h)
}

// cutOnWord is s in at most n cells, cut after its last whole word with
// an ellipsis; s itself when it fits.
func cutOnWord(s string, n int) string {
	if Width(s) <= n {
		return s
	}
	cut := Fit(s, n-1) // n-1 cells, without Fit's own mark
	cut = strings.TrimSuffix(cut, GlyphEllipsis)
	if i := strings.LastIndex(cut, " "); i > 0 && !strings.HasPrefix(s[len(cut):], " ") {
		cut = cut[:i]
	}
	return strings.TrimRight(cut, " ") + GlyphEllipsis
}

// writeToCard is w on a Board card (redesign plan §4.3): the chat with its
// owner, the card's suggested act written in (busmon-kanban §5, the person's
// Q2); on a card master replied on, master's (K3b). The card's chip goes on.
// It sends nothing. false: the card is with no agent the person can write to.
func (m *Model) writeToCard() bool {
	if m.ui.focus != PanelNow {
		return false
	}
	r, ok := m.nowRowByKey(m.lists.now.Selected())
	switch {
	case ok && cardReplied(r):
		m.openMasterChat()
	case ok && nowWithAgent(r):
		if text := cardSuggest(r); text != "" {
			m.openMessageCompose("@"+r.Owner+" "+text, "")
		} else {
			m.openMessageCompose("", r.Owner)
		}
	default:
		return false
	}
	m.attachCardChip(r.Key)
	return true
}

// cardReplied: master replied on the card, in the chat.
func cardReplied(r nowRow) bool {
	return slices.ContainsFunc(r.Records, func(rec nowRecord) bool { return rec.Kind == "chat" })
}

// cardWritable: w on the card opens a chat (writeToCard).
func cardWritable(r nowRow) bool { return cardReplied(r) || nowWithAgent(r) }

// openMasterChat is the chat on master, master's line read, a report's
// excepted: that one is read once unfolded (dev-review §C 4). It is c,
// and the header's "master N new" (board-plan-refinements §7).
func (m *Model) openMasterChat() {
	if fl, ok := m.masterLast(); ok && !lineIsReport(fl) {
		m.markLineReadIDs(fl.ev.ID)
	}
	m.openMessageCompose("", m.masterName())
	m.refresh() // the sentence over the Board loses its ✉ with the line
}

// attachCardChip puts the Board card keyed key's chip on the open message
// (board-plan-refinements §7), in place of any chip the draft held; a card
// that names no valid context leaves the window without one.
func (m *Model) attachCardChip(key string) {
	c := m.ui.compose
	card, ok := m.boardCardOf(key)
	if c == nil || c.kind != composeMessage || !ok {
		return
	}
	if ch, ok := cardChip(card); ok {
		c.setChip(&ch)
	} else {
		c.setChip(nil)
	}
	m.layoutCompose()
}

// cardSuggest is the act w writes in for a card, "" none: an unclosed
// review is closed if it merged, else a reviewer is challenged. busmon
// closes nothing itself; the agent does. The task's name is drawn as the
// card draws it, on one line (§8).
func cardSuggest(r nowRow) string {
	for _, rec := range r.Records {
		if rec.Kind == "request" && rec.Word == nowUnclosed {
			return "close " + cardLine(Preview(nowScrub(r.Subject))) + " if merged, else challenge a reviewer"
		}
	}
	return ""
}

// nowWithAgent: the row's owner is an agent the person can write to, as
// the model's actions say (an "i reply" or "i nudge" to it).
func nowWithAgent(r nowRow) bool {
	return !r.System && slices.ContainsFunc(r.Actions, func(a string) bool {
		return strings.HasPrefix(a, "i ") && strings.HasSuffix(a, " "+r.Owner)
	})
}

// nowNudge is w on a Board card or group card with a ⚠, or in Blocked
// (busmon-kanban §5): the chat to its owner, "nudge: <the ⚠ text>" (a
// blocked card's words) written in as the card draws it, on one line, sent
// only when the person sends; false elsewhere, and on a group whose cards
// have more than one owner (groups are owner-free, board-plan-chat-r3 §1.1).
func (m *Model) nowNudge() bool {
	if m.ui.focus != PanelNow {
		return false
	}
	sel := m.lists.now.Selected()
	card, cause := boardCard{}, ""
	if it, ok := m.boardGroupOf(sel); ok {
		for _, c := range it.Cards {
			if c.Row.Owner != it.Cards[0].Row.Owner {
				return false
			}
		}
		card, cause = it.Cards[0], it.Cause
	} else if c, ok := m.boardCardOf(sel); ok {
		card, cause = c, c.Row.Phrase
	} else {
		return false
	}
	text := cardNudge(card, cause)
	if text == "" || !nowWithAgent(card.Row) {
		return false
	}
	m.openMessageCompose("@"+card.Row.Owner+" nudge: "+text, "")
	return true
}

// cardNudge is what w says of a card: its first ⚠, else in Blocked its
// cause; "" for a card w does not nudge.
func cardNudge(c boardCard, cause string) string {
	switch {
	case len(c.Marks) > 0:
		return cardLine(Preview(nowScrub(c.Marks[0].Note)))
	case c.Col == boardBlocked:
		return cardLine(Preview(nowScrub(cause)))
	}
	return ""
}

// nowMerge is m on a Board card (busmon-future §4.2): a card with a PR
// ready opens its question; any other card only says why not.
func (m *Model) nowMerge() {
	r, ok := m.nowRowByKey(m.lists.now.Selected())
	if !ok {
		m.ui.flash, m.ui.flashErr = "m: select a row whose PR is ready to merge", true
		return
	}
	head := ""
	for _, rec := range r.Records {
		if rec.Kind != "merge" {
			continue
		}
		if it, ok := m.mergeItemOf(rec.ID); ok && it.Mergeable && rec.yes != yesWith {
			head = rec.ID
			break
		}
		head = cmp.Or(head, rec.ID)
	}
	if head == "" {
		m.ui.flash, m.ui.flashErr = "m: this row has no PR to merge", true
		return
	}
	it, ok := m.mergeItemOf(head)
	m.openMergeQuestion(it, ok, r.Key)
}
