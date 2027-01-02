package main

import (
	"slices"
	"strings"

	tea "charm.land/bubbletea/v2"

	"github.com/netbja/agent-bus-monitor/bus"
)

// The chat's states and their keys (chat-v3-plan §2.2, §4, step C3).
// Compose is the composer's table (composeBindings); History
// has its own, so the footer names only what acts there. A printable key
// neither binds returns to Compose and is typed: nothing typed is lost.

// chatFocus is who has the chat's keyboard.
type chatFocus int

const (
	chatCompose  chatFocus = iota // the composer
	chatHistory                   // a selected message of the thread
	chatDecision                  // the card of what waits (chat_card.go, chat_decision.go)
	chatPick                      // the agent selector (chat_pick.go, step C5)
)

var (
	// chatPasteBinding is Ctrl+V out of the input. Esc then Ctrl+V in one write is the Esc.
	chatPasteBinding = binding{Keys: "Ctrl+V", Help: "back to the input, the clipboard pasted there, as any paste", Act: ActPasteImage, match: func(k Key) bool { return !k.Alt && keyIs(keyCtrlV)(k) }}

	// escEscBinding is chatEsc's, for the hints and Help: no key press is it, a
	// click on its hint is.
	escEscBinding = binding{Keys: "Esc Esc", Hint: "close", Help: "close the chat, the draft kept: two Esc within half a second, the first acting at once (one that closes a list, or clears a selection does not count)", Act: ActChat, match: never}
	// chatCBinding is c out of the input. Esc then c in one write arrives as
	// Alt+c: that was not a c here.
	chatCBinding = binding{Keys: "c", Help: "close the chat, the draft kept (in the input it is a letter)", Act: ActChat, match: func(k Key) bool { return !k.Alt && runeIs('c')(k) }}

	chatHistoryBindings = []binding{
		{Keys: arrows, Hint: "select", Help: "the message before or after; the header says who wrote it and when", Act: ActUp, match: keyIs(keyUp)},
		{Keys: GlyphDownArrow, Act: ActDown, match: keyIs(keyDown)},
		{Keys: "enter", Hint: "open", Help: "a long message unfolds or folds (unfolding a report that asks nothing reads it), a report opens its page (it marks it read), a question still open gives its card the keyboard", Act: ActOpen, match: keyIs(keyEnter)},
		{Keys: "y", Hint: "copy", Help: "copy the message, as it was written", Act: ActCopy, match: runeIs('y')},
		chatPasteBinding,
		{Keys: "R", Hint: "reply", Help: "the reply, prefilled, into the composer when it is empty; a draft is kept", Act: ActChatReply, match: runeIs('R')},
		{Keys: "m", Help: "mark a report read (unfolding one that asks nothing does; so does a key or a click in the chat once its end was shown 2 s, unless it needs something from you)", Act: ActChatRead, match: runeIs('m')},
		{Keys: "esc", Hint: "back to compose", Help: "back to the composer, its draft as it was", Act: ActClose, match: keyIs(keyEscape)},
		escEscBinding, chatCBinding,
		{Keys: "tab", Help: "the chat's next place: the card of what waits for you, or the input; shift-tab the one before", Act: ActChatNext, match: keyIs(keyTab)},
		{Keys: "shift-tab", Help: "the chat's place before (tab the next)", Act: ActChatPrev, match: keyIs(keyBacktab)},
	}
)

// chatMode is the mode of the chat's state.
func chatMode(c *composeState) Mode {
	switch c.focus {
	case chatHistory:
		return ModeChatHistory
	case chatDecision:
		return ModeChatDecision
	case chatPick:
		return ModeChatPick
	}
	return ModeCompose
}

// chatStateKey is a key in History or Decision.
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
	if act == ActPasteImage { // the keyboard at once: an Enter may come before the clipboard is read
		m.chatToInput(c)
		return m.modeKey(k)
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
		case ActCopy:
			p, ok := m.chatPickedOf(ch, ch.sel)
			if !ok {
				m.ui.flash, m.ui.flashErr = "nothing to copy here", false
				return nil
			}
			return m.copy(p.text, "message")
		case ActChatReply:
			m.chatReply(c)
			return nil
		case ActChatRead:
			if id, ok := chatReportOfKey(ch.sel); ok {
				m.markLineRead(id)
				m.ui.flash, m.ui.flashErr = "marked read", false
				return nil
			}
			act = ActNone // no report: a letter, typed
		}
	} else if c.focus == chatDecision {
		if cmd, ok := m.chatDecisionAct(c, act, k); ok {
			return cmd
		}
		act = ActNone // a digit on a card without options: a letter, typed
	}
	if act == ActNone && k.Code == keyRune && !k.Alt { // typed: back to the composer, the letter in it
		if c.focus == chatDecision {
			m.chatCardLeave(c)
		}
		c.focus, ch.sel, ch.dirty = chatCompose, "", true
		m.chatLayout(c)
		return m.modeKey(k)
	}
	return nil
}

// chatReply is R on the selected message: the reply, prefilled as a page's r
// does, into the composer when it is empty; a draft is never replaced.
func (m *Model) chatReply(c *composeState) {
	p, ok := m.chatPickedOf(c.chat, c.chat.sel)
	switch {
	case !ok || p.ev.ID == "":
		m.ui.flash, m.ui.flashErr = "nothing to reply to here", false
		return
	case p.who != c.chat.agent:
		m.ui.flash, m.ui.flashErr = "a reply to "+Preview(p.who)+" goes in its own chat: enter then r", false
		return
	case strings.TrimSpace(c.area.value()) != "":
		m.ui.flash, m.ui.flashErr = "your draft is kept: the reply was not put in", false
		return
	}
	c.focus, c.chat.sel, c.chat.dirty = chatCompose, "", true
	c.area.set(replyPrefill(m.replySource(p.ev)))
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

// chatToggle unfolds or folds the long message of key, its start kept in
// view; a report unfolded is read, unless it waits for the person: only its card's
// button ends that one. false: it is not a long one.
func (m *Model) chatToggle(c *composeState, key string) bool {
	ch := c.chat
	i := slices.Index(ch.keys, key)
	for i >= 0 && i < len(ch.keys) && ch.keys[i] == key && ch.kinds[i] != rowHot { // the time over it, the words that it was not sent from here
		i++
	}
	if i < 0 || i >= len(ch.keys) || ch.keys[i] != key || ch.kinds[i] != rowHot {
		return false
	}
	if ch.whole == nil {
		ch.whole = map[string]bool{}
	}
	ch.whole[key], ch.dirty = !ch.whole[key], true
	if id, ok := chatReportOfKey(key); ok && ch.whole[key] && !m.reportWaits(ch, id) {
		m.markLineRead(id)
		m.refresh()
	}
	m.chatLayout(c)
	m.chatKeyTop(c, key)
	return true
}

// chatHistoryEnter is Enter in History: a long message unfolds or folds, a
// report that is whole opens its page, the chat suspended, and a
// question still open gives its card the keyboard.
func (m *Model) chatHistoryEnter(c *composeState) tea.Cmd {
	ch := c.chat
	if id, ok := chatReportOfKey(ch.sel); ok {
		if !ch.whole[ch.sel] && m.chatToggle(c, ch.sel) {
			return nil
		}
		ev, ok := m.chatReportEvent(ch, id)
		if !ok {
			m.ui.flash, m.ui.flashErr = "this report is no longer retained", true
			return nil
		}
		m.chatSuspend(awayPage) // Esc there brings the same chat back
		return m.pushMessage(ev, bus.IDTime(ev.ID))
	}
	if m.chatCardAt(ch, ch.sel) {
		cmd, _ := m.chatCardGo(c)
		return cmd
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

// chatClickRow is a click on the thread's row y (screen row): it selects the
// message (History) and unfolds or folds a long one; on a question still
// open it gives its card the keyboard. false: no message there.
func (m *Model) chatClickRow(c *composeState, y int) (tea.Cmd, bool) {
	ch := c.chat
	i := m.chatRowAt(c, y)
	if i < 0 || ch.keys[i] == "" {
		return nil, false
	}
	key, hot := ch.keys[i], ch.kinds[i] == rowHot
	if c.focus == chatDecision { // a click in the thread: the card is left, nothing sent
		m.chatCardLeave(c)
	}
	if hot && m.chatCardAt(ch, key) {
		return m.chatCardGo(c)
	}
	c.focus, ch.sel, ch.dirty = chatHistory, key, true
	m.chatLayout(c)
	if hot {
		m.chatToggle(c, key)
	}
	return nil, true
}

// chatToInput gives the input the keyboard from the card or a selected message, as a
// typed letter does: what is pasted is the message's, and so is the Enter after it.
func (m *Model) chatToInput(c *composeState) {
	if c.focus == chatHistory || c.focus == chatDecision {
		m.chatLeaveStates(c)
		m.chatLayout(c)
	}
}

// chatLeaveStates ends what History or Decision held as the chat
// closes: its thread is kept (m.ui.chats), and the chat opens in Compose.
func (m *Model) chatLeaveStates(c *composeState) {
	if c.focus == chatPick {
		c.focus, c.agentQ, c.agentRow, c.agentTop = chatCompose, "", 0, 0
	}
	if c.chat == nil || c.focus == chatCompose {
		return
	}
	if c.focus == chatDecision {
		m.chatCardLeave(c)
	}
	c.focus, c.chat.sel, c.chat.dirty = chatCompose, "", true
}
