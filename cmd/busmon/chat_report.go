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

// Reports as inline cards in the chat (chat-v3-plan §2.3, step C3). A
// report is drawn folded, one line in a thin cyan box: "▸ REPORT ·
// <headline>  09:26". Ctrl+R on its pending card, Enter on it in History or
// a click on its head unfolds it in place and puts the chat in Review: the
// head, its body through the same markdown cache, its actions, then its
// sources and its technical details, each folded. Unfolding it reads it, as
// its page does (the person's answer of 2026-12-22, dev-review §C 4); folded
// on screen it stays unread.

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

// chatReportCard draws report ev at w cells, folded or as ch unfolded it.
// outcome is its cleared card's word ("resolved 09:27"), on its head.
func (m *Model) chatReportCard(ch *chatView, ev bus.Event, outcome string, w int) []Line {
	role := RoleChatReport
	in := max(1, w-4) // the box's borders and a space each side
	box := func(l Line) Line {
		l = FitLine(l, in)
		pad := in - l.Width()
		return append(append(Line{{Text: glyphVertical + " ", Role: role}}, l...), Seg{Text: strings.Repeat(" ", max(0, pad)) + " " + glyphVertical, Role: role})
	}
	edge := func(l, r string) Line {
		return Line{{Text: l + strings.Repeat(glyphHorizontal, max(0, w-2)) + r, Role: role}}
	}
	right := Line{}
	if outcome != "" {
		right = append(right, Seg{Text: outcome, Role: RoleMuted}, Seg{Text: "  "})
	}
	if t := m.chatTime(bus.IDTime(ev.ID)); t != "" {
		right = append(right, Seg{Text: t, Role: RoleMuted})
	}
	head := func(glyph, words string) Line {
		l := Line{{Text: glyph + " ", Role: role}, {Text: "REPORT", Role: role, Bold: true}, {Text: " · ", Role: RoleMuted}, {Text: words, Role: RoleText, Bold: glyph == GlyphDown}}
		if pad := in - l.Width() - right.Width(); pad >= 2 {
			return append(append(l, Seg{Text: strings.Repeat(" ", pad)}), right...)
		}
		return append(append(FitLine(l, max(1, in-right.Width()-2)), Seg{Text: "  "}), right...)
	}
	text := reportFullText(ev)
	if !ch.open[ev.ID] {
		words := bus.ReportHeadline(text)
		if words == "" {
			words = nowFirstLine(text)
		}
		return []Line{edge(glyphTopLeft, glyphTopRight), box(head(GlyphCardFocus, Preview(words))), edge(glyphBottomLeft, glyphBottomRight)}
	}
	out := []Line{edge(glyphTopLeft, glyphTopRight), box(head(GlyphDown, Preview(ev.Agent))), box(Line{{Text: strings.Repeat(glyphHorizontal, in), Role: RoleLine}})}
	body := m.cache.markdown("chat:report:"+ev.ID, text, in)
	for _, l := range body {
		out = append(out, box(l))
	}
	if acts := shownActions(ev); len(acts) > 0 {
		out = append(out, box(nil), box(actionBar(acts, in)))
	}
	out = append(out, box(nil))
	var refs, words []string // the ids its text names, as its page links them (links.go)
	linked := linkLines(body, boardTask(m.snap.board))
	for _, k := range pageLinks(linked) {
		if !slices.Contains(refs, k.ref) {
			refs, words = append(refs, k.ref), append(words, linked[k.line][k.seg].Text)
		}
	}
	fold := func(open bool, words string) Line {
		g := GlyphCardFocus
		if open {
			g = GlyphDown
		}
		return box(Line{{Text: g + " ", Role: RoleMuted}, {Text: words, Role: RoleText}})
	}
	plural := "s"
	if len(refs) == 1 {
		plural = ""
	}
	out = append(out, fold(ch.sources[ev.ID], fmt.Sprintf("%d source%s", len(refs), plural)))
	if ch.sources[ev.ID] {
		for i, r := range refs {
			out = append(out, box(Line{{Text: "    "}, {Text: Preview(words[i]), Role: RoleAccent, Link: r}}))
		}
	}
	out = append(out, fold(ch.details[ev.ID], "Technical details"))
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
			{"Time", bus.IDTime(ev.ID).Local().Format(time.DateTime)}, {"Length", fmt.Sprintf("%d characters", utf8.RuneCountInString(text))},
			{"Verification", "sender not verified"}, // an agent's name is a claim (chatRows' ? rule)
		} {
			out = append(out, box(Line{{Text: fmt.Sprintf("    %-14s", kv[0]), Role: RoleMuted}, {Text: Preview(kv[1]), Role: RoleText}}))
		}
	}
	return append(out, edge(glyphBottomLeft, glyphBottomRight))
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
	m.chatReportTop(c, id)
}

// chatReportTop scrolls so report id's box starts in view: a report taller
// than the thread shows its head first, and what unfolds under it never
// pushes the head out.
func (m *Model) chatReportTop(c *composeState, id string) {
	ch := c.chat
	key := "e:report:" + id
	if !slices.Contains(ch.keys, key) {
		key = reportCardKey + id
	}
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
