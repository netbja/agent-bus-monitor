package main

import (
	"maps"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"

	tea "charm.land/bubbletea/v2"

	"github.com/netbja/agent-bus-monitor/bus"
)

// The chat's agent selector (chat-v3-plan §2.2 Pick, §4, step C5; the
// person's Q3: Ctrl+A, and a click on the header's agent name, so a
// multiplexer that swallows Ctrl+A never leaves it unreachable). It lists
// the team in Tab's old order (chatTeam), each agent with its state and
// its unread, then @all for a broadcast; typing filters, Enter switches to
// the agent's own draft, Esc keeps the conversation. The recipient field no
// longer takes the keyboard: its typing is this filter.
//
// And Tab (C§K): the chat's states in a cycle, Compose, History, the
// focused pending card (a report selected, or Decision), Compose again; Shift+Tab the
// other way. Tab never switches agent, and outside the chat it is unchanged.

var chatPickBindings = []binding{
	{Keys: arrows, Hint: "select", Help: "the agent before or after", Act: ActUp, match: keyIs(keyUp)},
	{Keys: GlyphDownArrow, Act: ActDown, match: keyIs(keyDown)},
	{Keys: "enter", Hint: "switch", Help: "the chat with the selected agent, on its own draft; a name no row matches is taken as typed", Act: ActOpen, match: keyIs(keyEnter)},
	{Keys: "esc", Hint: "keep", Help: "back to the composer, the same agent and draft", Act: ActClose, match: keyIs(keyEscape)},
	{Keys: "type", Hint: "filter", Help: "the agents whose name starts with what is typed (@ optional); Backspace erases", Act: ActNone, match: never},
	{Keys: "Ctrl+L", Help: "empty the filter", Act: ActClearText, match: keyIs(keyCtrlL)},
	{Keys: "Ctrl+V", Help: "paste the clipboard's text into the filter (its first line)", Act: ActPasteImage, match: keyIs(keyCtrlV)},
}

// chatPickAll is the selector's broadcast row.
const chatPickAll = "all"

// chatPickOpen gives the selector the keyboard, its filter seeded: Ctrl+A,
// a click on the header, a chat opened with no recipient. What another
// state held open folds first; the composer's draft is never touched.
func (m *Model) chatPickOpen(c *composeState, seed string) {
	if c == nil || c.kind != composeMessage {
		return
	}
	m.chatLeaveStates(c)
	c.leaveField()
	c.focus, c.agentQ, c.agentRow, c.agentTop = chatPick, strings.TrimPrefix(seed, "@"), 0, 0
	if c.chat != nil {
		c.chat.dirty = true
	}
}

// chatPickRows are the selector's names for its filter: the team, then
// all, those starting with the filter.
func (m *Model) chatPickRows(c *composeState) []string {
	q := strings.ToLower(strings.TrimPrefix(c.agentQ, "@"))
	var out []string
	for _, n := range append(m.chatTeam(), chatPickAll) {
		if strings.HasPrefix(strings.ToLower(n), q) && !slices.Contains(out, n) {
			out = append(out, n)
		}
	}
	return out
}

// chatPickKey is a key while the selector has the keyboard.
func (m *Model) chatPickKey(act Action, k Key) tea.Cmd {
	c := m.ui.compose
	rows := m.chatPickRows(c)
	switch {
	case act == ActClose:
		m.chatPickClose(c)
	case act == ActUp || act == ActDown:
		if len(rows) > 0 {
			c.agentRow = max(0, min(len(rows)-1, c.agentRow+map[Action]int{ActUp: -1, ActDown: 1}[act]))
			m.chatPickShow(c)
		}
	case act == ActOpen:
		m.chatPickTake(c, rows)
	case act == ActPasteImage: // the clipboard's text comes back through pasteCompose: the filter
		return pasteImageCmd(m.cfg.clip, m.cfg.attachDir, maps.Clone(m.ui.pastedImages))
	case act == ActClearText:
		c.agentQ, c.agentRow, c.agentTop = "", 0, 0
	case k.Code == keyBackspace:
		if c.agentQ != "" {
			_, n := utf8.DecodeLastRuneInString(c.agentQ)
			c.agentQ, c.agentRow, c.agentTop = c.agentQ[:len(c.agentQ)-n], 0, 0
		}
	case act == ActNone && k.Code == keyRune: // a rune marked Alt too: a dead key's or AltGr's character (compose-dead-keys)
		if k.Rune == '@' && c.agentQ == "" {
			return nil // @coder typed as the field took it: the @ is optional
		}
		c.agentQ, c.agentRow, c.agentTop = c.agentQ+string(k.Rune), 0, 0
	}
	return nil
}

// chatPickPaste is a paste while the selector is open: its first line
// goes in the filter, as the recipient field took one line only.
func (m *Model) chatPickPaste(c *composeState, s string) {
	s, _, _ = strings.Cut(s, "\n")
	c.agentQ, c.agentRow, c.agentTop = strings.TrimPrefix(c.agentQ+strings.TrimSpace(s), "@"), 0, 0
}

// chatPickClose is Esc: the composer again, agent and draft unchanged.
func (m *Model) chatPickClose(c *composeState) {
	c.focus, c.agentQ, c.agentRow, c.agentTop = chatCompose, "", 0, 0
	if c.chat != nil {
		c.chat.dirty = true
	}
	m.layoutCompose()
}

// chatPickTake is Enter: the selected agent's chat on its own draft (the
// one being left saved in its slot, §2.1); a filter no row matches is the
// name as typed, as the recipient field took any name.
func (m *Model) chatPickTake(c *composeState, rows []string) {
	name := ""
	switch q := strings.TrimSpace(strings.TrimPrefix(c.agentQ, "@")); {
	case len(rows) > 0:
		name = rows[min(c.agentRow, len(rows)-1)]
	case bus.ValidName(q):
		name = q
	default:
		m.ui.flash, m.ui.flashErr = "no agent matches "+Preview(c.agentQ)+": type a name, or Esc", true
		return
	}
	if name == c.recipient() {
		m.chatPickClose(c)
		return
	}
	m.saveMessageCompose()
	m.openMessageCompose("", name)
}

// chatPickVisible is how many agent rows the selector draws: the thread's
// rows less the filter's.
func (m *Model) chatPickVisible(c *composeState) int {
	_, tr, _, _ := m.chatZones(c)
	return max(1, tr.H-1)
}

// chatPickShow scrolls the list to its selected row.
func (m *Model) chatPickShow(c *composeState) {
	vis := m.chatPickVisible(c)
	switch {
	case c.agentRow < c.agentTop:
		c.agentTop = c.agentRow
	case c.agentRow >= c.agentTop+vis:
		c.agentTop = c.agentRow - vis + 1
	}
}

// chatPickWheel scrolls the selector's own list (W2), the selection kept.
func (m *Model) chatPickWheel(c *composeState, delta int) {
	n := len(m.chatPickRows(c))
	c.agentTop = max(0, min(max(0, n-m.chatPickVisible(c)), c.agentTop+delta))
}

// chatPickUnread is the person's unread lines from agent (Activity's
// marks), the count a row shows.
func (m *Model) chatPickUnread(agent string) int {
	n := 0
	for _, fl := range m.feed.feed {
		if !fl.sep && fl.mark == markUnread && fl.ev.Agent == agent {
			n++
		}
	}
	return n
}

// chatPickLines are the selector's lines: the filter, then its rows from
// the scroll's top, the selected one marked.
func (m *Model) chatPickLines(c *composeState, h int) []Line {
	rows := m.chatPickRows(c)
	head := Line{{Text: "to: ", Role: RoleMuted}, {Text: "@" + Preview(c.agentQ), Role: RoleText}, {Text: " ", Role: RoleText, Reverse: true}}
	if len(rows) == 0 {
		head = append(head, Seg{Text: "   no agent matches: Enter takes the name as typed", Role: RoleMuted})
	}
	out := []Line{head}
	for i := c.agentTop; i < len(rows) && len(out) < h; i++ {
		cur := Seg{Text: "  "}
		if i == c.agentRow {
			cur = Seg{Text: GlyphPrompt + " ", Role: RoleAccent, Bold: true}
		}
		l := Line{cur}
		if rows[i] == chatPickAll {
			l = append(l, Seg{Text: GlyphNone + " ", Role: RoleMuted}, Seg{Text: "@all", Role: RoleText}, Seg{Text: " " + GlyphNone + " a broadcast to every agent", Role: RoleMuted})
		} else {
			l = append(l, m.chatAgentStatus(rows[i])...)
			if n := m.chatPickUnread(rows[i]); n > 0 {
				l = append(l, Seg{Text: "  " + strconv.Itoa(n) + " unread", Role: RoleAccent, Bold: true})
			}
		}
		if i == c.agentRow {
			for j := range l {
				l[j].Bold = true
			}
		}
		out = append(out, l)
	}
	return out
}

// drawChatPick draws the selector over the thread's rows.
func (m *Model) drawChatPick(g *grid, c *composeState, tr Rect) {
	for y := tr.Y; y < tr.Y+tr.H; y++ {
		drawLine(g, tr.X, y, tr.W, nil, false)
	}
	for i, l := range m.chatPickLines(c, tr.H) {
		drawLine(g, tr.X, tr.Y+i, tr.W, l, false)
	}
}

// chatTab is Tab (dir 1) or Shift+Tab (dir -1) in the chat (C§K): Compose
// → History → the focused pending card → Compose, or backwards; a step
// with nothing to hold is passed (no card: History ↔ Compose). It never
// switches agent, and a card that opens a page is not a step.
func (m *Model) chatTab(c *composeState, dir int) {
	ch := c.chat
	if c.kind != composeMessage || ch == nil {
		return
	}
	from, sel := c.focus, ""
	if c.chat != nil {
		sel = c.chat.sel
	}
	if from == chatPick {
		return
	}
	m.chatLeaveStates(c)
	c.leaveField() // the text's selection ends with the focus that leaves it
	switch {
	case from == chatCompose && dir > 0, from == chatDecision && dir < 0:
		m.chatTabHistory(c)
	case from == chatHistory && dir > 0, from == chatCompose && dir < 0:
		if !m.chatTabCard(c, sel) && from == chatCompose {
			m.chatTabHistory(c)
		}
	}
	m.chatLayout(c)
}

// chatTabHistory gives History the keyboard on the newest message (the
// one a click would select), none: Compose stays.
func (m *Model) chatTabHistory(c *composeState) {
	ch := c.chat
	ks := chatMessageKeys(ch)
	if len(ks) == 0 {
		return
	}
	c.focus, ch.sel, ch.dirty = chatHistory, ks[len(ks)-1], true
	m.chatShow(c, ch.sel)
}

// chatTabCard opens the focused pending card inline, from History's step:
// in master's thread the focused card when it is a report (selected, unless
// sel, the message left, is that one) or an ask (Decision); elsewhere the focused question (Decision). false:
// none to open inline.
func (m *Model) chatTabCard(c *composeState, sel string) bool {
	ch := c.chat
	if m.chatAgent(c) != ch.agent {
		return false
	}
	if m.chatInbox(ch) {
		cards := m.inboxOpen()
		focus := inboxFocus(ch, cards)
		i := slices.IndexFunc(cards, func(x inboxCard) bool { return x.key == focus })
		if i < 0 {
			return false
		}
		if id, ok := strings.CutPrefix(focus, "report:report:"); ok {
			if _, ok := m.chatReportEvent(ch, id); ok && reportRowKey(ch, id) != sel {
				m.chatShowReport(c, id)
				return true
			}
		}
		if cards[i].askID != "" && !m.chatWide() { // beside the page a question opens in its window, on Enter or Ctrl+R
			if q, ok := m.askQuestion(cards[i].askID); ok && panelQuestion(q) {
				m.chatOpenDecision(c, q, chatHistory)
				return true
			}
		}
		return false
	}
	q, ok := m.chatFocusedQuestion(ch)
	if !ok || !panelQuestion(q) || m.chatWide() {
		return false
	}
	m.chatOpenDecision(c, q, chatHistory)
	return true
}
