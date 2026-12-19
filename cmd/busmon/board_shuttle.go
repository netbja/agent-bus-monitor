package main

import (
	"math"

	"github.com/netbja/agent-bus-monitor/internal/finedraw"
)

// The shuttle (board-plan-refinements §8, the directive's D): a column
// change folds the card to one line where it stood (0-25%), rides the rail
// under the column headers as ▐ title ▌ with a fading ━ wake (25-70%), then
// unfolds in its new column (70-100%). The card's column is the board's from
// the start (motion owns no workflow state): the fill only draws its rows
// elsewhere for the flight, and the list's selection keeps the real rows.
const (
	shuttleFold  = 0.25 // the fold ends, the rail begins
	shuttleLand  = 0.70 // the rail ends, the unfold begins
	shuttleTitle = 20   // the capsule's title, in cells
	shuttleWake  = 14   // the wake's length, in cells
)

// easeInOut is the motion's curve: slow out, fast through, slow in.
func easeInOut(p float64) float64 {
	p = min(1, max(0, p))
	if p < 0.5 {
		return 4 * p * p * p
	}
	q := -2*p + 2
	return 1 - q*q*q/2
}

// flight is the Board's one shuttle at now: its card, transition and how far.
type flight struct {
	key string
	tr  transition
	p   float64
}

func (m Model) flightOf() (flight, bool) {
	if m.motion == nil {
		return flight{}, false
	}
	now := m.motion.Now()
	for k, tr := range m.motion.trans {
		if tr.Primary != primaryShuttle {
			continue
		}
		if p := float64(now.Sub(tr.Start)) / float64(motionTimings.Shuttle); p >= 0 && p < 1 {
			return flight{key: k, tr: tr, p: p}, true
		}
	}
	return flight{}, false
}

// flyBoard lays the flight over the fill's view: the ghost folding in the
// column the card left, the card held back then unfolding in its new one,
// and the counts as drawn. It returns the cards in flight (1 on the rail,
// counted once in the Board's total). The rows are copied: the list's items
// were built from the card's real rows.
func (m *Model) flyBoard(v boardView, f flight) (boardView, int) {
	to, ok := m.boardColOfKey(f.key)
	if !ok || to == f.tr.From {
		return v, 0
	}
	inFlight := 0
	counts := v.counts
	switch {
	case f.p < shuttleFold:
		counts[f.tr.From]++
		counts[to]--
	case f.p < shuttleLand:
		counts[to]--
		inFlight = 1
	}
	for i := range v.cols {
		cv := &v.cols[i]
		switch {
		case cv.col == to:
			cv.rows = unfoldRows(cv.rows, f)
		case cv.col == f.tr.From && f.p < shuttleFold:
			cv.rows = m.ghostRows(cv.rows, f, cv.w)
		}
	}
	return v, inFlight
}

// unfoldRows are a column's rows with the card in flight held back until
// it lands, then growing back line by line; the cards under it reflow.
func unfoldRows(rows []boardLine, f flight) []boardLine {
	full := 0
	for _, r := range rows {
		if r.cardKey() == f.key { // its top border too (board-v3-plan §3.2)
			full++
		}
	}
	h := 0
	if f.p >= shuttleLand {
		h = max(1, int(math.Round(float64(full)*easeInOut((f.p-shuttleLand)/(1-shuttleLand)))))
	}
	out := make([]boardLine, 0, len(rows))
	n := 0
	for _, r := range rows {
		if r.cardKey() == f.key {
			if n >= h {
				continue
			}
			n++
		}
		out = append(out, r)
	}
	return out
}

// ghostRows are the column the card left with its ghost folding where it
// stood: before the card that followed it, else last above the tail folds. The ghost's rows are
// the card's own, unselectable, from all of them down to one.
func (m *Model) ghostRows(rows []boardLine, f flight, w int) []boardLine {
	card, ok := m.boardCardOf(f.key)
	if !ok {
		return rows
	}
	own := m.cardOf(card, w)
	full := len(own)
	h := max(1, int(math.Round(float64(full)-float64(full-1)*easeInOut(f.p/shuttleFold))))
	ghost := make([]boardLine, 0, h)
	for _, r := range own[:min(h, full)] {
		ghost = append(ghost, boardLine{line: r.line, edge: r.edge, boxed: r.boxed, ghost: f.key}) // its box too (board-v3-plan §3.2)
	}
	if len(rows) == 1 && rows[0].key == "" && rows[0].ghost == "" { // "nothing here": the ghost is the column
		return ghost
	}
	at := len(rows) // last, but above the column's tail folds (queued, other open)
	for i, r := range rows {
		if r.key == boardFoldQueued || r.key == boardFoldOther {
			at = i
			break
		}
	}
	if f.tr.Next != "" {
		for i, r := range rows {
			if r.key == f.tr.Next {
				at = i
				break
			}
		}
	}
	out := make([]boardLine, 0, len(rows)+len(ghost))
	out = append(out, rows[:at]...)
	out = append(out, ghost...)
	return append(out, rows[at:]...)
}

// railLine is the capsule and its wake on the rail (the headers' rule) of
// the Board w cells wide, cols its shown columns among all: from the column
// the card left (its edge when that column is not shown) to its new one.
// The x of the line's first cell, and false outside the rail's phase.
func (m Model) railLine(f flight, cols []boardColView, all []boardCol, w int) (int, Line, bool) {
	if f.p < shuttleFold || f.p >= shuttleLand {
		return 0, nil, false
	}
	to, ok := m.boardColOfKey(f.key)
	if !ok {
		return 0, nil, false
	}
	colX := func(c boardCol) (int, bool) {
		for _, cv := range cols {
			if cv.col == c {
				return cv.x + 2, true
			}
		}
		return 0, false
	}
	dx, ok := colX(to)
	if !ok {
		return 0, nil, false
	}
	sx, shown := colX(f.tr.From)
	if !shown { // from off screen: it enters at the edge on that side
		sx = 0
		for i, c := range all {
			if c == f.tr.From && len(cols) > 0 && i > colIndex(all, cols[len(cols)-1].col) {
				sx = w - 1
			}
		}
	}
	card, _ := m.boardCardOf(f.key)
	l, r := shuttleEnds()
	title := Truncate(Preview(nowScrub(card.Row.Subject)), shuttleTitle)
	capsule := Line{{Text: l, Role: RoleAccent}, {Text: " " + title + " ", Role: RoleText, Bold: true}, {Text: r, Role: RoleAccent}}
	cw := capsule.Width()
	x := int(math.Round(float64(sx) + float64(dx-sx)*easeInOut((f.p-shuttleFold)/(shuttleLand-shuttleFold))))
	x = min(max(0, x), max(0, w-cw))
	wake := pick(drawCaps().Mode == finedraw.ModeASCII, "=", GlyphFocusBar)
	lo, hi := min(sx, dx), max(sx, dx)+cw
	var trail Line
	n := 0
	for k := 1; k <= shuttleWake; k++ { // behind the capsule, towards where it came from
		tx := x - k
		if dx < sx {
			tx = x + cw - 1 + k
		}
		if tx < lo || tx >= hi || tx < 0 || tx >= w {
			break
		}
		n++
	}
	for k := 1; k <= n; k++ {
		trail = append(trail, Seg{Text: wake, Role: RoleAccent, Fade: max(1, 100-k*100/(shuttleWake+1))})
	}
	if dx >= sx { // moving right: the wake on the left, the faintest first
		var rev Line
		for i := len(trail) - 1; i >= 0; i-- {
			rev = append(rev, trail[i])
		}
		return x - n, append(rev, capsule...), true
	}
	return x, append(capsule, trail...), true
}

func colIndex(all []boardCol, c boardCol) int {
	for i, a := range all {
		if a == c {
			return i
		}
	}
	return -1
}

// shuttleRelayout: a flight lives or the last fill laid one: this frame
// refills, so the fold, the rail and the unfold move on, and the layout
// returns to rest once the flight ends.
func (m Model) shuttleRelayout() bool {
	_, ok := m.flightOf()
	return ok || m.flown
}
