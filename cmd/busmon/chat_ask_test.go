package main

import (
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/netbja/agent-bus-monitor/bus"
	"github.com/netbja/agent-bus-monitor/history"
)

// board-plan K5 (busmon-future §8.4): a pending question from the chat's
// agent is drawn in the thread at its time, with a ⚠ pending question mark.

// chatAsk is an open ask from from, created at, with one question per text.
func chatAsk(id, from string, at time.Time, questions ...string) bus.Ask {
	a := bus.Ask{ID: id, From: from, Title: "t", State: "open", CreatedAt: at.UnixMilli()}
	for i, q := range questions {
		a.Questions = append(a.Questions, bus.AskQuestionState{AskQuestion: bus.AskQuestion{ID: "q" + string(rune('a'+i)), Header: "H",
			Question: q, Options: []bus.AskOption{{Label: "Sample of 60", Recommended: true}, {Label: "All 253"}}}})
	}
	return a
}

// withAsks polls the fixture with asks as the snapshot's.
func withAsks(t *testing.T, m Model, asks ...bus.Ask) Model {
	t.Helper()
	s := shellFixture(shellNow)
	s.asks = asks
	return step(t, m, pollMsg{snap: s, at: shellNow})
}

func TestChatShowsAPendingQuestionAtItsTime(t *testing.T) {
	dir := t.TempDir()
	now := time.Now()
	writeArchive(t, dir,
		history.Entry{Stream: "cmd", ID: histID(now.Add(-20 * time.Minute)), F: map[string]string{"from": "coder", "target": "charlie", "type": "reply", "command": "earlier line"}},
		history.Entry{Stream: "cmd", ID: histID(now.Add(-5 * time.Minute)), F: map[string]string{"from": "coder", "target": "charlie", "type": "reply", "command": "later line"}},
	)
	answered := chatAsk("a2", "coder", now.Add(-15*time.Minute), "an answered one?")
	answered.Questions[0].Answer = &bus.AskAnswer{Choice: "All 253", By: "charlie"}
	closed := chatAsk("a3", "coder", now.Add(-14*time.Minute), "a closed one?")
	closed.State = "closed"
	m := openChat(t, chatShell(t, 140, 45, &fakeWriter{}, dir), "coder")
	m = withAsks(t, m,
		chatAsk("a1", "coder", now.Add(-10*time.Minute), "Sample of 60 or all 253?"),
		answered, closed,
		chatAsk("a4", "master", now.Add(-9*time.Minute), "master's own?"))
	pane := strings.Join(paneText(m), "\n")
	order := []string{"earlier line", GlyphGate + " Sample of 60 or all 253?", "later line", GlyphGate + " DECISION · coder", "1. Sample of 60"} // its line in the thread, its options in the panel
	last := -1
	for _, s := range order {
		i := strings.Index(pane, s)
		if i < 0 || i < last {
			t.Fatalf("%q missing or out of order:\n%s", s, pane)
		}
		last = i
	}
	for _, s := range []string{"an answered one?", "a closed one?", "master's own?"} {
		if strings.Contains(pane, s) {
			t.Errorf("%q is no pending question from coder:\n%s", s, pane)
		}
	}
	// Its line is unverified (the ? mark, C2), like the agent's messages.
	lines := paneText(m)
	for _, l := range lines {
		if strings.Contains(l, GlyphGate+" Sample of 60 or all 253?") && !markedHead(strings.TrimRight(strings.TrimRight(l, " │"), " "+glyphVertical)) {
			t.Fatalf("the question's line is not marked: %q", l)
		}
	}
	// Answered on the next poll: its panel goes.
	done := chatAsk("a1", "coder", now.Add(-10*time.Minute), "Sample of 60 or all 253?")
	done.Questions[0].Answer = &bus.AskAnswer{Choice: "All 253", By: "charlie"}
	m = withAsks(t, m, done)
	if pane := strings.Join(paneText(m), "\n"); strings.Contains(pane, "DECISION") {
		t.Fatalf("an answered question stayed:\n%s", pane)
	}
}

// Of an ask with several questions, the first unanswered one is the
// pending question; the question's text is agent-written and drawn inert.
func TestChatPendingQuestionFirstOpenAndInert(t *testing.T) {
	now := time.Now()
	a := chatAsk("a1", "coder", now.Add(-time.Minute), "first?", "second \x1b]52;c;ZXZpbA==\x07now\x1b[2J?", "third?")
	a.Questions[0].Answer = &bus.AskAnswer{Choice: "Sample of 60", By: "charlie"}
	m := withAsks(t, openChat(t, chatShell(t, 140, 45, &fakeWriter{}, t.TempDir()), "coder"), a)
	pane := strings.Join(paneText(m), "\n")
	panel := pane[max(0, strings.Index(pane, "DECISION")):]
	if !strings.Contains(panel, "2/3") || !strings.Contains(panel, "second") || strings.Contains(panel, "first?") || strings.Contains(panel, "third?") {
		t.Fatalf("the pending question:\n%s", pane)
	}
	m = withAsks(t, m, chatAsk("a1", "coder", now.Add(-time.Minute), "line1\nline2?")) // foureyes r1 nit: Preview, not the grid alone
	if pane := strings.Join(paneText(m), "\n"); !strings.Contains(pane, "line1 line2?") {
		t.Fatalf("a newline in the question:\n%s", pane)
	}
	if v := m.View().Content; strings.Contains(v, "\x1b]52") || strings.Contains(v, "\x1b[2J") || strings.Contains(v, "\x07") {
		t.Fatalf("the question's escape reached the terminal: %q", v)
	}
}

// threadRows are the thread's rows as drawn: what the person sees of it.
func threadRows(m Model) string {
	_, tr, _, _ := m.chatZones(m.ui.compose)
	rows := strings.Split(screen(m), "\n")
	var out []string
	for y := tr.Y; y < tr.Y+tr.H; y++ {
		rs := []rune(rows[y])
		out = append(out, strings.TrimRight(string(rs[tr.X:min(tr.X+tr.W, len(rs))]), " "))
	}
	return strings.Join(out, "\n")
}

// Scrolled up, the rows the person sees stay put whatever a poll inserts or
// removes: a question older than them, a newer one, an answered one leaving
// (reviewer-codex r1).
func TestChatScrolledUpKeepsItsRowsWhenQuestionsComeAndGo(t *testing.T) {
	dir := t.TempDir()
	now := time.Now()
	var es []history.Entry
	for i := range 40 {
		es = append(es, history.Entry{Stream: "cmd", ID: histID(now.Add(time.Duration(i-60) * time.Minute)),
			F: map[string]string{"from": "coder", "target": "charlie", "type": "reply", "command": "message " + string(rune('A'+i%26)) + string(rune('a'+i/26)) + "\n\n- one\n- two"}}) // rows inside a message: the anchor's offset counts
	}
	writeArchive(t, dir, es...)
	m := openChat(t, chatShell(t, 120, 40, &fakeWriter{}, dir), "coder")
	old := chatAsk("a1", "coder", now.Add(-59*time.Minute-30*time.Second), "older than the view?")
	newer := chatAsk("a2", "coder", now, "newer than the view?")
	offsets := map[int]bool{}
	for pages := 1; pages <= 3; pages++ { // three views: the last row shown falls at different rows of its message
		m = keys(t, withAsks(t, m), kPgUp)
		seen := threadRows(m)
		if m.ui.compose.chat.back == 0 || strings.Contains(seen, "message Nb") {
			t.Fatalf("PgUp did not scroll:\n%s", seen)
		}
		ch := m.ui.compose.chat
		i := len(ch.keys) - 1 - ch.back
		offsets[i-slices.Index(ch.keys, ch.keys[i])] = true
		for _, c := range []struct {
			name string
			asks []bus.Ask
		}{
			{"an older question", []bus.Ask{old}},
			{"and a newer one", []bus.Ask{old, newer}},
			{"the older one answered", []bus.Ask{newer}},
			{"both gone", nil},
		} {
			m = withAsks(t, m, c.asks...)
			got := threadRows(m)
			if want := seen; len(c.asks) > 0 { // the panel takes rows from the bottom: what is left stays where it was
				if got == "" || strings.Count(got, "\n") >= strings.Count(want, "\n") || !strings.HasPrefix(want, got+"\n") {
					t.Fatalf("%d pages up, %s: the rows moved\nbefore:\n%s\nafter:\n%s", pages, c.name, want, got)
				}
			} else if got != want {
				t.Fatalf("%d pages up, %s: the rows moved\nbefore:\n%s\nafter:\n%s", pages, c.name, seen, got)
			}
		}
	}
	if len(offsets) < 2 {
		t.Fatalf("every view ended on the same row of a message %v: the offset is not tested", offsets)
	}
	m = withAsks(t, m, old)
	for prev := -1; m.ui.compose.chat.back != prev && !strings.Contains(threadRows(m), "older than the view?"); { // up to its time, however tall the thread is (C1's header rule took a row)
		prev = m.ui.compose.chat.back
		m = keys(t, m, kPgUp)
	}
	if !strings.Contains(threadRows(m), "older than the view?") {
		t.Fatalf("the older question is not in the thread:\n%s", threadRows(m))
	}
}
