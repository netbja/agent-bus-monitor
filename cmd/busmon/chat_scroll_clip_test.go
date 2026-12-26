package main

import (
	"fmt"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/netbja/agent-bus-monitor/bus"
	"github.com/netbja/agent-bus-monitor/history"
)

// chatClipThread is foureyes' probe (chat-scroll-anchor-clip): coder's chat
// on 3 messages of 70 numbered lines, each line wrapped at 120x35 and whole
// at 220x60, so the newest message alone is many pages long at 120x35.
func chatClipThread(t *testing.T) Model {
	t.Helper()
	dir := t.TempDir()
	now := time.Now()
	var es []history.Entry
	for i := range 3 {
		var b strings.Builder
		for l := range 70 {
			fmt.Fprintf(&b, "m%d line %02d wraps in the narrow chat and fits whole in the wide one, sixty more\n\n", i, l)
		}
		es = append(es, history.Entry{Stream: "cmd", ID: histID(now.Add(time.Duration(i-10) * time.Minute)),
			F: map[string]string{"from": "coder", "target": "charlie", "type": "reply", "command": b.String()}})
	}
	writeArchive(t, dir, es...)
	m := openChat(t, chatShell(t, 120, 35, &fakeWriter{}, dir), "coder")
	ch := m.ui.compose.chat
	ch.whole = map[string]bool{}
	for _, k := range ch.keys { // each unfolded, as the person reads it
		ch.whole[k] = true
	}
	ch.dirty = true
	m.layoutCompose()
	return m
}

// clipped scrolls the probe up pages, widens to 220x60 and checks the clip
// the bug needs: the reading row inside the newest message, back now 0.
func clipped(t *testing.T, pages int) (m Model, before string) {
	t.Helper()
	m = chatClipThread(t)
	for range pages {
		m = keys(t, m, kPgUp)
	}
	if ch := m.ui.compose.chat; ch.back == 0 || lastShown(m) != ch.keys[len(ch.keys)-1] {
		t.Fatalf("setup: %d pages up, back %d, last row in %q: want inside the newest message", pages, ch.back, lastShown(m))
	}
	before = threadRows(m)
	m = step(t, m, tea.WindowSizeMsg{Width: 220, Height: 60})
	if ch := m.ui.compose.chat; ch.back != 0 {
		t.Fatalf("setup: %d pages up, 220x60 left back %d, want the clip to 0", pages, ch.back)
	}
	return m, before
}

// The rule: back 0 only because a wider message clipped the reading row keeps
// the anchor, and the narrower width brings the row back.
func TestChatClipToBottomKeepsTheReadingPosition(t *testing.T) {
	for pages := 1; pages <= 3; pages++ {
		m, before := clipped(t, pages)
		m = step(t, m, tea.WindowSizeMsg{Width: 120, Height: 35})
		if got := threadRows(m); got != before {
			t.Errorf("%d pages up: back at 120x35 (back %d) the rows moved\nbefore:\n%s\nafter:\n%s", pages, m.ui.compose.chat.back, before, got)
		}
	}
}

// The person going to the bottom drops the kept anchor: End, PgDn, a sent
// message; the narrower width then stays at the bottom.
func TestChatBottomByThePersonDropsTheClippedAnchor(t *testing.T) {
	for _, tc := range []struct {
		name string
		act  func(Model) Model
	}{
		{"end", func(m Model) Model { return keys(t, m, kEnd) }},
		{"pgdn", func(m Model) Model { return keys(t, m, kPgDn) }},
		{"send", func(m Model) Model { m.chatPending(m.ui.compose, "hello"); return m }},
	} {
		m, _ := clipped(t, 2)
		m = tc.act(m)
		m = step(t, m, tea.WindowSizeMsg{Width: 120, Height: 35})
		if ch := m.ui.compose.chat; ch.back != 0 || ch.anchor != "" {
			t.Errorf("%s at the clip: back %d anchor %q at 120x35, want the bottom", tc.name, ch.back, ch.anchor)
		}
	}
}

// A message arriving while the clip holds the anchor is a new one below the
// row the person reads: it is counted, and the row stays shown.
func TestChatMessageDuringTheClipIsCounted(t *testing.T) {
	m, _ := clipped(t, 2)
	anchor := m.ui.compose.chat.anchor
	m = step(t, m, tailMsg{events: []bus.Event{{ID: histID(time.Now()), Kind: "cmd", Type: bus.CmdReply, From: "coder", Target: "charlie", Message: "live one"}}})
	ch := m.ui.compose.chat
	if ch.fresh != 1 || ch.back == 0 || lastShown(m) != anchor {
		t.Fatalf("a message during the clip: fresh %d back %d last row in %q, want 1 new, the row %q kept", ch.fresh, ch.back, lastShown(m), anchor)
	}
}
