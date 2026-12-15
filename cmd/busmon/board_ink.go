package main

import (
	"math"
	"strings"
	"time"

	"github.com/netbja/agent-bus-monitor/internal/finedraw"
)

// Fresh ink (board-plan I, the animation directive's B): when an event
// changes a card's line, the old text is struck left to right with ─ over
// the first 12% of the ink's 2.6 s, then the new text appears on a
// background tinted with the event's colour that dries back in 8 steps; a ┃
// takes the bar's cell on that row and fades over the same time. The
// event's Activity row dries at the same pace. Drawn at View from the
// motion model: the ink runs only where the model makes one (true colour,
// animations on), so 16 colours and NO_COLOR draw the end state.

const (
	inkStrike = 0.12 // the strike's share of the ink
	inkSteps  = 8    // the tint dries in this many steps
)

// inkTint is the tint at p: whole while the old line is struck, then one
// step less every eighth of the rest. The Activity row takes the same.
func inkTint(p float64) int {
	if p < inkStrike {
		return 100
	}
	step := min(inkSteps-1, int((p-inkStrike)/(1-inkStrike)*inkSteps))
	return (100*(inkSteps-step) + inkSteps/2) / inkSteps
}

// inkRow is a card's detail row at p of its ink: the old text struck so far,
// or the row's new line on the event role's tint.
func inkRow(old string, cur Line, w int, p float64, role Role) Line {
	if p < inkStrike {
		rs := []rune(strings.TrimRight(Fit(old, max(0, w-1)), " "))
		k := min(len(rs), int(math.Ceil(p/inkStrike*float64(len(rs)))))
		struck := ""
		for range k {
			struck += glyphHorizontal
		}
		return Line{{Text: " "}, {Text: struck, Role: RoleDim}, {Text: string(rs[k:]), Role: RoleDim}}
	}
	tint := inkTint(p)
	out := make(Line, len(cur))
	for i, s := range cur {
		s.Tint, s.TintRole = tint, role
		out[i] = s
	}
	return out
}

// inkBar is the bar cell's ┃ at p, in the event's colour, fading.
func inkBar(p float64, role Role) Seg {
	return Seg{Text: pick(drawCaps().Mode == finedraw.ModeASCII, "|", glyphThumb), Role: role, Fade: max(1, int(100*(1-p)))}
}

// inkOf is the live ink of a card at now: its transition, how far it is,
// and its event's colour.
func (m Model) inkOf(key string) (transition, float64, Role, bool) {
	now := m.motion.Now()
	tr, ok := m.motion.Transition(key, now)
	if !ok || tr.Primary != primaryInk {
		return transition{}, 0, 0, false
	}
	p := float64(now.Sub(tr.Start)) / float64(motionTimings.Ink)
	if p < 0 || p >= 1 {
		return transition{}, 0, 0, false
	}
	role := RoleText
	for _, e := range m.motion.Strip(key) {
		if e.ID == tr.EventID {
			role = stripRole(e.Kind, false)
		}
	}
	return tr, p, role, true
}

// cardInk is a detail row drawn with its card's ink, and the bar cell's ┃;
// false when the row is not the ink's line.
func (m Model) cardInk(row boardLine) (Line, Seg, bool) {
	tr, p, role, ok := m.inkOf(row.key)
	if !ok || tr.InkRow != row.text-1 {
		return nil, Seg{}, false
	}
	old := ""
	if ps := wrapWords(tr.InkOld, row.wrapW, row.wrapN); row.part < len(ps) {
		old = ps[row.part]
	}
	return inkRow(old, row.line, row.wrapW+1, p, role), inkBar(p, role), true
}

// inkLost are the rows a card keeps for its ink's old line while the strike
// runs (board-plan I r1): the pieces of line i, wrapped as the line's rows
// are (wrap pieces in w cells), from piece from on, when the ink is on that
// line. A line that lost a row, or left the card, is struck where it stood,
// then its rows go (inkRelayout).
func (m Model) inkLost(key string, i, from, wrap, w int) []boardLine {
	tr, p, _, ok := m.inkOf(key)
	if !ok || p >= inkStrike || tr.InkRow != i || tr.InkOld == "" {
		return nil
	}
	var out []boardLine
	ps := wrapWords(tr.InkOld, w, wrap)
	for j := from; j < len(ps); j++ {
		out = append(out, boardLine{line: Line{{Text: " "}}, key: key, bar: true, text: i + 1, part: j, wrapW: w, wrapN: wrap, gone: true})
	}
	return out
}

// inkRelayout: the Board's layout is behind its inks, so this frame
// refills it: an ink still striking that the last fill did not lay out (the
// build that made it came after the rows), or a kept row whose strike is
// over.
func (m Model) inkRelayout() bool {
	now := m.motion.Now()
	for key, tr := range m.motion.trans {
		if tr.Primary == primaryInk && tr.live(now) && now.Sub(tr.Start) < time.Duration(inkStrike*float64(motionTimings.Ink)) && !m.inkLaid[key].Equal(tr.Start) {
			return true
		}
	}
	for _, cv := range m.boardV.cols {
		for _, r := range cv.rows {
			if !r.gone {
				continue
			}
			if _, p, _, ok := m.inkOf(r.key); !ok || p >= inkStrike {
				return true
			}
		}
	}
	return false
}

// activityInk is an Activity row tinted while the ink of its event's card
// runs: the feed and the card dry together. The cached row is copied.
func (m Model) activityInk(fl feedLine, l Line) Line {
	key := motionKeyOf(fl.ev)
	if key == "" {
		return l
	}
	tr, p, role, ok := m.inkOf(key)
	if !ok || tr.EventID != fl.ev.ID {
		return l
	}
	out := make(Line, len(l))
	for i, s := range l {
		s.Tint, s.TintRole = inkTint(p), role
		out[i] = s
	}
	return out
}

// dryActivity re-tints, on a motion frame, the Activity rows of the events
// whose ink runs, and clears the tint of a row whose ink has ended: the list
// holds the rows of the last fill, which a frame does not redo.
func (m *Model) dryActivity() {
	items := m.lists.activity.items
	var byID map[string]feedLine
	for i, it := range items {
		tinted := len(it.Line) > 0 && it.Line[0].Tint > 0
		if !tinted && !m.motion.inking() {
			continue
		}
		if byID == nil {
			byID = make(map[string]feedLine, len(m.feed.feed))
			for _, fl := range m.feed.feed {
				byID[fl.id] = fl
			}
		}
		fl, ok := byID[it.Key]
		if !ok {
			continue
		}
		l := make(Line, len(it.Line))
		for j, s := range it.Line {
			s.Tint, s.TintRole = 0, 0
			l[j] = s
		}
		items[i].Line = m.activityInk(fl, l)
	}
}
