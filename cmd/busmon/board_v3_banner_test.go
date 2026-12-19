package main

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/netbja/agent-bus-monitor/bus"
)

// board-v3-plan §3.4, step B3: the Board's banner is the header's count,
// moved, never a second inbox.

// inboxBannerRow is the screen row holding the Board's banner and its y, "" and
// -1 when none is drawn.
func inboxBannerRow(m Model) (string, int) {
	for y, l := range strings.Split(m.grid().plain(), "\n") {
		if strings.Contains(l, GlyphGate) && strings.Contains(l, "T review") {
			return l, y
		}
	}
	return "", -1
}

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

// One count: on the Board the banner says the header's number, the oldest
// open card's line and T review, and the header's chip is hidden; on the
// Plan tab the same model draws the chip and no banner. With nothing open,
// neither is drawn.
func TestBannerIsTheHeaderCountMoved(t *testing.T) {
	m := keys(t, inboxAway(t), '1')
	q := m.inboxStrip(0)
	n := q.decide + q.merge
	open := m.inboxOpen()
	if n != 3 || len(open) != n {
		t.Fatalf("fixture: count %d, %d open cards, want 3", n, len(open))
	}
	row, _ := inboxBannerRow(m)
	want := fmt.Sprintf("%s %d actions", GlyphGate, n)
	if !strings.Contains(row, want) || !strings.Contains(row, Preview(open[0].say)) {
		t.Fatalf("banner %q, want %q and the oldest card's %q", row, want, open[0].say)
	}
	if hasHeaderChip(m) {
		t.Error("the Board shows the banner and the header's chip: the count said twice")
	}
	m = keys(t, m, '2')
	if row, _ := inboxBannerRow(m); row != "" {
		t.Errorf("the Plan tab draws the banner: %q", row)
	}
	if !hasHeaderChip(m) {
		t.Error("the Plan tab hides the header's chip")
	}
	m = keys(t, inboxShell(t, inboxCase{}), '1')
	if q := m.inboxStrip(0); q.decide+q.merge != 0 {
		t.Fatalf("fixture: %d open cards, want none", q.decide+q.merge)
	}
	if row, _ := inboxBannerRow(m); row != "" || hasHeaderChip(m) {
		t.Errorf("nothing open: banner %q, chip %v, want neither", row, hasHeaderChip(m))
	}
}

// A single open card says "1 action".
func TestBannerOneAction(t *testing.T) {
	cs := inboxCases()
	m := keys(t, inboxShell(t, inboxCase{build: cs[1].build}), '1')
	if q := m.inboxStrip(0); q.decide+q.merge != 1 {
		t.Fatalf("fixture: %d open cards, want 1", q.decide+q.merge)
	}
	if row, _ := inboxBannerRow(m); !strings.Contains(row, GlyphGate+" 1 action ") {
		t.Fatalf("banner %q, want %q", row, GlyphGate+" 1 action")
	}
}

// Its act is T's: a click on the banner opens master's chat at the oldest
// open card, and acknowledges nothing (the count stays).
func TestBannerClickIsT(t *testing.T) {
	m := keys(t, inboxAway(t), '1')
	row, y := inboxBannerRow(m)
	if y < 0 {
		t.Fatal("no banner")
	}
	x := len([]rune(row[:strings.Index(row, GlyphGate)]))
	m = clickAt(t, m, x+2, y)
	if c := m.ui.compose; c == nil || c.chat == nil || c.chat.agent != "master" {
		t.Fatalf("the banner's click is not the chat on master: %+v", c)
	}
	if l := focusedCard(m); !strings.Contains(l, "master · request (1/") {
		t.Fatalf("focused card in view %q, want the oldest", l)
	}
	if q := m.inboxStrip(0); q.decide+q.merge != 3 {
		t.Errorf("the click acknowledged a card: %d open, want 3", q.decide+q.merge)
	}
}

// enter is not the banner's: with the banner shown, enter on a card runs
// that card's first item (an ask's page), never the chat.
func TestBannerLeavesEnterToTheCard(t *testing.T) {
	m, _ := selKeyShell(t, func(s *snapshot) {
		s.asks = append(s.asks, bus.Ask{ID: msID(shellNow.Add(-time.Minute)), From: "coder", Title: "which head?", Task: "spec-review", State: "open", Questions: []bus.AskQuestionState{{}}})
	})
	m.selectCardKey("task:spec-review")
	if row, _ := inboxBannerRow(m); row == "" {
		t.Fatalf("fixture: no banner with an open ask:\n%s", m.grid().plain())
	}
	m = keys(t, m, kEnter)
	if len(m.rd.pages) != 1 || m.rd.pages[0].kind != ovAsk || m.ui.compose != nil {
		t.Fatalf("enter with the banner shown: %d pages, compose %v, want the card's ask", len(m.rd.pages), m.ui.compose != nil)
	}
}

// A page over the Board hides its banner: the header's chip is drawn then,
// so the count is never off the screen (the reader takes the lower zone,
// tea_view.go).
func TestBannerUnderAPageGivesTheChipBack(t *testing.T) {
	m := keys(t, inboxAway(t), '1')
	if row, _ := inboxBannerRow(m); row == "" || hasHeaderChip(m) {
		t.Fatalf("fixture: banner %q, chip %v", row, hasHeaderChip(m))
	}
	m = keys(t, m, '?')
	if !m.rd.open() {
		t.Fatal("fixture: no page open")
	}
	if row, _ := inboxBannerRow(m); row != "" {
		t.Fatalf("the banner is drawn under the page: %q", row)
	}
	if !hasHeaderChip(m) {
		t.Error("a page over the Board: no banner and no chip, the count is off the screen")
	}
}
