package main

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/netbja/agent-bus-monitor/bus"
)

// board-plan-chat-r3 §1.1: a clipped column ends with "↓ n more", n the
// cards it does not draw; PgUp, PgDn, Home and End move inside the focused
// column, a page at a time.

// manyWorking is a board of n working cards, page-01 the newest.
func manyWorking(n int) func(*snapshot) {
	return func(s *snapshot) {
		for i := range n {
			at := shellNow.Add(-time.Duration(i+1) * time.Minute)
			s.board[fmt.Sprintf("page-%02d", i+1)] = bus.BoardEntry{Owner: fmt.Sprintf("agent%02d", i), State: "working", Updated: at.Unix(),
				Request: &bus.RequestInfo{ID: msID(at), From: "master", Target: fmt.Sprintf("agent%02d", i),
					CreatedAt: at.UnixMilli(), AcceptedAt: at.UnixMilli()}}
		}
	}
}

var moreLine = regexp.MustCompile(`↓ (\d+) more`)

// inProgress is the In progress column as drawn: the titles of its cards
// in view, top to bottom, and the n of its "↓ n more" line (-1 when none).
func inProgress(t *testing.T, m Model) (shown []string, more int) {
	t.Helper()
	g := m.grid()
	var cv boardColView
	for _, c := range m.boardV.cols {
		if c.col == boardInProgress {
			cv = c
		}
	}
	titles := map[string]bool{}
	for _, it := range m.board.Cols[boardInProgress] {
		titles[Preview(nowScrub(it.Cards[0].Row.Subject))] = true
	}
	more = -1
	for y := 0; y < g.h; y++ {
		row := []rune(g.rowText(y))
		if len(row) < 2+cv.x+cv.w {
			continue
		}
		cell := string(row[1+cv.x : 1+cv.x+cv.w]) // the panel's frame is the first cell
		for _, w := range strings.Fields(cell) {
			if titles[w] {
				shown = append(shown, w)
			}
		}
		if mm := moreLine.FindStringSubmatch(cell); mm != nil {
			more, _ = strconv.Atoi(mm[1])
		}
	}
	return shown, more
}

func TestBoardMoreLineCountsHidden(t *testing.T) {
	pinLocal(t)
	m, _ := boardShell(t, 160, 45, manyWorking(40))
	shown, more := inProgress(t, m)
	if len(shown) == 0 || more < 0 {
		t.Fatalf("shown %v, more %d", shown, more)
	}
	// every entry of the column, page-NN or not, drawn or counted once
	hidden := map[string]bool{}
	for _, it := range m.board.Cols[boardInProgress] {
		hidden[it.Cards[0].Row.Key] = true
	}
	g := m.grid().plain()
	for k := range hidden {
		if c, _ := m.boardCardOf(k); strings.Contains(g, " "+Preview(nowScrub(c.Row.Subject))+" ") {
			delete(hidden, k)
		}
	}
	if more != len(hidden) {
		t.Errorf("↓ %d more with %d entries not drawn", more, len(hidden))
	}
	m = keys(t, m, 'G') // the last card: nothing below, no ↓ line
	if _, more := inProgress(t, m); more >= 0 {
		t.Errorf("at the end, ↓ %d more is still drawn", more)
	}
}

func TestBoardPageMovesByTheCardsInView(t *testing.T) {
	pinLocal(t)
	m, _ := boardShell(t, 160, 45, manyWorking(40))
	if !m.selectCardKey("task:page-01") {
		t.Fatal("no page-01")
	}
	m = keys(t, m, tea.Key{Code: tea.KeyHome}) // the column's first card, the oldest
	first := m.lists.now.Selected()
	shown, _ := inProgress(t, m)
	if len(shown) < 2 {
		t.Fatalf("fixture: %v in view", shown)
	}
	m = keys(t, m, tea.Key{Code: tea.KeyPgDown})
	// a page: the card as many entries down as the column draws
	items := m.board.Cols[boardInProgress]
	at := func(key string) int {
		for i, it := range items {
			if it.Cards[0].Row.Key == key {
				return i
			}
		}
		return -1
	}
	if got, want := at(m.lists.now.Selected()), at(first)+len(shown); got != want {
		t.Errorf("PgDn from entry %d selects entry %d, want %d (%d in view)", at(first), got, want, len(shown))
	}
	after, _ := inProgress(t, m)
	if after[0] == shown[0] {
		t.Errorf("PgDn kept the same first card %s in view", after[0])
	}
	m = keys(t, m, tea.Key{Code: tea.KeyPgUp})
	if sel := m.lists.now.Selected(); sel != first {
		t.Errorf("PgUp after PgDn selects %q, want %s", sel, first)
	}
}

// PgDn in In progress leaves the other long column where it was (foureyes, on
// r3-pr7-scroll: the acceptance test reads an empty one).
func TestPgDnLeavesTheOtherColumns(t *testing.T) {
	pinLocal(t)
	m, _ := boardShell(t, 236, 45, func(s *snapshot) {
		manyWorking(40)(s)
		for i := range 40 {
			at := shellNow.Add(-time.Duration(i+1) * time.Minute)
			s.board[fmt.Sprintf("rev-%02d", i+1)] = bus.BoardEntry{Owner: fmt.Sprintf("rv%02d", i), State: "review", Updated: at.Unix(),
				Request: &bus.RequestInfo{ID: msID(at), From: "master", Target: fmt.Sprintf("rv%02d", i), CreatedAt: at.UnixMilli(), AcceptedAt: at.UnixMilli()}}
		}
	})
	m.ui.now.open = map[string]bool{} // same-state cards fold into one row: unfold them
	for _, items := range m.board.Cols {
		for _, it := range items {
			if it.group() {
				m.ui.now.open[boardGroupKey(it)] = true
			}
		}
	}
	m.refresh()
	if !m.selectCardKey("task:page-01") {
		t.Fatal("no page-01")
	}
	m = keys(t, m, tea.Key{Code: tea.KeyHome})
	tops := func(m Model) (own int, others string, long bool) {
		for _, c := range m.boardV.cols {
			if c.col == m.ui.now.col {
				own = c.top
				continue
			}
			long = long || len(c.rows) > c.vis+2
			others += fmt.Sprint(c.col, ":", c.top, " ")
		}
		return
	}
	own, others, long := tops(m)
	if !long {
		t.Fatal("fixture: no other column to page")
	}
	m = keys(t, m, tea.Key{Code: tea.KeyPgDown})
	if o, oth, _ := tops(m); o == own || oth != others {
		t.Errorf("own %d to %d, others %q to %q", own, o, others, oth)
	}
}
