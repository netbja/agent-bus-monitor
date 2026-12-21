package main

import (
	"time"

	tea "charm.land/bubbletea/v2"
)

// The Board's motion model (board-plan-chat-r3 §1.3, amending
// board-plan-refinements §8): a card that changes column fades its
// background over motionFade, drawn by the one 50 ms tick with a
// generation; while a working card's bar is drawn, the same tick runs at
// shimmerFrame (160 ms) and lights one filled cell (D§PR5). It owns no workflow state: a card's column is the board's,
// applied at once; motion only says how the change is drawn. The strip (E),
// the ink (B) and the shuttle (D) are gone, and their limits with them.

const (
	motionFrame = 50 * time.Millisecond
	motionFade  = 2 * time.Second // a column change's fading background
)

// transition is a card's one running fade: when it began and the column the
// card left.
type transition struct {
	Start time.Time
	From  boardCol
}

// End is when the fade ends.
func (t transition) End() time.Time { return t.Start.Add(motionFade) }

// live: the fade still runs at now.
func (t transition) live(now time.Time) bool { return now.Before(t.End()) }

// fade is the tint at now, in percent: 100 at the start, falling to 1 just
// before the end; 0 once it ended.
func (t transition) fade(now time.Time) int {
	p := float64(now.Sub(t.Start)) / float64(motionFade)
	if p < 0 || p >= 1 {
		return 0
	}
	return max(1, int(100*(1-p)))
}

// motionCard is what the motion model reads of a board card: its key, its
// column, and whether it is drawn now.
type motionCard struct {
	Key     string
	Col     boardCol
	Visible bool
	Working bool // an In progress card whose bar has a filled cell: the shimmer runs while one is drawn
}

// motionTickMsg is a motion frame; a frame whose generation is old (after a
// resize, a mode change, leaving the Board) is dropped.
type motionTickMsg struct {
	gen int
	at  time.Time
}

// motionState lives behind a pointer, like the lists: Model is copied.
type motionState struct {
	trans   map[string]transition
	memo    map[string]boardCol // the last build's column per card
	primed  bool                // a build has recorded the cards: the next can tell a change
	gen     int
	armed   bool             // a motionTickMsg of gen is outstanding
	ticks   int              // motion frames handled (the idle measurement counts them apart from the poll)
	view    string           // the Board's view the transitions belong to (tab, filter, columns shown)
	shimmer bool             // a working card's bar is drawn, animations on: the shimmer runs
	clock   func() time.Time // nil: time.Now (tests pin it)
}

// Now is the motion clock: a transition starts and is drawn on it, not on
// the poll's.
func (s *motionState) Now() time.Time {
	if s.clock != nil {
		return s.clock()
	}
	return time.Now()
}

func newMotion() *motionState {
	return &motionState{trans: map[string]transition{}, memo: map[string]boardCol{}}
}

// Transition is a card's running transition at now.
func (s *motionState) Transition(key string, now time.Time) (transition, bool) {
	t, ok := s.trans[key]
	if !ok || !t.live(now) {
		return transition{}, false
	}
	return t, true
}

// build reads the board after each refresh: a card whose column changed
// since the last build fades. on is the setting (and a palette with the
// shades): off, nothing animates. The first build after startup or a settle
// records the cards only, and so does a card's first build. A card not
// drawn now (scrolled out, its column or group hidden) ends its fade at
// once and starts none.
func (s *motionState) build(view string, cards []motionCard, now time.Time, on bool) {
	if view != s.view { // the tab, the filter or the columns shown changed: settle first
		s.settle()
		s.view = view
	}
	present := map[string]bool{}
	s.shimmer = false
	for _, c := range cards {
		present[c.Key] = true
		s.shimmer = s.shimmer || on && c.Visible && c.Working
		prev, seen := s.memo[c.Key]
		s.memo[c.Key] = c.Col
		if !on || !c.Visible { // not drawn now: a running fade ends at once
			delete(s.trans, c.Key)
			continue
		}
		if s.primed && seen && prev != c.Col {
			s.trans[c.Key] = transition{Start: now, From: prev}
		}
	}
	for k := range s.memo {
		if !present[k] {
			delete(s.memo, k)
			delete(s.trans, k)
		}
	}
	s.primed = true
}

// settle ends every transition at once (their end state) and makes any
// outstanding frame stale: a resize, a mode change, leaving the Board. The
// next build records the cards again without motion.
func (s *motionState) settle() {
	s.gen++
	s.armed = false
	clear(s.trans)
	s.primed = false
	s.shimmer = false
}

// alive: a transition still runs at now, or the shimmer does.
func (s *motionState) alive(now time.Time) bool {
	if s.shimmer {
		return true
	}
	for _, t := range s.trans {
		if t.live(now) {
			return true
		}
	}
	return false
}

// motionTick arms a motion frame (tea.Tick; a test reads its delay).
var motionTick = tea.Tick

// cmd arms the one motion frame, frame from now, while a transition lives
// and none is outstanding; nil at rest. frame is motionFrame, or a second
// while a text field owns the keyboard (Model.clockFrame).
func (s *motionState) cmd(now time.Time, frame time.Duration) tea.Cmd {
	if s.armed || !s.alive(now) {
		return nil
	}
	s.armed = true
	gen := s.gen
	return motionTick(s.frame(now, frame), func(t time.Time) tea.Msg { return motionTickMsg{gen: gen, at: t} })
}

// frame is the next frame's delay: frame while a fade runs (or a text field
// slowed it), else the shimmer's 160 ms.
func (s *motionState) frame(now time.Time, frame time.Duration) time.Duration {
	for _, t := range s.trans {
		if t.live(now) {
			return frame
		}
	}
	if frame != motionFrame {
		return frame
	}
	return shimmerFrame
}

// tick takes a frame: false for a stale one (dropped, nothing re-armed);
// true moves the frames on and drops the transitions that ended.
func (s *motionState) tick(msg motionTickMsg) bool {
	if msg.gen != s.gen {
		return false
	}
	s.armed = false
	s.ticks++
	for k, t := range s.trans {
		if !t.live(msg.at) {
			delete(s.trans, k)
		}
	}
	return true
}

// cardFade is the fading background of a card's row at the motion clock's
// now: the row's line tinted Accent, true while its card's fade runs.
func (m Model) cardFade(key string, l Line) (Line, bool) {
	now := m.motion.Now()
	tr, ok := m.motion.Transition(key, now)
	if !ok {
		return l, false
	}
	tint := tr.fade(now)
	if tint == 0 {
		return l, false
	}
	out := make(Line, len(l))
	for i, s := range l {
		s.Tint, s.TintRole = tint, RoleAccent
		out[i] = s
	}
	return out, true
}

// pick is a when ascii, else g.
func pick(ascii bool, a, g string) string {
	if ascii {
		return a
	}
	return g
}
