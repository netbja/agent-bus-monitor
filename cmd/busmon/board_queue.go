package main

import (
	"fmt"
	"strconv"
	"strings"
)

// The Queue drawer (board-v3-plan §4): b.Queued and b.Other, moved out of
// In progress into a drawer under the Board's columns. Collapsed, one line;
// open, about 40 % of the Board's rows; maximized, the columns keep their
// header and one card. A queued or other card with an item stays drawn in
// In progress (the lift rule, board_model.go), and is counted there.

// queueMode is the drawer's height: Q cycles it.
type queueMode uint8

const (
	queueClosed queueMode = iota
	queueOpen
	queueMax
)

func (q queueMode) String() string { return [...]string{"collapsed", "open", "maximized"}[q] }

// queueFilter is the drawer's filter, only what the data has (§4): a
// requested request, a plan task waiting on another, a row with no stage.
// Requested, Waiting and Other open partition All.
type queueFilter uint8

const (
	queueAll queueFilter = iota
	queueRequested
	queueWaiting
	queueOther
	queueFilters
)

var queueFilterNames = [queueFilters]string{"All", "Requested", "Waiting", "Other open"}

// queueLineKey is the drawer's line as a list entry: collapsed, the one
// entry the focus in it selects.
const queueLineKey = "queue:line"

// Rows the columns keep (§4), headers and their rule included: open, two
// bordered cards; maximized, one.
const (
	boardColsOpenMin = 2 + 2*cardRows
	boardColsMaxRows = 2 + cardRows
	cardRows         = 5 // a bordered card: its top, two lines, its bottom, and the strip line under it
)

// queueLine is one drawn row of the drawer: its line and its card's key
// ("" for the title, the header and a blank).
type queueLine struct {
	line Line
	key  string
}

// queueRows are the drawer's cards for filter f, in the build's order:
// the queued ones (requests and plan tasks), then the other open ones.
func queueRows(b boardModel, f queueFilter) []boardCard {
	var out []boardCard
	for _, c := range b.Queued {
		plan := strings.HasPrefix(c.Row.Key, "plan:")
		if f == queueAll || f == queueWaiting && plan || f == queueRequested && !plan {
			out = append(out, c)
		}
	}
	if f == queueAll || f == queueOther {
		out = append(out, b.Other...)
	}
	return out
}

// queueHas: the drawer has something to draw or to name.
func queueHas(b boardModel) bool { return len(b.Queued)+len(b.Other)+b.Lifted > 0 }

// queueState is a drawer row's state word: a queued plan task waits on
// another, a queued request is requested, an other-open row says its state.
func queueState(c boardCard) string {
	switch {
	case strings.HasPrefix(c.Row.Key, "plan:"):
		return "waiting"
	case c.Stage == placeQueued:
		return "requested"
	}
	word, _, _ := strings.Cut(c.Row.State, " ")
	if word == "" {
		return "open"
	}
	return word
}

func queueStateRole(word string) Role {
	if word == "waiting" {
		return RoleAttention
	}
	return boardStateRole(word)
}

// queueClosedLine is the collapsed drawer's line: "▸ Queue · 17 queued · 3
// other open", then the cards lifted into In progress, so none seems lost.
func queueClosedLine(b boardModel, w int, focused bool) Line {
	role := RoleDim
	if focused {
		role = RoleAccent
	}
	words := fmt.Sprintf(" %s %d queued %s %d other open", GlyphNone, len(b.Queued), GlyphNone, len(b.Other))
	if b.Lifted > 0 {
		words += fmt.Sprintf(" %s %d in In progress", GlyphNone, b.Lifted)
	}
	l := Line{{Text: GlyphChoiceR + " ", Role: role}, {Text: "Queue", Role: RoleText, Bold: true}, {Text: words, Role: RoleMuted}}
	if focused {
		l = append(l, Seg{Text: "   enter or Q opens", Role: RoleDim})
	}
	return FitLine(l, w)
}

// queueTitle is the open drawer's first line: its name, then each filter
// and its count, the active one bracketed.
func queueTitle(b boardModel, f queueFilter, w int, focused bool) Line {
	role := RoleDim
	if focused {
		role = RoleAccent
	}
	l := Line{{Text: GlyphDown + " ", Role: role}, {Text: "Queue", Role: RoleText, Bold: true}}
	for i, name := range queueFilterNames {
		n := strconv.Itoa(len(queueRows(b, queueFilter(i))))
		if queueFilter(i) == f {
			l = append(l, Seg{Text: "  [ " + name + " " + n + " ]", Role: RoleAccent, Bold: true})
			continue
		}
		l = append(l, Seg{Text: "  " + name + " " + n, Role: RoleMuted})
	}
	if b.Lifted > 0 {
		l = append(l, Seg{Text: fmt.Sprintf("  %s %d in In progress", GlyphNone, b.Lifted), Role: RoleDim})
	}
	return FitLine(l, w)
}

// queueCols are the table's widths in w cells: a bar, then Task, Agent,
// State and Waiting for, a cell between.
func queueCols(w int) (task, agent, state, wait int) {
	agent, state = 12, 11
	rest := max(0, w-1-agent-state-3)
	task = rest * 55 / 100
	return task, agent, state, max(0, rest-task)
}

// queueHeader is the table's header, the position "3/17" at its right.
func queueHeader(w, sel, n int) Line {
	tw, aw, sw, ww := queueCols(w)
	pos := ""
	if n > 0 {
		pos = strconv.Itoa(sel+1) + "/" + strconv.Itoa(n)
	}
	text := " " + Fit("Task", tw) + " " + Fit("Agent", aw) + " " + Fit("State", sw) + " " + Fit("Waiting for", max(0, ww-Width(pos)-1))
	l := Line{{Text: text, Role: RoleMuted}}
	return FitLine(append(l, Seg{Text: strings.Repeat(" ", max(0, w-l.Width()-Width(pos))) + pos, Role: RoleMuted}), w)
}

// queueRow is one card's table row, its words cut safely.
func queueRow(c boardCard, w int) Line {
	tw, aw, sw, ww := queueCols(w)
	word := queueState(c)
	wait := c.Row.Blocker
	if wait == "" {
		wait = GlyphDash
	}
	return FitLine(Line{
		{Text: " " + Fit(Preview(nowScrub(c.Row.Subject)), tw) + " ", Role: RoleText},
		{Text: Fit(Preview(c.Owner), aw) + " ", Role: RoleMuted},
		{Text: Fit(word, sw) + " ", Role: queueStateRole(word)},
		{Text: Fit(Preview(nowScrub(wait)), ww), Role: RoleAccent},
	}, w)
}

// queueLines are the drawer's h lines in w cells for its mode: collapsed
// its line; else its title, the table's header and the rows from its
// scroll top, the selected one in view. top is the rows' new scroll top.
func queueLines(b boardModel, u nowUI, sel string, w, h int, focused bool) (out []queueLine, top int) {
	if h <= 0 {
		return nil, u.qTop
	}
	if u.queue == queueClosed {
		return []queueLine{{line: queueClosedLine(b, w, focused), key: queueLineKey}}, u.qTop
	}
	rows := queueRows(b, u.qFilter)
	out = []queueLine{{line: queueTitle(b, u.qFilter, w, focused), key: queueLineKey}}
	if h == 1 {
		return out, u.qTop
	}
	at := -1
	for i, c := range rows {
		if c.Row.Key == sel {
			at = i
		}
	}
	out = append(out, queueLine{line: queueHeader(w, max(at, 0), len(rows))})
	room := h - 2
	top = clamp(u.qTop, 0, max(0, len(rows)-room))
	if at >= 0 && at < top {
		top = at
	}
	if at >= top+room && room > 0 {
		top = at - room + 1
	}
	if len(rows) == 0 && room > 0 {
		out = append(out, queueLine{line: Line{{Text: " nothing here", Role: RoleDim}}})
	}
	for i := top; i < len(rows) && i < top+room; i++ {
		out = append(out, queueLine{line: queueRow(rows[i], w), key: rows[i].Row.Key})
	}
	return out, top
}

// queueHeights splits avail rows between the columns and the drawer for
// mode q (§4): collapsed one line; open about 40 %, the columns keeping
// boardColsOpenMin; maximized, the columns boardColsMaxRows. Below
// boardColsMaxRows and a line, the columns keep every row: one whole card
// first, no drawer drawn.
func queueHeights(q queueMode, avail int) (cols, drawer int) {
	if avail <= boardColsMaxRows {
		return avail, 0
	}
	switch q {
	case queueOpen:
		cols = max(boardColsOpenMin, avail-avail*40/100)
	case queueMax:
		cols = boardColsMaxRows
	default:
		cols = avail - 1
	}
	cols = clamp(cols, 3, avail-1)
	return cols, avail - cols
}

// queueItems are the list's entries while the drawer has the focus:
// collapsed its line, else its rows (its line when it has none).
func queueItems(lines []queueLine, mode queueMode) []ListItem {
	var items []ListItem
	for _, l := range lines {
		if l.key == "" || (l.key == queueLineKey && mode != queueClosed) {
			continue
		}
		items = append(items, ListItem{Key: l.key, Line: l.line, Selectable: true})
	}
	if len(items) == 0 {
		items = []ListItem{{Key: queueLineKey, Selectable: true}}
	}
	return items
}

// queueOf is the drawer's card keyed key, and the filter that shows it.
func queueOf(b boardModel, key string) (queueFilter, bool) {
	for f := queueRequested; f < queueFilters; f++ {
		for _, c := range queueRows(b, f) {
			if c.Row.Key == key {
				return f, true
			}
		}
	}
	return 0, false
}

// queueCycle steps the drawer: collapsed → open (the focus in it) →
// maximized → collapsed (the focus back on the columns).
func (m *Model) queueCycle() {
	u := &m.ui.now
	if !queueHas(m.boardShown(parseBoardFilter(u.filter))) {
		m.ui.flash, m.ui.flashErr = "the queue is empty: nothing requested, waiting or other open", false
		return
	}
	switch u.queue {
	case queueClosed:
		u.queue = queueOpen
		m.queueFocus(true)
	case queueOpen:
		u.queue = queueMax
		m.queueFocus(true)
	default:
		u.queue = queueClosed
		m.queueFocus(false)
	}
	m.refresh()
}

// queueFocus moves the focus into the drawer or back on the columns, each
// keeping its own selection.
func (m *Model) queueFocus(in bool) {
	u := &m.ui.now
	if u.qFocus == in {
		return
	}
	l := &m.lists.now
	if in {
		if u.sel == nil {
			u.sel = map[boardCol]string{}
		}
		u.sel[u.col] = l.Selected()
		l.sel = u.qSel
	} else {
		u.qSel = l.Selected()
		l.sel = u.sel[u.col]
		u.selKey = l.sel
	}
	u.qFocus = in
	u.moved = false
}

// queueStepFilter moves the drawer's filter to the next or previous one,
// wrapping; the drawer collapsed, it says how to open it.
func (m *Model) queueStepFilter(next bool) {
	u := &m.ui.now
	if u.queue == queueClosed {
		m.ui.flash, m.ui.flashErr = "Q opens the queue; [ ] then change its filter", false
		return
	}
	d := queueFilters - 1
	if next {
		d = 1
	}
	u.qFilter = (u.qFilter + d) % queueFilters
	m.refresh()
}

// queueKey is a Board key the drawer takes: Q, [ ], and with the focus in
// it ← →, esc, enter on its line, k above its first row; done false when
// the key is the columns'.
func (m *Model) queueKey(act Action) bool {
	u := &m.ui.now
	l := &m.lists.now
	switch act {
	case ActQueue:
		m.queueCycle()
		return true
	case ActQueueNext, ActQueuePrev:
		m.queueStepFilter(act == ActQueueNext)
		return true
	case ActDown: // j past the columns' bottom: the drawer's line (§2.6)
		if u.qFocus || u.gone != "" || l.selIdx < l.lastSelectable() || !queueHas(m.boardShown(parseBoardFilter(u.filter))) {
			return false
		}
		m.queueFocus(true)
		m.refresh()
		return true
	}
	if !u.qFocus {
		return false
	}
	switch act {
	case ActColPrev, ActColNext:
		m.queueStepFilter(act == ActColNext)
		return true
	case ActEscape:
		m.queueFocus(false)
		m.refresh()
		return true
	case ActUp:
		if l.selIdx > l.nearestSelectable(0) {
			return false
		}
		m.queueFocus(false)
		m.refresh()
		return true
	case ActOpen, ActNowFold:
		if l.Selected() != queueLineKey {
			return false
		}
		if u.queue == queueClosed {
			m.queueCycle()
		}
		return true
	}
	return false
}
