package main

import (
	"strings"
	"testing"
	"time"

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

// An item with no stage is a ◆ card in In progress itself, never in the
// other-open fold, which is closed by default: a prompt the person must answer
// never hides (master's call on board-redesign-q6, option B until step 3).
func TestBoardItemCardNeverInTheFold(t *testing.T) {
	pinLocal(t)
	st := bnShared(t, "coder/accepted")
	st.asks = askOn("nope", "1700000000000-0") // names no board task: its own card
	m, _, _ := bnScreen(t, st)
	if len(m.board.Other) != 0 {
		t.Errorf("%d cards in the other-open fold, want 0", len(m.board.Other))
	}
	if m.ui.now.open[boardFoldOther] {
		t.Fatalf("the other-open fold is open: the test needs it closed")
	}
	text := boardColText(m, boardInProgress)
	if !strings.Contains(text, GlyphGate+" ask q") {
		t.Errorf("the ask's card, want it drawn in In progress with the fold closed:\n%s", text)
	}
}

// With a Board filter set, an item's card with no stage is one the filter
// shows: the diagnosis counts it once, never as hidden.
func TestBoardFilterShowsFoldCardsToTheDiagnosis(t *testing.T) {
	pinLocal(t)
	st := bnShared(t, "coder/accepted")
	st.asks = askOn("nope", "1700000000000-0") // names no board task: its own card
	m, _, _ := bnScreen(t, st)
	key := ""
	for _, c := range m.board.You {
		if !c.staged() {
			key = c.Row.Key
		}
	}
	if key == "" {
		t.Fatalf("no item card without a stage: %+v", m.board.You)
	}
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

// A row the fold takes for its state (a request word no stage names, as Now's
// Other open) with an item on it is lifted into In progress too: the
// other-open fold, closed by default, keeps only cards without an item
// (foureyes r1: the placeOther path, not only the no-stage one).
func TestBoardOtherOpenRowWithAnItemLifted(t *testing.T) {
	in := nowIn(shellNow)
	in.requests = []request{tracked("rp", "replied", "coder", shellNow.Add(-time.Hour))}
	b := boardFor(in, false)
	if got, _ := where(b, "task:rp"); got != "other" {
		t.Fatalf("fixture: task:rp without an item is %s, want the other-open fold", got)
	}
	in.asks = askOn("rp", "1700000000000-0")
	b = boardFor(in, false)
	got, card := where(b, "task:rp")
	if got != "In progress" || card.Stage != placeOther || len(card.Attn) != 1 {
		t.Errorf("task:rp with an ask: %s, stage %v, %d items; want In progress, its stage other open, 1 item", got, card.Stage, len(card.Attn))
	}
	if len(b.Other) != 0 {
		t.Errorf("%d cards in the other-open fold, want 0", len(b.Other))
	}
}
