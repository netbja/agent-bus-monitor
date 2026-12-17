package main

import (
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/netbja/agent-bus-monitor/history"
)

// chatScrollThread opens coder's chat on 40 messages of several rows each.
func chatScrollThread(t *testing.T) Model {
	t.Helper()
	dir := t.TempDir()
	now := time.Now()
	var es []history.Entry
	for i := range 40 {
		es = append(es, history.Entry{Stream: "cmd", ID: histID(now.Add(time.Duration(i-60) * time.Minute)),
			F: map[string]string{"from": "coder", "target": "charlie", "type": "reply", "command": "message " + string(rune('A'+i%26)) + string(rune('a'+i/26)) + " a line long enough to wrap at the narrowest chat width of the four sizes, and then some more words to be sure\n\n- one\n- two"}})
	}
	writeArchive(t, dir, es...)
	return openChat(t, chatShell(t, 120, 35, &fakeWriter{}, dir), "coder")
}

// lastShown is the message the thread's last drawn row belongs to.
func lastShown(m Model) string {
	ch := m.ui.compose.chat
	return ch.keys[len(ch.keys)-1-ch.back]
}

// T§10: the reading position is kept across a resize, at each of T§13's
// sizes: scrolled up, the last row shown stays in the same message; at the
// bottom, the thread stays at its bottom. Back to the first size, the rows
// are those it showed.
func TestChatResizeKeepsTheReadingPosition(t *testing.T) {
	sizes := [][2]int{{120, 35}, {160, 45}, {190, 50}, {220, 60}, {120, 35}}

	m := chatScrollThread(t)
	for _, s := range sizes {
		m = step(t, m, tea.WindowSizeMsg{Width: s[0], Height: s[1]})
		if ch := m.ui.compose.chat; ch.back != 0 || !strings.Contains(threadRows(m), "message Nb") {
			t.Fatalf("at the bottom, %dx%d left it (back %d):\n%s", s[0], s[1], ch.back, threadRows(m))
		}
	}

	m = keys(t, m, kPgUp, kPgUp)
	before, anchor := threadRows(m), lastShown(m)
	if m.ui.compose.chat.back == 0 || strings.Contains(before, "message Nb") {
		t.Fatalf("PgUp did not scroll:\n%s", before)
	}
	for _, s := range sizes[1:] {
		m = step(t, m, tea.WindowSizeMsg{Width: s[0], Height: s[1]})
		if got := lastShown(m); m.ui.compose.chat.back == 0 || got != anchor {
			t.Fatalf("%dx%d: the last row shown is in %q, want %q (back %d)", s[0], s[1], got, anchor, m.ui.compose.chat.back)
		}
	}
	if got := threadRows(m); got != before {
		t.Fatalf("back at 120x35, the rows moved\nbefore:\n%s\nafter:\n%s", before, got)
	}
}
