package main

import (
	"strings"
	"testing"
	"time"

	"github.com/netbja/agent-bus-monitor/bus"
)

// board-plan-chat-r3 §3 C1, §6 Q1 A, through takeSnapshot and the view: an
// ask moves its card to For you. A task in progress and one in review, an
// ask on each: both in For you, "◆ ask" on their second line, in neither
// stage column.
func TestBoardAskCardGoesToForYou(t *testing.T) {
	pinLocal(t)
	st := bnShared(t, "coder/accepted", "coder/review") // ta in progress, tb in review
	st.asks = append(askOn("ta", "1700000000000-0"), askOn("tb", "1700000000001-0")...)
	m, _, _ := bnScreen(t, st)
	for _, c := range []struct {
		col  boardCol
		task string
	}{{boardInProgress, "ta"}, {boardReview, "tb"}} {
		if strings.Contains(boardColText(m, c.col), c.task+" ") {
			t.Errorf("%s still in its stage's column %v:\n%s", c.task, c.col, boardColText(m, c.col))
		}
		var body string
		lines := strings.Split(boardColText(m, boardForYou), "\n")
		for i, l := range lines {
			if strings.HasPrefix(l, c.task+" ") && i+1 < len(lines) {
				body = lines[i+1]
			}
		}
		if !strings.HasSuffix(body, GlyphGate+" ask") {
			t.Errorf("%s in For you: line 2 %q, want it to end in %q:\n%s", c.task, body, GlyphGate+" ask", boardColText(m, boardForYou))
		}
	}
	if got := len(m.board.You); got != 2 {
		t.Errorf("%d cards with an item, want 2", got)
	}
}

// A mergeable PR's card is drawn in For you, its sub-line naming the step,
// merge and ready ("merge · <PR>: ready to merge, …", the merge row's own
// line, which says it: no second "merge · ready" above it); the card still
// in review stays in Review (board-plan-chat-r3 §3 C7: the person's m).
func TestBoardMergeableReadsMergeReady(t *testing.T) {
	pinLocal(t)
	st := bnShared(t, "coder/review", "coder/review") // ta, tb in review; ta's PR mergeable
	st.mergeQ = bus.MergeQueueRecord{Items: []bus.MergeItem{{Head: "a" + strings.Repeat("0", 39), Title: "ta change", Subjects: []string{"ta"},
		Branch: "coder/ta", Approvers: []string{"foureyes", "reviewer-codex"}, Mergeable: true, ApprovedAt: shellNow.UnixMilli()}}}
	st.mergeQRead = true
	m, _, _ := bnScreen(t, st)
	you := strings.Split(boardColText(m, boardForYou), "\n")
	if len(you) < 2 || !strings.HasPrefix(you[0], "ta ") || !strings.HasPrefix(you[1], "coder "+GlyphNone+" merge "+GlyphNone+" ") || !strings.Contains(you[1], "ready") || !strings.HasSuffix(you[1], GlyphGate+" merge") {
		t.Fatalf("For you, want ta, its sub-line merge · … ready:\n%s", strings.Join(you, "\n"))
	}
	if review := boardColText(m, boardReview); !strings.HasPrefix(review, "tb ") {
		t.Errorf("tb, still in review, is not in Review:\n%s", review)
	}
	for _, c := range []boardCol{boardInProgress, boardReview, boardBlocked} {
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
	text := boardColText(m, boardForYou)
	if !strings.Contains(text, GlyphGate+" ask +1") {
		t.Errorf("ta with two asks, want %q:\n%s", GlyphGate+" ask +1", text)
	}
}

// An item with no stage is a For you card but no task (board-plan-chat-r3
// §6 Q1 A): the diagnosis, which reads the Board's staged cards, neither
// counts it nor calls it hidden, with a filter set or not.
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
// Other open) with an item on it is For you's card: the Queue's Other open,
// collapsed by default, keeps only cards without an item (foureyes r1: the
// placeOther path, not only the no-stage one).
func TestBoardOtherOpenRowWithAnItemInForYou(t *testing.T) {
	in := nowIn(shellNow)
	in.requests = []request{tracked("rp", "replied", "coder", shellNow.Add(-time.Hour))}
	b := boardFor(in, false)
	if got, _ := where(b, "task:rp"); got != "other" {
		t.Fatalf("fixture: task:rp without an item is %s, want the Queue's Other open", got)
	}
	in.asks = askOn("rp", "1700000000000-0")
	b = boardFor(in, false)
	got, card := where(b, "task:rp")
	if got != "For you" || card.Stage != placeOther || len(card.Attn) != 1 {
		t.Errorf("task:rp with an ask: %s, stage %v, %d items; want For you, its stage other open, 1 item", got, card.Stage, len(card.Attn))
	}
	if len(b.Other) != 0 {
		t.Errorf("%d cards in the Queue's Other open, want 0", len(b.Other))
	}
}

// An item with no stage is a For you card (board-plan-chat-r3 §6 Q1 A), its
// first line the task its ask names, never the ask's title (dev-review §A.1
// rule 3), in no other column; it is counted once and
// still master's thread's pending card.
func TestBoardUnlinkedItemIsAForYouCard(t *testing.T) {
	pinLocal(t)
	st := bnShared(t, "coder/accepted")
	st.asks = askOn("nope", "1700000000000-0") // names no board task
	st.asks[0].Title = "which width?"
	m, _, _ := bnScreen(t, st)
	for c := range boardCols {
		if strings.Contains(boardColText(m, boardCol(c)), "which width?") {
			t.Errorf("the ask's title is on a card of %v", boardCol(c))
		}
		if in := strings.HasPrefix(boardColText(m, boardCol(c)), "nope\n"); in != (boardCol(c) == boardForYou) {
			t.Errorf("the unlinked ask drawn in %v: %v\n%s", boardCol(c), in, boardColText(m, boardCol(c)))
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

