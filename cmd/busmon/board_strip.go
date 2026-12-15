package main

import "time"

// The card's strip (board-plan-refinements §8, PR H; the animation
// directive's E): its last events on its bottom row, newest on the right, one
// glyph every 3 cells over a dim rule, at most what fits (never wrapped). The
// 3 newest are whole, older ones faded 45% toward the rule. A live strip
// transition slides it left 3 cells in 3 steps, the newest glyph entering
// from the right lifted toward the text colour and settling in 8 steps;
// without one (at rest, animations off, NO_COLOR, a card not drawn) it is
// its end state.

const (
	stripGap     = 3  // cells between two glyphs
	stripWhole   = 3  // the newest glyphs drawn whole
	stripFaded   = 55 // an older glyph's intensity: 45% toward the rule
	stripSteps   = 3  // the slide's steps, one cell each
	stripSettles = 8  // the new glyph's colour steps
)

// cardStripLine is a card's strip, w cells wide; nil when it has no history.
// ready: the card is ready (in Merge), its approvals green. tr, when has, is
// the card's running transition at now.
func cardStripLine(ev []motionEvent, w int, ready bool, tr transition, has bool, now time.Time) Line {
	if len(ev) == 0 || w < 2 {
		return nil
	}
	n := min(len(ev), (w-2)/stripGap+1)
	offset, lift := 0, 0
	if has && tr.Strip && tr.EventID == ev[len(ev)-1].ID {
		if p := float64(now.Sub(tr.Start)) / float64(motionTimings.Strip); p >= 0 && p < 1 {
			offset = stripSteps - min(stripSteps, int(p*stripSteps)+1)
			lift = 100 * (stripSettles - min(stripSettles, int(p*stripSettles))) / stripSettles
		}
	}
	cells := make(Line, w)
	for x := range cells {
		cells[x] = Seg{Text: glyphHorizontal, Role: RoleDim}
	}
	for i := 0; i < n; i++ {
		x := w - 2 - stripGap*i + offset
		if x < 0 || x >= w {
			continue
		}
		e := ev[len(ev)-1-i]
		s := Seg{Text: motionGlyph(e.Kind), Role: stripRole(e.Kind, ready)}
		if i >= stripWhole {
			s.Fade = stripFaded
		}
		if i == 0 {
			s.Lift = lift
		}
		cells[x] = s
	}
	return cells
}

// stripRole is a strip glyph's colour: motion in white or grey, red for a
// challenge or a reject, green for an approval only on a ready card.
func stripRole(k motionKind, ready bool) Role {
	switch k {
	case motionStatus:
		return RoleDim
	case motionChallenge:
		return RoleError
	case motionApprove:
		if ready {
			return RoleOK
		}
	}
	return RoleText
}

// cardStrip is the strip of the card a row closes, as View draws it now.
func (m Model) cardStrip(row boardLine, w int) Line {
	now := m.motion.Now()
	tr, has := m.motion.Transition(row.key, now)
	return cardStripLine(m.motion.Strip(row.key), w, row.ready, tr, has, now)
}
