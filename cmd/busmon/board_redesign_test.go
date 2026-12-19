package main

import (
	"strings"
	"testing"
	"time"

	"github.com/netbja/agent-bus-monitor/bus"
)

// board-redesign §3.1, step 1, through takeSnapshot and the view: an ask
// never moves its card. A task in progress and one in review, an ask on
// each: each card stays in its stage's column, "◆ ask" on its second line
// (board-v3-plan §3.2; on its head before).
func TestBoardAskCardStaysInItsStage(t *testing.T) {
	pinLocal(t)
	st := bnShared(t, "coder/accepted", "coder/review") // ta in progress, tb in review
	st.asks = append(askOn("ta", "1700000000000-0"), askOn("tb", "1700000000001-0")...)
	m, _, _ := bnScreen(t, st)
	for _, c := range []struct {
		col  boardCol
		task string
	}{{boardInProgress, "ta"}, {boardReview, "tb"}} {
		var body string
		lines := strings.Split(boardColText(m, c.col), "\n")
		for i, l := range lines {
			if strings.HasPrefix(l, c.task+" ") && i+1 < len(lines) {
				body = lines[i+1]
			}
		}
		if !strings.HasSuffix(body, GlyphGate+" ask") {
			t.Errorf("%s in %v: line 2 %q, want it to end in %q:\n%s", c.task, c.col, body, GlyphGate+" ask", boardColText(m, c.col))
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
	if len(review) < 2 || !strings.HasPrefix(review[0], "ta ") || !strings.HasPrefix(review[1], "coder "+GlyphNone+" merge "+GlyphNone+" ") || !strings.Contains(review[1], "ready") || !strings.HasSuffix(review[1], GlyphGate+" merge") {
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
	if !strings.Contains(text, GlyphGate+" ask +1") {
		t.Errorf("ta with two asks, want %q:\n%s", GlyphGate+" ask +1", text)
	}
}

// An item with no stage is no Board card (board-redesign §3.1, step 3): the
// diagnosis, which reads the Board's cards, neither counts it nor calls it
// hidden, with a filter set or not; master's chat holds it.
func TestBoardFilterShowsFoldCardsToTheDiagnosis(t *testing.T) {
	pinLocal(t)
	st := bnShared(t, "coder/accepted")
	st.asks = askOn("nope", "1700000000000-0") // names no board task
	m, _, _ := bnScreen(t, st)
	key := ""
	for _, c := range m.board.You {
		if !c.staged() {
			key = c.Row.Key
		}
	}
	if key == "" {
		t.Fatalf("no item without a stage: %+v", m.board.You)
	}
	for _, filter := range []string{"", "all"} {
		m.ui.now.filter = filter
		ts, _ := diagTasksOf(m.diagInputOf())
		for _, d := range ts {
			if d.ID == key {
				t.Errorf("filter %q: %s in the diagnosis (hidden %v): it is no Board card", filter, key, d.Hidden)
			}
		}
	}
}

// A row the Queue takes for its state (a request word no stage names, as Now's
// Other open) with an item on it is lifted into In progress too: the
// Queue's Other open, collapsed by default, keeps only cards without an item
// (foureyes r1: the placeOther path, not only the no-stage one).
func TestBoardOtherOpenRowWithAnItemLifted(t *testing.T) {
	in := nowIn(shellNow)
	in.requests = []request{tracked("rp", "replied", "coder", shellNow.Add(-time.Hour))}
	b := boardFor(in, false)
	if got, _ := where(b, "task:rp"); got != "other" {
		t.Fatalf("fixture: task:rp without an item is %s, want the Queue's Other open", got)
	}
	in.asks = askOn("rp", "1700000000000-0")
	b = boardFor(in, false)
	got, card := where(b, "task:rp")
	if got != "In progress" || card.Stage != placeOther || len(card.Attn) != 1 {
		t.Errorf("task:rp with an ask: %s, stage %v, %d items; want In progress, its stage other open, 1 item", got, card.Stage, len(card.Attn))
	}
	if len(b.Other) != 0 {
		t.Errorf("%d cards in the Queue's Other open, want 0", len(b.Other))
	}
}

// §3.1, step 4 (moved from step 3, master's 1797526223144-0): an item with no stage is no Board card; it is counted, and
// drawn in master's thread.
func TestBoardUnlinkedItemLeavesTheBoard(t *testing.T) {
	pinLocal(t)
	st := bnShared(t, "coder/accepted")
	st.asks = askOn("nope", "1700000000000-0") // names no board task
	m, _, _ := bnScreen(t, st)
	for c := range boardCols {
		if strings.Contains(boardColText(m, boardCol(c)), GlyphGate+" ask q") {
			t.Errorf("the unlinked ask is drawn in %v", boardCol(c))
		}
	}
	if len(m.board.Other) != 0 || len(m.board.You) != 1 {
		t.Errorf("other open %d, with an item %d: want 0 and 1", len(m.board.Other), len(m.board.You))
	}
	m = openChat(t, m, "master")
	if l := focusedCard(m); !strings.Contains(l, "pending ask · coder") {
		t.Errorf("the ask is not the pending card in master's thread: %q\n%s", l, strings.Join(paneText(m), "\n"))
	}
}

