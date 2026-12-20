package main

import (
	"fmt"
	"slices"
	"strings"

	tea "charm.land/bubbletea/v2"

	"github.com/netbja/agent-bus-monitor/bus"
)

// Decisions as inline cards in the chat (chat-v3-plan §2.2, §2.3, step C4).
// An open ask's first unanswered question is drawn as a bordered card: "◆
// DECISION · <agent>  k/n" when it has options (amber), "? QUESTION" when it
// has none (violet, a free answer; Q2). Ctrl+R on it, or Enter on it in
// History, gives it the keyboard (Decision): Up/Down or a digit move the
// selection, Enter answers with the selected option through answerCmd, as
// the ask panel's digit does; the composer's text is never read. o opens the
// free answer, the chat suspended. A typed-proof question has one action:
// Enter opens its ask page or the promotion's dialog.

var chatDecisionBindings = []binding{
	{Keys: arrows, Hint: "select", Help: "the option above or below", Act: ActUp, match: keyIs(keyUp)},
	{Keys: GlyphDownArrow, Act: ActDown, match: keyIs(keyDown)},
	{Keys: "1-9", Help: "select the option of that number; it is never sent before Enter", Act: ActAskPick, match: runeIs('1', '2', '3', '4', '5', '6', '7', '8', '9')},
	{Keys: "enter", Hint: "answer", Help: "answer with the selected option (a question without options: your own words; a typed-proof one: its page)", Act: ActOpen, match: keyIs(keyEnter)},
	{Keys: "o", Hint: "own words", Help: "a free answer in the answer window, its draft kept per question; the chat comes back after", Act: ActChatOther, match: runeIs('o')},
	{Keys: "esc", Hint: "back", Help: "back where Decision was opened, nothing sent, the card on its first selection", Act: ActClose, match: keyIs(keyEscape)},
	{Keys: "tab", Help: "the chat's next state (Compose, History, the pending card); shift-tab the one before; nothing sent", Act: ActChatNext, match: keyIs(keyTab)},
	{Keys: "shift-tab", Help: "the chat's state before (tab the next)", Act: ActChatPrev, match: keyIs(keyBacktab)},
}

// decisionKind is the card's word, glyph and role (Q2): options make a
// Decision, none a Question.
func decisionKind(q chatQuestion) (word, glyph string, role Role) {
	if len(q.options) == 0 {
		return "QUESTION", "?", RoleChatAsk
	}
	return "DECISION", GlyphGate, RoleAttention
}

// decisionPos is q's place in its ask: k (1-based) of n questions.
func (m *Model) decisionPos(q chatQuestion) (k, n int) {
	a, ok := findAsk(m.snap.asks, q.askID)
	if !ok {
		return 1, 1
	}
	i := slices.IndexFunc(a.Questions, func(x bus.AskQuestionState) bool { return x.ID == q.qid })
	return i + 1, len(a.Questions)
}

// decisionTyped is what Enter opens for a typed-proof question ("" none).
func (m *Model) decisionTyped(q chatQuestion) string {
	a, ok := findAsk(m.snap.asks, q.askID)
	if !ok || !typedProofQuestion(a, q.qid) {
		return ""
	}
	if bus.PromoteQuestion(q.qid) {
		return "the promotion's dialog"
	}
	return "its ask page"
}

// chatDecisionCard draws q, asked by agent, as its card at w cells. hint:
// the card Ctrl+R acts on says so while Decision does not hold it. mark:
// the ? after its time, the agent's name a claim (chatRows' rule), as the
// question's head carried it before the card.
func (m *Model) chatDecisionCard(ch *chatView, q chatQuestion, agent string, hint, mark bool, w int) []Line {
	word, glyph, role := decisionKind(q)
	in := max(1, w-4)
	box := func(l Line) Line {
		l = FitLine(l, in)
		return append(append(Line{{Text: glyphVertical + " ", Role: role}}, l...), Seg{Text: strings.Repeat(" ", max(0, in-l.Width())) + " " + glyphVertical, Role: role})
	}
	edge := func(l, r string) Line {
		return Line{{Text: l + strings.Repeat(glyphHorizontal, max(0, w-2)) + r, Role: role}}
	}
	k, n := m.decisionPos(q)
	right := Line{{Text: fmt.Sprintf("%d/%d", k, n), Role: RoleMuted}}
	if t := m.chatTime(q.at); t != "" {
		right = append(right, Seg{Text: "  "}, Seg{Text: t, Role: RoleMuted})
	}
	if mark {
		right = append(right, Seg{Text: " ?", Role: RoleDim})
	}
	head := Line{{Text: glyph + " ", Role: role, Bold: true}, {Text: word, Role: role, Bold: true}, {Text: " · ", Role: RoleMuted}, {Text: Preview(agent), Role: RoleText}}
	if pad := in - head.Width() - right.Width(); pad >= 2 {
		head = append(append(head, Seg{Text: strings.Repeat(" ", pad)}), right...)
	}
	out := []Line{edge(glyphTopLeft, glyphTopRight), box(head)}
	for _, l := range wrapPlain(Preview(q.text), in, RoleText, false) {
		out = append(out, box(l))
	}
	held := ch.decide == q.key()
	typed := m.decisionTyped(q)
	sel := recommendedIndex(bus.AskQuestion{Options: q.options})
	if held {
		sel = ch.pick
	}
	for i, o := range q.options {
		cur, dot := "  ", GlyphRadioOff
		if i == sel && typed == "" {
			dot = GlyphRadioOn
			if held {
				cur = GlyphPrompt + " "
			}
		}
		l := Line{{Text: cur, Role: role, Bold: true}, {Text: dot + " ", Role: role}, {Text: Preview(o.Label), Role: RoleText, Bold: i == sel && held}}
		if o.Recommended {
			l = append(l, Seg{Text: "  "}, Seg{Text: "Recommended", Role: RoleMuted})
		}
		out = append(out, box(l))
		if o.Description != "" {
			out = append(out, box(Line{{Text: "    "}, {Text: Preview(o.Description), Role: RoleMuted}}))
		}
	}
	say := ""
	switch {
	case held && typed != "":
		say = "Enter: open " + typed + " · Esc back"
	case held && len(q.options) == 0:
		say = "Enter or o: your answer · Esc back"
	case held:
		say = fmt.Sprintf("%s 1-%d select · Enter answers · o your own words · Esc back", arrows, min(len(q.options), 9))
	case hint && typed != "":
		say = "Ctrl+R: " + typed
	case hint && len(q.options) == 0:
		say = "Ctrl+R: answer"
	case hint:
		say = "Ctrl+R: decide"
	}
	if say != "" {
		out = append(out, box(Line{{Text: say, Role: RoleMuted}}))
	}
	return append(out, edge(glyphBottomLeft, glyphBottomRight))
}

// chatDecisionQuestion is the question Decision holds, while it is open.
func (m *Model) chatDecisionQuestion(ch *chatView) (chatQuestion, bool) {
	if ch == nil || ch.decide == "" {
		return chatQuestion{}, false
	}
	qs := m.chatQuestions(ch)
	i := slices.IndexFunc(qs, func(q chatQuestion) bool { return q.key() == ch.decide })
	if i < 0 {
		return chatQuestion{}, false
	}
	return qs[i], true
}

// chatOpenDecision gives q's card the keyboard (Decision), from the state
// the chat was in, its recommended option selected: never sent, Enter is
// always the person's.
func (m *Model) chatOpenDecision(c *composeState, q chatQuestion, from chatFocus) {
	ch := c.chat
	if c.focus == chatReview {
		m.chatCloseReport(c, false)
		from = c.focus
	}
	ch.decide, ch.pick, ch.decideFrom, ch.dirty = q.key(), recommendedIndex(bus.AskQuestion{Options: q.options}), from, true
	ch.sel = ""
	if from == chatHistory {
		ch.sel = "q:" + q.key()
	}
	c.focus = chatDecision
	m.chatLayout(c)
	key := "q:" + q.key()
	if !slices.Contains(ch.keys, key) {
		key = inboxCardKey + "ask:" + q.askID
	}
	m.chatShow(c, key)
}

// chatCloseDecision leaves Decision for where it came from (Compose with
// all), the card on its first selection again.
func (m *Model) chatCloseDecision(c *composeState, all bool) {
	ch := c.chat
	c.focus = ch.decideFrom
	if all || c.focus != chatHistory {
		c.focus, ch.sel = chatCompose, ""
	}
	ch.decide, ch.pick, ch.dirty = "", 0, true
	if m.ui.compose == c {
		m.chatLayout(c)
	}
}

// chatDecisionAct is a Decision key; handled false: not one of its acts.
func (m *Model) chatDecisionAct(c *composeState, act Action, k Key) (tea.Cmd, bool) {
	ch := c.chat
	q, ok := m.chatDecisionQuestion(ch)
	if !ok {
		m.chatCloseDecision(c, true)
		return nil, act != ActNone
	}
	typed := m.decisionTyped(q)
	switch act {
	case ActClose:
		m.chatCloseDecision(c, false)
	case ActUp, ActDown:
		if typed == "" && len(q.options) > 0 {
			ch.pick = max(0, min(len(q.options)-1, ch.pick+map[Action]int{ActUp: -1, ActDown: 1}[act]))
			ch.dirty = true
			m.chatLayout(c)
		}
	case ActAskPick:
		n := int(k.Rune - '0')
		switch {
		case typed != "":
			m.ui.flash, m.ui.flashErr = "Enter opens "+typed+": it is answered there", false
		case len(q.options) == 0:
			m.ui.flash, m.ui.flashErr = "no options: Enter or o for your own words", true
		case n > len(q.options):
			m.ui.flash, m.ui.flashErr = fmt.Sprintf("no option %d: 1-%d, or o for your own words", n, len(q.options)), true
		default:
			ch.pick, ch.dirty = n-1, true
			m.chatLayout(c)
		}
	case ActOpen:
		switch {
		case typed != "":
			return m.chatDecisionTyped(q), true
		case len(q.options) == 0:
			return m.chatDecisionOther(c, q), true
		}
		return m.chatDecisionAnswer(c, q), true
	case ActChatOther:
		if typed != "" {
			m.ui.flash, m.ui.flashErr = "Enter opens "+typed+": it is answered there", false
			return nil, true
		}
		return m.chatDecisionOther(c, q), true
	default:
		return nil, false
	}
	return nil, true
}

// chatDecisionTyped is Enter on a typed-proof card: its ask page, or the
// promotion's dialog, over the chat (chatSuspend); the chat never answers it.
func (m *Model) chatDecisionTyped(q chatQuestion) tea.Cmd {
	a, ok := findAsk(m.snap.asks, q.askID)
	if !ok {
		return nil
	}
	if bus.PromoteQuestion(q.qid) {
		m.chatSuspend(awayPromote)
		return m.promoteFromAsk(a, q.qid)
	}
	m.chatSuspend(awayAsk)
	return m.pushAsk(a.ID)
}

// chatDecisionOther is o: the free answer in the answer window, its draft
// per question as today, the chat suspended until it is sent or closed.
func (m *Model) chatDecisionOther(c *composeState, cq chatQuestion) tea.Cmd {
	a, q, ok := m.decisionAskQuestion(cq)
	if !ok {
		return nil
	}
	m.chatCloseDecision(c, false)
	m.chatSuspend(awayAsk)
	m.openAnswerCompose(a, q, "")
	return nil
}

// decisionAskQuestion is cq's ask and question as the funnel takes them,
// an answer sent from here counted; false: no longer open.
func (m *Model) decisionAskQuestion(cq chatQuestion) (bus.Ask, bus.AskQuestionState, bool) {
	a, ok := findAsk(m.snap.asks, cq.askID)
	if !ok {
		return bus.Ask{}, bus.AskQuestionState{}, false
	}
	a = m.withLocalAnswers(a)
	qi := slices.IndexFunc(a.Questions, func(q bus.AskQuestionState) bool { return q.ID == cq.qid })
	if qi < 0 || a.Questions[qi].Answer != nil {
		return bus.Ask{}, bus.AskQuestionState{}, false
	}
	return a, a.Questions[qi], true
}

// chatDecisionAnswer is Enter in Decision: the selected option's label
// through answerCmd, the one funnel (as the ask panel's digit). The
// composer is never read nor touched; Decision leaves for where it came from.
func (m *Model) chatDecisionAnswer(c *composeState, cq chatQuestion) tea.Cmd {
	a, q, ok := m.decisionAskQuestion(cq)
	if !ok || c.chat.pick < 0 || c.chat.pick >= len(q.Options) {
		return nil
	}
	choice := q.Options[c.chat.pick].Label
	key := a.ID + "|" + q.ID
	if m.rd.sending[key] || m.cfg.w == nil {
		return nil
	}
	if m.pauseGate("answer|"+key+"|"+choice, pauseRetry{kind: retryDecision}) {
		return nil
	}
	m.rd.sending[key] = true
	m.chatCloseDecision(c, false)
	return m.answerCmd(a, q, choice, "")
}

// chatQuestionOfKey is the question a thread row key draws: an agent's
// pending question ("q:"), or an ask card in master's thread.
func (m *Model) chatQuestionOfKey(ch *chatView, key string) (chatQuestion, bool) {
	k, ok := strings.CutPrefix(key, "q:")
	if !ok {
		id, ok := strings.CutPrefix(key, inboxCardKey+"ask:")
		if !ok {
			return chatQuestion{}, false
		}
		q, ok := m.askQuestion(id)
		if !ok {
			return chatQuestion{}, false
		}
		k = q.key()
	}
	for _, q := range m.chatQuestions(ch) {
		if q.key() == k {
			return q, true
		}
	}
	return chatQuestion{}, false
}
