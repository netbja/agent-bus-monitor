package main

import (
	"fmt"
	"slices"
	"strings"

	tea "charm.land/bubbletea/v2"

	"github.com/netbja/agent-bus-monitor/bus"
)

// The keys of the card over the chat's input (chat_card.go; busmon-chat-simple-design
// §4.2), while it has the keyboard, and what answers a question from it.

var chatDecisionBindings = []binding{
	{Keys: GlyphArrowL + " " + GlyphArrowR, Hint: "choose", Help: "the button before or after; they stop at the ends (on a question's options up and down too)", Act: ActUp, match: keyIs(keyUp, keyLeft)},
	{Keys: GlyphDownArrow, Act: ActDown, match: keyIs(keyDown, keyRight)},
	{Keys: "1-9", Help: "select the option of that number; it is never sent before Enter", Act: ActAskPick, match: runeIs('1', '2', '3', '4', '5', '6', '7', '8', '9')},
	{Keys: "enter", Hint: "press", Help: "press the selected button: one press alone, on a card that has been there half a second. Merge is your yes to that PR at the head shown, a guardrail change asks for a typed word. Details opens the PR in your browser and shows its link, which the button then copies. Later sends nothing and shows the next thing", Act: ActOpen, match: keyIs(keyEnter)},
	{Keys: "esc", Hint: "write", Help: "back to the input, the card kept; esc there folds it (a letter goes back too, and is typed)", Act: ActClose, match: keyIs(keyEscape)},
	escEscBinding, chatPasteBinding,
	{Keys: "tab", Help: "the input; shift-tab the messages; nothing sent", Act: ActChatNext, match: keyIs(keyTab)},
	{Keys: "shift-tab", Help: "the messages (tab the input)", Act: ActChatPrev, match: keyIs(keyBacktab)},
}

// cleanupQuestion prefixes the questions of master's cleanup ask, which its
// own table answers (board-plan-chat-r3 §7.4).
const cleanupQuestion = "cleanup-"

// chatDecisionAct is a key on the card; handled false: not one of its acts, a
// letter for the input.
func (m *Model) chatDecisionAct(c *composeState, act Action, k Key) (tea.Cmd, bool) {
	ch := c.chat
	d, ok := m.chatCardOf(c)
	if !ok || d.id != ch.held {
		m.chatCardSync(c)
		return nil, act != ActNone
	}
	if k.Alt { // Esc and the next key in one write: the Esc
		act = ActClose
	}
	_, drawn := m.chatCardRect(c)
	switch act {
	case ActClose:
		m.chatCardLeave(c)
	case ActUp, ActDown:
		if !drawn { // the screen got too small for it
			if k.Code == keyDown {
				m.chatCardLeave(c)
				return m.cardPage(d), true
			}
			return nil, true
		}
		if !d.answers() && (k.Code == keyUp || k.Code == keyDown) { // buttons on a row: the ↓ that came here, pressed again, stays on the first (§4.2)
			return nil, true
		}
		ch.pick = max(0, min(len(d.buttons)-1, ch.pick+map[Action]int{ActUp: -1, ActDown: 1}[act]))
	case ActAskPick:
		n := int(k.Rune - '0')
		switch {
		case !d.answers():
			return nil, false
		case n > len(d.q.options):
			m.ui.flash, m.ui.flashErr = fmt.Sprintf("no option %d: 1-%d", n, len(d.q.options)), true
			return nil, true
		}
		ch.pick = n - 1
	case ActOpen:
		return m.cardEnter(c), true
	default:
		return nil, false
	}
	m.chatLayout(c)
	return nil, true
}

// chatDecisionTyped opens what answers q out of the chat, a typed-proof question
// or one the card has no room for: its ask page, or the promotion's dialog, over the chat (chatSuspend); the chat never answers it.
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

// chatDecisionOther is the free answer in the answer window, its draft
// per question as today, the chat suspended until it is sent or closed.
func (m *Model) chatDecisionOther(c *composeState, cq chatQuestion) tea.Cmd {
	a, q, ok := m.decisionAskQuestion(cq)
	if !ok {
		return nil
	}
	m.chatCardLeave(c)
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

// chatCardAt makes the card show the question a thread's row key draws, open still;
// false: it draws none.
func (m *Model) chatCardAt(ch *chatView, key string) bool {
	id, ok := strings.CutPrefix(key, inboxCardKey+"ask:")
	if k, q := strings.CutPrefix(key, "q:"); q {
		id, _, ok = strings.Cut(k, "\x00")
	}
	if !ok || !slices.ContainsFunc(m.chatItems(ch), func(x inboxCard) bool { return x.askID == id }) {
		return false
	}
	ch.focus = "ask:" + id
	return true
}

// reportWaits: report id is one of ch's cards: only its button ends it.
func (m *Model) reportWaits(ch *chatView, id string) bool {
	return slices.ContainsFunc(m.chatItems(ch), func(x inboxCard) bool { return x.key == "report:report:"+id })
}
