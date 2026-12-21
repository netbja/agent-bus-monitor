package main

import (
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/netbja/agent-bus-monitor/bus"
)

// board-v3-plan §4, step B4: the Queue drawer under the Board's columns.

// queueSnap is nowReadSnap (four plan tasks waiting on another) plus two
// requested requests and one replied (no stage: other open); edit, when not
// nil, changes it before the requests are derived from the board.
func queueSnap(edit func(*snapshot)) snapshot {
	snap := nowReadSnap(shellNow)
	req := func(task, owner, state string, ago time.Duration) {
		at := shellNow.Add(-ago)
		snap.board[task] = bus.BoardEntry{Owner: owner, State: state, Updated: at.Unix(),
			Request: &bus.RequestInfo{ID: msID(at), From: "master", Target: owner, CreatedAt: at.UnixMilli()}}
	}
	req("req-a", "coder2", "requested", 10*time.Minute)
	req("req-b", "docs", "requested", 5*time.Minute)
	req("rep-x", "docs", "replied", 30*time.Minute)
	if edit != nil {
		edit(&snap)
	}
	snap.requests = boardRequests(snap.board)
	return snap
}

func queueShell(t *testing.T, w, h int, edit func(*snapshot)) Model {
	t.Helper()
	m := fixtureShell(t, w, h)
	m.cfg.settings.NoReplyAfter, m.cfg.settings.NoAcceptAfter = 2*time.Hour, 30*time.Minute
	return keys(t, step(t, m, pollMsg{snap: queueSnap(edit), at: shellNow}), '1')
}

// queueKeys are the drawer's drawn rows' keys, in order.
func queueKeys(m Model) []string {
	var out []string
	for _, r := range m.boardV.queue {
		if r.key != "" && r.key != queueLineKey {
			out = append(out, r.key)
		}
	}
	return out
}

// queueText is the drawer's drawn lines as plain text.
func queueText(m Model) string {
	var out []string
	for _, r := range m.boardV.queue {
		out = append(out, plainOf(r.line))
	}
	return strings.Join(out, "\n")
}

// A queued card with an ask is drawn in In progress, the drawer collapsed:
// the lift rule (§4); the drawer's line names it, and it is no drawer row.
func TestQueueLiftRule(t *testing.T) {
	pinLocal(t)
	m := queueShell(t, 160, 45, func(s *snapshot) { s.asks = askOn("req-a", "1700000000000-0") })
	if m.ui.now.queue != queueClosed {
		t.Fatalf("the drawer is %v by default, want collapsed", m.ui.now.queue)
	}
	if col := boardColText(m, boardInProgress); !strings.Contains(col, "req-a") {
		t.Fatalf("req-a with an ask is not drawn in In progress:\n%s", col)
	}
	line := queueText(m)
	if !strings.Contains(line, GlyphChoiceR+" Queue") || !strings.Contains(line, "1 in In progress") {
		t.Errorf("the collapsed line does not name the lifted card: %q", line)
	}
	m = keys(t, m, 'Q')
	if slices.Contains(queueKeys(m), "task:req-a") {
		t.Errorf("the lifted card is also a drawer row: %v", queueKeys(m))
	}
}

// The other path into the lift rule: an other-open card with an item.
func TestQueueLiftRuleOtherOpen(t *testing.T) {
	pinLocal(t)
	m := queueShell(t, 160, 45, func(s *snapshot) { s.asks = askOn("rep-x", "1700000000000-0") })
	if col := boardColText(m, boardInProgress); !strings.Contains(col, "rep-x") {
		t.Fatalf("rep-x with an ask is not drawn in In progress:\n%s", col)
	}
	if line := queueText(m); !strings.Contains(line, "0 other open") || !strings.Contains(line, "1 in In progress") {
		t.Errorf("the collapsed line does not name the lifted card: %q", line)
	}
	m = keys(t, m, 'Q', 'Q')
	if slices.Contains(queueKeys(m), "task:rep-x") {
		t.Errorf("the lifted card is also a drawer row: %v", queueKeys(m))
	}
}

// Each card is counted once, where it is drawn (§4): the three columns'
// counts plus the drawer's rows equal the distinct card keys the build
// placed; each filter's count is its rows.
func TestQueueCountsEachCardOnce(t *testing.T) {
	pinLocal(t)
	m := queueShell(t, 160, 45, func(s *snapshot) { s.asks = askOn("req-a", "1700000000000-0") })
	m = keys(t, m, 'Q', 'Q') // maximized: every row drawn
	placed := map[string]bool{}
	for c, items := range m.board.Cols {
		if boardCol(c) == boardDone { // not shown: d shows it
			continue
		}
		for _, it := range items {
			for _, c := range it.Cards {
				placed[c.Row.Key] = true
			}
		}
	}
	for _, c := range append(append([]boardCard(nil), m.board.Queued...), m.board.Other...) {
		placed[c.Row.Key] = true
	}
	n := len(queueKeys(m))
	for _, c := range []boardCol{boardInProgress, boardReview, boardBlocked} {
		n += m.boardV.counts[c]
	}
	if n != len(placed) {
		t.Errorf("columns' counts plus drawer rows = %d, distinct cards placed = %d", n, len(placed))
	}
	for f := range queueFilters {
		m.ui.now.qFilter = queueFilter(f)
		m.refresh()
		rows := len(queueKeys(m))
		if want := queueFilterNames[f] + " " + strconv.Itoa(rows); !strings.Contains(queueText(m), want) {
			t.Errorf("filter %s: its count is not its %d rows:\n%s", queueFilterNames[f], rows, queueText(m))
		}
	}
}

// Each filter shows only its rows, and the three partition All.
func TestQueueFilters(t *testing.T) {
	pinLocal(t)
	m := keys(t, queueShell(t, 160, 45, nil), 'Q', 'Q') // maximized: every row drawn
	want := map[queueFilter][]string{
		queueRequested: {"task:notes-tidy", "task:req-a", "task:req-b"},
		queueWaiting:   {"plan:cleaning-6-wake", "plan:cleaning-7-autopark", "plan:cleaning-8-retire", "plan:code-intel-3"},
		queueOther:     {"task:rep-x"},
	}
	var all []string
	for f := queueAll; f < queueFilters; f++ {
		m.ui.now.qFilter = f
		m.refresh()
		got := queueKeys(m)
		if f == queueAll {
			all = got
			continue
		}
		if !sameSet(got, want[f]) {
			t.Errorf("filter %s: rows %v, want %v", queueFilterNames[f], got, want[f])
		}
	}
	var union []string
	for _, keys := range want {
		union = append(union, keys...)
	}
	if !sameSet(all, union) {
		t.Errorf("All: %v, want the three filters' rows %v", all, union)
	}
}

func sameSet(a, b []string) bool {
	x, y := slices.Clone(a), slices.Clone(b)
	slices.Sort(x)
	slices.Sort(y)
	return slices.Equal(x, y)
}

// Q cycles the drawer: collapsed → open (the focus in it) → maximized →
// collapsed (the focus back on the columns).
func TestQueueQCyclesModes(t *testing.T) {
	pinLocal(t)
	m := queueShell(t, 160, 45, nil)
	for _, want := range []struct {
		mode  queueMode
		focus bool
	}{{queueOpen, true}, {queueMax, true}, {queueClosed, false}} {
		m = keys(t, m, 'Q')
		if m.ui.now.queue != want.mode || m.ui.now.qFocus != want.focus {
			t.Fatalf("Q: mode %v focus %v, want %v %v", m.ui.now.queue, m.ui.now.qFocus, want.mode, want.focus)
		}
	}
	// Q is the drawer's on the Board only: on Plan it does nothing, in the
	// line it is a letter.
	m = keys(t, m, '2', 'Q')
	if m.ui.now.queue != queueClosed {
		t.Errorf("Q on Plan opened the drawer")
	}
	m = keys(t, m, '1', 'i', 'Q')
	if m.ui.now.queue != queueClosed || !strings.HasSuffix(m.ui.edit, "Q") {
		t.Errorf("Q in the line: mode %v, line %q", m.ui.now.queue, m.ui.edit)
	}
}

// [ ] change the filter with the drawer drawn; with the Queue focused ← →
// do too, while with a column focused ← → still move columns.
func TestQueueFilterKeys(t *testing.T) {
	pinLocal(t)
	m := queueShell(t, 160, 45, nil)
	m = keys(t, m, kRight)
	if m.ui.now.col != boardReview || m.ui.now.qFilter != queueAll {
		t.Fatalf("→ on a column: column %v filter %v", m.ui.now.col, m.ui.now.qFilter)
	}
	m = keys(t, m, kLeft, 'Q') // the drawer open, its focus
	for _, c := range []struct {
		key  any
		want queueFilter
	}{{']', queueRequested}, {']', queueWaiting}, {'[', queueRequested}, {kRight, queueWaiting}, {kRight, queueOther}, {kRight, queueAll}, {kLeft, queueOther}} {
		m = keys(t, m, c.key)
		if m.ui.now.qFilter != c.want || m.ui.now.col != boardInProgress {
			t.Fatalf("%v: filter %v column %v, want %v on In progress", c.key, m.ui.now.qFilter, m.ui.now.col, c.want)
		}
	}
	m = keys(t, m, kEsc) // the focus back on the columns, the drawer open
	if m.ui.now.qFocus || m.ui.now.queue != queueOpen {
		t.Fatalf("esc: focus %v mode %v", m.ui.now.qFocus, m.ui.now.queue)
	}
	m = keys(t, m, kRight, ']')
	if m.ui.now.col != boardReview || m.ui.now.qFilter != queueAll {
		t.Errorf("→ then ] with the columns focused: column %v filter %v", m.ui.now.col, m.ui.now.qFilter)
	}
}

// j past the columns' bottom reaches the drawer's line; k leaves it.
func TestQueueReachedByJ(t *testing.T) {
	pinLocal(t)
	m := queueShell(t, 160, 45, nil)
	m = keys(t, m, kEnd)
	m = keys(t, m, 'j')
	if !m.ui.now.qFocus || m.lists.now.Selected() != queueLineKey {
		t.Fatalf("j past the bottom: focus %v selected %q", m.ui.now.qFocus, m.lists.now.Selected())
	}
	m = keys(t, m, kEnter) // enter on the line opens the drawer
	if m.ui.now.queue != queueOpen || !m.ui.now.qFocus {
		t.Fatalf("enter on the line: mode %v focus %v", m.ui.now.queue, m.ui.now.qFocus)
	}
	m = keys(t, m, 'j')
	sel := m.lists.now.Selected()
	if !slices.Contains(queueKeys(m), sel) || queueKeys(m)[1] != sel {
		t.Fatalf("j in the drawer: selected %q, rows %v", sel, queueKeys(m))
	}
	if !strings.Contains(drawerFlat(m), strings.TrimPrefix(strings.TrimPrefix(sel, "plan:"), "task:")) {
		t.Errorf("the inspector does not follow the drawer's row %s:\n%s", sel, drawerFlat(m))
	}
	m = keys(t, m, 'k', 'k')
	if m.ui.now.qFocus || m.ui.now.col != boardInProgress {
		t.Errorf("k past the drawer's top: focus %v column %v", m.ui.now.qFocus, m.ui.now.col)
	}
}

// A poll that adds a queued row does not move the cursor, in the drawer or
// in the columns.
func TestQueuePollKeepsCursor(t *testing.T) {
	pinLocal(t)
	m := keys(t, queueShell(t, 160, 45, nil), 'Q', 'j', 'j')
	sel := m.lists.now.Selected()
	if !strings.HasPrefix(sel, "plan:") && !strings.HasPrefix(sel, "task:") {
		t.Fatalf("no drawer row selected: %q", sel)
	}
	more := func(s *snapshot) {
		at := shellNow.Add(-20 * time.Minute) // older than req-a, under board.no_accept_after (a mark lifts it)
		s.board["req-new"] = bus.BoardEntry{Owner: "coder", State: "requested", Updated: at.Unix(),
			Request: &bus.RequestInfo{ID: msID(at), From: "master", Target: "coder", CreatedAt: at.UnixMilli()}}
	}
	m = step(t, m, pollMsg{snap: queueSnap(more), at: shellNow})
	if !slices.ContainsFunc(m.lists.now.items, func(it ListItem) bool { return it.Key == "task:req-new" }) {
		t.Fatalf("the poll's queued row is not in the drawer: %v", m.lists.now.items)
	}
	if got := m.lists.now.Selected(); got != sel || m.ui.now.qSel != sel {
		t.Errorf("the poll moved the drawer's cursor: %q, was %q", got, sel)
	}
	m = keys(t, m, kEsc)
	colSel := m.lists.now.Selected()
	m = step(t, m, pollMsg{snap: queueSnap(func(s *snapshot) {
		more(s)
		at := shellNow.Add(-25 * time.Minute)
		s.board["req-newer"] = bus.BoardEntry{Owner: "coder", State: "requested", Updated: at.Unix(),
			Request: &bus.RequestInfo{ID: msID(at), From: "master", Target: "coder", CreatedAt: at.UnixMilli()}}
	}), at: shellNow})
	if got := m.lists.now.Selected(); got != colSel || m.ui.now.qFocus {
		t.Errorf("the poll moved the columns' cursor: %q, was %q (focus in the drawer %v)", got, colSel, m.ui.now.qFocus)
	}
}

// The drawer's modes keep the columns' least rows at 120×35: collapsed one
// line; open about 40 %, the columns two cards at least; maximized, the
// columns their header and one card.
func TestQueueModesKeepColumnRows(t *testing.T) {
	pinLocal(t)
	m := queueShell(t, 120, 35, nil)
	total := m.boardV.boardH + len(m.boardV.queue)
	if len(m.boardV.queue) != 1 {
		t.Fatalf("collapsed: %d drawer lines, want 1", len(m.boardV.queue))
	}
	m = keys(t, m, 'Q')
	if h := m.boardV.boardH; h < boardColsOpenMin || h+len(m.boardV.queue) != total || len(m.boardV.queue) < 3 {
		t.Errorf("open: columns %d rows (least %d), drawer %d, of %d", h, boardColsOpenMin, len(m.boardV.queue), total)
	}
	m = keys(t, m, 'Q')
	// the drawer's room is the rest: its title, its header and every row
	// it has, as many as fit (two-line cards leave it more than it holds)
	rows := 2 + len(queueRows(m.board, m.ui.now.qFilter))
	if h := m.boardV.boardH; h != boardColsMaxRows || len(m.boardV.queue) != min(total-h, rows) {
		t.Errorf("maximized: columns %d rows (want %d), drawer %d (%d rows), of %d", h, boardColsMaxRows, len(m.boardV.queue), rows, total)
	}
	plain := m.grid().plain()
	for _, w := range []string{"Task", "Agent", "State", "Waiting for", "cleaning-5"} {
		if !strings.Contains(plain, w) {
			t.Errorf("the maximized drawer lacks %q:\n%s", w, plain)
		}
	}
}

// Each row's state word is drawn, readable with no colour (§2.3).
func TestQueueStateWordsWithoutColour(t *testing.T) {
	pinLocal(t)
	withPalette(t, "dark", true, 0)
	m := keys(t, queueShell(t, 160, 45, nil), 'Q', 'Q')
	plain := m.grid().plain()
	for _, w := range []string{"requested", "waiting", "replied", GlyphDown + " Queue", "[ All 8 ]"} {
		if !strings.Contains(plain, w) {
			t.Errorf("the no-colour drawing lacks %q:\n%s", w, plain)
		}
	}
}
