package main

// ListItem is one row of a list. Key identifies it across refreshes (the
// selection and the wheel anchor follow keys, never indexes); a non-selectable
// item (a day separator, a section header, a continuation line) is drawn but
// skipped by every movement.
type ListItem struct {
	Key        string
	Line       Line
	Selectable bool
	Expanded   bool // its text is open below it: the gutter shows ▼, not ▶
	// Wide is drawn from the gutter's first cell, over the whole inside: a
	// line that carries its own mark (the Plan's headers and folds,
	// views-redesign §4.2); no selection marker is drawn for it.
	Wide bool
	// Page: Enter on this open row opens its page, not a fold (Now's open
	// row, now-tab-readability: "full history on Enter").
	Page bool
}

// listGutter is the column every row reserves on its left for the selection
// marker, so builders can lay a row out in a fixed width (panel width − 4).
const listGutter = 2

// listRowW is the width a list's rows are drawn at in a panel of rect r:
// its frame and the gutter out.
func listRowW(r Rect) int { return max(0, r.W-2-listGutter) }

// listState is busmon's one selectable, scrolling list (For you, Agents,
// Activity, Board, Requests and the picker): keyed selection, tail mode, the
// wheel's anchor, clicks and the scrollbar track. rect and focused are the
// frame's place and focus, set by the owner before drawing or a click.
type listState struct {
	rect         Rect
	focused      bool
	header       Line
	fixed        []Line // fixed lines over the header, inside the frame (master's line, the Flow line: busmon-future §4.1, §5)
	title, label Line
	footer       Line // words on the frame's bottom border (the Board's actions, views-redesign §3)
	hue          Role // the frame's colour (panelHue)
	items        []ListItem
	sel          string
	selIdx       int // index of sel at the last SetItems/move, for a departed key
	top          int
	anchor       string // keyed item the anchored viewport is pinned to; "" = follow
	anchorOff    int    // rows between that item and the top row; below 0, the item is under it (setLine)
	tail, live   bool
	// noFollow is display.follow off (palette spec §8.3): a tail list never
	// turns live; jump is an End/G (or the start) to do at the next draw:
	// the newest rows shown once, then held there while items arrive.
	noFollow, jump bool
	keep           int // rows after the selection kept in view with it (the shell's expansion), in every mode
	onChange       func(key string, live bool)
	lastSeen       string // the last item drawn while live (holdSelection)
	onOpen         func(key string)
	bottom         int  // rows kept under the items, inside the frame, for the caller to draw (the Plan tab's detail)
	right          int  // columns kept at the items' right, inside the frame, for the caller to draw (the Plan's inspector, board-v3-plan §5.2)
	noScroll       bool // the caller draws and scrolls the inside (the Board): no scrollbar on the frame
	bare           bool // no frame: the title is its first line, the rows go to its last (the agents' strip), the selection drawn with the focus only
}

func (l *listState) SetHeader(h Line) { l.header = h }

// SetTop sets the fixed lines drawn inside the frame over the header; they
// never scroll, and give way when the frame keeps fewer than two item rows.
func (l *listState) SetTop(lines []Line) { l.fixed = lines }

// shownTop is how many of the top lines the frame draws: all, or none when
// they would leave fewer than two item rows.
func (l *listState) shownTop() int {
	inner := l.rect.H - 2
	if l.showHeader() {
		inner--
	}
	if inner-len(l.fixed) < 2 {
		return 0
	}
	return len(l.fixed)
}

// SetBottom keeps n rows under the items, inside the frame, for the caller
// to draw (BottomRect); the items scroll above them.
func (l *listState) SetBottom(n int) { l.bottom = max(0, n) }

// BottomRect is the rows SetBottom kept: inside the frame, under the items;
// zero height when none, or when the frame has no room for them.
func (l *listState) BottomRect() Rect {
	x, y, w, h := l.inner()
	full := l.rect.H - 2 // inner()'s height before it takes the kept rows: the same clamp (foureyes)
	if l.showHeader() {
		full--
	}
	b := min(l.bottom, max(full, 0))
	if b <= 0 || w <= 0 {
		return Rect{}
	}
	return Rect{x, y + h, w, b}
}

// SetRight keeps n columns at the items' right, inside the frame, for the
// caller to draw (RightRect); the items are drawn in what is left.
func (l *listState) SetRight(n int) { l.right = max(0, n) }

// RightRect is the columns SetRight kept: inside the frame, beside the
// items, from the first item row to the frame's last inner row; zero width
// when none, or when the frame has no room for them.
func (l *listState) RightRect() Rect {
	x, y, w, h := l.inner()
	if l.right <= 0 || w <= 0 || h <= 0 {
		return Rect{}
	}
	return Rect{x + w, y, min(l.right, l.rect.W-2), h + min(l.bottom, max(l.rect.H-2, 0))}
}

func (l *listState) SetFrame(title, label Line) { l.title, l.label = title, label }

// SetFooter puts words on the frame's bottom border, left; nil: none.
func (l *listState) SetFooter(f Line) { l.footer = f }

// SetHue gives the list's frame its panel colour.
func (l *listState) SetHue(r Role) { l.hue = r }

func (l *listState) SetOnChange(f func(key string, live bool)) { l.onChange = f }

func (l *listState) SetOnOpen(f func(key string)) { l.onOpen = f }

func (l *listState) Selected() string { return l.sel }

func (l *listState) Live() bool { return l.tail && l.live }

// SetTail turns tail mode on (starting live) or off.
func (l *listState) SetTail(on bool) {
	l.tail, l.live = on, on
	if on {
		l.sel = ""
	}
}

// SetItems replaces the content. The selection is kept by key; a departed key
// moves the selection to the selectable item now at its former index.
func (l *listState) SetItems(items []ListItem) {
	l.items = items
	if l.sel == "" {
		return
	}
	if i := l.index(l.sel); i >= 0 {
		l.selIdx = i
		return
	}
	prev := l.sel
	l.sel = ""
	if len(items) > 0 {
		i := min(l.selIdx, len(items)-1)
		if j := l.nearestSelectable(i); j >= 0 {
			l.sel, l.selIdx = items[j].Key, j
		}
	}
	if l.sel != prev {
		l.changed()
	}
}

// SetItemsKeepLine is SetItems keeping the selected row on its screen line
// (busmon-three-tabs §4.7): rows that come or go above it shift the
// viewport, clamped to the list's ends; a departed key falls back as
// SetItems does.
func (l *listState) SetItemsKeepLine(items []ListItem) {
	line, had := 0, false
	if i := l.index(l.sel); i >= 0 && l.anchor == "" && !l.Live() {
		line, had = i-l.top, true
	}
	l.SetItems(items)
	if i := l.index(l.sel); had && i >= 0 {
		l.top = max(0, min(i-line, len(l.items)-l.rows()))
	}
}

// lineOf is the item key's line in the viewport as the next draw places it,
// from 0 (outside it when the item is scrolled away); false with no such item.
func (l *listState) lineOf(key string) (int, bool) {
	l.viewport()
	i := l.index(key)
	return i - l.top, i >= 0
}

// setLine scrolls the item key onto that line (board-plan-chat-r3 §1.5: what
// folds above an opened row shrinks the scroll), the draw still following the
// selection. pin holds it there too: the scroll stays, the selection in view
// or not, until the selection moves or the wheel turns.
func (l *listState) setLine(key string, line int, pin bool) {
	i := l.index(key)
	if i < 0 {
		return
	}
	l.top = i - line
	if pin {
		l.anchor, l.anchorOff = key, -line
	}
}

// Select selects key (ignored when absent or not selectable) and returns the
// viewport to follow-selection.
func (l *listState) Select(key string) {
	i := l.index(key)
	if i < 0 || !l.items[i].Selectable {
		return
	}
	l.setSel(i)
}

// Resume returns a tail-mode list to live: no selection, last rows shown.
// With follow off it is a jump instead: the newest rows once, not live.
func (l *listState) Resume() {
	if l.tail && l.noFollow {
		l.sel, l.live, l.anchor, l.jump = "", false, "", true
		l.changed()
		return
	}
	if !l.tail || (l.live && l.sel == "") {
		return
	}
	l.sel, l.live, l.anchor = "", true, ""
	l.changed()
}

// SetFollow is display.follow: on, a tail list is live (as today); off, it
// leaves live and jumps once to the newest rows (answer d).
func (l *listState) SetFollow(on bool) {
	if l.noFollow == !on {
		return
	}
	l.noFollow = !on
	if !l.tail {
		return
	}
	if on {
		l.sel, l.live, l.anchor, l.jump = "", true, "", false
		l.changed()
		return
	}
	l.live, l.anchor, l.jump = false, "", l.sel == ""
	if l.sel != "" {
		l.setAnchor()
	}
	l.changed()
}

// Follows: display.follow is on (a tail list may be live).
func (l *listState) Follows() bool { return !l.noFollow }

// JumpPending: an End/G (or the start) with follow off, not drawn yet.
func (l *listState) JumpPending() bool { return l.jump }

// Pause leaves live in tail mode without selecting anything: the viewport
// stays where it is (anchored to its top item) while new items arrive below.
func (l *listState) Pause() {
	if !l.tail || !l.live {
		return
	}
	l.live = false
	l.setAnchor()
	l.changed()
}

// ClearSelection drops the selection without resuming live.
func (l *listState) ClearSelection() {
	if l.sel == "" {
		return
	}
	l.sel = ""
	l.changed()
}

// Scroll reports the viewport for the scrollbar and the frame label.
func (l *listState) Scroll() ScrollState {
	if l.noScroll {
		return ScrollState{}
	}
	return ScrollState{Total: len(l.items), Top: l.top, Visible: l.rows()}
}

// Move moves the selection by delta selectable items (PgUp/PgDn pass ±rows).
// With nothing selected it lands on the newest item in tail mode, else the first.
func (l *listState) Move(delta int) {
	if len(l.items) == 0 {
		return
	}
	cur := l.index(l.sel)
	if l.sel == "" || cur < 0 {
		if l.tail {
			l.setSel(l.lastSelectable())
		} else {
			l.setSel(l.nearestSelectable(0))
		}
		return
	}
	step, i := 1, cur
	if delta < 0 {
		step, delta = -1, -delta
	}
	for n := 0; n < delta; n++ {
		j := i + step
		for j >= 0 && j < len(l.items) && !l.items[j].Selectable {
			j += step
		}
		if j < 0 || j >= len(l.items) {
			break
		}
		i = j
	}
	// A3: moving down onto the newest item of a paused tail list resumes it
	// (the selection stays, as a selection made while live does).
	l.setSel(i)
	if step > 0 && l.tail && !l.live && !l.noFollow && i == l.lastSelectable() {
		l.live = true
		l.changed()
	}
}

// First selects the first selectable item.
func (l *listState) First() { l.setSel(l.nearestSelectable(0)) }

// Last selects the last item, or in tail mode returns to live.
func (l *listState) Last() {
	if l.tail {
		l.Resume()
		return
	}
	l.setSel(l.lastSelectable())
}

// Open reports the selected item to the open callback.
func (l *listState) Open() {
	if l.sel != "" && l.onOpen != nil {
		l.onOpen(l.sel)
	}
}

// ScrollBy moves the viewport only (wheel, scrollbar): it anchors to the item
// at the new top and, in tail mode, leaves live without selecting anything.
func (l *listState) ScrollBy(delta int) {
	l.top = clamp(l.top+delta, 0, max(0, len(l.items)-l.rows()))
	l.setAnchor()
	switch {
	case l.tail && l.live && delta < 0:
		l.live = false
		l.changed()
	case l.tail && !l.live && !l.noFollow && delta > 0 && l.top >= max(0, len(l.items)-l.rows()):
		// A3: the wheel back at the bottom resumes auto-scroll.
		l.sel, l.live, l.anchor = "", true, ""
		l.changed()
	}
}

func (l *listState) setSel(i int) {
	if i < 0 || i >= len(l.items) {
		return
	}
	prevSel, prevLive := l.sel, l.live
	l.sel, l.selIdx, l.anchor = l.items[i].Key, i, ""
	if l.sel != prevSel || l.live != prevLive {
		l.changed()
	}
}

// outsideLive: a live tail list whose item i is above its live window, the
// last rows. Live pins that window, so a selection there would be hidden and
// the list's first rows would never show (activity-scroll-bug, the person,
// 2026-11-07): it leaves live, as a wheel-up does. A selection inside the
// window keeps it live (charm spec: selecting keeps it live).
func (l *listState) outsideLive(i int) bool {
	return l.Live() && i >= 0 && i < max(0, len(l.items)-l.rows())
}

// holdSelection leaves live when the selection is above the live window,
// whatever put it there: a key (Up, Home, g, u), a click, new items or a
// smaller frame (foureyes, reviewer-codex). The fill calls it after the
// list's items and frame are set, so it is the one place that decides. It
// returns the key of the last item drawn while live: what came after it is
// counted as new.
//
// An open expansion (open) keeps live: viewport holds it in view while live
// (keep), and Esc returns to the tail (charm spec: in auto-scroll the open
// expansion stays in view).
func (l *listState) holdSelection(open bool) (lastSeen string, left bool) {
	if open || !l.outsideLive(l.index(l.sel)) {
		return "", false
	}
	l.live = false
	l.changed()
	return l.lastSeen, true
}

func (l *listState) setAnchor() {
	l.anchor, l.anchorOff = "", 0
	for i := l.top; i >= 0 && i < len(l.items); i-- {
		if l.items[i].Key != "" {
			l.anchor, l.anchorOff = l.items[i].Key, l.top-i
			return
		}
	}
}

func (l *listState) changed() {
	if l.onChange != nil {
		l.onChange(l.sel, l.Live())
	}
}

func (l *listState) index(key string) int {
	if key == "" {
		return -1
	}
	for i, it := range l.items {
		if it.Key == key {
			return i
		}
	}
	return -1
}

// nearestSelectable is the first selectable item at or after i, else before it.
func (l *listState) nearestSelectable(i int) int {
	for j := max(i, 0); j < len(l.items); j++ {
		if l.items[j].Selectable {
			return j
		}
	}
	for j := min(i, len(l.items)-1); j >= 0; j-- {
		if l.items[j].Selectable {
			return j
		}
	}
	return -1
}

func (l *listState) lastSelectable() int { return l.nearestSelectable(len(l.items) - 1) }

// showHeader: the column header gives way when the frame has room for only
// one inner row, so a tiny view still shows a data row (spec §8.1).
func (l *listState) showHeader() bool {
	return l.header != nil && l.rect.H+l.edge() >= 4
}

// edge is the row a list without a frame wins: its bottom border.
func (l *listState) edge() int {
	if l.bare {
		return 1
	}
	return 0
}

// inner is the content rectangle: inside the frame, below the header row.
func (l *listState) inner() (x, y, w, h int) {
	x, y, w, h = l.rect.X, l.rect.Y, l.rect.W, l.rect.H
	x, y, w, h = x+1, y+1, w-2, h-2+l.edge()
	if t := l.shownTop(); t > 0 {
		y, h = y+t, h-t
	}
	if l.showHeader() {
		y, h = y+1, h-1
	}
	h -= min(l.bottom, max(h, 0)) // the caller's rows under the items
	w -= min(l.right, max(w, 0))  // the caller's columns at their right
	return x, y, max(w, 0), max(h, 0)
}

func (l *listState) rows() int { _, _, _, h := l.inner(); return h }

// viewport recomputes top for the current mode. Called by Draw only: it reads
// and adjusts list state, never focus, never I/O.
func (l *listState) viewport() {
	rows, n := l.rows(), len(l.items)
	maxTop := max(0, n-rows)
	// A wheel over a kept expansion anchors the list, in auto-scroll too:
	// the wheel wins until the next key.
	wheeled := l.keep > 0 && l.anchor != ""
	if l.jump && n > 0 { // follow off: End/G, or the start, shows the newest rows once
		l.top, l.jump = maxTop, false
		l.setAnchor()
	}
	switch {
	case l.Live() && !wheeled:
		l.top = maxTop
	case l.anchor != "":
		if i := l.index(l.anchor); i >= 0 {
			l.top = i + max(l.anchorOff, 1-max(rows, 1)) // a row pinned lower than a shorter frame stays in it (setLine)
		}
	default:
		if i := l.index(l.sel); i >= 0 && rows > 0 {
			if i < l.top {
				// The rows no one selects right above it (a day separator,
				// the first rows of the list) come into view with it.
				l.top = i
				for l.top > 0 && !l.items[l.top-1].Selectable && i-(l.top-1) < rows {
					l.top--
				}
			} else if i >= l.top+rows {
				l.top = i - rows + 1
			}
		}
	}
	// An expanded selection and its text stay in view, the row first when
	// both do not fit: the tail does not push them off the top. A wheel
	// scrolls away from them.
	if i := l.index(l.sel); l.keep > 0 && !wheeled && i >= 0 && rows > 0 {
		if end := i + l.keep; end >= l.top+rows {
			l.top = min(i, end-rows+1)
		}
		l.top = min(l.top, i)
	}
	l.top = clamp(l.top, 0, maxTop)
	if l.Live() { // where a later hold starts counting: the last line in view once every adjustment is made (reviewer-codex)
		l.lastSeen = ""
		for i := min(n, l.top+rows) - 1; i >= l.top; i-- {
			if k := l.items[i].Key; k != "" && !isExpandKey(k) {
				l.lastSeen = k
				break
			}
		}
	}
}

// draw draws the frame, the header and the visible rows inside rect.
func (l *listState) draw(screen cellSink) {
	x, y, w, h := l.rect.X, l.rect.Y, l.rect.W, l.rect.H
	if l.bare {
		drawLine(screen, x, y, w, l.title, false)
	}
	if w < 2 || h < 2 {
		return
	}
	l.viewport()
	scroll := l.Scroll()
	if l.bare {
		for i := 1; i < h; i++ { // what was under it goes
			drawLine(screen, x, y+i, w, nil, false)
		}
		drawScrollbar(screen, x+w-1, y, h+1, scroll, cellStyle{Role: RoleDim})
	} else {
		drawFrame(screen, x, y, w, h, Frame{Title: l.title, Label: l.label, Footer: l.footer, Focused: l.focused, Scroll: scroll, Hue: l.hue})
	}
	ix, iy, iw, ih := l.inner()
	if iw <= 0 {
		return
	}
	gutter := min(listGutter, iw)
	fw := iw + min(l.right, max(w-2-iw, 0)) // the fixed lines and the header span the caller's columns too
	fixed := l.shownTop()
	for i := range fixed {
		hy := iy - fixed + i
		if l.showHeader() {
			hy--
		}
		drawLine(screen, ix, hy, gutter, nil, false)
		drawLine(screen, ix+gutter, hy, fw-gutter, l.fixed[i], false)
	}
	if l.showHeader() {
		drawLine(screen, ix, iy-1, gutter, nil, false)
		drawLine(screen, ix+gutter, iy-1, fw-gutter, l.header, false)
	}
	for r := 0; r < ih; r++ {
		i := l.top + r
		var it ListItem
		if i < len(l.items) {
			it = l.items[i]
		}
		selected := it.Key != "" && it.Key == l.sel && (!l.bare || l.focused)
		var mark Line
		switch {
		case it.Expanded:
			mark = Line{{Text: GlyphDown, Role: RoleAccent}}
		case selected:
			mark = Line{{Text: GlyphSelect, Role: RoleAccent}}
		}
		if it.Wide {
			drawLine(screen, ix, iy+r, iw, it.Line, selected)
			continue
		}
		drawLine(screen, ix, iy+r, gutter, mark, selected)
		drawLine(screen, ix+gutter, iy+r, iw-gutter, it.Line, selected)
	}
}

// click selects the row under (mx, my) or opens it when it is the selected
// one; on the scrollbar column it pages towards the click.
func (l *listState) click(mx, my int) {
	x, w := l.rect.X, l.rect.W
	ix, iy, iw, ih := l.inner()
	if my < iy || my >= iy+ih || l.right > 0 && mx >= ix+iw && mx < l.rect.X+l.rect.W-1 {
		return // the caller's columns at the right are not a row (the scrollbar still pages)
	}
	if mx == x+w-1 && len(l.items) > l.rows() {
		l.pageTowards(my - iy)
		return
	}
	i := l.top + (my - iy)
	if i >= len(l.items) || !l.items[i].Selectable {
		return
	}
	if l.items[i].Key == l.sel {
		l.Open()
	} else {
		l.setSel(i)
		l.anchor = "" // the clicked row is visible: follow from here
	}
}

// itemAt is the index of the row under (mx, my), off the scrollbar column.
func (l *listState) itemAt(mx, my int) (int, bool) {
	ix, iy, iw, ih := l.inner()
	if my < iy || my >= iy+ih || mx <= l.rect.X || mx >= l.rect.X+l.rect.W-1 || l.right > 0 && mx >= ix+iw {
		return 0, false
	}
	i := l.top + (my - iy)
	return i, i < len(l.items)
}

// pageTowards scrolls one page up or down depending on whether row (relative
// to the first data row) is above or below the thumb.
func (l *listState) pageTowards(row int) {
	rows := l.rows()
	track := rows - 2
	if track <= 0 {
		return
	}
	n := len(l.items)
	thumb := max(1, min(track, track*rows/n))
	maxTop := max(1, n-rows)
	start := 1 + (track-thumb)*min(l.top, maxTop)/maxTop
	switch {
	case row < start:
		l.ScrollBy(-rows)
	case row >= start+thumb:
		l.ScrollBy(rows)
	}
}
