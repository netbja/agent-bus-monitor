package main

import (
	"fmt"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	tea "charm.land/bubbletea/v2"

	"github.com/netbja/agent-bus-monitor/bus"
)

// Reports in the chat (chat-v3-plan §2.3; board-plan-chat-r3 §1.6). A report
// is drawn folded, "▸ REPORT · <headline>" with no frame, the first lines of a
// long one under it. Ctrl+R on its pending card, Enter on it in History or a
// click anywhere on it unfolds it in place and puts the chat in Review: its
// body through the same markdown cache, its actions, then its sources and
// its technical details, each folded. Unfolding it reads it, as its page does
// (the person's answer of 2026-12-22, dev-review §C 4); folded on screen it
// stays unread.

// reportCardKey prefixes the thread row key of a report drawn from its
// inbox card, when the thread does not hold its message (a report to the
// person from another agent, in master's thread).
const reportCardKey = inboxCardKey + "report:report:"

// chatReportEvent is report id's event: its thread entry's, else the
// feed's (an inbox card's report from another agent).
func (m *Model) chatReportEvent(ch *chatView, id string) (bus.Event, bool) {
	if ch != nil {
		for _, e := range ch.entries {
			if e.stream == "report" && e.id == id && e.ev.ID != "" {
				return e.ev, true
			}
		}
	}
	if fl, ok := m.feed.lineOf(id); ok && fl.ev.Kind == "report" && fl.ev.ID == id {
		return fl.ev, true
	}
	return bus.Event{}, false
}

// reportFullText is the report's text as the thread keeps it: its full text
// when it has one.
func reportFullText(ev bus.Event) string {
	if ev.Full != "" {
		return ev.Full
	}
	return ev.Message
}

// chatReportRows draws report ev at w cells. Folded it is one line, "▸ REPORT
// · <headline>", and under it the first lines of a long one; unfolded, its
// text, its actions, then its sources and its technical details, each
// folded. outcome is its cleared card's word ("resolved 09:27"), at the right
// of its head. An agent other than the thread's is named.
func (m *Model) chatReportRows(ch *chatView, ev bus.Event, outcome string, w int) []Line {
	in := max(1, w-2)
	text := reportFullText(ev)
	words := bus.ReportHeadline(text)
	if words == "" {
		words = nowFirstLine(text)
	}
	open := ch.open[ev.ID]
	glyph := GlyphCardFocus
	if open {
		glyph = GlyphDown
	}
	head := Line{{Text: glyph + " ", Role: RoleChatReport}, {Text: "REPORT", Role: RoleChatReport, Bold: true}, {Text: " " + GlyphNone + " ", Role: RoleMuted}}
	if ev.Agent != ch.agent {
		head = append(head, Seg{Text: Preview(ev.Agent), Role: m.chatAgentRole(ev.Agent), Bold: true}, Seg{Text: " " + GlyphNone + " ", Role: RoleMuted})
	}
	head = append(head, Seg{Text: Preview(words), Role: RoleText, Bold: open})
	right := m.chatRight(outcome, bus.IDTime(ev.ID), false)
	out := []Line{rowRight(head, right, w)}
	if first, rest, _ := strings.Cut(strings.TrimLeft(text, "\n"), "\n"); strings.TrimSpace(first) == words && head.Width() < w-right.Width() {
		text = strings.TrimLeft(rest, "\n") // the head says its first line whole: not twice
	}
	var body []Line
	if strings.TrimSpace(text) != "" {
		body = m.cache.markdown("chat:report:"+ev.ID, text, in)
	}
	if !open {
		if shown, long := ch.folded("", body); long {
			for _, l := range shown {
				out = append(out, FitLine(indented(l), w))
			}
		}
		return out
	}
	add := func(l Line) { out = append(out, FitLine(indented(l), w)) }
	for _, l := range body {
		add(l)
	}
	if acts := shownActions(ev); len(acts) > 0 {
		add(nil)
		add(actionBar(acts, in))
	}
	add(nil)
	var refs, names []string                                                    // the ids its text names, as its page links them (links.go)
	linked := linkLines(append([]Line{head}, body...), boardTask(m.snap.board)) // the head may be the only place of its first line
	for _, k := range pageLinks(linked) {
		if !slices.Contains(refs, k.ref) {
			refs, names = append(refs, k.ref), append(names, linked[k.line][k.seg].Text)
		}
	}
	fold := func(open bool, words string) Line {
		g := GlyphCardFocus
		if open {
			g = GlyphDown
		}
		return Line{{Text: g + " ", Role: RoleMuted}, {Text: words, Role: RoleText}}
	}
	plural := "s"
	if len(refs) == 1 {
		plural = ""
	}
	add(fold(ch.sources[ev.ID], fmt.Sprintf("%d source%s", len(refs), plural)))
	if ch.sources[ev.ID] {
		for i, r := range refs {
			add(Line{{Text: "    "}, {Text: Preview(names[i]), Role: RoleAccent, Link: r}})
		}
	}
	add(fold(ch.details[ev.ID], "Technical details"))
	if ch.details[ev.ID] {
		thread := ev.Ref
		if thread == "" {
			thread = ev.ID
		}
		to := ev.To
		if to == "" {
			to = "everyone"
		}
		for _, kv := range [][2]string{
			{"Message ID", ev.ID}, {"Thread ID", thread}, {"Kind", "report " + ev.RKind}, {"Sender", ev.Agent}, {"Recipient", to},
			{"Time", bus.IDTime(ev.ID).Local().Format(time.DateTime)}, {"Length", fmt.Sprintf("%d characters", utf8.RuneCountInString(reportFullText(ev)))},
			{"Verification", "sender not verified"}, // an agent's name is a claim (chatRows' ? rule)
		} {
			add(Line{{Text: fmt.Sprintf("    %-14s", kv[0]), Role: RoleMuted}, {Text: Preview(kv[1]), Role: RoleText}})
		}
	}
	return out
}

// chatReportOutcomes are the cleared cards of reports the thread draws: the
// grey word their head carries (resolved 09:27) in place of their own line.
func (m *Model) chatReportOutcomes(ch *chatView) map[string]string {
	out := map[string]string{}
	if !m.chatInbox(ch) {
		return out
	}
	for _, c := range m.inboxCards(ch, chatFormAsks(ch)) {
		id, ok := strings.CutPrefix(c.key, "report:report:")
		if !ok || c.open || inboxMsgKey(ch, c) == "" {
			continue
		}
		w := c.outcome
		if !c.cleared.IsZero() {
			w += " " + c.cleared.Local().Format("15:04")
		}
		out[id] = w
	}
	return out
}

// chatOpenReport unfolds report id, which reads it, and puts the chat in
// Review, from the state it was in; the scroll it had comes back with Esc.
// Reading it clears its card, and the next one may open at the thread's
// bottom: that is drawn first, so the scroll kept and the head's place both
// count its rows, and the next poll moves nothing.
func (m *Model) chatOpenReport(c *composeState, id string, from chatFocus) {
	ch := c.chat
	m.markLineRead(id)
	m.refresh()
	m.chatLayout(c)
	if ch.open == nil {
		ch.open = map[string]bool{}
	}
	if c.focus != chatReview {
		ch.from, ch.reviewBack = from, ch.back
	}
	ch.open[id], ch.review, ch.dirty = true, id, true
	c.focus = chatReview
	m.chatLayout(c)
	m.chatKeyTop(c, reportRowKey(ch, id))
}

// reportRowKey is report id's row key in the thread: its message's, else its
// inbox card's.
func reportRowKey(ch *chatView, id string) string {
	if key := "e:report:" + id; slices.Contains(ch.keys, key) {
		return key
	}
	return reportCardKey + id
}

// chatKeyTop scrolls so key's rows start in view: a message taller than the
// thread shows its head first, and what unfolds under it never pushes the
// head out.
func (m *Model) chatKeyTop(c *composeState, key string) {
	ch := c.chat
	at := slices.Index(ch.keys, key)
	if at < 0 {
		return
	}
	_, tr, _, _ := m.chatZones(c)
	if top := len(ch.keys) - ch.back - tr.H; at < top || at >= len(ch.keys)-ch.back {
		ch.back = max(0, len(ch.keys)-at-tr.H)
		m.chatLayout(c)
	}
}

// chatCloseReport folds the report under review and returns to where
// Review came from (to Compose with all), the scroll as it was.
func (m *Model) chatCloseReport(c *composeState, all bool) {
	ch := c.chat
	if ch.review != "" {
		delete(ch.open, ch.review)
		delete(ch.details, ch.review)
	}
	c.focus = ch.from
	if all || c.focus != chatHistory {
		c.focus, ch.sel = chatCompose, ""
	}
	ch.review, ch.back, ch.dirty = "", ch.reviewBack, true
	if m.ui.compose == c { // a suspended chat is laid out when it opens again
		m.chatLayout(c)
	}
}

// chatReviewKey is Ctrl+R in Compose: the focused pending item. A report
// unfolds in the thread (Review); a question's card takes the keyboard
// (Decision); any other card opens its page, the chat suspended.
func (m *Model) chatReviewKey(c *composeState) tea.Cmd {
	ch := c.chat
	if ch == nil || m.chatAgent(c) != ch.agent {
		m.ui.flash, m.ui.flashErr = "nothing to review here", false
		return nil
	}
	if m.chatInbox(ch) {
		cards := m.inboxOpen()
		focus := inboxFocus(ch, cards)
		if id, ok := strings.CutPrefix(focus, "report:report:"); ok {
			if _, ok := m.chatReportEvent(ch, id); ok {
				m.chatOpenReport(c, id, chatCompose)
				return nil
			}
		}
	}
	if cmd, ok := m.chatQuestionAct(c); ok {
		return cmd
	}
	m.ui.flash, m.ui.flashErr = "nothing pending to review", false
	return nil
}
