package main

import (
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
)

var kCtrlV = tea.Key{Code: 'v', Mod: tea.ModCtrl}

// lands gives the chat msgs, what each starts run (a paste's quiet tick).
func lands(t *testing.T, m Model, msgs ...tea.Msg) Model {
	t.Helper()
	for _, msg := range msgs {
		next, cmd := m.Update(msg)
		m = fireAnswer(t, next.(Model), []tea.Cmd{cmd})
	}
	return m
}

// pastes are the ways a paste reaches the chat: the terminal's own, Ctrl+V's (the
// clipboard's text or its image's path), and one asked from the input that lands once
// something else has the keyboard. want is what it puts in the input.
var pastes = map[string]struct {
	do   func(*testing.T, Model) Model
	want string
}{
	"the terminal's": {func(t *testing.T, m Model) Model {
		return lands(t, m, tea.PasteStartMsg{}, tea.PasteMsg{Content: "hello"}, tea.PasteEndMsg{})
	}, "hello"},
	"ctrl+v, a text": {func(t *testing.T, m Model) Model {
		m, cmd := pressCmd(t, m, kCtrlV)
		if cmd == nil || m.ui.compose.focus != chatCompose { // at once: Enter may come before the clipboard is read
			t.Errorf("ctrl+v: reads the clipboard %v, keyboard %v", cmd != nil, m.ui.compose.focus)
		}
		return lands(t, m, pastedImageMsg{text: "hello"})
	}, "hello"},
	"a text that lands late": {func(t *testing.T, m Model) Model { return lands(t, m, pastedImageMsg{text: "hello"}) }, "hello"},
	"an image that lands late": {func(t *testing.T, m Model) Model {
		return lands(t, m, pastedImageMsg{path: "/tmp/a.png", hash: "h"})
	}, "/tmp/a.png"},
}

// A paste while the card has the keyboard gives it to the input, the draft kept: Enter
// then sends the text, never the yes to the merge nor the option selected.
func TestChatPasteLeavesTheCard(t *testing.T) {
	for name, p := range pastes {
		t.Run("a merge, "+name, func(t *testing.T) {
			m, f, _ := mergeCard(t, nil)
			m.snap.agents["master"] = &agentState{state: "idle", stateAt: shellNow, lastSeen: shellNow, registered: true} // a message can reach it
			m = tap(t, typeText(t, m, "not yet "), kCtrlR)
			if m.ui.compose.focus != chatDecision {
				t.Fatalf("fixture: the card has not the keyboard:\n%s", screen(m))
			}
			m.View()
			passes(t, time.Second)
			m = p.do(t, m)
			if c := m.ui.compose; c.focus != chatCompose || c.area.value() != "not yet "+p.want || chatCardText(m) == nil {
				t.Errorf("after the paste: keyboard %v, input %q\n%s", c.focus, c.area.value(), screen(m))
			}
			m.View()
			passes(t, time.Second)
			m = enter(t, m, "")
			if got := sentOf(f.fakeWriter); len(f.calls) != 0 || len(got) != 1 || !strings.HasPrefix(got[0], "reply master not yet "+p.want+" ") || m.ui.compose.area.value() != "" {
				t.Fatalf("Enter: merge calls %v, sent %q, input %q, flash %q", f.calls, got, m.ui.compose.area.value(), m.ui.flash)
			}
		})
		t.Run("a question, "+name, func(t *testing.T) {
			fw := &fakeWriter{}
			m := tap(t, decisionChat(t, fw, ""), kCtrlR)
			m.View()
			passes(t, time.Second)
			m = p.do(t, m)
			m.View()
			passes(t, time.Second)
			m = enter(t, m, "")
			if got := sentOf(fw); len(got) != 1 || got[0] != "cmd coder "+p.want {
				t.Fatalf("sent %q, want the message alone; flash %q", got, m.ui.flash)
			}
		})
	}
}

// The same with a message selected: the paste goes to the input with the keyboard, and
// what is typed next is text.
func TestChatPasteLeavesTheMessages(t *testing.T) {
	for name, p := range pastes {
		t.Run(name, func(t *testing.T) {
			m := tap(t, focusChatShell(t, 150), kTab)
			if m.ui.compose.focus != chatHistory {
				t.Fatal("fixture: no message selected")
			}
			m = tap(t, p.do(t, m), 'y')
			if c := m.ui.compose; c == nil || c.focus != chatCompose || c.chat.sel != "" || !strings.HasPrefix(c.area.value(), "my draft") || !strings.HasSuffix(c.area.value(), p.want+"y") {
				t.Fatalf("after the paste and y:\n%s", screen(m))
			}
		})
	}
}

// An empty paste (what a terminal sends for an image alone) gives the keyboard too, and
// Esc joined to Ctrl+V is the Esc: nothing is read.
func TestChatPasteEdges(t *testing.T) {
	m := tap(t, decisionChat(t, &fakeWriter{}, "draft"), kCtrlR)
	if got := step(t, m, tea.PasteMsg{}); got.ui.compose.focus != chatCompose || got.ui.compose.area.value() != "draft" {
		t.Errorf("an empty paste: keyboard %v, input %q", got.ui.compose.focus, got.ui.compose.area.value())
	}
	m = tap(t, decisionChat(t, &fakeWriter{}, "draft"), kCtrlR)
	got, cmd := pressCmd(t, m, tea.Key{Code: 'v', Mod: tea.ModCtrl | tea.ModAlt})
	if cmd != nil || got.ui.compose == nil || got.ui.compose.focus != chatCompose || got.ui.compose.area.value() != "draft" {
		t.Errorf("esc joined to ctrl+v: reads the clipboard %v\n%s", cmd != nil, screen(got))
	}
}
