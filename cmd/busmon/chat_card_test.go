package main

import (
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/netbja/agent-bus-monitor/bus"
	"github.com/netbja/agent-bus-monitor/history"
)

// busmon-chat-simple-design §4: the card over the chat's input. Its keys are in
// chat_decision_test.go, each kind's row in chat_inbox_test.go.

// passes moves inputClock on by d for the rest of the test.
func passes(t *testing.T, d time.Duration) {
	t.Helper()
	old, oldEsc := inputClock, escClock
	inputClock = func() time.Time { return old().Add(d) }
	escClock = func() time.Time { return oldEsc().Add(d) }
	t.Cleanup(func() { inputClock, escClock = old, oldEsc })
}

// tap presses ks as a person does: each a second after what came before, on a
// drawn screen, what it starts run.
func tap(t *testing.T, m Model, ks ...any) Model {
	t.Helper()
	for _, k := range ks {
		m.View()
		passes(t, time.Second)
		var cmd tea.Cmd
		m, cmd = pressCmd(t, m, k)
		m = fireAnswer(t, m, []tea.Cmd{cmd})
	}
	return m
}

// toPage is Esc until the chat gives the keyboard back: the card folded first when
// one is drawn, a second between two so that they are no pair.
func toPage(t *testing.T, m Model) Model {
	t.Helper()
	for range 4 {
		if m.ui.compose == nil {
			return m
		}
		m = tap(t, m, kEsc)
	}
	t.Fatalf("Esc never gives the page the keyboard:\n%s", screen(m))
	return m
}

// chatCardText is the card's rows as drawn, nil when it is not.
func chatCardText(m Model) []string {
	if m.ui.compose == nil {
		return nil
	}
	r, ok := m.chatCardRect(m.ui.compose)
	if !ok {
		return nil
	}
	return chatRows(m, r.Y, r.Y+r.H)
}

// cardPicked is the label of the selected button, "" while the card has not the keyboard.
func cardPicked(m Model) string {
	c := m.ui.compose
	if c == nil || c.focus != chatDecision {
		return ""
	}
	d, _ := m.chatCardOf(c)
	return d.buttons[c.chat.pick].label
}

// cardPick selects the button label with the arrows, the card given the keyboard.
func cardPick(t *testing.T, m Model, label string) Model {
	t.Helper()
	if m.ui.compose.focus != chatDecision {
		m = tap(t, m, kCtrlR)
	}
	for _, k := range []any{kLeft, kRight} { // to the first one, then on
		for at := ""; at != cardPicked(m); m = keys(t, m, k) {
			if at = cardPicked(m); at == label {
				return m
			}
		}
	}
	t.Fatalf("no button %q:\n%s", label, screen(m))
	return m
}

// cardClick clicks the cell of the card that holds s and runs what it starts.
func cardClick(t *testing.T, m Model, s string) Model {
	t.Helper()
	r, ok := m.chatCardRect(m.ui.compose)
	rows := chatCardText(m)
	i := slices.IndexFunc(rows, func(l string) bool { return strings.Contains(l, s) })
	if !ok || i < 0 {
		t.Fatalf("no %q on the card:\n%s", s, screen(m))
	}
	f, _ := m.composeRects()
	next, cmd := m.Update(clickMsg(f.X+1+len([]rune(rows[i][:strings.Index(rows[i], s)]))+1, r.Y+i))
	return fireAnswer(t, next.(Model), []tea.Cmd{cmd})
}

// foldedLine is the folded card's line, "" none.
func foldedLine(m Model) string {
	for _, l := range paneText(m) {
		if strings.Contains(l, "waits for you") || strings.Contains(l, "things wait for you") {
			return strings.TrimSpace(strings.Trim(l, "│ "))
		}
	}
	return ""
}

// twoAsksAndAMerge is master's chat with two questions of coder's, nine and eight
// minutes old, and a merge.
func twoAsksAndAMerge(t *testing.T) Model {
	t.Helper()
	cs := inboxCases()
	m := inboxShell(t, inboxCase{build: func(t *testing.T, s *snapshot, m *Model) {
		for i, q := range []string{"The oldest?", "The newer?"} {
			s.asks = append(s.asks, bus.Ask{ID: fmt.Sprintf("170000000050%d-0", i), From: "coder", Title: q, State: "open", CreatedAt: shellNow.Add(time.Duration(i-9) * time.Minute).UnixMilli(),
				Questions: []bus.AskQuestionState{{AskQuestion: bus.AskQuestion{ID: "q1", Question: q, Options: []bus.AskOption{{Label: "yes"}, {Label: "no"}}}}}})
		}
		cs[5].build(t, s, m)
	}})
	m.snap.pause = nil
	return m
}

// Master's card shows the For you line's items one at a time, oldest first, with
// its place; another agent's shows its own questions alone.
func TestChatCardShowsWhatWaitsOldestFirst(t *testing.T) {
	m := twoAsksAndAMerge(t)
	if n := m.board.forYouCount(); n != 3 || len(m.chatItems(m.ui.compose.chat)) != n {
		t.Fatalf("%d items on the card, %d for you, want 3", len(m.chatItems(m.ui.compose.chat)), n)
	}
	for _, want := range [][2]string{{"The oldest?", "1 of 3"}, {"The newer?", "2 of 3"}, {"Merge PR #1190", "3 of 3"}, {"The oldest?", "1 of 3"}} {
		p := chatCardText(m)
		if len(p) == 0 || !strings.Contains(p[0], want[0]) || !strings.Contains(p[0], want[1]) {
			t.Fatalf("want %q:\n%s", want, strings.Join(p, "\n"))
		}
		m = tap(t, cardPick(t, m, laterButton), kEnter)
	}
	m.snap.agents["coder"] = &agentState{state: "idle", stateAt: shellNow, lastSeen: shellNow, registered: true}
	m = openChat(t, closeChat(t, m), "coder")
	if p := strings.Join(chatCardText(m), "\n"); !strings.Contains(p, "1 of 2") || len(m.chatItems(m.ui.compose.chat)) != 2 {
		t.Fatalf("coder's chat: want its two questions alone, has %d:\n%s\n%s", len(m.chatItems(m.ui.compose.chat)), p, screen(m))
	}
}

// Later sends nothing, shows the next item and gives the input the keyboard: a
// second Enter, at once or after, presses nothing. With one item it folds the card.
func TestChatCardLater(t *testing.T) {
	m := twoAsksAndAMerge(t)
	fw := innerWriter(m.cfg.w).(*fakeWriter)
	m = tap(t, cardPick(t, m, laterButton), kEnter)
	for _, k := range []any{kEnter, kEnter} {
		if m.ui.compose.focus != chatCompose || !strings.Contains(strings.Join(chatCardText(m), "\n"), "The newer?") || len(sentOf(fw)) != 0 || len(m.inboxOpen()) != 3 {
			t.Fatalf("Later: state %v, sent %q, %d open\n%s", m.ui.compose.focus, sentOf(fw), len(m.inboxOpen()), screen(m))
		}
		m = tap(t, m, k)
	}
	one := inboxShell(t, inboxCaseNamed(t, "an open ask"))
	one = tap(t, cardPick(t, one, laterButton), kEnter)
	if chatCardText(one) != nil || foldedLine(one) != "1 thing waits for you   ↓ show" || one.ui.compose.focus != chatCompose {
		t.Fatalf("Later on the only item: %q\n%s", foldedLine(one), screen(one))
	}
}

// Esc in the input folds the card, and the next one closes the chat: nothing is
// sent, the item waits, the header's count stays. ↓, Ctrl+R and Ctrl+T show it
// again; so does opening the chat.
func TestChatCardEscFolds(t *testing.T) {
	m := inboxShell(t, inboxCaseNamed(t, "an open ask"))
	fw := innerWriter(m.cfg.w).(*fakeWriter)
	count, open := m.headerData().strip, len(m.inboxOpen())
	if chatCardText(m) == nil || !strings.Contains(strings.Join(chatFoot(m), " "), "Esc fold") {
		t.Fatalf("fixture: no card, or its Esc is not named: %q", chatFoot(m))
	}
	for _, back := range []any{kDown, kCtrlR, kCtrlT} {
		m = tap(t, m, kEsc)
		if m.ui.compose == nil || chatCardText(m) != nil || foldedLine(m) != "1 thing waits for you   ↓ show" {
			t.Fatalf("Esc: want the chat open, its card folded:\n%s", screen(m))
		}
		if got := m.headerData().strip; got != count || len(m.inboxOpen()) != open || len(sentOf(fw)) != 0 {
			t.Errorf("Esc changed the count %+v to %+v, or sent %q", count, got, sentOf(fw))
		}
		if !strings.Contains(strings.Join(chatFoot(m), " "), "Esc close") {
			t.Errorf("folded, Esc is still %q", chatFoot(m))
		}
		if m = tap(t, m, back); chatCardText(m) == nil || m.ui.compose.focus != chatDecision {
			t.Errorf("%v does not unfold the card:\n%s", back, screen(m))
		}
		m = tap(t, m, kEsc) // to the input
	}
	if m = tap(t, m, kEsc, kEsc); m.ui.compose != nil {
		t.Fatal("Esc on the folded card does not close the chat")
	}
	if m = keys(t, m, 'I'); chatCardText(m) == nil {
		t.Errorf("opened again, the chat keeps its card folded:\n%s", screen(m))
	}
}

// A folded card stays folded when something else comes; its count grows.
func TestChatCardStaysFolded(t *testing.T) {
	a, b := chatAsk("a1", "coder", time.Now().Add(-time.Minute), "one?"), chatAsk("a2", "coder", time.Now(), "two?")
	m := tap(t, answerChat(t, &fakeWriter{}, "coder", a), kEsc)
	if m = withAsks(t, m, a, b); chatCardText(m) != nil || foldedLine(m) != "2 things wait for you   ↓ show" {
		t.Fatalf("%q:\n%s", foldedLine(m), screen(m))
	}
}

// A click on an option is its answer, once, and the draft stays; a click
// elsewhere on the card gives it the keyboard; one in its first half second, a double
// click on the question before it, answers nothing.
func TestChatCardClickAnswers(t *testing.T) {
	fw := &fakeWriter{}
	m := typeText(t, answerChat(t, fw, "coder"), "my draft")
	past := handClock(t)
	m = withAsks(t, m, chatAsk("a1", "coder", time.Now().Add(-2*time.Minute), "Sample of 60 or all 253?"))
	m.snap.pause = nil
	past(cardArm - time.Millisecond)
	if m = cardClick(t, m, "2. All 253"); len(sentOf(fw)) != 0 || !strings.Contains(m.ui.flash, "just came") {
		t.Fatalf("a click as the card appears sent %q, flash %q", sentOf(fw), m.ui.flash)
	}
	past(time.Millisecond)
	if m = cardClick(t, m, "Sample of 60 or all 253?"); m.ui.compose.focus != chatDecision || len(sentOf(fw)) != 0 {
		t.Fatalf("a click on the question: state %v sent %q", m.ui.compose.focus, sentOf(fw))
	}
	m = cardClick(t, m, "2. All 253")
	if got := sentOf(fw); !slices.Equal(got, []string{"answer a1 qa All 253"}) || m.ui.compose.area.value() != "my draft" || m.ui.compose.focus != chatCompose {
		t.Fatalf("sent %q, draft %q, state %v", got, m.ui.compose.area.value(), m.ui.compose.focus)
	}
}

// The half second counts from the moment the card is seen: not while the window
// was too short for it, nor while a page covered it. For clicks and for Enter.
func TestChatCardIsArmedOnceItIsSeen(t *testing.T) {
	press := map[string]func(Model) Model{
		"click": func(m Model) Model { return cardClick(t, m, "1. Sample of 60") },
		"enter": func(m Model) Model {
			m = keys(t, m, kCtrlR)
			m.View()
			passes(t, 2*deferDelay)
			m, cmd := pressCmd(t, m, kEnter)
			return fireAnswer(t, m, []tea.Cmd{cmd})
		},
	}
	hide := map[string]func(Model) Model{
		"a short window": func(m Model) Model {
			m = step(t, m, tea.WindowSizeMsg{Width: 140, Height: 14})
			if chatCardText(m) != nil {
				t.Fatalf("fixture: the short window still has the card:\n%s", screen(m))
			}
			passes(t, time.Hour)
			return step(t, m, tea.WindowSizeMsg{Width: 140, Height: 45})
		},
		"a page": func(m Model) Model {
			m.chatSuspend(awayPage)
			passes(t, time.Hour)
			return step(t, m, fadeMsg(m.now)) // an update with nothing over the screen brings the chat back
		},
	}
	for over, cover := range hide {
		for how, act := range press {
			fw := &fakeWriter{}
			m := decisionChat(t, fw, "")
			handClock(t)
			passes(t, time.Hour)
			m = cover(m)
			if chatCardText(m) == nil {
				t.Fatalf("fixture: the card did not come back:\n%s", screen(m))
			}
			if m = act(m); len(sentOf(fw)) != 0 {
				t.Fatalf("%s: the first %s sent %q", over, how, sentOf(fw))
			}
			passes(t, cardArm)
			if m = act(m); len(answersOf(fw)) != 1 {
				t.Fatalf("%s: a later %s sent %q, flash %q", over, how, sentOf(fw), m.ui.flash)
			}
		}
	}
}

// Enter is one press: the one that comes with the key that went to the card, or as the
// repeat of an Enter held since before it counted, or joined to an Esc, answers
// nothing (§4.3).
func TestChatCardEnterIsOnePress(t *testing.T) {
	enter := func(t *testing.T, m Model, k tea.Key) Model {
		m, cmd := pressCmd(t, m, k)
		return fireAnswer(t, m, []tea.Cmd{cmd})
	}
	held, joined := kEnter, kEnter
	held.IsRepeat, joined.Mod = true, tea.ModAlt
	for name, there := range map[string]tea.Key{"down": kDown, "ctrl+r": kCtrlR} {
		fw := &fakeWriter{}
		m := answerChat(t, fw, "coder")
		past := handClock(t) // after answerChat's own clock, before the card comes
		m = withAsks(t, m, chatAsk("a1", "coder", time.Now().Add(-2*time.Minute), "Sample of 60 or all 253?"))
		m.snap.pause = nil
		m.View()
		past(time.Hour)
		m = enter(t, keys(t, m, there), kEnter)
		if len(sentOf(fw)) != 0 || m.ui.compose.focus != chatDecision || !strings.Contains(m.ui.flash, "as a paste") {
			t.Fatalf("%s and Enter in one write: sent %q, state %v, flash %q", name, sentOf(fw), m.ui.compose.focus, m.ui.flash)
		}
		m.View()
		past(time.Second)
		if m = enter(t, m, held); len(sentOf(fw)) != 0 {
			t.Fatalf("%s: a held Enter sent %q", name, sentOf(fw))
		}
		m.View()
		past(time.Second)
		if m = enter(t, m, joined); len(sentOf(fw)) != 0 || m.ui.compose.focus != chatCompose {
			t.Fatalf("%s: Esc and Enter in one write: sent %q, state %v", name, sentOf(fw), m.ui.compose.focus)
		}
		m.View()
		past(time.Second)
		m = keys(t, m, there)
		m.View()
		past(time.Second)
		m, cmd := pressCmd(t, m, kEnter) // ↓ comes before it acts: the press is no answer to the next option
		if cmd == nil {
			t.Fatalf("%s: fixture: Enter started nothing: %q", name, m.ui.flash)
		}
		if m = fireAnswer(t, keys(t, m, kDown), []tea.Cmd{cmd}); len(sentOf(fw)) != 0 || cardPicked(m) != "All 253" {
			t.Fatalf("%s: Enter and down in one write: sent %q, on %q", name, sentOf(fw), cardPicked(m))
		}
		m.View()
		past(time.Second)
		if m = enter(t, m, kEnter); len(answersOf(fw)) != 1 {
			t.Fatalf("%s: a press alone sent %q, flash %q", name, sentOf(fw), m.ui.flash)
		}
		if chatCardText(m) != nil || foldedLine(m) != "" { // before a poll says so
			t.Fatalf("%s: answered, it still waits:\n%s", name, screen(m))
		}
	}
}

// An answer given here takes its question off the card at once, before a poll says
// so: in master's chat, whose card has the For you line's items, and in the agent's.
func TestChatCardAnsweredIsGoneBeforeThePoll(t *testing.T) {
	for _, agent := range []string{"master", "coder"} {
		fw := &fakeWriter{}
		m := answerChat(t, fw, agent, chatAsk("a1", "coder", time.Now().Add(-2*time.Minute), "one?"))
		m = inboxFocusOn(t, m, "ask:a1")
		was := len(m.chatItems(m.ui.compose.chat))
		if m = pressFirst(t, m); len(answersOf(fw)) != 1 {
			t.Fatalf("%s: sent %q, flash %q", agent, sentOf(fw), m.ui.flash)
		}
		if n := len(m.chatItems(m.ui.compose.chat)); n != was-1 || strings.Contains(strings.Join(chatCardText(m), "\n"), "one?") {
			t.Errorf("%s: %d things waited, now %d:\n%s", agent, was, n, screen(m))
		}
	}
}

// §7.4: the cleanup ask is answered on its own table, or its page in another
// agent's chat: its card has Open and Later alone, whatever the key.
func TestChatCardOfACleanupAsk(t *testing.T) {
	for _, agent := range []string{"coder", "master"} {
		a := chatAsk("ac", agent, time.Now().Add(-time.Minute), "close the thread?")
		a.Questions[0].ID = cleanupQuestion + "1"
		fw := &fakeWriter{}
		m := answerChat(t, fw, agent, a)
		if agent == "master" && !strings.Contains(strings.Join(chatCardText(m), "\n"), "close the thread?") {
			m.ui.compose.chat.focus = "ask:ac"
			m.chatLayout(m.ui.compose)
		}
		if p := strings.Join(chatCardText(m), "\n"); !strings.Contains(p, "[ Open ]") || !strings.Contains(p, "[ Later ]") || strings.Contains(p, "All 253") {
			t.Fatalf("%s: its card:\n%s", agent, p)
		}
		m = tap(t, m, kCtrlR, '2')
		if m.ui.compose.area.value() != "2" || len(sentOf(fw)) != 0 { // a card without options: a digit is a letter
			t.Fatalf("%s: 2 on it: text %q, sent %q", agent, m.ui.compose.area.value(), sentOf(fw))
		}
		m = tap(t, m, kCtrlR, kEnter)
		p := m.rd.top()
		opened := p != nil && p.kind == ovAsk && p.key == "ac"
		if agent == "master" { // its page is the table (cleanup.go)
			opened = p == nil && m.ui.cleanup != nil
		}
		if !opened || len(sentOf(fw)) != 0 {
			t.Errorf("%s: Open: page %+v, table %v, sent %q", agent, p, m.ui.cleanup, sentOf(fw))
		}
	}
}

// More options than the pane has room for: the selected one is always in view,
// what is hidden is counted, the thread keeps its rows, and Later its own.
func TestChatCardTallerThanItsRoom(t *testing.T) {
	a := chatAsk("a1", "coder", time.Now().Add(-time.Minute), "Which one?")
	a.Questions[0].Options = nil
	for i := range 40 {
		a.Questions[0].Options = append(a.Questions[0].Options, bus.AskOption{Label: fmt.Sprintf("option-%02d", i+1), Description: "what it does"})
	}
	m := keys(t, answerChat(t, &fakeWriter{}, "coder", a), kCtrlR)
	for i := range 40 {
		p := chatCardText(m)
		if !strings.Contains(strings.Join(p, "\n"), fmt.Sprintf("%s %d. option-%02d", GlyphPrompt, i+1, i+1)) {
			t.Fatalf("option %d selected is out of the card:\n%s", i+1, strings.Join(p, "\n"))
		}
		if _, tr, _, _ := m.chatZones(m.ui.compose); tr.H < chatCardThread {
			t.Fatalf("the card leaves the thread %d rows", tr.H)
		}
		last := p[len(p)-1]
		if !strings.Contains(last, "[ Later ]") || !strings.Contains(last, GlyphUp) && !strings.Contains(last, GlyphDownArrow) {
			t.Fatalf("its last row does not have Later and what is hidden: %q", last)
		}
		m = keys(t, m, kDown)
	}
}

// What is not on the screen drawn now is never pressed, at the press nor when it
// acts: a window too short for the card, or one too small to draw anything.
func TestChatCardOffScreenIsNeverPressed(t *testing.T) {
	sizes := []tea.WindowSizeMsg{{Width: 60, Height: 12}, {Width: 60, Height: 3}, {Width: 10, Height: 3}, {Width: 140, Height: 8}, {Width: 20, Height: 45}}
	for _, size := range sizes {
		fw := &fakeWriter{}
		m := tap(t, decisionChat(t, fw, ""), kCtrlR)
		small := step(t, m, size)
		if chatCardText(small) != nil && small.layout.Tier != TierTooSmall {
			t.Fatalf("fixture: %v still draws the card:\n%s", size, screen(small))
		}
		if tap(t, small, kEnter); len(sentOf(fw)) != 0 {
			t.Fatalf("%v: Enter on a card not drawn sent %q", size, sentOf(fw))
		}
		// Enter on the drawn card, the window smaller before it acts
		m = tap(t, decisionChat(t, fw, ""), kCtrlR)
		m.View()
		passes(t, time.Second)
		m, cmd := pressCmd(t, m, kEnter)
		if cmd == nil {
			t.Fatalf("fixture: Enter did nothing: %q", m.ui.flash)
		}
		m = step(t, m, size)
		if fireAnswer(t, m, []tea.Cmd{cmd}); len(sentOf(fw)) != 0 {
			t.Fatalf("%v before it acts: sent %q", size, sentOf(fw))
		}
	}
}

// With no room for the card its line says ↓ open, and ↓ opens the item's page.
func TestChatCardWithNoRoomOpensItsPage(t *testing.T) {
	for _, h := range []int{16, 14, 12, 10} {
		fw := &fakeWriter{}
		m := step(t, decisionChat(t, fw, ""), tea.WindowSizeMsg{Width: 140, Height: h})
		if chatCardText(m) != nil {
			continue
		}
		if l := foldedLine(m); l != "1 thing waits for you   ↓ open" {
			t.Fatalf("height %d: %q\n%s", h, l, screen(m))
		}
		if m = tap(t, m, kDown); m.rd.top() == nil || m.rd.top().kind != ovAsk || len(sentOf(fw)) != 0 {
			t.Fatalf("height %d: ↓ opened %+v, sent %q", h, m.rd.top(), sentOf(fw))
		}
		return
	}
	t.Fatal("fixture: every height has room for the card")
}

// An agent's words reach the card inert.
func TestChatCardIsInert(t *testing.T) {
	a := chatAsk("a1", "coder", time.Now().Add(-time.Minute), "go\x1b]52;c;ZXZpbA==\x07 on\nnow?")
	a.Task = "task\x1b[2J\nname"
	a.Questions[0].Options[0].Label = "ye\x1b[2Js\nor so"
	a.Questions[0].Options[0].Description = "it\x1b]52;c;ZXZpbA==\x07 runs"
	m := answerChat(t, &fakeWriter{}, "coder", a)
	if v := m.View().Content; chatCardText(m) == nil || strings.Contains(v, "\x1b]52") || strings.Contains(v, "\x1b[2J") || strings.Contains(v, "\x07") {
		t.Fatalf("an escape reached the terminal:\n%s", screen(m))
	}
	if p := strings.Join(chatCardText(m), "\n"); !strings.Contains(p, "s or so") || !strings.Contains(p, " on now?") {
		t.Fatalf("a newline in the agent's words is not a space:\n%s", p)
	}
}

// Scrolled up inside a long message, the first row stays where it is at
// every relayout after the card came, changed and went.
func TestChatCardKeepsTheReadingRowAcrossRelayouts(t *testing.T) {
	m := clickText(t, foldChat(t, "coder", 120), "item-02")
	c := m.ui.compose
	m.chatScrollBy(c, 30)
	m.chatLayout(c)
	first := func(m Model) string { return strings.TrimSpace(strings.SplitN(threadRows(m), "\n", 2)[0]) }
	want := first(m)
	if !strings.Contains(want, "item-") {
		t.Fatalf("fixture: the first row is %q", want)
	}
	a, b := chatAsk("a1", "coder", time.Now(), "ship it?"), chatAsk("a2", "coder", time.Now().Add(time.Second), "and this?")
	b.Questions[0].Options[0].Description = "one row more"
	for _, s := range []struct {
		name string
		asks []bus.Ask
	}{{"a question", []bus.Ask{a}}, {"a second", []bus.Ask{a, b}}, {"one left", []bus.Ask{b}}, {"none", nil}, {"one again", []bus.Ask{a}}, {"folded", []bus.Ask{a}}, {"none again", nil}} {
		if s.name == "folded" {
			m = tap(t, m, kEsc, kEsc)
		}
		m = withAsks(t, m, s.asks...)
		if (chatCardText(m) != nil) != (len(s.asks) > 0 && s.name != "folded") {
			t.Fatalf("%s: fixture: card %v", s.name, chatCardText(m))
		}
		for range 2 { // the poll's relayout, then one more
			if got := first(m); got != want {
				t.Fatalf("%s: the first row went from %q to %q", s.name, want, got)
			}
			c.chat.dirty = true
			m.layoutCompose()
		}
	}
}

// Scrolled up with the card drawn, the messages that came below are counted at the
// end of the agent's status, and a click there goes to them.
func TestChatNewBelowWithACard(t *testing.T) {
	m := clickText(t, foldChat(t, "coder", 120), "item-02")
	m = withAsks(t, m, chatAsk("a1", "coder", time.Now(), "ship it?"))
	c := m.ui.compose
	m.chatScrollBy(c, 30)
	m = step(t, m, tailMsg{events: []bus.Event{{Kind: "cmd", ID: histID(time.Now()), Type: bus.CmdReply, From: "coder", Target: "charlie", Message: "the newest"}}})
	x, y := textAt(t, m, GlyphDownArrow+" 1 new")
	if r, ok := m.chatCardRect(c); !ok || y != r.Y-1 {
		t.Fatalf("the count is on row %d, the card %+v:\n%s", y, r, screen(m))
	}
	if m = step(t, m, clickMsg(x+1, y)); c.chat.back != 0 || !strings.Contains(threadRows(m), "the newest") {
		t.Fatalf("a click on it: %d rows up:\n%s", c.chat.back, screen(m))
	}
}

// §4.8: a promotion's or a plan draft's answer leaves its question and the answer
// when it was given from here, and no line at all when it was not.
func TestChatAnsweredPromotionAndDraftDrawnOnce(t *testing.T) {
	at := shellNow.Add(-5 * time.Minute)
	for _, kind := range []string{"promote", "draft"} {
		for _, here := range []bool{true, false} {
			id := histID(at)
			a := bus.Ask{ID: id, From: "master", Title: "the-title", State: "answered", CreatedAt: at.UnixMilli(), Questions: []bus.AskQuestionState{{
				AskQuestion: bus.AskQuestion{ID: "q1", Question: "the-question?", Options: []bus.AskOption{{Label: "yes-word"}, {Label: "no"}}},
				Answer:      &bus.AskAnswer{Choice: "yes-word", By: "charlie", At: at.Add(time.Minute).UnixMilli()}}}}
			if kind == "promote" {
				a.Questions[0].ID = bus.PromoteQID(strings.Repeat("b", 40))
			}
			m := chatShell(t, 150, 45, &fakeWriter{}, t.TempDir())
			if here {
				m.keepAct(sentAct{Ask: id, QID: a.Questions[0].ID, Value: "yes-word"})
			}
			s := takeSnapshot(bnShared(t), shellNow)
			s.asks = []bus.Ask{a}
			if kind == "draft" {
				s.planState.draft.has, s.planState.draft.rec.Ask = true, id
			}
			m = openChat(t, step(t, m, pollMsg{snap: s, at: shellNow}), "master")
			rows, want := threadRows(m), map[bool]int{true: 1}[here]
			if strings.Count(rows, GlyphDone+" You answered: yes-word") != want || strings.Count(rows, "the-question?") != want || strings.Contains(rows, "the-title") {
				t.Errorf("%s, answered here %v:\n%s", kind, here, rows)
			}
		}
	}
}

// A merge's card names the PR, its base, who approved it, its short head and what
// makes the yes less sure; what it does not know it leaves out.
func TestChatCardOfAMerge(t *testing.T) {
	m := inboxShell(t, inboxCaseNamed(t, "a merge the person's m may do"))
	if p := chatCardText(m); len(p) != 5 || !strings.Contains(p[0], "Merge PR #1190?") || !strings.Contains(p[1], "x change") ||
		!strings.Contains(p[2], "approved by foureyes, reviewer-codex "+GlyphNone+" at "+shortHead(m.snap.mergeQ.Items[0].Head)) || !strings.Contains(p[3], "changes a guardrail") || !strings.Contains(p[4], "[ Merge… ]") {
		t.Fatalf("the card:\n%s", strings.Join(p, "\n"))
	}
	m.snap.mergeQ.Base = "dev"
	m.snap.mergeQ.Items[0].SameModel, m.snap.mergeQ.Items[0].Reasons = true, []string{"CI not read"}
	m.snap.mergeQ.Items[0].Classified, m.snap.mergeQ.Items[0].Guardrail = true, []string{"roles.toml"}
	m.layoutCompose()
	for _, want := range []string{"Merge PR #1190 into dev?", "changes a guardrail", "CI not read", "same-model review"} {
		if p := strings.Join(chatCardText(m), "\n"); !strings.Contains(p, want) {
			t.Errorf("no %q:\n%s", want, p)
		}
	}
	m = tap(t, m, kCtrlR, kEnter)
	if m.ui.merge == nil {
		t.Fatalf("Merge… did not open its dialog: %q", m.ui.flash)
	}
}

// A report's card: the reply goes in the input, the reading leaves its line, and
// unread again takes the line away. A draft is never replaced.
func TestChatCardOfAReport(t *testing.T) {
	m, id := reviewShell(t)
	if p := strings.Join(chatCardText(m), "\n"); !strings.Contains(p, "B1 merged") || !strings.Contains(p, "[ I have read it ]") {
		t.Fatalf("the card:\n%s", p)
	}
	line := GlyphDone + " You read master's report"
	m = tap(t, m, kCtrlR, kEnter)
	if !m.feed.unread.read[id] || count(paneText(m), line) != 1 || chatCardText(m) != nil || m.ui.compose.focus != chatCompose {
		t.Fatalf("I have read it: read %v\n%s", m.feed.unread.read[id], screen(m))
	}
	m.markUnreadID(id)
	m.refresh()
	m.layoutCompose()
	if count(paneText(m), line) != 0 || chatCardText(m) == nil {
		t.Fatalf("unread again:\n%s", screen(m))
	}
	if m.openFeedLine(id); !m.feed.unread.read[id] || len(m.cache_().Acts) != 1 || m.cache_().Acts[0].Read != id { // its page reads it too
		t.Fatalf("its page: read %v, kept %+v", m.feed.unread.read[id], m.cache_().Acts)
	}
	for _, draft := range []string{"", "mine"} {
		m := inboxShell(t, inboxCase{evs: []bus.Event{masterReport("which one?", bus.NeedsAnswer, time.Minute)}})
		m = tap(t, typeText(t, m, draft), kCtrlR, kEnter)
		c := m.ui.compose
		if draft == "" && !strings.HasPrefix(c.area.value(), "re: ") || draft != "" && c.area.value() != draft || c.focus != chatCompose || len(m.inboxOpen()) != 1 {
			t.Errorf("Reply with the draft %q: text %q state %v, %d open", draft, c.area.value(), c.focus, len(m.inboxOpen()))
		}
	}
	m = inboxShell(t, inboxCaseNamed(t, "a report --needs"))
	m.snap.agents["docs"] = &agentState{state: "idle", stateAt: shellNow, lastSeen: shellNow, registered: true}
	m = tap(t, m, kCtrlR, kEnter)
	if c := m.ui.compose; c.recipient() != "docs" || !strings.HasPrefix(c.area.value(), "re: ") {
		t.Errorf("Reply to docs' report: to %q, text %q", c.recipient(), c.area.value())
	}
}

// The agent's status is right over the input's box, and the box's rule says
// nothing of it (busmon-chat-simple-design §5).
func TestChatStatusIsOverTheInput(t *testing.T) {
	m := openChat(t, chatShell(t, 140, 45, &fakeWriter{}, t.TempDir()), "coder")
	_, _, ruleY, in := m.chatZones(m.ui.compose)
	if over := chatRows(m, ruleY-1, ruleY)[0]; !strings.HasPrefix(strings.TrimSpace(over), "● ● ●  ") {
		t.Errorf("no status over the input: %q", over)
	}
	for _, y := range []int{ruleY, in.Y + in.H + 1} {
		if row := chatRows(m, y, y+1)[0]; strings.Contains(row, "● ●") {
			t.Errorf("row %d says the status too: %q", y, row)
		}
	}
}

// foldChat is coder's chat on a message of n lines and a short one.
func foldChat(t *testing.T, from string, n int) Model {
	t.Helper()
	var b strings.Builder
	for i := range n {
		fmt.Fprintf(&b, "- item-%02d\n", i+1)
	}
	to := map[string]string{"coder": "charlie", "charlie": "coder"}[from]
	dir := t.TempDir()
	now := time.Now()
	writeArchive(t, dir,
		history.Entry{Stream: "cmd", ID: histID(now.Add(-3 * time.Minute)), F: map[string]string{"from": from, "target": to, "type": "reply", "command": b.String()}},
		history.Entry{Stream: "cmd", ID: histID(now.Add(-2 * time.Minute)), F: map[string]string{"from": "coder", "target": "charlie", "type": "reply", "command": "short"}},
	)
	return openChat(t, chatShell(t, 140, 60, &fakeWriter{}, dir), "coder")
}

// A long message, an agent's or the person's, shows its first lines and
// "▸ n more lines", which add up; a click on any of its rows, or Enter on it
// in History, unfolds it and folds it back. A short one is whole.
func TestChatLongMessageFolds(t *testing.T) {
	const n = 30
	more := fmt.Sprintf("%s %d more lines", GlyphCardFocus, n-chatFoldShow)
	items := func(m Model) int { return strings.Count(threadRows(m), "item-") }
	for _, from := range []string{"coder", "charlie"} {
		m := foldChat(t, from, n)
		if !strings.Contains(threadRows(m), more) || items(m) != chatFoldShow {
			t.Fatalf("%s: %d items and no %q:\n%s", from, items(m), more, threadRows(m))
		}
		for _, on := range []string{"item-02", more} {
			w := clickText(t, m, on)
			if items(w) != n || strings.Contains(threadRows(w), "more lines") {
				t.Fatalf("%s: a click on %q shows %d of %d", from, on, items(w), n)
			}
			if w = clickText(t, w, "item-09"); items(w) != chatFoldShow {
				t.Fatalf("%s: a second click shows %d", from, items(w))
			}
		}
		w := keys(t, clickText(t, m, "item-02"), kEnter) // unfolded by the click, folded by Enter
		if items(w) != chatFoldShow || w.ui.compose.focus != chatHistory {
			t.Fatalf("%s: Enter in History shows %d", from, items(w))
		}
		if w = keys(t, w, kEnter); items(w) != n {
			t.Fatalf("%s: Enter again shows %d", from, items(w))
		}
	}
	for _, c := range []struct{ n, shown int }{{chatFoldOver, chatFoldOver}, {chatFoldOver + 1, chatFoldShow}} {
		if m := foldChat(t, "coder", c.n); items(m) != c.shown || strings.Contains(threadRows(m), "more lines") != (c.shown < c.n) {
			t.Errorf("a message of %d lines shows %d, want %d", c.n, items(m), c.shown)
		}
	}
}

// The row a click acts on is highlighted under the pointer: a long message's,
// a report's, a question's, an option's. A short message's is not, nor any
// row while a dialog is over the chat; the screen is drawn again only when
// the row changes.
func TestChatHoverHighlightsClickableRows(t *testing.T) {
	lit := func(m Model, y int) bool {
		_, tr, _, _ := m.chatZones(m.ui.compose)
		return m.grid().at(tr.X+3, y).st.Selected
	}
	move := func(m Model, x, y int) (Model, bool) {
		redraw, _ := m.hoverMove(tea.Mouse{X: x, Y: y})
		return m, redraw
	}
	m := foldChat(t, "coder", 30)
	x, y := textAt(t, m, "item-02")
	on, redraw := move(m, x, y)
	if !redraw || !lit(on, y) || lit(on, y+1) {
		t.Fatalf("a long message's row: redraw %v, lit %v, the next one %v", redraw, lit(on, y), lit(on, y+1))
	}
	if _, redraw = move(on, x+1, y); redraw {
		t.Error("a move inside the row draws the screen again")
	}
	sx, sy := textAt(t, m, "short")
	if off, redraw := move(on, sx, sy); !redraw || lit(off, sy) || lit(off, y) {
		t.Errorf("a short message is highlighted, or the row left still is")
	}
	d := decisionChat(t, &fakeWriter{}, "")
	r, _ := d.chatCardRect(d.ui.compose)
	for i, l := range chatCardText(d) {
		n, _ := move(d, r.X+3, r.Y+i)
		if want := strings.Contains(l, "1. Sample of 60") || strings.Contains(l, "2. All 253"); lit(n, r.Y+i) != want {
			t.Errorf("the card's row %q lit %v, want %v", l, !want, want)
		}
	}
	n, _ := move(d, r.X+3, r.Y+1)
	n.ui.dialog = &confirmDialog{}
	if n.chatHoverRow() != -1 {
		t.Error("a row is highlighted under a dialog")
	}
}

// Q2 A: a code block has its own background across the width, inline code its
// own colour, bold stays bold.
func TestMarkdownCodeStyles(t *testing.T) {
	ls := renderMarkdown("a `word` and **bold**\n```\nx := 1\n\ny\n```", 20)
	role := func(l Line, s string) Seg {
		for _, g := range l {
			if strings.Contains(g.Text, s) {
				return g
			}
		}
		t.Fatalf("no %q in %+v", s, l)
		return Seg{}
	}
	if g := role(ls[0], "word"); g.Role != RoleCode || g.Block != BlockNone {
		t.Errorf("inline code %+v", g)
	}
	if g := role(ls[0], "bold"); !g.Bold {
		t.Errorf("bold %+v", g)
	}
	if len(ls) != 4 {
		t.Fatalf("%d lines, want 4", len(ls))
	}
	for _, l := range ls[1:] {
		if l.Width() != 20 || l[0].Block != BlockCode {
			t.Errorf("a code row %+v is not on the code's background across the width", l)
		}
	}
}

// The person's lines share their row with the time, whose width varies with
// chat.timestamps' words; they still wrap at one width, so a thread asks the
// Markdown cache for no more widths than it keeps: drawn again, nothing is
// rendered again.
func TestChatThreadIsDrawnAgainFromTheCache(t *testing.T) {
	now := time.Now()
	dir := t.TempDir()
	var es []history.Entry
	for i, ago := range []time.Duration{70 * time.Hour, 50 * time.Hour, 26 * time.Hour, 3 * time.Hour, time.Minute} { // each its own words for the time
		for j, from := range []string{"charlie", "coder"} {
			to := map[string]string{"coder": "charlie", "charlie": "coder"}[from]
			es = append(es, history.Entry{Stream: "cmd", ID: histID(now.Add(-ago + time.Duration(j)*time.Second)), F: map[string]string{"from": from, "target": to, "type": "reply", "command": fmt.Sprintf("line %d of %s", i, from)}})
		}
	}
	writeArchive(t, dir, es...)
	m := chatShell(t, 140, 60, &fakeWriter{}, dir)
	m.cfg.settings.ChatTimestamps = "relative"
	m = openChat(t, m, "coder")
	if n := strings.Count(threadRows(m), "line "); n < 8 {
		t.Fatalf("fixture: %d of the 10 lines drawn:\n%s", n, threadRows(m))
	}
	before := m.cache.mdRenders
	m.ui.compose.chat.dirty = true
	m.layoutCompose()
	if d := m.cache.mdRenders - before; d != 0 {
		t.Errorf("the thread drawn again renders %d messages again", d)
	}
}
