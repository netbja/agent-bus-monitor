package main

import (
	"cmp"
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
	warn := func(text string, role Role) Line {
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
			out = append(out, warn(Preview(nowScrub(r.Subject)), RoleError))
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
				out = append(out, warn(Preview(nowFirstLine(rec.Detail))+age(since)+sep+"/ drain to new build", role))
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
		l = append(l, Seg{Text: " " + GlyphNone + " +" + textfmt.Count(n, "alert") + " (F5)", Role: last.Role, Pill: last.Pill})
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

// masterLine is §4.1's line: master's last words to the person, its dot
// while unread, the open questions, and c where c opens the chat (not on
// the Plan tab, where c folds the groups).
func (m Model) masterLine(width int) Line {
	name := m.masterName()
	var tail Line
	if n := len(openAsks(m.snap.asks)); n > 0 {
		tail = append(tail, Seg{Text: "   " + textfmt.Count(n, "question"), Role: RoleAttention})
	}
	if m.layout.Active != PanelPlan {
		tail = append(tail, Seg{Text: "   " + GlyphArrowR + " ", Role: RoleMuted}, Seg{Text: "c", Role: RoleAccent, Bold: true}, Seg{Text: " chat", Role: RoleMuted})
	}
	head := Line{{Text: name, Role: RoleAccent, Bold: true}}
	var body Line
	fl, ok := m.masterLast()
	switch {
	case masterDown(m.snap.agents, name):
		head = Line{{Text: "master down", Role: RoleError, Bold: true}}
	case ok:
		dot := Seg{Text: "   ", Role: RoleMuted}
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
		body = Line{dot, {Text: `"` + Preview(nowFirstLine(msg)) + `"`, Role: RoleText}}
	default:
		body = Line{{Text: "   nothing from master yet", Role: RoleMuted}}
	}
	room := width - head.Width() - tail.Width()
	if body.Width() > room {
		body = FitLine(body, max(0, room))
	}
	return FitLine(append(append(head, body...), tail...), width)
}

// openChat is c (busmon-future §8.5, the chat's first step): the compose
// window on master, master's line read.
func (m *Model) openChat() {
	if fl, ok := m.masterLast(); ok {
		m.markLineReadIDs(fl.ev.ID)
	}
	m.openMessageCompose("", m.masterName())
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
