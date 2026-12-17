package main

import (
	"strings"
	"testing"
	"time"

	"github.com/netbja/agent-bus-monitor/bus"
)

// board-plan-refinements §4.1: the Board's selection and its drawer are
// bound to a card's key. A refresh that moves, adds or removes cards
// keeps the selected card selected wherever it went, and the drawer on
// it; the drawer closes when its card is gone and never shows another.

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

// drawerNames is the drawer's rule naming key's subject, as drawn.
func drawerNames(t *testing.T, m Model, key string) bool {
	t.Helper()
	r, ok := m.nowRowByKey(key)
	if !ok || len(m.boardV.drawer) == 0 {
		return false
	}
	rows := strings.Split(m.grid().plain(), "\n")
	y := m.layout.Lower.Y + 1 + m.boardV.y0() + m.boardV.boardH
	return strings.Contains(rows[y], Preview(nowScrub(r.Subject)))
}

// A refresh adds cards above the selected one: it stays selected, the
// drawer on it. (The list kept a key within its column before §4.1 too:
// this pins that it still does.)
func TestBoardSelectionSurvivesAReorder(t *testing.T) {
	m, poll := selKeyShell(t, nil)
	m.selectCardKey("task:spec-review")
	m = keys(t, m, kEnter)
	m = poll(m, func(s *snapshot) {
		reviewCard(s, "aaa-first", 4*time.Hour)
		reviewCard(s, "aab-second", 5*time.Hour)
	})
	if sel := m.lists.now.Selected(); sel != "task:spec-review" || m.ui.now.drawer != "task:spec-review" || !drawerNames(t, m, "task:spec-review") {
		t.Fatalf("after a reorder: selection %q, drawer %q", sel, m.ui.now.drawer)
	}
}

// The selected card is deleted by a refresh, another card left in its
// column: the drawer closes and the neighbour's drawer is not drawn (the
// list's nearest card is selected, the drawer never follows it).
func TestBoardDrawerClosesWhenItsCardGoes(t *testing.T) {
	other := func(s *snapshot) { reviewCard(s, "zzz-other", 5*time.Hour) }
	m, poll := selKeyShell(t, other)
	m.selectCardKey("task:spec-review")
	m = keys(t, m, kEnter)
	gone := func(s *snapshot) { other(s); delete(s.board, "spec-review") }
	m = poll(m, gone)
	if m.lists.now.Selected() != "task:zzz-other" {
		t.Fatalf("fixture: the nearest card %q, want task:zzz-other", m.lists.now.Selected())
	}
	if m.ui.now.drawer != "" || len(m.boardV.drawer) != 0 {
		t.Fatalf("the card is gone: drawer %q, %d lines drawn", m.ui.now.drawer, len(m.boardV.drawer))
	}
	// The next poll does not reopen it on whatever is selected now.
	if m = poll(m, gone); m.ui.now.drawer != "" {
		t.Fatalf("reopened on %q", m.ui.now.drawer)
	}
}

// A card moves Review -> Blocked (its request blocked): still selected, its
// column now the active one, its drawer still open on it. An ask on it moved
// nothing (board-redesign §3.1).
func TestBoardSelectionFollowsAMovedCard(t *testing.T) {
	ask := func(s *snapshot) {
		s.asks = append(s.asks, bus.Ask{ID: msID(shellNow.Add(-time.Minute)), From: "coder", Title: "which head?", Task: "spec-review", State: "open", Questions: []bus.AskQuestionState{{}}})
	}
	m, poll := selKeyShell(t, ask)
	if c, _ := m.boardColOfKey("task:spec-review"); c != boardReview {
		t.Fatalf("fixture: spec-review with an ask in %v, want Review", c)
	}
	m.selectCardKey("task:spec-review")
	m = keys(t, m, kEnter)
	m = poll(m, func(s *snapshot) {
		e := s.board["spec-review"]
		e.State = "blocked"
		s.board["spec-review"] = e
		s.requests = boardRequests(s.board)
	})
	if m.ui.now.col != boardBlocked || m.lists.now.Selected() != "task:spec-review" || m.ui.now.drawer != "task:spec-review" || !drawerNames(t, m, "task:spec-review") {
		t.Fatalf("moved to Blocked: column %v, selection %q, drawer %q", m.ui.now.col, m.lists.now.Selected(), m.ui.now.drawer)
	}
}

// The golden of §4.1's B1: the drawer open on spec-review, then h: it
// shows In progress's selected card (k's golden is board-drawer-moved).
func TestBoardDrawerAcrossGolden(t *testing.T) {
	pinLocal(t)
	m, _ := boardShell(t, 160, 45, nil)
	m.selectCardKey("task:busmon-charm-b") // In progress keeps a card, not a fold line, for the return
	m.selectCardKey("task:spec-review")
	m = keys(t, m, kEnter, 'h')
	if m.ui.now.col != boardInProgress || m.ui.now.drawer != m.lists.now.Selected() {
		t.Fatalf("after h: column %v, drawer %q, selection %q", m.ui.now.col, m.ui.now.drawer, m.lists.now.Selected())
	}
	checkGolden(t, "board-drawer-across-160x45.txt", m.grid().plain()+"\n")
}
