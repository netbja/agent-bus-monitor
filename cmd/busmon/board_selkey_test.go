package main

import (
	"testing"
	"time"

	"github.com/netbja/agent-bus-monitor/bus"
)

// board-plan-refinements §4.1: the Board's selection and its detail pane are
// bound to a card's key. A refresh that moves, adds or removes cards
// keeps the selected card selected wherever it went, and the detail pane on
// it; the pane never shows another card (board-redesign §3.2).

// selKeyShell is the Board with edit applied to its first snapshot, and a
// poll that redraws it from another snapshot.
func selKeyShell(t *testing.T, edit func(*snapshot)) (Model, func(Model, func(*snapshot)) Model) {
	t.Helper()
	pinLocal(t)
	base := func(e func(*snapshot)) snapshot {
		snap := nowSnap(shellNow)
		snap.pause = nil
		if e != nil {
			e(&snap)
		}
		snap.requests = boardRequests(snap.board)
		return snap
	}
	m := step(t, shellWith(t, 236, 60, shellConfig{w: &fakeWriter{}}, false), pollMsg{snap: base(edit), at: shellNow})
	m = keys(t, m, '1')
	poll := func(m Model, e func(*snapshot)) Model {
		return step(t, m, pollMsg{snap: base(e), at: shellNow.Add(time.Second)})
	}
	return m, poll
}

// reviewCard puts task in review, owned by coder, updated ago.
func reviewCard(s *snapshot, task string, ago time.Duration) {
	s.board[task] = bus.BoardEntry{Owner: "coder", State: "review", Updated: shellNow.Add(-ago).Unix(),
		Request: &bus.RequestInfo{ID: msID(shellNow.Add(-ago)), From: "master", Target: "coder",
			CreatedAt: shellNow.Add(-ago).UnixMilli(), AcceptedAt: shellNow.Add(-ago).UnixMilli()}}
}

// drawerNames is the inspector's box naming key's subject on its first line, as
// drawn (board-v3-plan §3.3: the detail pane, at the right).
func drawerNames(t *testing.T, m Model, key string) bool {
	t.Helper()
	return paneNames(t, m, key)
}

// A refresh adds cards above the selected one: it stays selected, the
// drawer on it. (The list kept a key within its column before §4.1 too:
// this pins that it still does.)
func TestBoardSelectionSurvivesAReorder(t *testing.T) {
	m, poll := selKeyShell(t, nil)
	m.selectCardKey("task:spec-review")
	m = poll(m, func(s *snapshot) {
		reviewCard(s, "aaa-first", 4*time.Hour)
		reviewCard(s, "aab-second", 5*time.Hour)
	})
	if sel := m.lists.now.Selected(); sel != "task:spec-review" || !drawerNames(t, m, "task:spec-review") {
		t.Fatalf("after a reorder: selection %q, the pane not on it", sel)
	}
}

// The selected card deleted by a refresh: board_detail_test.go's
// TestBoardSelectedCardLeftStaysOnSlot (board-redesign §3.2, Q6) holds what
// TestBoardDrawerClosesWhenItsCardGoes held, the neighbour never shown in its
// place, and adds the empty slot.

// A card moves Review -> For you (an ask on it, board-plan-chat-r3 §6 Q1 A)
// -> Blocked (the ask answered, its request blocked): still selected, its
// column the active one each time, its drawer still open on it.
func TestBoardSelectionFollowsAMovedCard(t *testing.T) {
	m, poll := selKeyShell(t, nil)
	if c, _ := m.boardColOfKey("task:spec-review"); c != boardReview {
		t.Fatalf("fixture: spec-review in %v, want Review", c)
	}
	m.selectCardKey("task:spec-review")
	m = poll(m, func(s *snapshot) {
		s.asks = append(s.asks, bus.Ask{ID: msID(shellNow.Add(-time.Minute)), From: "coder", Title: "which head?", Task: "spec-review", State: "open", Questions: []bus.AskQuestionState{{}}})
	})
	if m.ui.now.col != boardForYou || m.lists.now.Selected() != "task:spec-review" || !drawerNames(t, m, "task:spec-review") {
		t.Fatalf("an ask on it: column %v, selection %q, the pane not on it", m.ui.now.col, m.lists.now.Selected())
	}
	m = poll(m, func(s *snapshot) {
		s.asks = nil
		e := s.board["spec-review"]
		e.State = "blocked"
		s.board["spec-review"] = e
		s.requests = boardRequests(s.board)
	})
	if m.ui.now.col != boardBlocked || m.lists.now.Selected() != "task:spec-review" || !drawerNames(t, m, "task:spec-review") {
		t.Fatalf("moved to Blocked: column %v, selection %q, the pane not on it", m.ui.now.col, m.lists.now.Selected())
	}
}

// The golden of §4.1's B1: the drawer open on spec-review, then h: it
// shows In progress's selected card (k's golden is board-drawer-moved).
func TestBoardDrawerAcrossGolden(t *testing.T) {
	pinLocal(t)
	m, _ := boardShell(t, 160, 45, nil)
	m.selectCardKey("task:busmon-charm-b") // In progress keeps a card for the return
	m.selectCardKey("task:spec-review")
	m = keys(t, m, 'h')
	if m.ui.now.col != boardInProgress || !drawerNames(t, m, m.lists.now.Selected()) {
		t.Fatalf("after h: column %v, selection %q, the pane not on it", m.ui.now.col, m.lists.now.Selected())
	}
	checkGolden(t, "board-drawer-across-160x45.txt", m.grid().plain()+"\n")
}
