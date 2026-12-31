package main

import (
	"strings"
	"testing"
)

// board-plan-chat-r3 §1.4, §5 "PR 6", D§PR6: the Queue is one line under
// the Board, always drawn; Q or a click on it opens and closes it, two
// states; open, it sits under the Board, which shrinks.

// queueLineAt is the drawn "▸ Queue" line's cell, found on the screen.
func queueLineAt(t *testing.T, m Model) (x, y int) {
	t.Helper()
	g := m.grid()
	for y := range m.height {
		row := []rune(g.rowText(y))
		if i := strings.Index(string(row), GlyphCardFocus+" Queue"); i >= 0 {
			return len([]rune(string(row)[:i])), y
		}
	}
	t.Fatalf("no %q line:\n%s", GlyphCardFocus+" Queue", g.plain())
	return 0, 0
}

func TestQueueLineSaysItsCountsAndHowToOpen(t *testing.T) {
	pinLocal(t)
	m := queueShell(t, 160, 45, nil) // four plan tasks waiting, three requested (notes-tidy, req-a, req-b), one other open
	_, y := queueLineAt(t, m)
	want := GlyphCardFocus + " Queue  4 waiting " + GlyphNone + " 1 other open " + GlyphNone + " 3 requested   Q or click"
	if got := m.grid().rowText(y); !strings.Contains(got, want) {
		t.Errorf("the Queue line: %q, want %q in it", got, want)
	}
}

// With nothing queued the line is still drawn, its counts 0.
func TestQueueLineDrawnWhenEmpty(t *testing.T) {
	pinLocal(t)
	m, _ := boardShell(t, 160, 45, func(s *snapshot) {
		for k, e := range s.board { // no queued request, no other open row
			if e.State == "requested" || e.State == "replied" {
				delete(s.board, k)
			}
		}
		s.planState = planState{}
		s.requests = boardRequests(s.board)
	})
	_, y := queueLineAt(t, m)
	if got := m.grid().rowText(y); !strings.Contains(got, "0 waiting "+GlyphNone+" 0 other open "+GlyphNone+" 0 requested") {
		t.Errorf("the empty Queue's line: %q", got)
	}
	if len(m.boardV.queue) != 1 {
		t.Errorf("collapsed: %d drawer lines, want 1", len(m.boardV.queue))
	}
	m = keys(t, m, 'Q') // open, empty: says so
	if !strings.Contains(queueText(m), "nothing here") {
		t.Errorf("Q on the empty Queue:\n%s", queueText(m))
	}
}

// Q toggles: open with the focus in it, then closed with the focus back on
// the columns; no third state.
func TestQueueQToggles(t *testing.T) {
	pinLocal(t)
	m := queueShell(t, 160, 45, nil)
	for i, want := range []struct {
		mode  queueMode
		focus bool
	}{{queueOpen, true}, {queueClosed, false}, {queueOpen, true}} {
		m = keys(t, m, 'Q')
		if m.ui.now.queue != want.mode || m.ui.now.qFocus != want.focus {
			t.Fatalf("Q #%d: mode %v focus %v, want %v %v", i+1, m.ui.now.queue, m.ui.now.qFocus, want.mode, want.focus)
		}
	}
}

// A click on the line does what Q does, open and closed; the line stays
// "▸ Queue" open too, first in the drawer.
func TestQueueClickOnItsLineToggles(t *testing.T) {
	pinLocal(t)
	m := queueShell(t, 160, 45, nil)
	x, y := queueLineAt(t, m)
	m = clickAt(t, m, x+2, y)
	if m.ui.now.queue != queueOpen || !m.ui.now.qFocus {
		t.Fatalf("a click on the line: mode %v focus %v, want open, focused", m.ui.now.queue, m.ui.now.qFocus)
	}
	if !strings.HasPrefix(plainOf(m.boardV.queue[0].line), GlyphCardFocus+" Queue") {
		t.Errorf("open, the drawer's first line: %q", plainOf(m.boardV.queue[0].line))
	}
	x, y = queueLineAt(t, m)
	m = clickAt(t, m, x+2, y)
	if m.ui.now.queue != queueClosed || m.ui.now.qFocus {
		t.Fatalf("a second click: mode %v focus %v, want closed, the columns'", m.ui.now.queue, m.ui.now.qFocus)
	}
}

// Open, the Queue lists its rows under its line and the Board ends above
// it: the columns lose the drawer's rows, their header stays.
func TestQueueOpenShrinksTheBoard(t *testing.T) {
	pinLocal(t)
	m := queueShell(t, 160, 40, nil) // the drawer is full: all its share is rows
	closedH := m.boardV.boardH
	_, closedY := queueLineAt(t, m)
	m = keys(t, m, 'Q')
	_, openY := queueLineAt(t, m)
	if m.boardV.boardH >= closedH || openY >= closedY || m.boardV.boardH+len(m.boardV.queue) != closedH+1 {
		t.Errorf("open: columns %d rows (closed %d), line on row %d (closed %d), drawer %d lines", m.boardV.boardH, closedH, openY, closedY, len(m.boardV.queue))
	}
	if keys := queueKeys(m); len(keys) == 0 || !strings.Contains(queueText(m), "req-a") {
		t.Errorf("open: rows %v\n%s", keys, queueText(m))
	}
}

// Only the line toggles: a click on a task's row under it, or beside it in
// the inspector on the same screen row, leaves the Queue as it is.
func TestQueueClickOffItsLineKeepsIt(t *testing.T) {
	pinLocal(t)
	m := queueShell(t, 160, 45, nil)
	x, y := queueLineAt(t, m)
	if c := clickAt(t, m, x+m.boardV.queueW+4, y); c.ui.now.queue != queueClosed {
		t.Errorf("a click in the inspector beside the line opened the Queue")
	}
	m = keys(t, m, 'Q')
	x, y = queueLineAt(t, m)
	if c := clickAt(t, m, x+2, y+3); c.ui.now.queue != queueOpen { // its first task: the line, the filters, the header, then the rows
		t.Errorf("a click on a task's row closed the Queue")
	}
}

// The narrow tier's detail (enter on a task of the open Queue) is drawn over
// the list: no Queue there, its focus back on the columns.
func TestQueueGoesUnderTheNarrowDetail(t *testing.T) {
	pinLocal(t)
	m := keys(t, queueShell(t, 70, 30, nil), 'Q')
	key := m.lists.now.Selected()
	if m.layout.Tier != TierNarrow || !m.ui.now.qFocus || key == queueLineKey {
		t.Fatalf("the fixture: tier %v, focus in the Queue %v, on %q", m.layout.Tier, m.ui.now.qFocus, key)
	}
	m = keys(t, m, kEnter)
	if !m.ui.now.detail || len(m.boardV.queue) != 0 || m.ui.now.queue != queueClosed || m.ui.now.qFocus {
		t.Errorf("enter: detail %v, %d drawer lines, mode %v, focus %v", m.ui.now.detail, len(m.boardV.queue), m.ui.now.queue, m.ui.now.qFocus)
	}
}

// A click on the Queue's line draws its rows at once, not at the next poll
// (foureyes, on r3-pr7-scroll).
func TestQueueClickDrawsAtOnce(t *testing.T) {
	pinLocal(t)
	m := queueShell(t, 160, 45, nil)
	x, y := queueLineAt(t, m)
	m = clickAt(t, m, x+2, y)
	if len(queueKeys(m)) == 0 {
		t.Errorf("a click opened the Queue but draws none of its rows")
	}
}
