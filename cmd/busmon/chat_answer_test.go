package main

import (
	"slices"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/netbja/agent-bus-monitor/bus"
)

// board-plan K5b (busmon-future §8.4), chat-v3-plan C4: Ctrl+R gives the
// newest pending question's card the keyboard (Decision); the composer's
// text is always a message. Decision's own tests are in
// chat_decision_test.go (the digit, Enter, o, Esc, typed-proof asks, a
// question answered elsewhere, a refused answer).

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
			case deferTickMsg, runTickMsg, sendResultMsg, answerMsg, cleanupAskedMsg:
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

// Enter on an empty input acts on nothing; Ctrl+R gives the newest
// question's card the keyboard (chat-v3-plan §1.3, C3, C4).
func TestChatCtrlRDecidesTheNewestQuestion(t *testing.T) {
	now := time.Now()
	older := chatAsk("a1", "coder", now.Add(-10*time.Minute), "the older one?")
	newer := chatAsk("a2", "coder", now.Add(-2*time.Minute), "the newer one?")
	newer.Questions[0].Options[1].Description = "every row"
	fw := &fakeWriter{}
	m := answerChat(t, fw, "coder", older, newer)
	m = enter(t, m, "")
	if m.ui.compose.focus != chatCompose || !strings.Contains(m.ui.flash, "Ctrl+R") {
		t.Fatalf("enter on an empty input acted (flash %q, state %v)", m.ui.flash, m.ui.compose.focus)
	}
	m = keys(t, m, kCtrlR)
	if c := m.ui.compose; c.focus != chatDecision || c.chat.decide != "a2\x00qa" {
		t.Fatalf("Ctrl+R: state %v on %q, want Decision on the newer question", c.focus, c.chat.decide)
	}
	pane := strings.Join(paneText(m), "\n")
	q := strings.Index(pane, "the newer one?")
	o1 := strings.Index(pane, GlyphPrompt+" 1. Sample of 60")
	o2 := strings.Index(pane[max(0, o1):], "2. All 253")
	if q < 0 || o1 < q || o2 < 0 || !strings.Contains(pane, "every row") {
		t.Fatalf("the newer question's card, its selection on the recommended option:\n%s", pane)
	}
	if len(sentOf(fw)) != 0 {
		t.Fatalf("sent %q", sentOf(fw))
	}
}

// A text is a message, its question's card drawn beside it (acceptance 11).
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

// The panel is the newest pending question's and says what Ctrl+R does to it,
// once; the hint gives way to Decision's once the panel has the keyboard.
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
		{"options", chatAsk("a2", "coder", now.Add(-2*time.Minute), "the newer one?"), GlyphDownArrow + "/Ctrl+R choose"},
		{"typed proof", install, "Ctrl+R its ask page"},
	} {
		t.Run(c.name, func(t *testing.T) {
			m := answerChat(t, &fakeWriter{}, "coder", older, c.ask)
			pane := strings.Join(paneText(m), "\n")
			if strings.Count(pane, c.hint) != 1 || strings.Index(pane, c.hint) < strings.LastIndex(pane, c.ask.Questions[0].Question) {
				t.Fatalf("want %q once, under the newest question:\n%s", c.hint, pane)
			}
		})
	}
	m := keys(t, answerChat(t, &fakeWriter{}, "coder", chatAsk("a2", "coder", now.Add(-2*time.Minute), "the newer one?")), kCtrlR)
	if pane := strings.Join(paneText(m), "\n"); strings.Contains(pane, "Ctrl+R choose") || !strings.Contains(pane, "Enter/click answer") {
		t.Fatalf("Decision holds the card: its hint, not Ctrl+R's:\n%s", pane)
	}
}
