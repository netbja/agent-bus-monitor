package main

import (
	"fmt"
	"slices"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/netbja/agent-bus-monitor/bus"
)

// The question panel (board-plan-chat-r3 §1.6 and §7.3, D§PR8): the focused
// item's question, as wide as the chat, above its input. It shows without a
// key pressed and takes the keyboard (Decision, chat_decision.go) from Down on
// an empty input, Ctrl+R or a click; an option's row clicked is its answer.
// Moving the selection sends nothing. Esc puts the question off.

// cleanupQuestion prefixes the questions of master's cleanup ask, which its
// own table answers (board-plan-chat-r3 §7.4): the panel leaves them out.
const cleanupQuestion = "cleanup-"

// panelQuestion: q is one the panel answers.
func panelQuestion(q chatQuestion) bool { return !strings.HasPrefix(q.qid, cleanupQuestion) }

// panelArm is how long a question just drawn takes no click as its answer: a
// double click on the one before it is not an answer to it.
const panelArm = 500 * time.Millisecond

// panelMin is the least q's panel is drawn in: its title, a line of its
// question, an option if it has any, and its keys.
func panelMin(q chatQuestion) int { return 3 + min(1, len(q.options)) }

// questionRow is a row of the panel; opt is the option it draws, -1 for none.
type questionRow struct {
	line Line
	opt  int
}

// chatFocusedQuestion is the question Ctrl+R acts on: in master's thread the
// focused item's, none when it is no question; elsewhere the one Ctrl+T
// focused while it is open, else the newest.
func (m *Model) chatFocusedQuestion(ch *chatView) (chatQuestion, bool) {
	if m.chatInbox(ch) {
		cards := m.inboxOpen()
		focus := inboxFocus(ch, cards)
		i := slices.IndexFunc(cards, func(x inboxCard) bool { return x.key == focus })
		if i < 0 || cards[i].askID == "" {
			return chatQuestion{}, false
		}
		return m.askQuestion(cards[i].askID)
	}
	qs := m.chatQuestions(ch)
	if len(qs) == 0 {
		return chatQuestion{}, false
	}
	if i := slices.IndexFunc(qs, func(q chatQuestion) bool { return q.askID == ch.focus }); i >= 0 {
		return qs[i], true
	}
	return qs[len(qs)-1], true
}

// chatNextQuestion is Ctrl+T outside master's thread: the agent's question
// asked after the focused one, wrapping.
func (m *Model) chatNextQuestion(c *composeState) bool {
	ch := c.chat
	cur, ok := m.chatFocusedQuestion(ch)
	if !ok {
		return false
	}
	qs := m.chatQuestions(ch)
	i := slices.IndexFunc(qs, func(q chatQuestion) bool { return q.key() == cur.key() })
	next := qs[(i+1)%len(qs)]
	ch.focus = next.askID
	delete(ch.later, next.key())
	m.chatLayout(c)
	m.chatShow(c, "q:"+next.key())
	return true
}

// chatDecisionNext is Ctrl+T in the panel: the next open question after q,
// focused, the keyboard kept. With no other, q stays as it is.
func (m *Model) chatDecisionNext(c *composeState, q chatQuestion) {
	ch := c.chat
	var qs []chatQuestion
	for _, x := range m.chatQuestions(ch) {
		if panelQuestion(x) {
			qs = append(qs, x)
		}
	}
	i := slices.IndexFunc(qs, func(x chatQuestion) bool { return x.key() == q.key() })
	if len(qs) < 2 || i < 0 {
		m.ui.flash, m.ui.flashErr = "no other question", false
		return
	}
	next := qs[(i+1)%len(qs)]
	ch.focus = next.askID
	if m.chatInbox(ch) {
		ch.focus = "ask:" + next.askID
	}
	m.chatOpenDecision(c, next, ch.decideFrom)
}

// chatLater is Esc on the panel: q's panel hides. The question stays open, on
// the pending line and in the header's count.
func (m *Model) chatLater(c *composeState, q chatQuestion) {
	ch := c.chat
	if ch.later == nil {
		ch.later = map[string]bool{}
	}
	ch.later[q.key()] = true
	m.layoutCompose()
}

// chatPanelQuestion is the question the panel shows and who asks it: the one
// Decision holds, else the focused item's unless Esc put it off.
func (m *Model) chatPanelQuestion(c *composeState) (q chatQuestion, from string, ok bool) {
	ch := c.chat
	if c.kind != composeMessage || ch == nil || m.chatAgent(c) != ch.agent || m.chatWide() { // beside the page a question is a line of the thread (chatQuestionLine)
		return chatQuestion{}, "", false
	}
	if q, ok = m.chatDecisionQuestion(ch); !ok {
		if q, ok = m.chatFocusedQuestion(ch); !ok || ch.later[q.key()] || !panelQuestion(q) {
			return chatQuestion{}, "", false
		}
	}
	a, ok := findAsk(m.snap.asks, q.askID)
	return q, a.From, ok
}

// chatPanel is the panel in w cells and at most room rows: its title, the
// question, its numbered options, and its keys. Taller than room, its middle
// scrolls to keep the selected option in view and the title counts what is
// hidden. nil: no question, or no room for one.
func (m *Model) chatPanel(c *composeState, w, room int) []questionRow {
	q, from, ok := m.chatPanelQuestion(c)
	if !ok || room < panelMin(q) {
		return nil
	}
	ch := c.chat
	word, glyph, role := decisionKind(q)
	held, typed := ch.decide == q.key(), m.decisionTyped(q)
	sel := recommendedIndex(bus.AskQuestion{Options: q.options})
	if held {
		sel = ch.pick
	}
	if typed != "" {
		sel = -1
	}
	var mid []questionRow
	for _, l := range wrapPlain(Preview(q.text), w, RoleText, true) {
		mid = append(mid, questionRow{l, -1})
	}
	first, last := 0, 0 // the selected option's rows
	for i, o := range q.options {
		cur, bold := "  ", false
		if i == sel {
			first, bold = len(mid), held
			cur = GlyphPrompt + " "
		}
		l := Line{{Text: cur, Role: role, Bold: bold}, {Text: fmt.Sprintf("%d. ", i+1), Role: RoleMuted}, {Text: Preview(o.Label), Role: RoleText, Bold: bold}}
		if o.Recommended {
			l = append(l, Seg{Text: "  Recommended", Role: RoleMuted})
		}
		l = FitLine(l, w)
		if i == sel && held {
			l = selectedLine(l, w)
		}
		mid = append(mid, questionRow{l, i})
		if o.Description != "" {
			for _, d := range wrapIndented(Preview(o.Description), w, "     ") {
				mid = append(mid, questionRow{d, i})
			}
		}
		if i == sel {
			last = len(mid) - 1
		}
	}
	top, h := 0, min(len(mid), room-2)
	if last >= h {
		top = min(first, last-h+1)
	}
	k, n := m.decisionPos(q)
	pos := fmt.Sprintf(" %d/%d", k, n)
	if top > 0 {
		pos += fmt.Sprintf(" %s%d", GlyphUp, top)
	}
	if below := len(mid) - top - h; below > 0 {
		pos += fmt.Sprintf(" %s%d", GlyphDownArrow, below)
	}
	title := Line{{Text: glyph + " ", Role: role, Bold: true}, {Text: word, Role: role, Bold: true}, {Text: " " + GlyphNone + " ", Role: RoleMuted}, {Text: Preview(from), Role: RoleText}, {Text: pos + " ", Role: RoleMuted}}
	if pad := w - title.Width(); pad > 0 {
		title = append(title, Seg{Text: strings.Repeat(glyphHorizontal, pad), Role: role})
	}
	out := append([]questionRow{{FitLine(title, w), -1}}, mid[top:top+h]...)
	return append(out, questionRow{FitLine(panelKeys(q, held, typed), w), -1})
}

// panelKeys is the panel's last row: what answers, and what puts it off.
func panelKeys(q chatQuestion, held bool, typed string) Line {
	var ks [][2]string
	switch {
	case held && typed != "":
		ks = [][2]string{{"Enter", "open " + typed}}
	case held && len(q.options) == 0:
		ks = [][2]string{{"Enter", "your answer"}}
	case held:
		ks = [][2]string{{arrows, "choose"}, {"Enter/click", "answer"}} // o, the free answer, is the footer's
	case typed != "":
		ks = [][2]string{{"Ctrl+R", typed}}
	case len(q.options) == 0:
		ks = [][2]string{{"Ctrl+R", "answer"}}
	default:
		ks = [][2]string{{GlyphDownArrow + "/Ctrl+R", "choose"}, {"click", "answer"}}
	}
	var l Line
	for _, k := range append(ks, [2]string{"Ctrl+T", "next"}, [2]string{"Esc", "later"}) {
		if len(l) > 0 {
			l = append(l, Seg{Text: " " + GlyphNone + " ", Role: RoleMuted})
		}
		l = append(l, Seg{Text: k[0], Role: RoleAccent, Bold: true}, Seg{Text: " " + k[1], Role: RoleMuted})
	}
	return l
}

// chatPanelRect is where the panel is drawn, above the rule over the input;
// false when it is not.
func (m *Model) chatPanelRect(c *composeState) (Rect, bool) {
	f, _, ruleY, _ := m.chatZones(c)
	h := m.chatPanelH(c)
	if ruleY < 0 || h == 0 {
		return Rect{}, false
	}
	return Rect{f.X + 2, ruleY - h, max(1, f.W-4), h}, true
}

// chatPanelClick is a click at (x, y); false: not on the panel. An option's
// row is its answer, a typed-proof question's its page; the rest of the panel
// gives it the keyboard.
func (m *Model) chatPanelClick(c *composeState, x, y int) (tea.Cmd, bool) {
	r, ok := m.chatPanelRect(c)
	if !ok || !r.contains(x, y) {
		return nil, false
	}
	q, _, _ := m.chatPanelQuestion(c)
	ch := c.chat
	opt := m.chatPanel(c, r.W, r.H)[y-r.Y].opt
	if ch.panelKey != q.key() || inputClock().Sub(ch.panelAt) < panelArm {
		return nil, true
	}
	if ch.decide != q.key() {
		m.chatOpenDecision(c, q, chatCompose)
	}
	switch {
	case opt < 0:
		return nil, true
	case m.decisionTyped(q) != "":
		return m.chatDecisionTyped(q), true
	}
	ch.pick, ch.dirty = opt, true
	return m.chatDecisionAnswer(c, q), true
}

// chatPanelDown is Down on the empty input while the panel offers options: it
// takes the keyboard, its selection one down. false: Down is the text's.
func (m *Model) chatPanelDown(c *composeState, k Key) bool {
	if k.Code != keyDown || k.Shift || k.Alt || c.area.value() != "" {
		return false
	}
	q, _, ok := m.chatPanelQuestion(c)
	if _, drawn := m.chatPanelRect(c); !ok || !drawn || len(q.options) == 0 || m.decisionTyped(q) != "" {
		return false
	}
	m.chatOpenDecision(c, q, chatCompose)
	c.chat.pick = min(len(q.options)-1, c.chat.pick+1)
	return true
}
