package main

import (
	"slices"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/netbja/agent-bus-monitor/bus"
)

// The composer's text is always a message, whatever waits on the card over it. The
// card's keys are in chat_decision_test.go.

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
			case deferTickMsg, runTickMsg, cardTick, mergeYTick, cardLinkMsg, sendResultMsg, answerMsg, mergeYesMsg, cleanupAskedMsg:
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
