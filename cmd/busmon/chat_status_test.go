package main

import (
	"fmt"
	"strings"
	"testing"
	"time"
)

// animChatShell is the chat's fixture shell with animations on, as busmon's
// default is (the LED does not ask it: chat_led_test.go).
func animChatShell(t *testing.T) Model {
	t.Helper()
	m := chatShell(t, 120, 40, &fakeWriter{}, t.TempDir())
	m.cfg.settings.Animations = true
	return m
}

// withAgent is the shell after a poll where agent's record is set by edit.
func withAgent(t *testing.T, m Model, agent string, edit func(a *agentState)) Model {
	t.Helper()
	snap := shellFixture(shellNow)
	for _, a := range snap.agents {
		a.judgedAt = shellNow
	}
	edit(snap.agents[agent])
	return step(t, m, pollMsg{snap: snap, at: shellNow})
}

// chatStatusText is the rule above the chat's input, as drawn.
func chatStatusText(t *testing.T, m Model) string {
	t.Helper()
	for _, l := range paneText(m) {
		if strings.Contains(l, " "+m.ui.compose.chat.agent+" "+GlyphNone+" ") {
			return l
		}
	}
	t.Fatalf("no status line in the chat:\n%s", strings.Join(paneText(m), "\n"))
	return ""
}

// T§7, plan §6: the status line says the agent's state, from the states the
// model has, each with its mark; offline with no registration or a stale
// observation.
func TestChatStatusLineSaysTheAgentsState(t *testing.T) {
	for _, c := range []struct {
		name string
		edit func(a *agentState)
		want string
	}{
		{"working, since its declaration", func(a *agentState) { a.state, a.stateAt = "working", shellNow.Add(-12*time.Second) }, GlyphWorking + " coder " + GlyphNone + " working " + GlyphNone + " 12s"}, // the agents' LED, one space (chat-led-spinner-2)
		{"a decision the person owes", func(a *agentState) { a.state, a.openAsk = "waiting", 1 }, GlyphGate + " coder " + GlyphNone + " needs your decision"},
		{"a declared wait, no question asked: its words", func(a *agentState) { a.state, a.message = "waiting", "for PR 12 to merge" }, GlyphIdle + " coder " + GlyphNone + " waiting: for PR 12 to merge"},
		{"a declared wait with no words", func(a *agentState) { a.state, a.message = "waiting", "" }, GlyphIdle + " coder " + GlyphNone + " waiting"},
		{"a wait the person answered", func(a *agentState) {
			a.state, a.stateAt, a.answeredAt = "waiting", shellNow.Add(-time.Hour), shellNow.Add(-time.Minute)
		}, GlyphDone + " coder " + GlyphNone + " answered"},
		{"blocked", func(a *agentState) { a.state = "blocked" }, GlyphChallenge + " coder " + GlyphNone + " blocked"},
		{"idle", func(a *agentState) { a.state = "idle" }, GlyphIdle + " coder " + GlyphNone + " idle"},
		{"done", func(a *agentState) { a.state = "done" }, GlyphDone + " coder " + GlyphNone + " done"},
		{"not registered", func(a *agentState) { a.registered = false }, GlyphIdle + " coder " + GlyphNone + " offline"},
		{"a stale observation", func(a *agentState) { a.obsAt = shellNow.Add(-time.Hour) }, GlyphIdle + " coder " + GlyphNone + " offline"},
		{"a fresh observation", func(a *agentState) { a.obsAt = shellNow.Add(-5 * time.Second) }, " coder " + GlyphNone + " working " + GlyphNone + " 2m"},
	} {
		t.Run(c.name, func(t *testing.T) {
			m := openChat(t, animChatShell(t), "coder")
			m = withAgent(t, m, "coder", c.edit)
			if got := chatStatusText(t, m); !strings.Contains(got, c.want) {
				t.Errorf("status line %q, want %q", got, c.want)
			}
		})
	}
}

// T§13's sizes: the chat on a working agent, its status line above the
// input.
func TestChatStatusGoldens(t *testing.T) {
	for _, size := range [][2]int{{120, 35}, {160, 45}, {190, 50}, {220, 60}} {
		t.Run(fmt.Sprintf("%dx%d", size[0], size[1]), func(t *testing.T) {
			withPalette(t, "dark", false, 1<<24)
			m := chatShell(t, size[0], size[1], &fakeWriter{}, t.TempDir())
			m.cfg.settings.Animations = true
			m = openChat(t, m, "coder")
			m.paint = newPainter(th)
			base := fmt.Sprintf("chat-status-%dx%d-dark", size[0], size[1])
			checkGolden(t, base+".txt", m.grid().plain()+"\n")
			checkGolden(t, base+".ansi", m.View().Content+"\n")
		})
	}
}
