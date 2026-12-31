package main

import (
	"fmt"
	"slices"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/netbja/agent-bus-monitor/bus"
)

// The chat beside the page (redesign plan §4.3): from besideMin columns it
// takes the right of the screen on every tab, and the page the rest. There it
// is drawn whoever has the keyboard: with it, the chat is m.ui.compose, as over
// the page; without, m.ui.beside. One of the two holds it, never both.
const (
	besidePage = 111 // the page's least: four columns of 26 and their gaps, and its edges
	besideChat = 40  // the chat's least
	besideMin  = besidePage + besideChat
)

// chatWide: the chat has its place beside the page.
func (m *Model) chatWide() bool { return m.width >= besideMin }

// chatState is the chat on this screen, with the keyboard or without it; nil
// when it is closed.
func (m *Model) chatState() *composeState {
	if c := m.ui.compose; c != nil && c.kind == composeMessage {
		return c
	}
	return m.ui.beside
}

// chatBeside: the chat is drawn beside the page now.
func (m *Model) chatBeside() bool { return m.chatWide() && m.chatState() != nil }

// chatTyping: the chat beside the page has the keyboard.
func (m *Model) chatTyping() bool { return m.chatBeside() && m.ui.compose == m.chatState() }

// pageWidth is what the chat leaves the page: all the screen when it is not
// beside it.
func (m *Model) pageWidth() int {
	if m.chatBeside() {
		return m.width - besideWidth(m.width, m.cfg.settings.ChatWidth)
	}
	return m.width
}

// headTier is the header's tier: it keeps the whole width over the chat.
func (m *Model) headTier() Tier {
	if m.layout.Chat.W > 0 {
		return TierWide
	}
	return m.layout.Tier
}

// besideWidth is the chat's width beside the page on w columns: pct percent
// (chatPercent), besideChat at least, besidePage left to the page.
func besideWidth(w, pct int) int {
	return clamp(w*chatPercent(pct)/100, besideChat, w-besidePage)
}

// withChat gives l, laid out for the page, the chat at its right, from under
// the header to the bottom; the header keeps the w columns.
func withChat(l shellLayout, w, h int) shellLayout {
	if l.Tier == TierTooSmall || l.Header.W == w {
		return l
	}
	l.Chat = Rect{l.Header.W, l.Header.H, w - l.Header.W, h - l.Header.H}
	l.Header.W = w
	return l
}

// setChatOpen keeps whether the chat is open beside the page, in the local file
// too: busmon starts as it was left.
func (m *Model) setChatOpen(open bool) {
	if m.ui.chatOpen == open {
		return
	}
	m.ui.chatOpen = open
	m.cache_().ChatOpen = &open
	m.sig.readDirty = true // saved at the end of this update (afterUpdate)
}

// syncBeside keeps the chat drawn beside the page while it is open: at the
// start, on a screen wide again, once what replaced it is sent. Called before
// every layout.
func (m *Model) syncBeside() {
	if c := m.ui.compose; c != nil && c.kind == composeMessage && m.chatWide() {
		m.setChatOpen(true)
		if c.focus == chatDecision { // held over the page: beside it a question is answered in its window
			m.chatCloseDecision(c, true)
		}
	}
	if !m.chatWide() || !m.ui.chatOpen || !m.snap.polled || m.chatState() != nil || m.ui.chatAway != nil {
		return
	}
	m.ui.beside = m.newMessage(m.draftFor(m.masterName()))
	m.layoutCompose()
}

// closeBeside is a resize under besideMin: the chat beside the page closes, its
// draft kept. What the person chose, open, stands for the next wide screen.
func (m *Model) closeBeside() {
	if m.chatTyping() {
		m.chatBlur()
	}
	m.dropBeside()
}

// dropBeside takes the chat without the keyboard off the screen, its draft
// saved and its thread kept.
func (m *Model) dropBeside() {
	c := m.ui.beside
	if c == nil {
		return
	}
	m.ui.beside = nil
	m.chatLeft(c)
}

// chatLeft is what a chat window leaves as it closes: the chat opens again in
// Compose (chat-v3-plan §2.2), a question put off is shown again with it, its
// draft is saved.
func (m *Model) chatLeft(c *composeState) {
	m.chatLeaveStates(c)
	if ch := c.chat; ch != nil {
		ch.panelKey, ch.later = "", nil
	}
	m.saveDraftOf(c)
}

// focusChat gives the chat beside the page the keyboard; false when there is
// none, or it has it.
func (m *Model) focusChat() bool {
	c := m.ui.beside
	if c == nil {
		return false
	}
	m.ui.compose, m.ui.beside = c, nil
	if m.ui.line != lineNone {
		m.leaveLine(true)
	}
	m.layoutCompose()
	return true
}

// chatBlur gives the keyboard back to the page; the chat stays beside it as it
// is: text, cursor, mode, what is unfolded.
func (m *Model) chatBlur() {
	c := m.ui.compose
	if c == nil || c.kind != composeMessage {
		return
	}
	if c.focus == chatPick {
		m.chatLeaveStates(c)
	}
	c.focus, c.at = chatCompose, nil
	if ch := c.chat; ch != nil && (ch.sel != "" || ch.review != "") { // a report left unfolded stays so: a click folds it
		ch.sel, ch.review, ch.dirty = "", "", true
	}
	m.ui.compose, m.ui.beside = nil, c
	m.besideNext()
	m.ui.askDraft, m.ui.broadcastDraft = "", ""
	m.setChatOpen(true)
	m.layoutCompose()
}

// besideNext shows the next draft held for the agent of the chat beside the page
// in its input, once that is empty: over the page it opens with the next window.
func (m *Model) besideNext() {
	c := m.ui.beside
	if c == nil || !c.draft().empty() || c.slot != c.recipient() {
		return
	}
	m.spendDraft(c.slot)
	d, ok := m.ui.drafts[c.slot]
	if !ok {
		return
	}
	c.area.set(d.body)
	c.area.cur = max(0, len(c.area.text)-d.tail)
	c.setChip(d.chip)
	m.layoutCompose()
}

// toggleChat is c and the header's chevron: it closes the chat, whoever it is
// on (closeChat), or opens it: beside the page on master, with no keyboard; under besideMin over the page, on
// master.
func (m *Model) toggleChat() {
	defer m.holdAgentOpen()()
	switch {
	case m.chatState() != nil, m.questionWindow():
		m.closeChat() // which says why it cannot, with a question open
	case m.chatWide():
		m.openMasterChat()
		m.chatBlur()
	default:
		m.openMasterChat()
	}
}

// questionWindow: a question's window is open over the columns.
func (m *Model) questionWindow() bool { return m.inWindow() && m.rd.top().kind == ovAsk }

// chatWord is c's word in the footer: what it does now, and closed, how many
// messages of master came since the chat showed them.
func (m Model) chatWord() string {
	if m.chatBeside() {
		return "close chat"
	}
	if n := m.chatUnseen(); n > 0 {
		return fmt.Sprintf("chat %s %d new", GlyphNone, n)
	}
	return "chat"
}

// hideOlderCmd is the command that hides the chat's older messages.
const hideOlderCmd = "hide-older"

// besideHints are the chat's hints while the page has the keyboard.
func besideHints() []composeHint {
	return []composeHint{{keys: "i", word: "write", act: ActCompose}, {keys: "c", word: "close", act: ActChat}}
}

// atAt: (x, y) is on the @ popup, open over the chat's input and the page.
func (m *Model) atAt(x, y int) bool {
	if m.ui.compose == nil || m.ui.compose.at == nil {
		return false
	}
	fr, _ := m.atRects()
	return fr.contains(x, y)
}

// clickLeavesChat gives the keyboard back to the page on a click at (x, y) out
// of the chat beside it, which then does what it does there; the header's
// envelope and theme leave the text being typed (click).
func (m *Model) clickLeavesChat(x, y int) {
	if !m.chatTyping() || m.overChat() || m.chatPane().contains(x, y) || m.atAt(x, y) {
		return
	}
	if h := m.layout.Header; y >= h.Y && y < h.Y+h.H {
		if hit := m.headerAt(x, y-h.Y).hit; hit == hitUnread || hit == hitTheme || hit == hitChevron {
			return
		}
	}
	m.chatBlur()
}

// besideClickAt is a click at (x, y) on the chat beside the page while the page
// has the keyboard, ok false when it is not one. In the input it takes the
// keyboard, as on the header, whose agent selector needs it; anywhere else it
// does what it does with the keyboard, and the page keeps it.
func (m *Model) besideClickAt(x, y int) (cmd tea.Cmd, ok bool) {
	c := m.ui.beside
	if c == nil || !m.chatWide() || !m.chatPane().contains(x, y) {
		return nil, false
	}
	if m.chatCloseHit(x, y) {
		m.closeChat()
		return nil, true
	}
	f, _, ruleY, in := m.chatZones(c)
	if n := m.chatFootN(); y >= f.Y+f.H-1-n && y < f.Y+f.H-1 {
		_, hits := m.chatFootRows(f.W - 4)
		for _, h := range hits {
			if h.row == y-(f.Y+f.H-1-n) && x >= f.X+2+h.x && x < f.X+2+h.x+h.w {
				return m.runPanelAct(h.act), true
			}
		}
		return nil, true
	}
	box := y >= in.Y && y < in.Y+in.H
	if ruleY >= 0 { // its borders too
		box = y >= in.Y-1 && y <= in.Y+in.H
	}
	m.focusChat()
	cmd = m.composeClick(x, y)
	if !box && m.ui.compose == c && c.focus != chatPick {
		m.chatBlur()
	}
	return cmd, true
}

// questionAbout is the thread's line for ask a, open, beside the page.
func questionAbout(a bus.Ask) string {
	if t := Preview(nowScrub(a.Task)); strings.TrimSpace(t) != "" {
		return "A question waits for you about " + t
	}
	return "A question waits for you from " + Preview(a.From)
}

// chatQuestionLine is text with "← open" at its end in w cells, on as many rows
// as it needs, and the time at when it fits.
func (m *Model) chatQuestionLine(text string, at time.Time, w int) []Line {
	open := Line{{Text: "  "}, {Text: GlyphArrowL + " open", Role: RoleAccent, Bold: true}}
	out := wrapPlain(text, w, RoleText, false)
	if n := len(out) - 1; n < 0 || out[n].Width()+open.Width() > w {
		out = append(out, open[1:])
	} else {
		out[n] = append(slices.Clone(out[n]), open...)
	}
	if at.IsZero() {
		return out
	}
	if n, right := len(out)-1, m.chatRight("", at, false); right.Width() > 0 && out[n].Width()+right.Width()+1 <= w {
		out[n] = rowRight(out[n], right, w)
	}
	return out
}

// openQuestion opens question q from the chat beside the page in its window,
// its card selected when one holds it, no option chosen. It answers nothing.
func (m *Model) openQuestion(q chatQuestion) tea.Cmd {
	a, ok := findAsk(m.snap.asks, q.askID)
	if !ok {
		return nil
	}
	m.chatBlur()
	m.closeReader()
	if bus.PromoteQuestion(q.qid) {
		return m.promoteFromAsk(a, q.qid)
	}
	m.focusTab(PanelNow)
	m.refresh()
	key := ""
	for _, c := range m.inboxOpen() { // none for a question that is part of another entry: a plan draft's
		if c.askID == a.ID {
			key = c.row.Key
			m.selectCardKey(key)
			break
		}
	}
	cmd, _ := m.pushAskWindow(key, a.ID, "")
	return cmd
}

// chatHide is where the person hid a thread's older messages: the newest id
// shown then on each stream (ids are unique per stream only), and its time.
type chatHide struct {
	Cmd    string `json:"cmd,omitempty"`
	Report string `json:"report,omitempty"`
	At     int64  `json:"at,omitempty"` // ms
}

// holds: e was in the thread when it was hidden. A line being sent never is.
func (h chatHide) holds(e chatEntry) bool {
	last := h.Cmd
	if e.stream == "report" {
		last = h.Report
	}
	return !e.pending && last != "" && !bus.IDLess(last, e.id)
}

// holdsAt: what the thread draws at that time besides its messages (a question,
// a cleared card) was there.
func (h chatHide) holdsAt(at time.Time) bool { return h.At > 0 && at.UnixMilli() <= h.At }

// hideOlder is /hide-older: the open chat's messages go off this screen, or,
// hidden already, are back. Nothing is deleted nor sent.
func (m *Model) hideOlder() {
	c := m.chatState()
	if c == nil || c.chat == nil {
		m.ui.flash, m.ui.flashErr = "no thread is open: c opens the chat", true
		return
	}
	ch, k := c.chat, m.cache_()
	if _, on := k.ChatHidden[ch.agent]; on {
		delete(k.ChatHidden, ch.agent)
		m.ui.flash, m.ui.flashErr = "the older messages are back", false
	} else {
		h := chatHide{}
		note := func(at time.Time) { h.At = max(h.At, at.UnixMilli()) }
		for _, e := range ch.entries {
			if e.pending {
				continue
			}
			last := &h.Cmd
			if e.stream == "report" {
				last = &h.Report
			}
			if *last == "" || bus.IDLess(*last, e.id) {
				*last = e.id
			}
			note(e.at)
		}
		for _, x := range m.chatMarks(ch, nil, max(1, ch.rowsW)) {
			note(x.at)
		}
		if h == (chatHide{}) {
			m.ui.flash, m.ui.flashErr = "no message to hide", false
			return
		}
		if k.ChatHidden == nil {
			k.ChatHidden = map[string]chatHide{}
		}
		k.ChatHidden[ch.agent] = h
		m.ui.flash, m.ui.flashErr = "hidden on this screen only, nothing is deleted: /hide-older again shows them", false
	}
	m.sig.readDirty = true
	ch.dirty = true
	ch.bottom()
	m.layoutCompose()
}

// chatHidden is where ch's older messages are hidden; the zero value hides none.
func (m *Model) chatHidden(ch *chatView) chatHide { return m.cache_().ChatHidden[ch.agent] }

// hiddenRows are the rows in place of what is hidden, n messages of it, and of the
// hidden questions still open.
func (m *Model) hiddenRows(n int, open []bus.Ask, w int) (out, question []Line) {
	what := fmt.Sprintf("%d older messages", n)
	switch n {
	case 0: // answers and cleared cards alone
		what = "Older lines"
	case 1:
		what = "1 older message"
	}
	out = wrapPlain(what+" hidden "+GlyphNone+" /hide-older shows them", w, RoleMuted, false)
	if len(open) == 0 {
		return out, nil
	}
	text := "One question still waits for you"
	if len(open) > 1 {
		text = fmt.Sprintf("%d questions still wait for you", len(open))
	}
	if m.chatWide() {
		return out, m.chatQuestionLine(text, time.Time{}, w)
	}
	return out, wrapPlain(text, w, RoleText, false)
}
