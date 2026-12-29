package main

import (
	"strings"
	"testing"
	"time"

	"github.com/netbja/agent-bus-monitor/bus"
)

// The person's review of dev, item A (2026-12-22-dev-review-design.md §A.1):
// what tests/acceptance/busmon's drA tests cannot reach on a whole screen.

// Rule 3: with no title, line 1 is the task's id, whole, on the board or not;
// with no task an agent, or "PR n". Never the row's subject. (cardName: the title.)
func TestCardTitleIsAnIdOrAnAgent(t *testing.T) {
	m := Model{}
	m.cfg.self = "charlie"
	const prose = "a sentence nobody wants as a title"
	for _, c := range []struct {
		name string
		row  nowRow
		want string
	}{
		{"a board task", nowRow{Key: "task:fix-x", Owner: "coder"}, "fix-x"},
		{"a task named like a hash", nowRow{Key: "task:1a2b3c4d", Owner: "coder"}, "1a2b3c4d"},
		{"a plan task", nowRow{Key: "plan:k2", Owner: "coder"}, "k2"},
		{"an ask on a task the board lacks", nowRow{Key: "ask:1-0", Owner: "coder", Records: []nowRecord{{Kind: "ask", From: "coder", task: "gone"}}}, "gone"},
		{"an ask with no task", nowRow{Key: "ask:1-0", Owner: "coder", Records: []nowRecord{{Kind: "ask", From: "coder", To: "charlie"}}}, "coder"},
		{"a merge with no task", nowRow{Key: "merge:abc", Owner: "coder", Records: []nowRecord{{Kind: "merge", pr: 102}}}, "PR 102"},
		{"a merge with no PR", nowRow{Key: "merge:abc", Owner: "coder", Records: []nowRecord{{Kind: "merge"}}}, "coder"},
		{"a thread to the person", nowRow{Key: "thr:1-0", Owner: "charlie", Records: []nowRecord{{Kind: "thread", From: "ui-kimi", To: "charlie"}}}, "ui-kimi"},
		{"the delivery base", nowRow{Key: nowBaseKey}, "delivery base"},
		{"the broker's ACL", nowRow{Key: aclNowKey}, "broker ACL"},
		{"nothing known", nowRow{Key: "thr:1-0"}, "no task"},
	} {
		c.row.Subject = prose
		if got := m.cardTitle(c.row); got != c.want {
			t.Errorf("%s: %q, want %q", c.name, got, c.want)
		}
	}
}

// The number and the task reach the card from the merge queue and the asks.
func TestCardTitleFromTheSources(t *testing.T) {
	m, _ := selKeyShell(t, func(s *snapshot) {
		s.asks = append(s.asks, bus.Ask{ID: msID(shellNow.Add(-time.Minute)), From: "coder", Title: "which head?", Task: "off-the-board", State: "open", Questions: []bus.AskQuestionState{{}}})
		s.mergeQ.Items = append(s.mergeQ.Items, bus.MergeItem{Number: 102, Title: "a PR of nobody's task", Branch: "other/x", Head: strings.Repeat("d", 40), Mergeable: true})
	})
	col := "\n" + boardColText(m, boardMerge)
	if !strings.Contains(col, "\nPR 102\n") {
		t.Errorf("no card PR 102 in Merge:\n%s", col)
	}
	for c := range boardCols {
		if col := boardColText(m, boardCol(c)); strings.Contains(col, "which head?") || strings.Contains(col, "nobody's task") || strings.Contains(col, "off-the-board") {
			t.Errorf("a subject, or an ask whose task has no record, is on a card of %v:\n%s", boardCol(c), col)
		}
	}
}

// An agent's card has its name on line 1 and not again on line 2.
func TestAgentCardNamesItOnce(t *testing.T) {
	m := Model{}
	rows := m.cardOf(boardCard{Col: boardInProgress, Owner: "coder", Row: nowRow{Key: "ask:1-0", Owner: "coder", State: "ask", Phrase: "asks you"}}, 40)
	if a, b := plainOf(rows[0].line), plainOf(rows[1].line); !strings.HasPrefix(a, "coder") || strings.Contains(b, "coder") {
		t.Errorf("lines %q and %q, want coder on the first alone", a, b)
	}
}

// Rule 4: the detail that is the state again is not drawn beside it.
func TestCardTextSaysAStateOnce(t *testing.T) {
	for _, c := range []struct{ state, phrase, want string }{
		{"working", "working", "working"},
		{"working", "working: on the parser", "working " + GlyphNone + " working: on the parser"},
		{"review 1/2", "review 1/2", "review 1/2"},
	} {
		got := cardText(boardCard{Col: boardInProgress, Row: nowRow{State: c.state, Phrase: c.phrase}})
		if len(got) != 1 || got[0] != c.want {
			t.Errorf("%q, %q: %q, want %q", c.state, c.phrase, got, c.want)
		}
	}
}

// Rule 4: a card in progress starts with its steps, then What to do; one in
// review keeps its steps under its fields; the note of a ⚠, which line 2 has
// no room for, is in the inspector though What blocks is not.
func TestInspectorOrderByColumn(t *testing.T) {
	pinLocal(t)
	m, _ := selKeyShell(t, func(s *snapshot) {
		progTask(s, "p-steps", nil)
		progTask(s, "p-review", func(_ *bus.RequestInfo, e *bus.BoardEntry) { e.State = "review" })
	})
	at := func(key, heading string) int {
		t.Helper()
		if !m.selectCardKey(key) {
			t.Fatalf("no %s", key)
		}
		for i, l := range lineTexts(m.boardPane(60, 60)) {
			if strings.HasPrefix(strings.Trim(l, "│ "), heading) {
				return i
			}
		}
		return -1
	}
	if p, d, o := at("task:p-steps", "Progress"), at("task:p-steps", "What to do"), at("task:p-steps", "Owner:"); p < 0 || d < p || o < d {
		t.Errorf("in progress: Progress %d, What to do %d, Owner %d; want them in that order", p, d, o)
	}
	if c := mustCard(t, m, "task:p-review"); c.Col != boardReview {
		t.Fatalf("p-review is in %v", c.Col)
	}
	if p, d, o := at("task:p-review", "Progress"), at("task:p-review", "What to do"), at("task:p-review", "Owner:"); d < 0 || o < d || p < o {
		t.Errorf("in review: What to do %d, Owner %d, Progress %d; want them in that order", d, o, p)
	}
	m, _ = boardShell(t, 160, 60, nil)
	key := "task:" + hostileTask
	if c := mustCard(t, m, key); c.Col != boardReview || !cardUnclosed(c) {
		t.Fatalf("fixture: no unclosed review: %+v", c)
	}
	if b, n := at(key, "What blocks"), at(key, GlyphWarn+" review with no gate open"); b >= 0 || n < 0 {
		t.Errorf("an unclosed review: What blocks on line %d, its ⚠ note on %d; want none, and the note", b, n)
	}
}

// Rule 5: Merge keeps its stage's words on its cards.
func TestMergeCardSaysWhatItWaitsOn(t *testing.T) {
	c := boardCard{Col: boardMerge, Stage: placeMerge, Row: nowRow{State: "accepted", Phrase: "accepted 1h ago",
		Records: []nowRecord{{Kind: "merge", Word: "merge", Note: "rebase pending"}}}}
	if got := cardText(c); len(got) == 0 || got[0] != "merge "+GlyphNone+" rebase pending" {
		t.Errorf("%q, want the merge's stage first", got)
	}
}

// Rule 5: with For you first, the window shows as many columns as fit around
// the selected one, wherever it stood, and the next build shows the same.
func TestBoardFit(t *testing.T) {
	for _, c := range []struct {
		name          string
		sel, first, w int
		narrow        []int
		from, k       int
	}{
		{"all fit", 1, 0, 200, []int{0, 0, 0, 10, 0}, 0, 5},
		{"three narrow ones past a full For you", 1, 0, 40, []int{0, 16, 11, 10, 0}, 1, 3},
		{"the nearest of two windows that fit", 2, 0, 53, []int{0, 0, 0, 0, 0}, 1, 2},
		{"the window stays where it was", 2, 2, 53, []int{0, 0, 0, 0, 0}, 2, 2},
		{"one when nothing fits", 4, 0, 5, []int{0, 0, 0, 0, 0}, 4, 1},
	} {
		from, k := boardFit(c.sel, c.first, c.narrow, c.w)
		if from != c.from || k != c.k {
			t.Errorf("%s: %d from %d, want %d from %d", c.name, k, from, c.k, c.from)
		}
		if f2, k2 := boardFit(c.sel, from, c.narrow, c.w); f2 != from || k2 != k {
			t.Errorf("%s: the next build shows %d from %d, was %d from %d", c.name, k2, f2, k, from)
		}
	}
}
