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
	// escEscBinding is chatEsc's, for the hints and Help: no key press is it, a
	// click on its hint is.
	escEscBinding = binding{Keys: "Esc Esc", Hint: "close", Help: "close the chat, the draft kept: two Esc within half a second, the first acting at once (one that closes a list, clears a selection, folds the details or puts a question off does not count)", Act: ActChat, match: never}
	// chatCBinding is c out of the input. Esc then c in one write arrives as
	// Alt+c: that was not a c here.
	chatCBinding = binding{Keys: "c", Help: "close the chat, the draft kept (in the input it is a letter)", Act: ActChat, match: func(k Key) bool { return !k.Alt && runeIs('c')(k) }}

	chatHistoryBindings = []binding{
		{Keys: arrows, Hint: "select", Help: "the message before or after", Act: ActUp, match: keyIs(keyUp)},
		{Keys: GlyphDownArrow, Act: ActDown, match: keyIs(keyDown)},
		{Keys: "enter", Hint: "expand", Help: "a report unfolds (Review), an open question's panel takes the keyboard, a long message unfolds or folds", Act: ActOpen, match: keyIs(keyEnter)},
		{Keys: "esc", Hint: "back to compose", Help: "back to the composer, its draft as it was", Act: ActClose, match: keyIs(keyEscape)},
		escEscBinding, chatCBinding,
		{Keys: "tab", Help: "the chat's next state (Compose, History, the pending card); shift-tab the one before", Act: ActChatNext, match: keyIs(keyTab)},
		{Keys: "shift-tab", Help: "the chat's state before (tab the next)", Act: ActChatPrev, match: keyIs(keyBacktab)},
	}
	chatReviewBindings = []binding{
		{Keys: "esc", Hint: "back to chat", Help: "the technical details fold first, then the report, back where it was opened", Act: ActClose, match: keyIs(keyEscape)},
		escEscBinding, chatCBinding,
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
	if act == ActChat { // c, or a click on Esc Esc's hint
		m.closeChat()
		return nil
	}
	if c.focus == chatHistory {
		switch act {
		case ActUp, ActDown:
			m.chatSelect(c, map[Action]int{ActUp: -1, ActDown: 1}[act])
			return nil
		case ActOpen:
			return m.chatHistoryEnter(c)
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
		m.chatKeyTop(c, reportRowKey(ch, id))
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

// chatToggle unfolds or folds the long message of key, its head kept in
// view. false: it is not a long one.
func (m *Model) chatToggle(c *composeState, key string) bool {
	ch := c.chat
	i := slices.Index(ch.keys, key)
	for i >= 0 && i < len(ch.keys) && ch.keys[i] == key && ch.kinds[i] == rowApart {
		i++
	}
	if i < 0 || i >= len(ch.keys) || ch.keys[i] != key || ch.kinds[i] != rowHot {
		return false
	}
	if ch.whole == nil {
		ch.whole = map[string]bool{}
	}
	ch.whole[key], ch.dirty = !ch.whole[key], true
	m.chatLayout(c)
	m.chatKeyTop(c, key)
	return true
}

// chatHistoryEnter is Enter in History: a report unfolds (Review), an open
// question's panel takes the keyboard (Decision), a long message unfolds or
// folds.
func (m *Model) chatHistoryEnter(c *composeState) tea.Cmd {
	ch := c.chat
	if id, ok := chatReportOfKey(ch.sel); ok {
		m.chatOpenReport(c, id, chatHistory)
		return nil
	}
	if q, ok := m.chatQuestionOfKey(ch, ch.sel); ok {
		if !panelQuestion(q) {
			return m.chatDecisionTyped(q) // its page
		}
		return m.chatOpenDecision(c, q, chatHistory)
	}
	m.chatToggle(c, ch.sel)
	return nil
}

// chatReportOfKey is the report id a row key draws, if any.
func chatReportOfKey(key string) (string, bool) {
	if id, ok := strings.CutPrefix(key, "e:report:"); ok {
		return id, true
	}
	return strings.CutPrefix(key, reportCardKey)
}

// chatRowAt is the thread's row index at screen row y, -1 for none.
func (m *Model) chatRowAt(c *composeState, y int) int {
	ch := c.chat
	if ch == nil {
		return -1
	}
	_, tr, _, _ := m.chatZones(c)
	if y < tr.Y || y >= tr.Y+tr.H {
		return -1
	}
	if i := max(0, len(ch.keys)-ch.back-tr.H) + y - tr.Y; i < len(ch.keys) {
		return i
	}
	return -1
}

// chatClickRow is a click on the thread's row y (screen row): anywhere on a
// report unfolds it (Review) or folds it back, on a long message unfolds or
// folds it, on an open question gives its panel the keyboard; any other
// message is selected (History). false: no message there.
func (m *Model) chatClickRow(c *composeState, y int) (tea.Cmd, bool) {
	ch := c.chat
	i := m.chatRowAt(c, y)
	if i < 0 || ch.keys[i] == "" {
		return nil, false
	}
	key, hot := ch.keys[i], ch.kinds[i] == rowHot
	if c.focus == chatDecision { // a click in the thread: Decision leaves, nothing sent
		m.chatCloseDecision(c, true)
	}
	if id, ok := chatReportOfKey(key); ok && hot {
		if c.focus != chatReview && ch.open[id] { // left unfolded beside the page (chatBlur)
			delete(ch.open, id)
			delete(ch.details, id)
			ch.dirty = true
			m.chatLayout(c)
			return nil, true
		}
		if c.focus == chatReview {
			same := ch.review == id
			m.chatCloseReport(c, false)
			if same {
				return nil, true
			}
		}
		m.chatOpenReport(c, id, c.focus)
		return nil, true
	}
	if c.focus == chatReview {
		m.chatCloseReport(c, true)
	}
	if q, ok := m.chatQuestionOfKey(ch, key); ok && hot && panelQuestion(q) {
		return m.chatOpenDecision(c, q, chatCompose), true
	}
	c.focus, ch.sel, ch.dirty = chatHistory, key, true
	m.chatLayout(c)
	if hot {
		m.chatToggle(c, key)
	}
	return nil, true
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
