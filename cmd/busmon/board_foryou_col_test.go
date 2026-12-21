package main

import (
	"strings"
	"testing"
	"time"

	"github.com/netbja/agent-bus-monitor/bus"
)

// board-plan-chat-r3 §6 Q1 A: the For you column says what waits for the
// person, so the B3 banner went (§2) and the header's count stays on every
// tab, the Board's included.

// hasHeaderChip: the header draws the "◆ N for you" chip.
func hasHeaderChip(m Model) bool {
	_, spans := headerLayout(m.headerData(), m.width, m.layout.Tier, m.layout.Header.H)
	for _, s := range spans {
		if s.hit == hitInbox {
			return true
		}
	}
	return false
}

// On the Board with open cards: the header's chip, no banner row, and a For
// you column; on the Plan tab the same chip; nothing open, no chip.
func TestBoardForYouKeepsTheHeaderCount(t *testing.T) {
	m := keys(t, inboxAway(t), '1')
	if q := m.inboxStrip(0); q.decide+q.merge != 3 {
		t.Fatalf("fixture: count %d, want 3", q.decide+q.merge)
	}
	if !hasHeaderChip(m) {
		t.Error("the Board hides the header's chip: the count is off the screen")
	}
	for _, l := range strings.Split(m.grid().plain(), "\n") {
		if strings.Contains(l, "T review") {
			t.Errorf("a banner is drawn: %q", l)
		}
	}
	if !strings.Contains(m.grid().plain(), "For you") {
		t.Errorf("no For you column:\n%s", m.grid().plain())
	}
	if m = keys(t, m, '2'); !hasHeaderChip(m) {
		t.Error("the Plan tab hides the header's chip")
	}
	m = keys(t, inboxShell(t, inboxCase{}), '1')
	if q := m.inboxStrip(0); q.decide+q.merge != 0 {
		t.Fatalf("fixture: %d open cards, want none", q.decide+q.merge)
	}
	if hasHeaderChip(m) {
		t.Error("nothing open: a chip")
	}
}

// A card with an ask is in For you, and enter on it runs its first item
// (the ask's page), never the chat.
func TestBoardEnterOnAForYouCardRunsItsItem(t *testing.T) {
	m, _ := selKeyShell(t, func(s *snapshot) {
		s.asks = append(s.asks, bus.Ask{ID: msID(shellNow.Add(-time.Minute)), From: "coder", Title: "which head?", Task: "spec-review", State: "open", Questions: []bus.AskQuestionState{{}}})
	})
	if !m.selectCardKey("task:spec-review") || m.ui.now.col != boardForYou {
		t.Fatalf("task:spec-review not selected in For you (column %v)", m.ui.now.col)
	}
	m = keys(t, m, kEnter)
	if len(m.rd.pages) != 1 || m.rd.pages[0].kind != ovAsk || m.ui.compose != nil {
		t.Fatalf("enter: %d pages, compose %v, want the card's ask", len(m.rd.pages), m.ui.compose != nil)
	}
}
