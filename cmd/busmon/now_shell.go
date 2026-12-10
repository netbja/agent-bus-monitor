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
// the pause or stopped-project banner, master down, the holder draining,
// the stall guard's two, an escalation joined to no row. Agent-written or
// dispatcher-written text is drawn through Preview (security N5).
func (m Model) alerts() []Line {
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
	var out []Line
	switch {
	case m.snap.pause != nil:
		out = append(out, m.pauseBannerSegs())
	case m.stoppedBanner():
		out = append(out, m.stoppedBannerSegs())
	}
	for _, r := range m.nowM.Rows {
		if r.Key == "master:down" {
			out = append(out, loud(Preview(nowScrub(r.Subject)), RoleError))
		}
	}
	if rec, ok := m.snap.guardianHealth["holder-draining"]; ok {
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
				out = append(out, warn(Preview(nowFirstLine(rec.Detail))+age(since), role, "/ drain", "F5"))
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
	return out
}

// alertLine is the most urgent alert, then how many more (F5 lists them).
func (m Model) alertLine(width int) Line {
	lines := m.alerts()
	if len(lines) == 0 {
		return nil
	}
	l := lines[0]
	if n := len(lines) - 1; n > 0 {
		last := l[len(l)-1]
		l = append(l, Seg{Text: " " + GlyphNone + " +" + textfmt.Count(n, "alert") + " (F5)", Role: RoleDim, Pill: last.Pill})
	}
	return FitLine(l, width)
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
		if personEntry(fl.ev, m.cfg.self) || fl.toPerson || len(fl.personNotices) > 0 || m.feed.unread.forPerson[fl.ev.ID] {
			return fl, true
		}
	}
	return feedLine{}, false
}

// masterQuote is how many cells of master's words the line shows (step 1b
// §8): cut on a word, the rest behind c.
const masterQuote = 80

// masterLine is §4.1's line: master's last words to the person, its dot
// while unread, then, right-aligned, the open questions and c, the chat on
// every tab (Plan folds on space, busmon-future-2). Orange only for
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
	tail = append(tail, Seg{Text: "c", Role: RoleAccent, Bold: true}, Seg{Text: " chat", Role: RoleDim})
	head := Line{{Text: name, Role: RoleText, Bold: true}}
	var body Line
	fl, ok := m.masterLast()
	switch {
	case masterDown(m.snap.agents, name):
		head = Line{{Text: "master down", Role: RoleError, Bold: true}}
	case ok:
		dot := Seg{Text: "   ", Role: RoleDim}
		if fl.mark == markUnread {
			dot = Seg{Text: " " + GlyphDotFull + " ", Role: RoleAttention}
		}
		msg := fl.ev.Message // a report's headline, a notice's preview, never its envelope or a "## Done"
		if fl.ev.Kind == "report" {
			if h := bus.ReportHeadline(msg); h != "" {
				msg = h
			}
		} else {
			msg, _ = reportText(nowFirstLine(msg))
		}
		msg = headingStripped(msg) // a "## Fait" reads "Fait" (busmon-agy-p2-6)
		body = Line{dot, {Text: `"` + cutOnWord(Preview(nowFirstLine(msg)), masterQuote) + `"`, Role: RoleText}}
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

// openChat is c (busmon-future §8.5, the chat's first step): the compose
// window on master, master's line read.
func (m *Model) openChat() {
	if owner := m.nowRowAgent(); owner != "" { // on a Now row: its owner (§8.5; the drawer's "c reply")
		m.openMessageCompose("", owner)
		return
	}
	if fl, ok := m.masterLast(); ok {
		m.markLineReadIDs(fl.ev.ID)
	}
	m.openMessageCompose("", m.masterName())
}

// nowRowAgent is the agent the selected Now row is with: its owner, when an
// agent of the team other than the person; "" otherwise.
func (m *Model) nowRowAgent() string {
	if m.ui.focus != PanelNow {
		return ""
	}
	r, ok := m.nowRowByKey(m.lists.now.Selected())
	if !ok || !nowWithAgent(r) {
		return ""
	}
	return r.Owner
}

// nowWithAgent: the row's owner is an agent the person can write to, as
// the model's actions say (an "i reply" or "i nudge" to it).
func nowWithAgent(r nowRow) bool {
	return !r.System && slices.ContainsFunc(r.Actions, func(a string) bool {
		return strings.HasPrefix(a, "i ") && strings.HasSuffix(a, " "+r.Owner)
	})
}

// nowNudge is w on a Needs attention row or group line (the person's Q3,
// step 1b §5): the chat to its owner, "nudge: <its words>" prefilled, sent
// only by Ctrl+S; false when the selection is neither.
func (m *Model) nowNudge() bool {
	if m.ui.focus != PanelNow {
		return false
	}
	sel := m.lists.now.Selected()
	if g, ok := strings.CutPrefix(sel, nowGroupKey); ok {
		owner, cause, ok := strings.Cut(strings.TrimPrefix(g, "att:"), "|")
		if !ok || !strings.HasPrefix(g, "att:") {
			return false
		}
		m.openMessageCompose("@"+owner+" nudge: "+Preview(cause), "")
		return true
	}
	r, ok := m.nowRowByKey(sel)
	if !ok || r.Section != nowAttention || m.nowRowAgent() == "" {
		return false
	}
	m.openMessageCompose("@"+r.Owner+" nudge: "+Preview(r.Phrase), "")
	return true
}

// nowMerge is m on a Now row (busmon-future §4.2): a row with a PR ready
// opens the typed-yes dialog; any other row only says why not.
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
		if it, ok := m.mergeItemOf(rec.ID); ok && it.Mergeable {
			head = rec.ID
			break
		}
		head = cmp.Or(head, rec.ID)
	}
	if head == "" {
		m.ui.flash, m.ui.flashErr = "m: this row has no PR to merge", true
		return
	}
	m.openMergeYes(head)
}
