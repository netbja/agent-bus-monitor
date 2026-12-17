package main

import (
	"strings"
	"testing"

	"github.com/netbja/agent-bus-monitor/bus"
)

// board-redesign §3.1, step 1, through takeSnapshot and the view: an ask
// never moves its card. A task in progress and one in review, an ask on
// each: each card stays in its stage's column, "◆ ask" on its head.
func TestBoardAskCardStaysInItsStage(t *testing.T) {
	pinLocal(t)
	st := bnShared(t, "coder/accepted", "coder/review") // ta in progress, tb in review
	st.asks = append(askOn("ta", "1700000000000-0"), askOn("tb", "1700000000001-0")...)
	m, _, _ := bnScreen(t, st)
	for _, c := range []struct {
		col  boardCol
		task string
	}{{boardInProgress, "ta"}, {boardReview, "tb"}} {
		var head string
		for _, l := range strings.Split(boardColText(m, c.col), "\n") {
			if strings.Contains(l, " "+c.task+" ") {
				head = l
			}
		}
		if !strings.HasPrefix(head, GlyphGate+" ask "+c.task) {
			t.Errorf("%s in %v: head %q, want %q first:\n%s", c.task, c.col, head, GlyphGate+" ask "+c.task, boardColText(m, c.col))
		}
	}
	if got := len(m.board.You); got != 2 {
		t.Errorf("%d cards with an item, want 2", got)
	}
}

// A mergeable PR's card is drawn in Review, its sub-line naming the step,
// merge and ready ("merge · <PR>: ready to merge, …", the merge row's own
// line, which says it: no second "merge · ready" above it), before the cards
// still in review (board-redesign §3.1: merge-ready first).
func TestBoardMergeableReadsMergeReady(t *testing.T) {
	pinLocal(t)
	st := bnShared(t, "coder/review", "coder/review") // ta, tb in review; ta's PR mergeable, tb drawn first without the rule
	st.mergeQ = bus.MergeQueueRecord{Items: []bus.MergeItem{{Head: "a" + strings.Repeat("0", 39), Title: "ta change", Subjects: []string{"ta"},
		Branch: "coder/ta", Approvers: []string{"foureyes", "reviewer-codex"}, Mergeable: true, ApprovedAt: shellNow.UnixMilli()}}}
	st.mergeQRead = true
	st.asks = askOn("tb", "1700000000000-0") // tb waits on the person too: merge-ready still first
	m, _, _ := bnScreen(t, st)
	review := strings.Split(boardColText(m, boardReview), "\n")
	if len(review) < 2 || !strings.HasPrefix(review[0], GlyphGate+" merge ta") || !strings.HasPrefix(review[1], "merge "+GlyphNone+" ") || !strings.Contains(review[1], "ready to merge") {
		t.Fatalf("Review, want ta first, its sub-line merge · … ready:\n%s", strings.Join(review, "\n"))
	}
	if !strings.Contains(strings.Join(review[2:], "\n"), "tb") {
		t.Errorf("tb, still in review, is not under it:\n%s", strings.Join(review, "\n"))
	}
	for _, c := range []boardCol{boardInProgress, boardBlocked} {
		if strings.Contains(boardColText(m, c), "ta") {
			t.Errorf("ta drawn in %v too", c)
		}
	}
}

// A card with two items reads its first item's word, then +1 (§3.1: one
// mark, the count of the rest).
func TestBoardCardCountsItsOtherItems(t *testing.T) {
	pinLocal(t)
	st := bnShared(t, "coder/accepted")
	st.asks = askOn("ta", "1700000000000-0", "1700000000001-0")
	m, _, _ := bnScreen(t, st)
	text := boardColText(m, boardInProgress)
	if !strings.Contains(text, GlyphGate+" ask +1 ta") {
		t.Errorf("ta with two asks, want %q:\n%s", GlyphGate+" ask +1 ta", text)
	}
}

// With a Board filter set, an item's card in the other-open fold is one the
// filter shows: the diagnosis counts it, never as hidden.
func TestBoardFilterShowsFoldCardsToTheDiagnosis(t *testing.T) {
	pinLocal(t)
	st := bnShared(t, "coder/accepted")
	st.asks = askOn("nope", "1700000000000-0") // names no board task: its own card, folded
	m, _, _ := bnScreen(t, st)
	if len(m.board.Other) != 1 {
		t.Fatalf("%d cards in the other-open fold, want 1", len(m.board.Other))
	}
	key := m.board.Other[0].Row.Key
	m.ui.now.filter = "all"
	ts, _ := diagTasksOf(m.diagInputOf())
	found := 0
	for _, d := range ts {
		if d.ID == key {
			found++
			if d.Hidden {
				t.Errorf("%s hidden under filter %q, which shows it", key, m.ui.now.filter)
			}
		}
	}
	if found != 1 {
		t.Errorf("%s in the diagnosis %d times, want 1", key, found)
	}
}
