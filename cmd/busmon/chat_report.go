package main

import (
	"slices"
	"strings"

	tea "charm.land/bubbletea/v2"

	"github.com/netbja/agent-bus-monitor/bus"
)

// Reports in the chat (busmon-chat-simple-design §3): drawn whole
// (chat_kinds.go), a long one folded. Unfolding it reads it, as its page does
// (the person's answer of 2026-12-22, dev-review §C 4).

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

// chatReportOutcomes are the cleared cards of reports the thread draws: the
// words under them (resolved 09:27) in place of their own line.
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
		out[id] = reportOutcome(c)
	}
	return out
}

// reportOutcome is a cleared card's word and time; "" for an open one.
func reportOutcome(c inboxCard) string {
	if c.open || c.cleared.IsZero() {
		return c.outcome
	}
	return c.outcome + " " + c.cleared.Local().Format("15:04")
}

// chatShowReport selects report id among the messages, its start in view. It
// reads nothing: Enter does.
func (m *Model) chatShowReport(c *composeState, id string) {
	m.chatLayout(c)
	c.focus, c.chat.sel = chatHistory, reportRowKey(c.chat, id)
	m.chatShowWhole(c, c.chat.sel)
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

// chatReviewKey is Ctrl+R in Compose: the focused pending item. A report
// is selected in the thread; a question's card takes the keyboard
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
				m.chatShowReport(c, id)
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
