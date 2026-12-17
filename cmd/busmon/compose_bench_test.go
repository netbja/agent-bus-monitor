package main

import (
	"fmt"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/netbja/agent-bus-monitor/bus"
)

// liveShell is the fixture grown to the live sizes compose-input-latency §1.2
// measured: 500 Activity lines (feedCap) and 760 requests, at 220x60, the
// message window open.
func liveShell(b *testing.B) Model {
	m := fixtureShell(b, 220, 60)
	var evs []bus.Event
	for i := range 500 {
		at := shellNow.Add(-time.Duration(500-i) * time.Minute)
		evs = append(evs, bus.Event{ID: fmt.Sprintf("%d-0", at.UnixMilli()), Kind: "cmd", Type: "report", From: "coder", Target: "master",
			Message: fmt.Sprintf("step %d done: a report line of a typical length, with some words", i)})
	}
	m = step(b, m, tailMsg{events: evs})
	snap := shellFixture(shellNow)
	for i := range 760 {
		snap.board[fmt.Sprintf("task-%03d", i)] = bus.BoardEntry{Owner: "coder", State: []string{"done", "accepted", "review", "requested"}[i%4],
			Updated: shellNow.Add(-time.Duration(i) * time.Minute).Unix()}
	}
	snap.requests = boardRequests(snap.board)
	m = step(b, m, pollMsg{snap: snap, at: shellNow})
	m.openMessageCompose("", "coder")
	return m
}

// One key press in the message window, end to end (Update and View), at the
// live sizes: the figure a PR quotes before and after (§7), never an
// assertion. full is the path every key took before step 1.
func BenchmarkComposeKeyLive(b *testing.B) {
	for _, c := range []struct {
		name string
		full bool
	}{{"full", true}, {"fast", false}} {
		b.Run(c.name, func(b *testing.B) {
			m := liveShell(b)
			m.cfg.fullPath = c.full
			_ = m.View()
			typed := tea.KeyPressMsg(tea.Key{Code: 'a', Text: "a"})
			back := tea.KeyPressMsg(tea.Key{Code: tea.KeyBackspace})
			b.ReportAllocs()
			b.ResetTimer()
			for i := range b.N {
				msg := typed
				if i%2 == 1 {
					msg = back
				}
				next, _ := m.Update(msg)
				m = next.(Model)
				_ = m.View()
			}
		})
	}
}

// One fade frame (fadeMsg, then View) at the live sizes, the window closed:
// the frame the team's animations send ten times a second (§2.4), the
// figure step 2 quotes before and after (§7), never an assertion. full is
// the path every fade frame took before step 2 (a refresh each).
func BenchmarkFadeFrameLive(b *testing.B) {
	for _, c := range []struct {
		name string
		full bool
	}{{"full", true}, {"fast", false}} {
		b.Run(c.name, func(b *testing.B) {
			m := liveShell(b)
			m.ui.compose = nil
			m.cfg.fullPath = c.full
			m = step(b, m, tea.WindowSizeMsg{Width: 220, Height: 60}) // the shell drawn without the window
			_ = m.View()
			at := m.now
			b.ReportAllocs()
			b.ResetTimer()
			for range b.N {
				at = at.Add(fadeFrame)
				next, _ := m.Update(fadeMsg(at))
				m = next.(Model)
				_ = m.View()
			}
		})
	}
}

// One spinner frame (chatSpinMsg, then View) at the live sizes, the chat open
// on a working agent: the frame T§7 sends every 120 ms while the person may
// type. It redraws the top over the kept base, as a key's field edit does
// (chat-ui-v2-plan §9 Q1): the figure S1 quotes beside BenchmarkComposeKeyLive's
// fast path, never an assertion.
func BenchmarkChatSpinFrameLive(b *testing.B) {
	m := liveShell(b)
	m.cfg.settings.Animations = true
	m = step(b, m, tea.WindowSizeMsg{Width: 220, Height: 60}) // an update: the chat follows its recipient, the chain is armed
	if c := m.ui.compose; c == nil || c.chat == nil || c.chat.agent != "coder" {
		b.Fatalf("not a chat with coder: %+v", c)
	}
	if !m.spin.armed {
		b.Fatalf("no spinner frame armed")
	}
	_ = m.View()
	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		next, _ := m.Update(chatSpinMsg{gen: m.spin.gen})
		m = next.(Model)
		_ = m.View()
	}
	b.StopTimer()
	if m.spin.frames != b.N {
		b.Fatalf("%d frames taken of %d", m.spin.frames, b.N)
	}
}
