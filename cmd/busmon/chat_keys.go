package main

import (
	"slices"
	"strings"

	tea "charm.land/bubbletea/v2"

	"github.com/netbja/agent-bus-monitor/bus"
)

// The chat's states and their keys (chat-v3-plan §2.2, §4, step C3).
// Compose is the composer's table (composeBindings); History and Review
// have their own, so the footer names only what acts there. A printable key
// neither binds returns to Compose and is typed: nothing typed is lost.

// chatFocus is who has the chat's keyboard.
type chatFocus int

const (
	chatCompose  chatFocus = iota // the composer
	chatHistory                   // a selected message of the thread
	chatReview                    // an unfolded report
	chatDecision                  // an open ask's card (chat_decision.go, step C4)
	chatPick                      // the agent selector (chat_pick.go, step C5)
)

var (
	chatHistoryBindings = []binding{
		{Keys: arrows, Hint: "select", Help: "the message before or after", Act: ActUp, match: keyIs(keyUp)},
		{Keys: GlyphDownArrow, Act: ActDown, match: keyIs(keyDown)},
		{Keys: "enter", Hint: "expand", Help: "a report unfolds (Review), an answers' block opens or folds", Act: ActOpen, match: keyIs(keyEnter)},
		{Keys: "esc", Hint: "back to compose", Help: "back to the composer, its draft as it was", Act: ActClose, match: keyIs(keyEscape)},
		{Keys: "tab", Help: "the chat's next state (Compose, History, the pending card); shift-tab the one before", Act: ActChatNext, match: keyIs(keyTab)},
		{Keys: "shift-tab", Help: "the chat's state before (tab the next)", Act: ActChatPrev, match: keyIs(keyBacktab)},
	}
	chatReviewBindings = []binding{
		{Keys: "esc", Hint: "back to chat", Help: "the technical details fold first, then the report, back where it was opened", Act: ActClose, match: keyIs(keyEscape)},
		{Keys: "R", Hint: "reply", Help: "the reply, prefilled, into the composer when it is empty; a draft is kept", Act: ActChatReply, match: runeIs('R')},
		{Keys: "V", Hint: "full page", Help: "the report's page (it marks it read, as opening it does); Esc there brings the chat back", Act: ActChatFull, match: runeIs('V')},
		{Keys: arrows, Hint: "scroll", Help: "the report a line up or down", Act: ActUp, match: keyIs(keyUp)},
		{Keys: GlyphDownArrow, Act: ActDown, match: keyIs(keyDown)},
		{Keys: "pgup pgdn", Help: "the report a page up or down", Act: ActPageUp, match: keyIs(keyPgUp)},
		{Keys: "pgdn", Act: ActPageDown, match: keyIs(keyPgDn)},
		{Keys: "m", Help: "mark the report read (unfolding it already did)", Act: ActChatRead, match: runeIs('m')},
		{Keys: "t", Help: "the technical details: ids, kind, sender, recipient, time, length, verification", Act: ActChatDetails, match: runeIs('t')},
		{Keys: "s", Help: "the sources: the links its text holds", Act: ActChatSources, match: runeIs('s')},
		{Keys: "tab", Help: "the chat's next state (Compose, History, the pending card); shift-tab the one before", Act: ActChatNext, match: keyIs(keyTab)},
		{Keys: "shift-tab", Help: "the chat's state before (tab the next)", Act: ActChatPrev, match: keyIs(keyBacktab)},
	}
)

// chatMode is the mode of the chat's state.
func chatMode(c *composeState) Mode {
	switch c.focus {
	case chatHistory:
		return ModeChatHistory
	case chatReview:
		return ModeChatReview
	case chatDecision:
		return ModeChatDecision
	case chatPick:
		return ModeChatPick
	}
	return ModeCompose
}

// chatStateKey is a key in History, Review or Decision.
func (m *Model) chatStateKey(act Action, k Key) tea.Cmd {
	c := m.ui.compose
	if c.focus == chatPick {
		return m.chatPickKey(act, k)
	}
	ch := c.chat
	if ch == nil {
		c.focus = chatCompose
		return nil
	}
	if act == ActChatNext || act == ActChatPrev { // Tab's cycle goes on from each state (C5)
		m.chatTab(c, map[Action]int{ActChatNext: 1, ActChatPrev: -1}[act])
		return nil
	}
	if c.focus == chatHistory {
		switch act {
		case ActUp, ActDown:
			m.chatSelect(c, map[Action]int{ActUp: -1, ActDown: 1}[act])
			return nil
		case ActOpen:
			m.chatHistoryEnter(c)
			return nil
		case ActClose:
			c.focus, ch.sel, ch.dirty = chatCompose, "", true
			m.chatLayout(c)
			return nil
		}
	} else if c.focus == chatDecision {
		if cmd, ok := m.chatDecisionAct(c, act, k); ok {
			return cmd
		}
	} else {
		if cmd, ok := m.chatReviewAct(c, act); ok {
			return cmd
		}
	}
	if act == ActNone && k.Code == keyRune && !k.Alt { // typed: back to the composer, the letter in it
		switch c.focus {
		case chatReview:
			m.chatCloseReport(c, true)
		case chatDecision:
			m.chatCloseDecision(c, true)
		}
		c.focus, ch.sel, ch.dirty = chatCompose, "", true
		m.chatLayout(c)
		return m.modeKey(k)
	}
	return nil
}

// chatReviewAct is a Review key; handled false: not one of its acts.
func (m *Model) chatReviewAct(c *composeState, act Action) (tea.Cmd, bool) {
	ch := c.chat
	id := ch.review
	switch act {
	case ActClose:
		if ch.details[id] {
			delete(ch.details, id)
			ch.dirty = true
			m.chatLayout(c)
			return nil, true
		}
		m.chatCloseReport(c, false)
	case ActUp:
		m.chatScrollBy(c, -1)
	case ActDown:
		m.chatScrollBy(c, 1)
	case ActPageUp:
		m.chatScroll(c, -1)
	case ActPageDown:
		m.chatScroll(c, 1)
	case ActChatDetails, ActChatSources:
		set := &ch.details
		if act == ActChatSources {
			set = &ch.sources
		}
		if *set == nil {
			*set = map[string]bool{}
		}
		(*set)[id] = !(*set)[id]
		ch.dirty = true
		m.chatLayout(c)
		m.chatReportTop(c, id)
	case ActChatRead:
		m.markLineRead(id)
		m.ui.flash, m.ui.flashErr = "marked read", false
	case ActChatFull:
		ev, ok := m.chatReportEvent(ch, id)
		if !ok {
			m.ui.flash, m.ui.flashErr = "this report is no longer retained", true
			return nil, true
		}
		m.chatSuspend(awayPage) // the page over the chat; Esc there brings the same chat back, in Review
		return m.pushMessage(ev, bus.IDTime(ev.ID)), true
	case ActChatReply:
		m.chatReviewReply(c, id)
	default:
		return nil, false
	}
	return nil, true
}

// chatReviewReply is R in Review: the reply, prefilled as a page's r does,
// into the composer when it is empty; a draft is never replaced.
func (m *Model) chatReviewReply(c *composeState, id string) {
	ev, ok := m.chatReportEvent(c.chat, id)
	switch {
	case !ok:
		m.ui.flash, m.ui.flashErr = "this report is no longer retained", true
		return
	case ev.Agent != c.chat.agent:
		m.ui.flash, m.ui.flashErr = "a reply to "+Preview(ev.Agent)+" goes in its own chat: V then r", false
		return
	case strings.TrimSpace(c.area.value()) != "":
		m.ui.flash, m.ui.flashErr = "your draft is kept: the reply was not put in", false
		return
	}
	m.chatCloseReport(c, true)
	c.area.set(replyPrefill(m.replySource(ev)))
	m.layoutCompose()
}

// chatMessageKeys are the thread's message keys in row order, once each.
func chatMessageKeys(ch *chatView) []string {
	var out []string
	for _, k := range ch.keys {
		if k != "" && (len(out) == 0 || out[len(out)-1] != k) && !slices.Contains(out, k) {
			out = append(out, k)
		}
	}
	return out
}

// chatSelect moves History's selection by dir messages, scrolled to.
func (m *Model) chatSelect(c *composeState, dir int) {
	ch := c.chat
	ks := chatMessageKeys(ch)
	if len(ks) == 0 {
		return
	}
	i := slices.Index(ks, ch.sel)
	switch {
	case i < 0:
		i = len(ks) - 1
	default:
		i = max(0, min(len(ks)-1, i+dir))
	}
	ch.sel, ch.dirty = ks[i], true
	m.chatLayout(c)
	m.chatShow(c, ch.sel)
}

// chatHistoryEnter is Enter in History: a report unfolds (Review); a
// question's card takes the keyboard (Decision); an answers' block opens or
// folds.
func (m *Model) chatHistoryEnter(c *composeState) {
	ch := c.chat
	if id, ok := chatReportOfKey(ch.sel); ok {
		m.chatOpenReport(c, id, chatHistory)
		return
	}
	if q, ok := m.chatQuestionOfKey(ch, ch.sel); ok {
		m.chatOpenDecision(c, q, chatHistory)
		return
	}
	if ask, ok := strings.CutPrefix(ch.sel, chatFormKey); ok {
		if ch.forms == nil {
			ch.forms = map[string]bool{}
		}
		ch.forms[ask], ch.dirty = !m.chatFormOpen(ch, ask), true
		m.chatLayout(c)
	}
}

// chatReportOfKey is the report id a row key draws, if any.
func chatReportOfKey(key string) (string, bool) {
	if id, ok := strings.CutPrefix(key, "e:report:"); ok {
		return id, true
	}
	return strings.CutPrefix(key, reportCardKey)
}

// chatClickRow is a click on the thread's row y (screen row): a report's
// head unfolds it (Review), any other message is selected (History).
// false: no message there.
func (m *Model) chatClickRow(c *composeState, y int) bool {
	ch := c.chat
	if ch == nil {
		return false
	}
	_, tr, _, _ := m.chatZones(c)
	if y < tr.Y || y >= tr.Y+tr.H {
		return false
	}
	top := max(0, len(ch.keys)-ch.back-tr.H)
	i := top + y - tr.Y
	if i < 0 || i >= len(ch.keys) || ch.keys[i] == "" {
		return false
	}
	key := ch.keys[i]
	if c.focus == chatDecision { // a click elsewhere in the thread: Decision leaves, nothing sent
		m.chatCloseDecision(c, true)
	}
	if id, ok := chatReportOfKey(key); ok && chatHeadRow(ch, i) {
		if c.focus == chatReview && ch.review == id {
			return true
		}
		from := c.focus
		if from == chatReview {
			m.chatCloseReport(c, false)
			from = c.focus
		}
		m.chatOpenReport(c, id, from)
		return true
	}
	if c.focus == chatReview {
		m.chatCloseReport(c, true)
	}
	c.focus, ch.sel, ch.dirty = chatHistory, key, true
	m.chatLayout(c)
	return true
}

// chatHeadRow: row i is a report card's head or its box's top edge above
// it, whatever the thread draws over them under the same key: a blank row,
// the day's line, the legend (chatRows).
func chatHeadRow(ch *chatView, i int) bool {
	top := func(i int) bool {
		return i >= 0 && len(ch.rows[i]) > 0 && strings.HasPrefix(ch.rows[i][0].Text, glyphTopLeft)
	}
	return top(i) || top(i-1)
}

// chatLeaveStates folds what History and Review left open as the chat
// closes: its thread is kept (m.ui.chats), and the chat opens in Compose.
func (m *Model) chatLeaveStates(c *composeState) {
	if c.focus == chatPick {
		c.focus, c.agentQ, c.agentRow, c.agentTop = chatCompose, "", 0, 0
	}
	if c.chat == nil || c.focus == chatCompose {
		return
	}
	switch c.focus {
	case chatReview:
		m.chatCloseReport(c, true)
	case chatDecision:
		m.chatCloseDecision(c, true)
	}
	c.focus, c.chat.sel, c.chat.dirty = chatCompose, "", true
}
