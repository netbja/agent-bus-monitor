package main

import (
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/netbja/agent-bus-monitor/bus"
	"github.com/netbja/agent-bus-monitor/history"
)

// chatScrollThread opens coder's chat on 40 messages of several rows each.
func chatScrollThread(t *testing.T) Model {
	t.Helper()
	return chatScrollThreadAt(t, time.Now())
}

// chatScrollThreadAt is that chat with its messages dated from now: two built
// from one now show the same times.
func chatScrollThreadAt(t *testing.T, now time.Time) Model {
	t.Helper()
	dir := t.TempDir()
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

// T§10, decided A by master (1797496759490-0): End does both. Scrolled up
// with messages come since, End brings the thread to its newest message and
// clears "↓ N new", and the cursor goes to the line's end as it always did.
// Shift+End only extends the selection: the thread stays where it is.
func TestChatEndReturnsToTheLatestMessage(t *testing.T) {
	m := chatScrollThread(t)
	m = keys(t, m, 'a', 'b', 'c', kHome)
	m = keys(t, m, kPgUp, kPgUp)
	m = step(t, m, tailMsg{events: []bus.Event{{ID: histID(time.Now()), Kind: "cmd", Type: bus.CmdReply, From: "coder", Target: "charlie", Message: "live one"}}})
	ch := m.ui.compose.chat
	if ch.back == 0 || ch.fresh != 1 {
		t.Fatalf("setup: back %d fresh %d, want scrolled up with 1 new", ch.back, ch.fresh)
	}

	m = keys(t, m, kShiftEnd)
	if ch := m.ui.compose.chat; ch.back == 0 || ch.fresh != 1 {
		t.Fatalf("shift+end moved the thread: back %d fresh %d", ch.back, ch.fresh)
	}
	if a := m.ui.compose.area; !a.mark || a.cur != 3 || a.anchor != 0 {
		t.Fatalf("shift+end: cur %d anchor %d mark %v, want the selection 0..3", a.cur, a.anchor, a.mark)
	}

	m = keys(t, m, kHome)
	if ch := m.ui.compose.chat; ch.back == 0 || ch.fresh != 1 {
		t.Fatalf("home moved the thread: back %d fresh %d", ch.back, ch.fresh)
	}
	m = keys(t, m, kEnd)
	ch = m.ui.compose.chat
	pane := strings.Join(paneText(m), "\n")
	if ch.back != 0 || ch.fresh != 0 || !strings.Contains(threadRows(m), "live one") || strings.Contains(pane, GlyphDownArrow+" 1 new") {
		t.Fatalf("end: back %d fresh %d, not at the newest message:\n%s", ch.back, ch.fresh, pane)
	}
	if a := m.ui.compose.area; a.cur != 3 || a.mark || a.value() != "abc" {
		t.Fatalf("end: cur %d mark %v text %q, want the cursor at the line's end, the text kept", a.cur, a.mark, a.value())
	}
}

// End is a field edit (no refresh, the base kept): scrolled up, its frame is
// cell for cell the full path's, and so is Shift+End's.
func TestChatEndFrameEqualsTheFullPath(t *testing.T) {
	pinLocal(t)
	now := time.Now()
	fast, full := chatScrollThreadAt(t, now), chatScrollThreadAt(t, now)
	full.cfg.fullPath = true
	for _, k := range []any{'a', 'b', kHome, kPgUp, kPgUp, kShiftEnd, kHome, kPgUp, kEnd} {
		fast, full = keys(t, fast, k), keys(t, full, k)
		if f, g := fast.View().Content, full.View().Content; f != g {
			t.Fatalf("after %v the fast frame differs from the full path's\nfast:\n%s\nfull:\n%s", k, screen(fast), screen(full))
		}
	}
	if fast.ui.compose.chat.back != 0 {
		t.Fatal("end did not reach the bottom")
	}
}

// T§10 at every page (C1 merge): whichever row of its message the last row
// shown is, a round trip through the widest size (where messages wrap to
// fewer rows) gives back the rows it showed. Before the fix, the offset
// clipped at 220 columns stayed clipped back at 120 (reviewer finding on
// the C1 + S2 merge: the thread one row shorter landed on such a row).
func TestChatResizeRoundTripAtEveryPage(t *testing.T) {
	for pages := 1; pages <= 4; pages++ {
		m := chatScrollThread(t)
		for range pages {
			m = keys(t, m, kPgUp)
		}
		before := threadRows(m)
		for _, s := range [][2]int{{220, 60}, {120, 35}} {
			m = step(t, m, tea.WindowSizeMsg{Width: s[0], Height: s[1]})
		}
		if got := threadRows(m); got != before {
			t.Errorf("%d pages up: back at 120x35 the rows moved\nbefore:\n%s\nafter:\n%s", pages, before, got)
		}
		if pages == 1 {
			continue
		}
		m = keys(t, m, kPgDn) // the person moves: the row kept is the new one, not the one before
		before = threadRows(m)
		for _, s := range [][2]int{{220, 60}, {120, 35}} {
			m = step(t, m, tea.WindowSizeMsg{Width: s[0], Height: s[1]})
		}
		if got := threadRows(m); got != before {
			t.Errorf("%d pages up then one down: back at 120x35 the rows moved\nbefore:\n%s\nafter:\n%s", pages, before, got)
		}
	}
}
