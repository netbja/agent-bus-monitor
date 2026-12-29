package main

import (
	"strings"

	tea "charm.land/bubbletea/v2"

	"github.com/netbja/agent-bus-monitor/bus"
)

// The Board inspector's blocks on top (board-plan-chat-r3 §1.2, dev-review
// §A.1 rule 4): a blocked card's What blocks, from its fields only, and What
// to do, the keys the footer
// draws for the same card (footerFit), so the two never disagree. And the
// retro card's y n x (§3 C11, C12, §6 Q4 A).

// boardSelCard is the Board's selected card, when one is.
func (m *Model) boardSelCard() (boardCard, bool) {
	if m.ui.focus != PanelNow {
		return boardCard{}, false
	}
	return m.boardCardOf(m.lists.now.Selected())
}

// cardRetroAsk is the open retro ask a card holds (one from bus.RetroSender:
// its answer is typed, never sent for the person), "" with none.
func (m *Model) cardRetroAsk(c boardCard) string {
	for _, a := range c.Attn {
		if a.Kind != "ask" {
			continue
		}
		if ask, ok := findAsk(m.snap.asks, a.Key); ok && ask.From == bus.RetroSender {
			return ask.ID
		}
	}
	return ""
}

// cardRetroTerm is the agent whose terminal waits on a retro prompt for
// the card: a wait item of the card whose agent declared a message whose
// first word is "retro" (no record carries a retro prompt seen in a
// terminal, §3 C11); "" with none.
func (m *Model) cardRetroTerm(c boardCard) string {
	for _, rec := range c.Row.Records {
		if rec.Kind != "foryou" || rec.Word != "wait" {
			continue
		}
		if a := m.snap.agents[rec.From]; a != nil && retroMessage(a.message) {
			return rec.From
		}
	}
	return ""
}

// retroMessage: the message's first word is "retro" (any case, a trailing
// colon dropped).
func retroMessage(msg string) bool {
	f := strings.Fields(msg)
	return len(f) > 0 && strings.EqualFold(strings.TrimSuffix(f[0], ":"), "retro")
}

// retroChoice is the option label y, n and x pick on a retro.
var retroChoice = map[rune]string{'y': "yes", 'n': "no", 'x': "later"}

// boardKeyHint is the footer's word for act on the selected Board card, ok
// false when the card has no say on act (the binding's own word stands): a
// card key's word when the card offers it, "" when it does not (no pair),
// rowNoPair for a general key the card takes over (y on a retro card).
func (m *Model) boardKeyHint(act Action) (string, bool) {
	c, ok := m.boardSelCard()
	if !ok {
		return "", false
	}
	r := c.Row
	if m.cardRetroTerm(c) != "" { // its terminal is the one place to answer (§3 C11)
		switch act {
		case ActRetro:
			return "in the terminal", true
		case ActAttach:
			return "go there", true
		case ActCopy:
			return rowNoPair, true
		}
		if cardHinted[act] {
			return "", true
		}
	}
	switch act {
	case ActRetro:
		if m.cardRetroAsk(c) != "" {
			return "yes no later", true
		}
		return "", true
	case ActCopy:
		if m.cardRetroAsk(c) != "" {
			return rowNoPair, true
		}
	case ActAsk:
		if nowAsk(r) != "" {
			return "answer", true
		}
	case ActNowMerge:
		if nowMergeAsks(r) {
			return "merge", true
		}
		return "", true
	case ActAskOrWrite:
		if nowWithAgent(r) && r.Section == nowAttention {
			return "nudge", true
		}
		return "", true
	case ActChat:
		if nowWithAgent(r) {
			return "reply", true
		}
		return "", true
	case ActNowPage: // the drawer's words for v (nowKeysLine)
		switch {
		case r.Key == aclNowKey:
			return "open its box", true
		case nowPromote(r):
			return "type yes to promote", true
		case m.nowHasPage(r):
			return "page", true
		}
		return "", true
	case ActNowReply:
		if nowWithAgent(r) {
			return "reply here", true
		}
		return "", true
	case ActAttach:
		if cardWaitAgent(c) != "" {
			return "terminal", true
		}
		return "", true
	case ActPriorityUp:
		if m.pageOffers(ActPriorityUp) {
			return "priority", true
		}
	}
	return "", false
}

// boardTodo is What to do: the footer's pairs, as drawn, that the selected
// card gives a word (boardKeyHint), and enter's.
func (m Model) boardTodo() []binding { return m.boardTodoIn(m.width) }

// boardTodoIn is boardTodo for a footer of width cells.
func (m Model) boardTodoIn(width int) []binding {
	_, drawn := footerFit(m.mode(), m.ui.focus, m.layout.Tier, width, m.pageOffers, m.pageHint)
	var out []binding
	for _, b := range drawn {
		if b.Act == ActOpen { // enter opens the card's window, whatever the card
			continue
		}
		if w, ok := m.boardKeyHint(b.Act); ok && w != "" && w != rowNoPair {
			out = append(out, b)
		}
	}
	return out
}

// todoLines are What to do's lines in w cells: "keys word" items, " · "
// between them, wrapped before an item; none when no key applies.
func (m Model) todoLines(w int) []Line {
	var l Line
	for i, b := range m.boardTodo() {
		if i > 0 {
			l = append(l, Seg{Text: " " + GlyphNone + " ", Role: RoleDim})
		}
		word := b.Hint
		if h := m.pageHint(b.Act); h != "" {
			word = h
		}
		l = append(l, Seg{Text: b.Keys, Role: RoleAccent, Bold: true}, Seg{Text: " " + word, Role: RoleDim})
	}
	if len(l) == 0 {
		return nil
	}
	return wrapKeys(l, w)
}

// cardWords are the words a card's second line cuts, in w cells: its stage,
// state and marks (cardText; a mark's note), then the task it waits on.
func cardWords(c boardCard, w int) []Line {
	var out []Line
	word, _, _ := strings.Cut(c.Row.State, " ")
	for _, t := range cardText(c) {
		out = append(out, wordLines(t, boardStateRole(word), w)...)
	}
	if c.Row.Blocker != "" {
		out = append(out, wordLines("waits on "+c.Row.Blocker, RoleText, w)...)
	}
	return out
}

// wordLines is s on two lines of w cells at most, its first word in role.
func wordLines(s string, role Role, w int) []Line {
	var out []Line
	for _, l := range wrapWords(s, w, 2) {
		out = append(out, cardDetailLine(l, role))
	}
	return out
}

// whatBlocks is What blocks' lines for card c in w cells, from its fields
// only: its words (cardWords), its review's count when they do not say it,
// and each item that waits on the person; with none of these, its owner's
// first message line.
func (m *Model) whatBlocks(c boardCard, w int) []Line {
	out := cardWords(c, w)
	add := func(s string, role Role) { out = append(out, wordLines(s, role, w)...) }
	text := cardText(c)
	if g := c.Row.Review; g != nil && !strings.Contains(strings.Join(text, " "), g.word()) { // its gate, short: the drawer says who
		add(g.word(), RoleText)
	}
	for _, a := range c.Attn {
		add(attnWord(a)+" waits on you", RoleAttention)
	}
	if len(out) == 0 {
		if a := m.snap.agents[c.Row.Owner]; a != nil && strings.TrimSpace(a.message) != "" {
			add(strings.TrimSpace(strings.SplitN(strings.TrimSpace(a.message), "\n", 2)[0]), RoleDim)
		}
	}
	if len(out) == 0 {
		add("nothing recorded", RoleDim)
	}
	return out
}

// boardRetroKey is y, n or x on the selected card when it is a retro's
// (ok): on a retro ask, its answer page with that choice selected, sent
// only once the person answers there; on a retro prompt in a terminal,
// nothing is sent: the flash says where to answer.
func (m *Model) boardRetroKey(k rune) (tea.Cmd, bool) {
	c, ok := m.boardSelCard()
	if !ok || retroChoice[k] == "" {
		return nil, false
	}
	if agent := m.cardRetroTerm(c); agent != "" {
		m.ui.flash, m.ui.flashErr = "answer y/n/x in "+agent+"'s terminal: t goes there", false
		return nil, true
	}
	id := m.cardRetroAsk(c)
	if id == "" {
		return nil, false
	}
	cmd, _ := m.pushAskWindow(c.Row.Key, id, retroChoice[k])
	return cmd, true
}

// pushAskChoice is pushAsk with the option labelled choice selected on its
// first open question (the recommended one when no option has that label).
func (m *Model) pushAskChoice(id, choice string) tea.Cmd {
	a, ok := findAsk(m.snap.asks, id)
	if !ok || len(a.Questions) == 0 {
		return nil
	}
	if a.Open() > 0 && isCleanupAsk(a, m.snap.pilot) { // every way to an ask's page: a cleanup's is its table (cleanup.go)
		return m.openCleanup()
	}
	a = m.withLocalAnswers(a)
	q := max(firstOpenQuestion(a, 0), 0)
	opt := recommendedIndex(a.Questions[q].AskQuestion)
	for i, o := range a.Questions[q].Options {
		if strings.EqualFold(o.Label, choice) {
			opt = i
		}
	}
	return m.push(page{kind: ovAsk, key: id, ask: askPanel{id: id, q: q, opt: opt}})
}
