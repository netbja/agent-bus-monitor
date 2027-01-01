package main

import (
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/netbja/agent-bus-monitor/bus"
)

// When a report is read (busmon-chat-simple-design §3.4): its last row was on
// screen in the open chat for chatReadAfter, then a key or a click in the chat.

// readClock makes inputClock stand still; the func moves it.
func readClock(t *testing.T) func(time.Duration) {
	t.Helper()
	old, at := inputClock, time.Unix(1_700_000_000, 0)
	inputClock = func() time.Time { return at }
	t.Cleanup(func() { inputClock = old })
	return func(d time.Duration) { at = at.Add(d) }
}

// wantUnread reads the count, and the envelope on the next frame as it is drawn: a
// letter keeps what is under the input (frameGrid).
func wantUnread(t *testing.T, m Model, want int, why string) {
	t.Helper()
	if n := activityUnread(m.feed.feed); n != want {
		t.Fatalf("%s: %d unread, want %d\n%s", why, n, want, screen(m))
	}
	if drawn := strings.Contains(strings.Join(strings.Split(m.frameGrid().plain(), "\n")[:2], "\n"), GlyphUnread); drawn != (want > 0) {
		t.Fatalf("%s: the envelope is drawn %v with %d unread", why, drawn, want)
	}
}

// Each act in the chat reads it, with the keyboard in the chat or, for a click,
// on the page beside it; the screen says so at once.
func TestChatAnActReadsTheReportShownToItsEnd(t *testing.T) {
	for name, c := range map[string]struct {
		w     int
		agent string
		act   func(*testing.T, Model) Model
	}{
		"a letter":                 {150, "master", func(t *testing.T, m Model) Model { return keys(t, m, 'k') }},
		"an arrow":                 {150, "master", func(t *testing.T, m Model) Model { return keys(t, m, kUp) }},
		"a letter, beside":         {236, "master", func(t *testing.T, m Model) Model { return keys(t, m, 'k') }},
		"tab":                      {150, "master", func(t *testing.T, m Model) Model { return keys(t, m, kTab) }},
		"esc":                      {150, "master", func(t *testing.T, m Model) Model { return keys(t, m, kEsc) }},
		"a click":                  {150, "master", func(t *testing.T, m Model) Model { return clickText(t, m, "the-report") }},
		"a click, the page's keys": {236, "master", func(t *testing.T, m Model) Model { m.chatBlur(); return clickText(t, m, "the-report") }},
		"another agent's chat":     {150, "coder", func(t *testing.T, m Model) Model { return keys(t, m, 'k') }},
	} {
		t.Run(name, func(t *testing.T) {
			wait := readClock(t)
			m := openChat(t, envShell(t, c.w, 45, envReport(time.Minute, c.agent, "the-report")), c.agent)
			wait(time.Hour)
			m = step(t, m, pollMsg{snap: m.snap, at: shellNow})
			wantUnread(t, m, 1, "nobody acts")
			wantUnread(t, c.act(t, m), 0, name)
		})
	}
}

// What is no act in the chat reads nothing, however long the report was shown.
func TestChatNoActReadsNoReport(t *testing.T) {
	for name, act := range map[string]func(*testing.T, Model) Model{
		"a key of the page":   func(t *testing.T, m Model) Model { m.chatBlur(); return keys(t, m, '3') },
		"a click on the page": func(t *testing.T, m Model) Model { return step(t, m, clickMsg(5, 20)) },
		"the wheel": func(t *testing.T, m Model) Model {
			p := m.chatPane()
			return step(t, m, tea.MouseWheelMsg{X: p.X + 5, Y: p.Y + 5, Button: tea.MouseWheelUp})
		},
		"a right click": func(t *testing.T, m Model) Model {
			p := m.chatPane()
			return step(t, m, tea.MouseClickMsg{X: p.X + 5, Y: p.Y + 5, Button: tea.MouseRight})
		},
		"a key held since before": func(t *testing.T, m Model) Model {
			return step(t, m, tea.KeyPressMsg{Code: 'b', Text: "b", IsRepeat: true})
		},
		"the key that wakes the idle view": func(t *testing.T, m Model) Model {
			m.ui.idle = true
			return keys(t, m, 'k')
		},
	} {
		t.Run(name, func(t *testing.T) {
			wait := readClock(t)
			m := openChat(t, envShell(t, 236, 45, envReport(time.Minute, "master", "the-report")), "master")
			wait(time.Hour)
			if m = act(t, m); activityUnread(m.feed.feed) != 1 {
				t.Fatalf("read by %s", name)
			}
		})
	}
}

// The next letter of a text being typed is no sign that they looked.
func TestChatReportNotReadWithinTwoSeconds(t *testing.T) {
	wait := readClock(t)
	m := keys(t, openChat(t, envShell(t, 150, 45), "master"), 'a')
	wait(time.Hour)
	m = step(t, m, tailMsg{events: []bus.Event{envReport(time.Minute, "master", "the-report")}})
	m = keys(t, m, 'b')
	wait(chatReadAfter - time.Millisecond)
	m = keys(t, m, 'c')
	wantUnread(t, m, 1, "a letter just under 2 s")
	wait(time.Millisecond)
	wantUnread(t, keys(t, m, 'd'), 0, "a letter at 2 s")
}

// The 2 seconds are of its end on screen: they start again once it was hidden.
func TestChatReportHiddenStartsAgain(t *testing.T) {
	for name, c := range map[string]struct{ hide, show func(*testing.T, Model) Model }{
		"a question over it": {
			func(t *testing.T, m Model) Model {
				m.openConfirm(&confirmDialog{Title: "Sure?", Yes: "Yes", No: "No"})
				return step(t, m, pollMsg{snap: m.snap, at: shellNow})
			},
			func(t *testing.T, m Model) Model { return keys(t, m, kEsc) },
		},
		"the agents' list over it": {
			func(t *testing.T, m Model) Model {
				m.chatPickOpen(m.ui.compose, "")
				return step(t, m, pollMsg{snap: m.snap, at: shellNow})
			},
			func(t *testing.T, m Model) Model { return keys(t, m, kEsc) },
		},
		"the @ list over it": {
			func(t *testing.T, m Model) Model { m, _ = pressCmd(t, m, '@'); return m },
			func(t *testing.T, m Model) Model { return keys(t, m, kEsc) },
		},
		"the idle view": {
			func(t *testing.T, m Model) Model { m.ui.idle = true; return step(t, m, tickMsg(shellNow)) },
			func(t *testing.T, m Model) Model { return keys(t, m, 'k') },
		},
		"the chat closed": {
			func(t *testing.T, m Model) Model { m.closeChat(); return step(t, m, tickMsg(shellNow)) },
			func(t *testing.T, m Model) Model { return openChat(t, m, "master") },
		},
	} {
		t.Run(name, func(t *testing.T) {
			wait := readClock(t)
			m := openChat(t, envShell(t, 150, 28, envReport(time.Minute, "master", "the-report")), "master")
			wait(time.Second)
			m = c.hide(t, m)
			if name == "the @ list over it" && strings.Contains(screen(m), "hidden-the-report") {
				t.Fatalf("setup: the list does not cover the report's end:\n%s", screen(m))
			}
			wait(time.Hour)
			m = c.show(t, m)
			if m.chatOf() == nil || m.ui.compose.focus != chatCompose {
				t.Fatalf("setup: the chat is not back:\n%s", screen(m))
			}
			m = keys(t, m, 'k')
			wantUnread(t, m, 1, "a letter as it comes back")
			wait(chatReadAfter)
			wantUnread(t, keys(t, m, 'k'), 0, "a letter 2 s after")
		})
	}
}

// One with needs is a card: no act on a chat that shows it reads it.
func TestChatReportWithNeedsIsNotReadByBeingShown(t *testing.T) {
	for _, needs := range []string{bus.NeedsRead, bus.NeedsAnswer} {
		wait := readClock(t)
		rep := envReport(time.Minute, "master", "the-report")
		rep.Needs = needs
		m := openChat(t, envShell(t, 150, 45, rep, envReport(2*time.Minute, "master", "the-plain-one")), "master")
		wait(time.Hour)
		m = keys(t, m, 'k')
		wantUnread(t, m, 1, needs+": a letter after both")
		wait(time.Hour)
		m = keys(t, m, 'k', kUp)
		if wantUnread(t, m, 1, needs+": two more"); m.feed.unread.read[rep.ID] {
			t.Fatalf("%s: read", needs)
		}
	}
}

// Its end is what counts: folded, or under the pane's bottom, it is not shown.
func TestChatReportReadOnlyAtItsEnd(t *testing.T) {
	wait := readClock(t)
	long := envReport(time.Minute, "master", "the-report")
	long.Full += "\n\n" + manyLines(30)
	m := openChat(t, envShell(t, 150, 45, long), "master")
	wait(time.Hour)
	m = keys(t, m, 'k')
	wantUnread(t, m, 1, "folded")

	c := m.ui.compose
	c.chat.whole, c.chat.dirty = map[string]bool{reportRowKey(c.chat, long.ID): true}, true // unfolded, as after m took its mark back in Activity
	m.chatLayout(c)
	m.chatScrollBy(c, -5)
	m = step(t, m, pollMsg{snap: m.snap, at: shellNow})
	wait(time.Hour)
	m = keys(t, m, 'k')
	wantUnread(t, m, 1, "its end under the bottom")
	m.chatScrollBy(m.ui.compose, 5)
	m = keys(t, m, 'k')
	wantUnread(t, m, 1, "its end just shown")
	wait(chatReadAfter)
	wantUnread(t, keys(t, m, 'k'), 0, "its end shown for 2 s")
}
