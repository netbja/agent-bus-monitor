package main

import (
	"strings"
	"testing"
	"time"

	"github.com/netbja/agent-bus-monitor/bus"
)

// Redesign plan §4.1: the For you line says what waits for the person, and the
// header's count stays on every tab, the Board's included.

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

// On the Board with open cards: the header's chip and the For you line; on the Plan tab the same chip; nothing open, no chip.
func TestBoardForYouKeepsTheHeaderCount(t *testing.T) {
	m := keys(t, inboxAway(t), '1')
	if q := m.inboxStrip(0); q.decide+q.merge != 3 {
		t.Fatalf("fixture: count %d, want 3", q.decide+q.merge)
	}
	if !hasHeaderChip(m) {
		t.Error("the Board hides the header's chip: the count is off the screen")
	}
	if !strings.Contains(m.grid().plain(), "  For you 3  T  "+GlyphGate+" ") {
		t.Errorf("no For you line:\n%s", m.grid().plain())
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

// A card with an ask stays in its stage's column, and enter on it opens its window, at
// the question, never the chat.
func TestBoardEnterOnAForYouCardOpensItsQuestion(t *testing.T) {
	m, _ := selKeyShell(t, func(s *snapshot) {
		s.asks = append(s.asks, bus.Ask{ID: msID(shellNow.Add(-time.Minute)), From: "coder", Title: "which head?", Task: "spec-review", State: "open", Questions: []bus.AskQuestionState{{}}})
	})
	if !m.selectCardKey("task:spec-review") || m.ui.now.col != boardReview {
		t.Fatalf("task:spec-review not selected in Review (column %v)", m.ui.now.col)
	}
	m = keys(t, m, kEnter)
	if len(m.rd.pages) != 1 || m.rd.pages[0].kind != ovAsk || m.ui.compose != nil {
		t.Fatalf("enter: %d pages, compose %v, want the card's ask", len(m.rd.pages), m.ui.compose != nil)
	}
}
