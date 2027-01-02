package main

import (
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/netbja/agent-bus-monitor/bus"
)

// busmon-chat-simple-design §4.2, §4.3: the keys of the card over the input. ↓ on
// the empty input gives it the keyboard; Enter presses the selected button, an
// option's answer through answerCmd, never with the composer's text.

// decisionChat is coder's chat with one open ask of two options, the first
// recommended, and draft typed in the composer.
func decisionChat(t *testing.T, fw *fakeWriter, draft string) Model {
	t.Helper()
	m := answerChat(t, fw, "coder", chatAsk("a1", "coder", time.Now().Add(-2*time.Minute), "Sample of 60 or all 253?"))
	return typeText(t, m, draft)
}

// decidePress presses k at once and runs what it starts (the answer).
func decidePress(t *testing.T, m Model, k any) Model {
	t.Helper()
	m, cmd := pressCmd(t, m, k)
	return fireAnswer(t, m, []tea.Cmd{cmd})
}

func answersOf(fw *fakeWriter) []string {
	var out []string
	for _, s := range sentOf(fw) {
		if strings.HasPrefix(s, "answer") {
			out = append(out, s)
		}
	}
	return out
}

// The card is drawn whether or not it has the keyboard: the question, its place in
// its ask, one row per option, the recommended one marked; then the person's own
// words, and Later last. A button is selected only while the card has the keyboard.
func TestChatDecisionCardIsDrawn(t *testing.T) {
	now := time.Now()
	two := chatAsk("a1", "coder", now.Add(-2*time.Minute), "Sample of 60 or all 253?", "Ship tonight?")
	two.Questions[0].Options[1].Description = "every row"
	two.Task = "the-task"
	m := answerChat(t, &fakeWriter{}, "coder", two)
	for _, held := range []bool{false, true} {
		if held {
			m = tap(t, m, kDown)
		}
		p := chatCardText(m)
		for i, want := range []string{"Sample of 60 or all 253?", "question 1 of 2", "about the-task", "1. Sample of 60  recommended", "2. All 253", "every row", "[ In my own words… ]", "[ Later ]"} {
			if len(p) != 8 || !strings.Contains(p[i], want) || !strings.HasPrefix(strings.TrimSpace(p[i]), GlyphCardBar) {
				t.Fatalf("row %d: want %q:\n%s", i, want, strings.Join(p, "\n"))
			}
		}
		if marks := strings.Count(strings.Join(p, "\n"), GlyphPrompt); marks != map[bool]int{true: 1}[held] || held && !strings.Contains(p[3], GlyphPrompt+" 1.") {
			t.Fatalf("the keyboard on it %v: %d selected:\n%s", held, marks, strings.Join(p, "\n"))
		}
	}
	free := chatAsk("a2", "coder", now.Add(-time.Minute), "What should the notes say?")
	free.Questions[0].Options = nil
	m = answerChat(t, &fakeWriter{}, "coder", free)
	if p := strings.Join(chatCardText(m), "\n"); !strings.Contains(p, "[ Write my answer ]") || !strings.Contains(p, "[ Later ]") {
		t.Fatalf("a question without options:\n%s", p)
	}
}

// The recommended option is the one selected first, wherever it is.
func TestChatDecisionStartsOnTheRecommendedOption(t *testing.T) {
	a := chatAsk("a1", "coder", time.Now().Add(-time.Minute), "Which?")
	a.Questions[0].Options[0].Recommended, a.Questions[0].Options[1].Recommended = false, true
	if m := tap(t, answerChat(t, &fakeWriter{}, "coder", a), kDown); cardPicked(m) != "All 253" {
		t.Fatalf("selected %q", cardPicked(m))
	}
}

// (9, 6) Decision, Down, Enter: the option's label through answerCmd, no
// page pushed, the draft and its cursor unchanged.
func TestChatDecisionAnswersInTheChat(t *testing.T) {
	fw := &fakeWriter{}
	m := decisionChat(t, fw, "my draft")
	cur := m.ui.compose.area.cur
	m = tap(t, m, kCtrlR)
	if c := m.ui.compose; c.focus != chatDecision || chatMode(c) != ModeChatDecision {
		t.Fatalf("Ctrl+R on the question: state %v", c.focus)
	}
	if pane := strings.Join(paneText(m), "\n"); !strings.Contains(pane, GlyphPrompt+" 1. Sample of 60") {
		t.Fatalf("Decision's selection is not on the recommended option:\n%s", pane)
	}
	m = keys(t, m, kDown)
	if pane := strings.Join(paneText(m), "\n"); !strings.Contains(pane, GlyphPrompt+" 2. All 253") {
		t.Fatalf("Down did not move the selection:\n%s", pane)
	}
	m = tap(t, m, kEnter)
	if got := answersOf(fw); !slices.Equal(got, []string{"answer a1 qa All 253"}) {
		t.Fatalf("sent %q, want the selected option", got)
	}
	c := m.ui.compose
	if m.rd.open() || c == nil || c.area.value() != "my draft" || c.area.cur != cur {
		t.Fatalf("page %v; the draft %q cursor %d, want %q at %d", m.rd.open(), c.area.value(), c.area.cur, "my draft", cur)
	}
	if c.focus != chatCompose {
		t.Fatalf("after the answer: state %v, want Compose", c.focus)
	}
}

// (10) Esc goes back to the input without sending, from wherever the card was
// reached: the card stays, its first selection when it is asked for again.
func TestChatDecisionEscCancels(t *testing.T) {
	fw := &fakeWriter{}
	m := tap(t, decisionChat(t, fw, "mine"), kCtrlR, kDown, kEsc)
	if len(answersOf(fw)) != 0 || m.ui.compose.focus != chatCompose || chatCardText(m) == nil || m.ui.compose.area.value() != "mine" {
		t.Fatalf("Esc sent %q, state %v\n%s", answersOf(fw), m.ui.compose.focus, screen(m))
	}
	if m = tap(t, m, kCtrlR); cardPicked(m) != "Sample of 60" {
		t.Fatalf("the card again is on %q", cardPicked(m))
	}
	if m = tap(t, m, kTab); m.ui.compose.focus != chatCompose {
		t.Fatalf("Tab on the card: state %v, want the input", m.ui.compose.focus)
	}
	if m = tap(t, m, kBacktab); m.ui.compose.focus != chatDecision || m.ui.compose.area.value() != "mine" {
		t.Fatalf("Shift+Tab from the input: state %v, draft %q", m.ui.compose.focus, m.ui.compose.area.value())
	}
}

// ↓ on the empty input goes to the card, selects its first button and sends
// nothing, however often it is pressed; it stops at the last one. In a text it is the
// text's; ↑ and Enter alone do nothing with the card.
func TestChatDownGoesToTheCard(t *testing.T) {
	fw := &fakeWriter{}
	m := keys(t, decisionChat(t, fw, ""), kDown)
	if cardPicked(m) != "Sample of 60" {
		t.Fatalf("↓ selected %q", cardPicked(m))
	}
	for range 12 {
		m = keys(t, m, kDown)
	}
	if cardPicked(m) != laterButton || len(sentOf(fw)) != 0 {
		t.Fatalf("↓ twelve times: on %q, sent %q", cardPicked(m), sentOf(fw))
	}
	for name, c := range map[string]struct {
		draft string
		key   any
	}{"down in a text": {"a draft", kDown}, "up": {"", kUp}, "enter": {"", kEnter}} {
		fw := &fakeWriter{}
		if m := tap(t, decisionChat(t, fw, c.draft), c.key); m.ui.compose.focus != chatCompose || len(answersOf(fw)) != 0 {
			t.Errorf("%s: state %v sent %q", name, m.ui.compose.focus, answersOf(fw))
		}
	}
}

// An Enter that is no single press answers nothing: one of a paste, marked or
// not, before or after another key; a held key's repeat; joined to an Esc.
func TestChatDecisionEnterIsOnePress(t *testing.T) {
	repeat := tea.KeyPressMsg(tea.Key{Code: tea.KeyEnter, IsRepeat: true})
	for name, c := range map[string]struct {
		msgs []tea.Msg
		gap  time.Duration
	}{
		"a letter just after": {[]tea.Msg{tea.KeyPressMsg(kEnter), tea.KeyPressMsg(tea.Key{Code: 'x', Text: "x"})}, time.Millisecond},
		"just after a digit":  {[]tea.Msg{tea.KeyPressMsg(tea.Key{Code: '2', Text: "2"}), tea.KeyPressMsg(kEnter)}, time.Millisecond},
		"a paste just after":  {[]tea.Msg{tea.KeyPressMsg(kEnter), tea.PasteMsg{Content: "x"}}, time.Millisecond},
		"just after a paste":  {[]tea.Msg{tea.PasteMsg{Content: ""}, tea.KeyPressMsg(kEnter)}, time.Millisecond},
		"held":                {[]tea.Msg{repeat, repeat, repeat}, 30 * time.Millisecond},
		"joined to Esc":       {[]tea.Msg{tea.KeyPressMsg(tea.Key{Code: tea.KeyEnter, Mod: tea.ModAlt})}, time.Second},
		"a click just after":  {[]tea.Msg{tea.KeyPressMsg(kEnter), clickMsg(1, 1)}, time.Millisecond},
	} {
		fw := &fakeWriter{}
		m := decisionChat(t, fw, "")
		handClock(t)
		passes(t, time.Hour)
		m = withAsks(t, m, m.snap.asks...)
		m.snap.pause = nil
		m = tap(t, m, kDown, kCtrlR)
		m.View()
		passes(t, time.Second)
		var cmds []tea.Cmd
		for _, msg := range c.msgs {
			next, cmd := m.Update(msg)
			m, cmds = next.(Model), append(cmds, cmd)
			passes(t, c.gap)
		}
		if fireAnswer(t, m, cmds); len(sentOf(fw)) != 0 {
			t.Errorf("%s: sent %q", name, sentOf(fw))
		}
	}
}

// One Enter answers one question: the next one's card needs its own ↓, and the
// rest of a held Enter, or a second one, never sends the draft the input kept.
func TestChatDecisionSecondEnterDoesNothing(t *testing.T) {
	now := time.Now()
	fw := &fakeWriter{}
	m := answerChat(t, fw, "coder", chatAsk("a1", "coder", now.Add(-2*time.Minute), "the first?"), chatAsk("a2", "coder", now.Add(-time.Minute), "the second?"))
	m = tap(t, typeText(t, m, "my draft"), kCtrlR, kEnter)
	for _, wait := range []time.Duration{30 * time.Millisecond, 300 * time.Millisecond, 600 * time.Millisecond} {
		m.View()
		passes(t, wait)
		var cmd tea.Cmd
		m, cmd = pressCmd(t, m, kEnter)
		m = fireAnswer(t, m, []tea.Cmd{cmd})
	}
	if got := sentOf(fw); !slices.Equal(got, []string{"answer a1 qa Sample of 60"}) || m.ui.compose.area.value() != "my draft" {
		t.Fatalf("sent %q, draft %q", got, m.ui.compose.area.value())
	}
	if p := strings.Join(chatCardText(m), "\n"); !strings.Contains(p, "the second?") || m.ui.compose.focus != chatCompose {
		t.Fatalf("state %v:\n%s", m.ui.compose.focus, p)
	}
	if m = tap(t, m, kEnter); !slices.Equal(sentOf(fw), []string{"answer a1 qa Sample of 60", "cmd coder my draft"}) {
		t.Fatalf("a later Enter is the draft's: sent %q", sentOf(fw))
	}
}

// While a window is open over the page the card takes no key and no click.
func TestChatDecisionUnderAWindow(t *testing.T) {
	m := inboxShell(t, inboxCaseNamed(t, "an open ask"))
	fw := innerWriter(m.cfg.w).(*fakeWriter)
	m.snap.pause = nil
	m = step(t, m, tea.WindowSizeMsg{Width: 236, Height: 55})
	m = tap(t, m, kCtrlR)
	m.View()
	passes(t, time.Second)
	m, cmd := pressCmd(t, m, kEnter)
	if cmd == nil {
		t.Fatalf("fixture: Enter did nothing: %q", m.ui.flash)
	}
	m.ui.dialog = &confirmDialog{}
	if fireAnswer(t, m, []tea.Cmd{cmd}); len(sentOf(fw)) != 0 {
		t.Fatalf("a dialog opened before the press acts: sent %q", sentOf(fw))
	}
}

// A question's window over the page, the chat beside it: a click on any button of the
// card does nothing, and the footer says where to answer.
func TestChatCardClickUnderAWindow(t *testing.T) {
	m, fw := winShell(t, 236, 60, winAsk("coder", 3), nil)
	m = sends(t, sends(t, m, kEsc), 'c', kEnter)
	c := m.chatState()
	if c == nil || !m.inWindow() {
		t.Fatalf("fixture: no chat beside a window:\n%s", screen(m))
	}
	r, ok := m.chatCardRect(c)
	if !ok {
		t.Fatalf("fixture: no card:\n%s", screen(m))
	}
	was := winText(m)
	for y, row := range m.chatCardRows(c, r.W, r.H) {
		for _, s := range row.spots {
			m.View()
			passes(t, time.Second)
			m.ui.flash = ""
			next, cmd := m.Update(clickMsg(r.X+s.x+1, r.Y+y))
			m = fireAnswer(t, next.(Model), []tea.Cmd{cmd})
			if len(fw.sent) != 0 || winText(m) != was || !strings.Contains(m.ui.flash, "a window is open over the page") {
				t.Fatalf("a click on button %d: sent %q, flash %q\n%s", s.button, fw.sent, m.ui.flash, screen(m))
			}
		}
	}
}

// A digit selects, never sends; one past the options says so.
func TestChatDecisionDigitSelects(t *testing.T) {
	fw := &fakeWriter{}
	m := keys(t, decisionChat(t, fw, ""), kCtrlR, '2')
	if pane := strings.Join(paneText(m), "\n"); len(answersOf(fw)) != 0 || !strings.Contains(pane, GlyphPrompt+" 2. All 253") {
		t.Fatalf("2 sent %q or did not select:\n%s", answersOf(fw), pane)
	}
	m = keys(t, m, '7')
	if !strings.Contains(m.ui.flash, "no option 7") || len(answersOf(fw)) != 0 || m.ui.compose.focus != chatDecision {
		t.Fatalf("7: flash %q sent %q state %v", m.ui.flash, answersOf(fw), m.ui.compose.focus)
	}
	m = tap(t, m, kEnter)
	if got := answersOf(fw); !slices.Equal(got, []string{"answer a1 qa All 253"}) {
		t.Fatalf("Enter after 2 sent %q", got)
	}
}

// (11) In Compose a text is a message, whatever card is drawn, and Enter on
// an empty input names ↓; the card reached and left changes neither.
func TestChatComposeTextIsAMessageBesideADecision(t *testing.T) {
	fw := &fakeWriter{}
	m := decisionChat(t, fw, "")
	m = enter(t, m, "")
	if len(sentOf(fw)) != 0 || !strings.Contains(m.ui.flash, GlyphDownArrow+" goes to what waits for you") {
		t.Fatalf("Enter on an empty input: sent %q flash %q", sentOf(fw), m.ui.flash)
	}
	m = keys(t, m, kCtrlR, kDown, kEsc)
	m = enter(t, m, "2")
	if got := sentOf(fw); !slices.Equal(got, []string{"cmd coder 2"}) {
		t.Fatalf("sent %q, want the message", got)
	}
}

// In my own words opens the answer window, its per-question draft, the chat
// suspended: its close returns to the same chat.
func TestChatDecisionFreeAnswer(t *testing.T) {
	fw := &fakeWriter{}
	m := decisionChat(t, fw, "kept")
	c := m.ui.compose
	m = tap(t, cardPick(t, m, "In my own words…"), kEnter)
	a := m.ui.compose
	if a == nil || a.kind != composeAnswer || a.askID != "a1" || a.qid != "qa" || m.ui.chatAway == nil {
		t.Fatalf("the window %+v, chat suspended %v", a, m.ui.chatAway != nil)
	}
	passes(t, time.Second)
	m = typeText(t, m, "neither")
	m = keys(t, m, kEsc)
	if m.ui.compose != c || c.area.value() != "kept" {
		t.Fatalf("Esc on the answer window: the same chat %v, draft %q", m.ui.compose == c, c.area.value())
	}
	if d := m.ui.askDrafts["a1|qa"]; d != "neither" {
		t.Fatalf("the free answer's draft: %q", d)
	}
	if len(answersOf(fw)) != 0 {
		t.Fatalf("sent %q", answersOf(fw))
	}
	// A question without options: its first button opens the window too.
	free := chatAsk("a2", "coder", time.Now().Add(-time.Minute), "What should the notes say?")
	free.Questions[0].Options = nil
	m = tap(t, answerChat(t, &fakeWriter{}, "coder", free), kDown, kEnter)
	if a := m.ui.compose; a == nil || a.kind != composeAnswer || a.askID != "a2" {
		t.Fatalf("Write my answer: %+v", a)
	}
}

// A letter on the card goes back to the input and is typed: o, y and n too. A digit
// selects an option there; in the input it is text.
func TestChatDecisionLettersAreTyped(t *testing.T) {
	fw := &fakeWriter{}
	if m := keys(t, decisionChat(t, fw, ""), 'o', '2'); m.ui.compose.area.value() != "o2" {
		t.Fatalf("o and 2 in the input: %q", m.ui.compose.area.value())
	}
	for _, r := range "oynxh" {
		m := tap(t, decisionChat(t, fw, ""), kDown, r)
		if c := m.ui.compose; c.focus != chatCompose || c.kind != composeMessage || c.area.value() != string(r) || chatCardText(m) == nil || len(sentOf(fw)) != 0 {
			t.Errorf("%c on the card: state %v text %q sent %q", r, c.focus, c.area.value(), sentOf(fw))
		}
	}
}

// A typed-proof question is never answered from the chat: its card has Open and
// Later, a click or Enter opens its page (the promotion its dialog), the chat
// suspended; the page answers as it does elsewhere.
func TestChatDecisionTypedProof(t *testing.T) {
	now := time.Now()
	install := chatAsk("ai", "coder", now.Add(-time.Minute), "install code-intel?")
	install.Questions[0].ID = "codeintel-" + strings.Repeat("a", 16)
	for _, c := range []struct {
		name, agent string
		ask         bus.Ask
	}{
		{"drain", bus.UpdaterSender, chatAsk("ad", bus.UpdaterSender, now.Add(-time.Minute), "drain the team?")},
		{"retro", bus.RetroSender, chatAsk("ar", bus.RetroSender, now.Add(-time.Minute), "apply the retro row?")},
		{"install", "coder", install},
	} {
		for how, open := range map[string]func(Model) Model{
			"enter": func(m Model) Model { return tap(t, m, kDown, kEnter) },
			"click": func(m Model) Model { passes(t, time.Second); return cardClick(t, m, "[ Open ]") },
		} {
			t.Run(c.name+" "+how, func(t *testing.T) {
				fw := &fakeWriter{}
				m := answerChat(t, fw, c.agent, c.ask)
				if p := strings.Join(chatCardText(m), "\n"); !strings.Contains(p, "[ Open ]") || strings.Contains(p, "All 253") || strings.Contains(p, "own words") {
					t.Fatalf("its card:\n%s", p)
				}
				m = open(m)
				p := m.rd.top()
				if p == nil || p.kind != ovAsk || p.key != c.ask.ID || m.ui.chatAway == nil || len(sentOf(fw)) != 0 {
					t.Fatalf("page %+v, chat suspended %v, sent %q", p, m.ui.chatAway != nil, sentOf(fw))
				}
				m = tap(t, m, '1') // the page answers as it does elsewhere: its digit
				if got := sentOf(fw); len(got) != 1 {
					t.Fatalf("the page's digit sent %q", got)
				}
			})
		}
	}
	t.Run("promotion", func(t *testing.T) {
		fw := &fakeWriter{}
		pr := chatAsk("ap", "master", now.Add(-time.Minute), "promote dev?")
		pr.Questions[0].ID = bus.PromoteQID(strings.Repeat("b", 40))
		m := inboxFocusOn(t, answerChat(t, fw, "master", pr), "ask:ap")
		m = tap(t, m, kCtrlR, kEnter)
		if len(sentOf(fw)) != 0 || !strings.Contains(m.ui.flash, "not master's open promotion") {
			t.Fatalf("sent %q flash %q", sentOf(fw), m.ui.flash)
		}
	})
}

// In master's chat another agent's question names who asks, and is answered there.
func TestChatDecisionInMastersThread(t *testing.T) {
	m := inboxShell(t, inboxCaseNamed(t, "an open ask"))
	fw := innerWriter(m.cfg.w).(*fakeWriter)
	m.snap.pause = nil
	if p := strings.Join(chatCardText(m), "\n"); !strings.Contains(p, "Ship it?") || !strings.Contains(p, "asked by coder") {
		t.Fatalf("the card:\n%s", p)
	}
	m = tap(t, m, kCtrlR, kDown, kEnter)
	if got := answersOf(fw); !slices.Equal(got, []string{"answer 1700000000500-0 q1 no"}) {
		t.Fatalf("sent %q", got)
	}
}

// Answered elsewhere while the card has the keyboard, or between Enter and its act:
// the keyboard goes back to the input, which says so, and nothing is sent.
func TestChatDecisionAnsweredElsewhere(t *testing.T) {
	now := time.Now()
	for _, pressed := range []bool{false, true} {
		fw := &fakeWriter{}
		m := tap(t, decisionChat(t, fw, ""), kCtrlR)
		var cmd tea.Cmd
		if pressed {
			m.View()
			passes(t, time.Second)
			if m, cmd = pressCmd(t, m, kEnter); cmd == nil {
				t.Fatalf("fixture: Enter did nothing: %q", m.ui.flash)
			}
		}
		done := chatAsk("a1", "coder", now.Add(-2*time.Minute), "Sample of 60 or all 253?")
		done.Questions[0].Answer = &bus.AskAnswer{Choice: "All 253", By: "charlie"}
		m = withAsks(t, m, done, chatAsk("a2", "coder", now.Add(-time.Minute), "another?"))
		m.snap.pause = nil
		if f := m.ui.compose.focus; f != chatCompose || !strings.Contains(m.ui.flash, "nothing was sent") {
			t.Fatalf("the question left; state %v, flash %q", f, m.ui.flash)
		}
		if m = fireAnswer(t, m, []tea.Cmd{cmd}); len(sentOf(fw)) != 0 {
			t.Fatalf("pressed %v: sent %q", pressed, sentOf(fw))
		}
		if m = enter(t, m, "1"); len(answersOf(fw)) != 0 {
			t.Fatalf("answered %q", answersOf(fw))
		}
	}
}

// A refused answer leaves the draft as it was and says why.
func TestChatDecisionRefusedKeepsTheDraft(t *testing.T) {
	fw := &fakeWriter{fail: errors.New("broker down")}
	m := keys(t, decisionChat(t, fw, "mine"), kCtrlR)
	m = tap(t, m, kEnter)
	if !strings.Contains(m.ui.flash, "answer not sent") || m.ui.compose.area.value() != "mine" {
		t.Fatalf("flash %q draft %q", m.ui.flash, m.ui.compose.area.value())
	}
}

// (20) A resize keeps the card's keyboard and its selection.
func TestChatDecisionResizeKeepsState(t *testing.T) {
	m := tap(t, decisionChat(t, &fakeWriter{}, ""), kCtrlR, kDown)
	c := m.ui.compose
	for _, sz := range [][2]int{{120, 35}, {150, 60}, {130, 45}, {140, 50}} {
		m = step(t, m, tea.WindowSizeMsg{Width: sz[0], Height: sz[1]})
		if m.ui.compose != c || cardPicked(m) != "All 253" || !strings.Contains(strings.Join(chatCardText(m), "\n"), GlyphPrompt+" 2. All 253") {
			t.Fatalf("%dx%d: state %v on %q:\n%s", sz[0], sz[1], c.focus, cardPicked(m), screen(m))
		}
	}
}

// The card, then with the keyboard and its second option selected, at five sizes, in
// Dark, Light and 16 colours; without colour its edge and the selection are still in
// the glyphs.
func TestChatDecisionGoldens(t *testing.T) {
	for _, size := range [][2]int{{120, 35}, {150, 45}, {160, 45}, {190, 50}, {220, 60}} {
		t.Run(fmt.Sprintf("%dx%d", size[0], size[1]), func(t *testing.T) {
			m := inboxShell(t, inboxCaseNamed(t, "an open ask"))
			m = step(t, m, tea.WindowSizeMsg{Width: size[0], Height: size[1]})
			for _, st := range []struct {
				name string
				keys []any
			}{{"card", nil}, {"decision", []any{kCtrlR, kDown}}} {
				m = keys(t, m, st.keys...)
				for _, p := range []struct {
					name, theme string
					colors      int
				}{{"dark", "dark", 1 << 24}, {"light", "light", 1 << 24}, {"16", "dark", 256}} {
					pt, err := ResolveTheme(p.theme, "", "", false, p.colors)
					if err != nil {
						t.Fatal(err)
					}
					m.paint = newPainter(pt)
					base := fmt.Sprintf("chat-decision-%s-%dx%d-%s", st.name, size[0], size[1], p.name)
					if p.name == "dark" {
						checkGolden(t, base+".txt", m.grid().plain()+"\n")
					}
					checkGolden(t, base+".ansi", m.View().Content+"\n")
				}
				none, _ := ResolveTheme("dark", "", "", true, 1<<24)
				m.paint = newPainter(none)
				v := regexp.MustCompile("\x1b\\[[0-9;]*m").ReplaceAllString(m.View().Content, "")
				want := GlyphCardBar + " Ship it?"
				if st.name == "decision" {
					want = GlyphPrompt + " 2. no"
				}
				if !strings.Contains(v, want) {
					t.Errorf("%s, no colour: %q is gone:\n%s", st.name, want, v)
				}
			}
		})
	}
}

// While the project is paused, Enter on an option asks first (the pause
// popup): Cancel sends nothing and keeps the card; Send anyway and Resume
// now replay that option's answer (retryDecision), never the composer's draft.
func TestChatDecisionPausedAnswer(t *testing.T) {
	for _, c := range []struct {
		name   string
		key    any
		answer []string
	}{
		{"esc", kEsc, nil},
		{"c", 'c', nil},
		{"s", 's', []string{"answer a1 qa All 253"}},
		{"r", 'r', []string{"answer a1 qa All 253"}},
	} {
		fw := &fakeWriter{}
		m := decisionChat(t, fw, "my draft")
		m.snap.pause = shellFixture(m.now).pause
		m = tap(t, m, kCtrlR, kDown, kEnter)
		if m.ui.pausePopup == nil {
			t.Fatalf("%s: no pause popup before the answer", c.name)
		}
		passes(t, time.Second)
		m, cmd := pressCmd(t, m, c.key)
		for cmds := []tea.Cmd{cmd}; len(cmds) > 0; { // resume, then the answer it replays
			cmd, cmds = cmds[0], cmds[1:]
			if cmd == nil {
				continue
			}
			msg := cmd()
			if b, ok := msg.(tea.BatchMsg); ok {
				cmds = append(cmds, b...)
				continue
			}
			next, more := m.Update(msg)
			m, cmds = next.(Model), append(cmds, more)
		}
		if got := answersOf(fw); !slices.Equal(got, c.answer) || m.ui.pausePopup != nil {
			t.Errorf("%s: sent %q, want %q (popup open %v)", c.name, got, c.answer, m.ui.pausePopup != nil)
		}
		comp := m.ui.compose
		if comp == nil || comp.area.value() != "my draft" {
			t.Fatalf("%s: the draft is not kept", c.name)
		}
		want := chatCompose
		if c.answer == nil {
			want = chatDecision
		}
		if comp.focus != want {
			t.Errorf("%s: state %v, want %v", c.name, comp.focus, want)
		}
	}
}
