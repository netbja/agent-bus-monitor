package main

import (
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
	order := []string{"earlier line", GlyphWarn + ` pending question: "Sample of 60 or all 253?"`, "later line"}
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
	// Its head is the agent's, unverified, like its messages.
	lines := paneText(m)
	for i, l := range lines {
		if strings.Contains(l, "pending question") && (i == 0 || !strings.Contains(lines[i-1], "coder (unverified)")) {
			t.Fatalf("the question's head: %q", lines[max(0, i-1)])
		}
	}
	// Answered on the next poll: it leaves the thread.
	done := chatAsk("a1", "coder", now.Add(-10*time.Minute), "Sample of 60 or all 253?")
	done.Questions[0].Answer = &bus.AskAnswer{Choice: "All 253", By: "charlie"}
	m = withAsks(t, m, done)
	if pane := strings.Join(paneText(m), "\n"); strings.Contains(pane, "pending question") {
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
	if !strings.Contains(pane, `pending question: "second`) || strings.Contains(pane, "first?") || strings.Contains(pane, "third?") {
		t.Fatalf("the pending question:\n%s", pane)
	}
	if v := m.View().Content; strings.Contains(v, "\x1b]52") || strings.Contains(v, "\x1b[2J") || strings.Contains(v, "\x07") {
		t.Fatalf("the question's escape reached the terminal: %q", v)
	}
}
