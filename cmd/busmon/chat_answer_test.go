package main

import (
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/netbja/agent-bus-monitor/bus"
)

// board-plan K5b (busmon-future §8.4): enter with the input empty on the
// newest pending question unfolds its options; a digit then enter answers
// with that option, any other text is the free answer; a typed-proof ask
// (drain, install, retro) opens its ask page, the promotion its dialog.

// answerChat is the chat with agent, input.enter_sends on, asks the
// snapshot's, the fixture's pause lifted.
func answerChat(t *testing.T, fw *fakeWriter, agent string, asks ...bus.Ask) Model {
	t.Helper()
	stepInputs(t) // every key a person's step apart, from the first
	m := openChat(t, chatShell(t, 140, 45, fw, t.TempDir()), agent)
	s := shellFixture(shellNow)
	s.asks = asks
	for _, extra := range []string{bus.UpdaterSender, bus.RetroSender} { // the senders of the typed asks, in the chat for the test
		if s.agents[extra] == nil {
			s.agents[extra] = s.agents["coder"]
		}
	}
	m = step(t, m, pollMsg{snap: s, at: shellNow})
	m.snap.pause = nil
	m.cfg.settings.EnterSends = true
	setEnterSends(true)
	t.Cleanup(func() { setEnterSends(false) })
	return m
}

// enter types text (a person's keys, one step apart), presses enter and
// runs what it starts: the deferred key's tick, the answer, the send.
func enter(t *testing.T, m Model, text string) Model {
	t.Helper()
	m = typeText(t, m, text)
	var cmds []tea.Cmd
	m = burst(t, m, &cmds, kEnter)
	return fireAnswer(t, m, cmds)
}

func fireAnswer(t *testing.T, m Model, cmds []tea.Cmd) Model {
	t.Helper()
	for _, c := range cmds {
		for _, msg := range runAll(t, c, 200*time.Millisecond) {
			switch msg.(type) {
			case deferTickMsg, runTickMsg, sendResultMsg, answerMsg:
				next, more := m.Update(msg)
				m = fireAnswer(t, next.(Model), []tea.Cmd{more})
			}
		}
	}
	return m
}

func sentOf(fw *fakeWriter) []string {
	fw.mu.Lock()
	defer fw.mu.Unlock()
	return slices.Clone(fw.sent)
}

// Ctrl+R shows the newest question's options; Enter on an empty input acts
// on nothing (chat-v3-plan §1.3, C3).
func TestChatCtrlRUnfoldsTheNewestQuestionsOptions(t *testing.T) {
	now := time.Now()
	older := chatAsk("a1", "coder", now.Add(-10*time.Minute), "the older one?")
	newer := chatAsk("a2", "coder", now.Add(-2*time.Minute), "the newer one?")
	newer.Questions[0].Options[1].Description = "every row"
	fw := &fakeWriter{}
	m := answerChat(t, fw, "coder", older, newer)
	if pane := strings.Join(paneText(m), "\n"); strings.Contains(pane, "1. Sample of 60") {
		t.Fatalf("options shown before enter:\n%s", pane)
	}
	m = enter(t, m, "")
	if pane := strings.Join(paneText(m), "\n"); strings.Contains(pane, "1. Sample of 60") || !strings.Contains(m.ui.flash, "Ctrl+R") {
		t.Fatalf("enter on an empty input acted (flash %q):\n%s", m.ui.flash, pane)
	}
	m = keys(t, m, kCtrlR)
	pane := strings.Join(paneText(m), "\n")
	q := strings.Index(pane, `pending question: "the newer one?"`)
	o1, o2 := strings.Index(pane, "1. Sample of 60 (recommended)"), strings.Index(pane, "2. All 253")
	if q < 0 || o1 < q || o2 < o1 || strings.Count(pane, "1. Sample of 60") != 1 || !strings.Contains(pane, "every row") {
		t.Fatalf("the newer question's options, once, under it:\n%s", pane)
	}
	if len(sentOf(fw)) != 0 {
		t.Fatalf("enter on an empty input sent %q", sentOf(fw))
	}
	// Ctrl+R again folds them.
	m = keys(t, m, kCtrlR)
	if pane := strings.Join(paneText(m), "\n"); strings.Contains(pane, "1. Sample of 60") {
		t.Fatalf("a second Ctrl+R left the options:\n%s", pane)
	}
}

func TestChatDigitEnterAnswersWithTheOption(t *testing.T) {
	now := time.Now()
	fw := &fakeWriter{}
	m := answerChat(t, fw, "coder", chatAsk("a1", "coder", now.Add(-2*time.Minute), "Sample of 60 or all 253?"))
	m = enter(t, keys(t, m, kCtrlR), "2")
	if got := sentOf(fw); !slices.Equal(got, []string{"answer a1 qa All 253"}) {
		t.Fatalf("sent %q, want the option's answer", got)
	}
	if v := m.ui.compose.area.value(); v != "" {
		t.Fatalf("the input kept %q after the answer", v)
	}
	if pane := strings.Join(paneText(m), "\n"); strings.Contains(pane, "pending question") || strings.Contains(pane, "2. All 253") {
		t.Fatalf("the answered question stayed:\n%s", pane)
	}
}

func TestChatTextWithOptionsShownIsTheFreeAnswer(t *testing.T) {
	now := time.Now()
	fw := &fakeWriter{}
	m := answerChat(t, fw, "coder", chatAsk("a1", "coder", now.Add(-2*time.Minute), "Sample of 60 or all 253?"))
	m = enter(t, keys(t, m, kCtrlR), "neither, wait for v0.36")
	if got := sentOf(fw); !slices.Equal(got, []string{"answer a1 qa neither, wait for v0.36"}) {
		t.Fatalf("sent %q, want the free answer", got)
	}
}

func TestChatAnswerRefusesWhatTheAskCannotTake(t *testing.T) {
	now := time.Now()
	for _, c := range []struct{ name, text, flash string }{
		{"a digit past the options", "7", "no option 7"},
		{"a text over the answer's cap", strings.Repeat("x", answerMaxRunes+1), "at most 2000 characters"},
	} {
		t.Run(c.name, func(t *testing.T) {
			fw := &fakeWriter{}
			m := answerChat(t, fw, "coder", chatAsk("a1", "coder", now.Add(-2*time.Minute), "Sample of 60 or all 253?"))
			m = enter(t, keys(t, m, kCtrlR), c.text)
			if got := sentOf(fw); len(got) != 0 {
				t.Fatalf("sent %q", got)
			}
			if !strings.Contains(m.ui.flash, c.flash) || m.ui.compose.area.value() != c.text {
				t.Fatalf("flash %q, text kept %v", m.ui.flash, m.ui.compose.area.value() == c.text)
			}
		})
	}
}

// Without the options shown, a text is a message, as before.
func TestChatTextWithoutOptionsIsAMessage(t *testing.T) {
	now := time.Now()
	fw := &fakeWriter{}
	m := answerChat(t, fw, "coder", chatAsk("a1", "coder", now.Add(-2*time.Minute), "Sample of 60 or all 253?"))
	m = enter(t, m, "2")
	if got := sentOf(fw); !slices.Equal(got, []string{"cmd coder 2"}) {
		t.Fatalf("sent %q, want the message", got)
	}
}

// With no pending question, enter on an empty input is what it was.
func TestChatEmptyEnterWithoutQuestion(t *testing.T) {
	fw := &fakeWriter{}
	m := enter(t, answerChat(t, fw, "coder"), "")
	if m.ui.flash != "nothing to send" || len(sentOf(fw)) != 0 {
		t.Fatalf("flash %q sent %q", m.ui.flash, sentOf(fw))
	}
}

// The options follow the question: answered elsewhere (the next poll), the
// unfolded one leaves and a text is a message again, never an answer to
// another question.
func TestChatUnfoldedQuestionAnsweredElsewhere(t *testing.T) {
	now := time.Now()
	fw := &fakeWriter{}
	a := chatAsk("a1", "coder", now.Add(-2*time.Minute), "Sample of 60 or all 253?")
	m := enter(t, answerChat(t, fw, "coder", a), "")
	done := chatAsk("a1", "coder", now.Add(-2*time.Minute), "Sample of 60 or all 253?")
	done.Questions[0].Answer = &bus.AskAnswer{Choice: "All 253", By: "charlie"}
	m = withAsks(t, m, done, chatAsk("a2", "coder", now.Add(-time.Minute), "another?"))
	m.snap.pause = nil
	if pane := strings.Join(paneText(m), "\n"); strings.Contains(pane, "1. Sample of 60") {
		t.Fatalf("the options outlived their question:\n%s", pane)
	}
	m = enter(t, m, "1")
	for _, s := range sentOf(fw) {
		if strings.HasPrefix(s, "answer") {
			t.Fatalf("a digit answered a question whose options were never shown: %q", sentOf(fw))
		}
	}
}

// Typed-proof asks are never answered from the chat: Ctrl+R opens the ask's
// page (drain, install, retro), the promotion its dialog or a refusal.
func TestChatTypedProofAsksOpenTheirPage(t *testing.T) {
	now := time.Now()
	install := chatAsk("ai", "coder", now.Add(-time.Minute), "install code-intel?")
	install.Questions[0].ID = "codeintel-" + strings.Repeat("a", 16)
	if !bus.InstallQuestion(install.Questions[0].ID) {
		t.Fatalf("%q is no install question", install.Questions[0].ID)
	}
	for _, c := range []struct {
		name, agent string
		ask         bus.Ask
	}{
		{"drain", bus.UpdaterSender, chatAsk("ad", bus.UpdaterSender, now.Add(-time.Minute), "drain the team?")},
		{"retro", bus.RetroSender, chatAsk("ar", bus.RetroSender, now.Add(-time.Minute), "apply the retro row?")},
		{"install", "coder", install},
	} {
		t.Run(c.name, func(t *testing.T) {
			fw := &fakeWriter{}
			m := answerChat(t, fw, c.agent, c.ask)
			if pane := strings.Join(paneText(m), "\n"); !strings.Contains(pane, "pending question") {
				t.Fatalf("no pending question in the chat:\n%s", pane)
			}
			m = keys(t, m, kCtrlR)
			p := m.rd.top()
			if p == nil || p.kind != ovAsk || p.key != c.ask.ID {
				t.Fatalf("the ask page did not open: %+v", p)
			}
			if m.ui.compose != nil {
				t.Fatal("the chat stayed over the ask page")
			}
			if len(sentOf(fw)) != 0 {
				t.Fatalf("sent %q", sentOf(fw))
			}
			// The page answers as today: its digit.
			m, cmd := pressCmd(t, m, '1')
			m = fireAnswer(t, m, []tea.Cmd{cmd})
			if got := sentOf(fw); len(got) != 1 {
				t.Fatalf("the page's digit sent %q", got)
			}
		})
	}
	t.Run("promotion", func(t *testing.T) {
		fw := &fakeWriter{}
		pr := chatAsk("ap", "master", now.Add(-time.Minute), "promote dev?")
		pr.Questions[0].ID = bus.PromoteQID(strings.Repeat("b", 40))
		m := answerChat(t, fw, "master", pr)
		m = inboxFocusOn(t, m, "ask:ap") // master's thread: Ctrl+R acts on the focused card, the oldest first (board-redesign §4.1, C3)
		m = keys(t, m, kCtrlR)
		if len(sentOf(fw)) != 0 {
			t.Fatalf("a promotion answered from the chat: %q", sentOf(fw))
		}
		if !strings.Contains(m.ui.flash, "not master's open promotion") {
			t.Fatalf("flash %q, want the promotion's refusal (no open promotion in the fixture)", m.ui.flash)
		}
		// With options shown by no path, a digit is a message, never an answer.
		m = enter(t, m, "1")
		for _, s := range sentOf(fw) {
			if strings.HasPrefix(s, "answer") {
				t.Fatalf("a promotion answered: %q", sentOf(fw))
			}
		}
	})
}

// The newest pending question says what Ctrl+R does to
// it; an older one says nothing, and the hint goes once the options show.
func TestChatNewestQuestionSaysWhatCtrlRDoes(t *testing.T) {
	now := time.Now()
	older := chatAsk("a1", "coder", now.Add(-10*time.Minute), "the older one?")
	install := chatAsk("ai", "coder", now.Add(-time.Minute), "install code-intel?")
	install.Questions[0].ID = "codeintel-" + strings.Repeat("a", 16)
	for _, c := range []struct {
		name string
		ask  bus.Ask
		hint string
	}{
		{"options", chatAsk("a2", "coder", now.Add(-2*time.Minute), "the newer one?"), "Ctrl+R: its options"},
		{"typed proof", install, "Ctrl+R: its ask page"},
	} {
		t.Run(c.name, func(t *testing.T) {
			m := answerChat(t, &fakeWriter{}, "coder", older, c.ask)
			pane := strings.Join(paneText(m), "\n")
			if strings.Count(pane, "Ctrl+R: its") != 1 || strings.Index(pane, c.hint) < strings.Index(pane, c.ask.Questions[0].Question) {
				t.Fatalf("want %q once, under the newest question:\n%s", c.hint, pane)
			}
		})
	}
	m := keys(t, answerChat(t, &fakeWriter{}, "coder", chatAsk("a2", "coder", now.Add(-2*time.Minute), "the newer one?")), kCtrlR)
	if pane := strings.Join(paneText(m), "\n"); strings.Contains(pane, "Ctrl+R: its options") {
		t.Fatalf("the hint stayed over the options:\n%s", pane)
	}
}

// inFlight unfolds (Ctrl+R), types text and presses enter; it runs the deferred
// key's tick but holds the answer it starts: the answer is in flight.
func inFlight(t *testing.T, m Model, text string) (Model, []tea.Cmd) {
	t.Helper()
	m = typeText(t, keys(t, m, kCtrlR), text)
	var cmds, held []tea.Cmd
	m = burst(t, m, &cmds, kEnter)
	for _, c := range cmds {
		for _, msg := range runAll(t, c, 200*time.Millisecond) {
			if _, ok := msg.(deferTickMsg); ok {
				next, more := m.Update(msg)
				m, held = next.(Model), append(held, more)
			}
		}
	}
	if len(held) == 0 {
		t.Fatal("enter started no answer")
	}
	return m, held
}

// Text typed while the answer is in flight is the person's next text: the
// answer's result never wipes it (foureyes r1).
func TestChatAnswerKeepsTextTypedWhileInFlight(t *testing.T) {
	fw := &fakeWriter{}
	m := answerChat(t, fw, "coder", chatAsk("a1", "coder", time.Now().Add(-2*time.Minute), "Sample of 60 or all 253?"))
	m, held := inFlight(t, m, "2")
	if v := m.ui.compose.area.value(); v != "" {
		t.Fatalf("the sent answer stayed in the input: %q", v)
	}
	m = fireAnswer(t, typeText(t, m, "x"), held)
	if got := sentOf(fw); !slices.Equal(got, []string{"answer a1 qa All 253"}) {
		t.Fatalf("sent %q", got)
	}
	if v := m.ui.compose.area.value(); v != "x" {
		t.Fatalf("the input after the answer: %q, want the x typed since", v)
	}
}

// A refused answer gives its text back: in the input when it is still
// empty, else as a kept draft beside what was typed since.
func TestChatAnswerRefusedKeepsItsText(t *testing.T) {
	for _, c := range []struct{ name, since string }{{"input empty", ""}, {"text typed since", "x"}} {
		t.Run(c.name, func(t *testing.T) {
			fw := &fakeWriter{fail: errors.New("broker down")}
			m := answerChat(t, fw, "coder", chatAsk("a1", "coder", time.Now().Add(-2*time.Minute), "Sample of 60 or all 253?"))
			m, held := inFlight(t, m, "neither, wait")
			m = fireAnswer(t, typeText(t, m, c.since), held)
			if !strings.Contains(m.ui.flash, "answer not sent") {
				t.Fatalf("flash %q", m.ui.flash)
			}
			if c.since == "" {
				if v := m.ui.compose.area.value(); v != "neither, wait" {
					t.Fatalf("the input after the refusal: %q", v)
				}
				if pane := strings.Join(paneText(m), "\n"); !strings.Contains(pane, "1. Sample of 60") {
					t.Fatalf("the options folded on a refusal:\n%s", pane)
				}
				return
			}
			kept := draftKept(&m, "neither, wait")
			if v := m.ui.compose.area.value(); v != "x" || !kept {
				t.Fatalf("input %q, answer kept as a draft %v", v, kept)
			}
		})
	}
}
