package main

import (
	"fmt"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/netbja/agent-bus-monitor/bus"
	"github.com/netbja/agent-bus-monitor/internal/finedraw"
)

// board-plan-refinements §8, PR G: the motion model.

var motionT0 = time.UnixMilli(1797200000000)

func mev(id string, k motionKind) motionEvent { return motionEvent{ID: id, Kind: k, At: motionT0} }

// primed is a motion state that has recorded cards a (In progress, line
// "x") once, so the next build can tell a change.
func primed(keys ...string) *motionState {
	s := newMotion()
	var cards []motionCard
	for _, k := range keys {
		cards = append(cards, motionCard{Key: k, Col: boardInProgress, Line: "x", Visible: true})
	}
	s.build("v", cards, motionT0, true)
	return s
}

// A card keeps its last 12 distinct events, oldest first; its strip draws
// at most the 10 newest. A repeated id is kept once.
func TestMotionHistoryKeepsTwelveDrawsTen(t *testing.T) {
	s := newMotion()
	for i := range 15 {
		s.record("task:a", mev(fmt.Sprint(i), motionStatus), false)
	}
	s.record("task:a", mev("14", motionApprove), false)
	h := s.hist["task:a"]
	if len(h) != motionKeep || h[0].ID != "3" || h[len(h)-1].ID != "14" || h[len(h)-1].Kind != motionStatus {
		t.Fatalf("history %v", h)
	}
	if st := s.Strip("task:a"); len(st) != motionDrawn || st[0].ID != "5" || st[9].ID != "14" {
		t.Fatalf("strip %v", st)
	}
	if st := s.Strip("task:none"); len(st) != 0 {
		t.Fatalf("an unknown card's strip %v", st)
	}
}

// An event joins its task's card, else its thread's; a verdict's decision
// picks ✓ or ✕; a status is ·.
func TestMotionEventJoinsAndClasses(t *testing.T) {
	for _, c := range []struct {
		e    bus.Event
		key  string
		kind motionKind
	}{
		{bus.Event{ID: "1-0", Kind: "status", Task: "t1"}, "task:t1", motionStatus},
		{bus.Event{ID: "2-0", Kind: "cmd", Type: "directive", Task: "t1"}, "task:t1", motionDirective},
		{bus.Event{ID: "3-0", Kind: "cmd", Type: "challenge", Ref: "r9"}, "thr:r9", motionChallenge},
		{bus.Event{ID: "4-0", Kind: "cmd", Type: "verdict", Task: "t1", Message: "approve: ok"}, "task:t1", motionApprove},
		{bus.Event{ID: "5-0", Kind: "cmd", Type: "verdict", Task: "t1", Message: "reject: no"}, "task:t1", motionChallenge},
		{bus.Event{ID: "6-0", Kind: "status"}, "", motionStatus},
	} {
		if k, kind := motionKeyOf(c.e), motionKindOf(c.e); k != c.key || kind != c.kind {
			t.Errorf("%s: key %q kind %v, want %q %v", c.e.ID, k, kind, c.key, c.kind)
		}
	}
}

// A transition ends with its longest effect; each is judged apart.
func TestMotionTransitionEndsWithTheLongest(t *testing.T) {
	for _, c := range []struct {
		t    transition
		want time.Duration
	}{
		{transition{Strip: true}, motionTimings.Strip},
		{transition{Strip: true, Primary: primaryInk}, motionTimings.Ink},
		{transition{Strip: true, Primary: primaryShuttle}, motionTimings.Strip},
		{transition{Primary: primaryShuttle}, motionTimings.Shuttle},
	} {
		c.t.Start = motionT0
		if got := c.t.End().Sub(motionT0); got != c.want {
			t.Errorf("%+v ends after %v, want %v", c.t, got, c.want)
		}
	}
}

// A live event slides the strip; a changed step line inks it too; a column
// change flies the card (the shuttle replaces the ink) and records »; a
// newer event replaces the running transition.
func TestMotionBuildTransitions(t *testing.T) {
	s := primed("task:a", "task:b", "task:c")
	now := motionT0.Add(time.Second)
	s.record("task:a", mev("e1", motionStatus), true)
	s.record("task:b", mev("e2", motionDirective), true)
	s.record("task:c", mev("e3", motionDirective), true)
	s.build("v", []motionCard{
		{Key: "task:a", Col: boardInProgress, Line: "x", Visible: true},
		{Key: "task:b", Col: boardInProgress, Line: "y", Visible: true},
		{Key: "task:c", Col: boardReview, Line: "y", Visible: true},
	}, now, true)
	if tr, ok := s.Transition("task:a", now); !ok || !tr.Strip || tr.Primary != primaryNone || tr.EventID != "e1" {
		t.Fatalf("a: %+v %v", tr, ok)
	}
	if tr, ok := s.Transition("task:b", now); !ok || tr.Primary != primaryInk || tr.EventID != "e2" {
		t.Fatalf("b: %+v %v", tr, ok)
	}
	tr, ok := s.Transition("task:c", now)
	if st := s.Strip("task:c"); !ok || tr.Primary != primaryShuttle || st[len(st)-1].Kind != motionMove || tr.EventID != st[len(st)-1].ID {
		t.Fatalf("c: %+v %v, strip %v", tr, ok, st)
	}
	later := now.Add(300 * time.Millisecond)
	s.record("task:b", mev("e4", motionStatus), true)
	s.build("v", []motionCard{
		{Key: "task:a", Col: boardInProgress, Line: "x", Visible: true},
		{Key: "task:b", Col: boardInProgress, Line: "y", Visible: true},
		{Key: "task:c", Col: boardReview, Line: "y", Visible: true},
	}, later, true)
	if tr, ok := s.Transition("task:b", later); !ok || tr.EventID != "e4" || tr.Primary != primaryNone || !tr.Start.Equal(later) {
		t.Fatalf("b replaced: %+v %v", tr, ok)
	}
	if _, ok := s.Transition("task:a", later); !ok {
		t.Fatal("a's transition ended early")
	}
}

// B3: five moves and eight updates in one build: one shuttle and three inks
// at most; the others are their end state (no transition), every event in
// its card's history, and every card where the board put it.
func TestMotionGlobalLimits(t *testing.T) {
	var keys []string
	for i := range 13 {
		keys = append(keys, fmt.Sprintf("task:%02d", i))
	}
	s := primed(keys...)
	now := motionT0.Add(time.Second)
	var cards []motionCard
	for i, k := range keys {
		c := motionCard{Key: k, Col: boardInProgress, Line: "x", Visible: true}
		if i < 5 {
			c.Col = boardReview // a move
		} else {
			c.Line = "changed" // an update
			s.record(k, mev("u"+k, motionStatus), true)
		}
		cards = append(cards, c)
	}
	s.record("task:05", mev("u2", motionStatus), true) // two updates to one task: the newest wins
	s.build("v", cards, now, true)
	if n := s.running(primaryShuttle, now); n != 1 {
		t.Fatalf("shuttles %d, want 1", n)
	}
	if n := s.running(primaryInk, now); n != 3 {
		t.Fatalf("inks %d, want 3", n)
	}
	if len(s.trans) != 4 {
		t.Fatalf("transitions %d, want 4 (the rest at their end state): %+v", len(s.trans), s.trans)
	}
	if tr, ok := s.Transition("task:05", now); ok && tr.EventID != "u2" {
		t.Fatalf("task:05 shows %q, want its newest u2", tr.EventID)
	}
	for i, k := range keys {
		h := s.hist[k]
		if len(h) == 0 || s.memo[k].col != cards[i].Col {
			t.Fatalf("%s: history %v, column %v", k, h, s.memo[k].col)
		}
	}
}

// No motion at startup, off, or for a card not drawn: the history still
// moves. A card gone from the board drops its state.
func TestMotionNoTransitionWhenNotLive(t *testing.T) {
	s := newMotion()
	s.record("task:a", mev("e0", motionStatus), true)
	s.build("v", []motionCard{{Key: "task:a", Col: boardInProgress, Line: "x", Visible: true}}, motionT0, true)
	if len(s.trans) != 0 || len(s.hist["task:a"]) != 1 {
		t.Fatalf("startup: %+v %v", s.trans, s.hist)
	}
	for _, c := range []struct {
		name    string
		on, vis bool
	}{{"off", false, true}, {"off screen", true, false}} {
		s.record("task:a", mev("e-"+c.name, motionStatus), true)
		s.build("v", []motionCard{{Key: "task:a", Col: boardReview, Line: "y", Visible: c.vis}}, motionT0.Add(time.Second), c.on)
		if len(s.trans) != 0 {
			t.Fatalf("%s: %+v", c.name, s.trans)
		}
		s.build("v", []motionCard{{Key: "task:a", Col: boardInProgress, Line: "x", Visible: true}}, motionT0.Add(2*time.Second), false)
	}
	if n := len(s.hist["task:a"]); n < 3 {
		t.Fatalf("history %v", s.hist["task:a"])
	}
	s.build("v", nil, motionT0.Add(3*time.Second), true)
	if len(s.hist) != 0 || len(s.memo) != 0 {
		t.Fatalf("a card gone kept %v %v", s.hist, s.memo)
	}
}

// The tick: no frame at rest; one outstanding frame while a transition
// lives; a frame of an old generation is dropped and re-arms nothing; the
// last frame after the end leaves the model at rest.
func TestMotionTick(t *testing.T) {
	s := primed("task:a")
	if cmd := s.cmd(motionT0, motionFrame); cmd != nil {
		t.Fatal("a frame at rest")
	}
	now := motionT0.Add(time.Second)
	s.record("task:a", mev("e1", motionStatus), true)
	s.build("v", []motionCard{{Key: "task:a", Col: boardInProgress, Line: "x", Visible: true}}, now, true)
	if s.cmd(now, motionFrame) == nil || !s.armed {
		t.Fatal("no frame while a transition lives")
	}
	if s.cmd(now, motionFrame) != nil {
		t.Fatal("a second frame outstanding")
	}
	gen := s.gen
	s.settle() // a resize
	if s.tick(motionTickMsg{gen: gen, at: now.Add(motionFrame)}) || s.armed || s.ticks != 0 {
		t.Fatalf("a stale frame was taken: armed %v ticks %d", s.armed, s.ticks)
	}
	if s.cmd(now, motionFrame) != nil {
		t.Fatal("settled, yet a frame")
	}
	s.record("task:a", mev("e2", motionStatus), true)
	s.build("v", []motionCard{{Key: "task:a", Col: boardInProgress, Line: "x", Visible: true}}, now, true) // re-primes after the settle
	s.record("task:a", mev("e3", motionStatus), true)
	s.build("v", []motionCard{{Key: "task:a", Col: boardInProgress, Line: "x", Visible: true}}, now, true)
	if s.cmd(now, motionFrame) == nil {
		t.Fatal("no frame for the new transition")
	}
	if !s.tick(motionTickMsg{gen: s.gen, at: now.Add(motionTimings.Strip)}) || s.ticks != 1 {
		t.Fatal("the current frame was dropped")
	}
	if s.alive(now.Add(motionTimings.Strip)) || s.cmd(now.Add(motionTimings.Strip), motionFrame) != nil {
		t.Fatal("a frame after the transition ended")
	}
}

// A change of the Board's view (tab, filter, columns shown) settles first:
// no transition crosses it, and the first build in the new view records
// the cards only.
func TestMotionViewChangeSettles(t *testing.T) {
	s := primed("task:a")
	s.record("task:a", mev("e1", motionStatus), true)
	s.build("other", []motionCard{{Key: "task:a", Col: boardReview, Line: "y", Visible: true}}, motionT0.Add(time.Second), true)
	if len(s.trans) != 0 {
		t.Fatalf("a transition across a view change: %+v", s.trans)
	}
}

// Through busmon: a live tail event on a drawn card starts its transition
// and arms the motion frame (PR H draws it); a backfilled one only joins the history; a resize
// settles and the stale frame is dropped; the setting off draws the end
// state; a column change on a poll flies the card.
func TestMotionInBusmon(t *testing.T) {
	pinLocal(t)
	key := "task:" + hostileTask
	setup := func(t *testing.T) Model {
		saved := th
		t.Cleanup(func() { th = saved })
		th, _ = ResolveTheme("dark", "", "", false, 1<<24) // a palette with the shades
		m, _ := boardShell(t, 236, 60, nil)
		m.motion.clock = func() time.Time { return shellNow }
		m.cfg.settings.Animations = true
		if _, ok := m.boardCardOf(key); !ok {
			t.Fatalf("no card %s", key)
		}
		return m
	}
	tail := func(m Model, backfill bool, id string) (Model, tea.Cmd) {
		mm, cmd := m.Update(tailMsg{events: []bus.Event{{ID: id, Kind: "cmd", Type: "directive", From: "master", Target: "coder", Task: hostileTask, Message: "go"}}, backfill: backfill})
		return mm.(Model), cmd
	}
	at := func(d time.Duration) string { return fmt.Sprintf("%d-0", shellNow.Add(d).UnixMilli()) }

	t.Run("live event", func(t *testing.T) {
		m := setup(t)
		m, _ = tail(m, false, at(-time.Second))
		tr, ok := m.motion.Transition(key, shellNow)
		if !ok || !tr.Strip || tr.EventID != at(-time.Second) {
			t.Fatalf("transition %+v %v", tr, ok)
		}
		if !m.motion.armed { // PR H draws the strip's slide: the live transition arms the frame
			t.Fatal("a live transition armed no motion frame")
		}
		gen := m.motion.gen
		mm, _ := m.Update(tea.WindowSizeMsg{Width: 200, Height: 60})
		m = mm.(Model)
		if _, ok := m.motion.Transition(key, shellNow); ok || m.motion.armed {
			t.Fatal("the resize did not settle")
		}
		mm, _ = m.Update(motionTickMsg{gen: gen, at: shellNow.Add(motionFrame)})
		if m = mm.(Model); m.motion.ticks != 0 || m.motion.armed {
			t.Fatalf("the stale frame was taken: ticks %d", m.motion.ticks)
		}
	})
	t.Run("backfill", func(t *testing.T) {
		m := setup(t)
		m, _ = tail(m, true, at(-time.Second))
		if _, ok := m.motion.Transition(key, shellNow); ok || m.motion.armed {
			t.Fatal("a backfilled event animated")
		}
		if st := m.motion.Strip(key); len(st) != 1 || st[0].Kind != motionDirective {
			t.Fatalf("strip %v", st)
		}
	})
	t.Run("off", func(t *testing.T) {
		m := setup(t)
		m.cfg.settings.Animations = false
		m, _ = tail(m, false, at(-time.Second))
		if _, ok := m.motion.Transition(key, shellNow); ok || m.motion.armed {
			t.Fatal("animations off, yet a transition")
		}
		if len(m.motion.Strip(key)) != 1 {
			t.Fatal("off dropped the strip's event")
		}
	})
	t.Run("NO_COLOR", func(t *testing.T) {
		m := setup(t)
		th, _ = ResolveTheme("dark", "", "", true, 1<<24)
		m, _ = tail(m, false, at(-time.Second))
		if _, ok := m.motion.Transition(key, shellNow); ok || m.motion.armed {
			t.Fatal("NO_COLOR, yet a transition")
		}
	})
	t.Run("column change", func(t *testing.T) {
		m := setup(t)
		before := mustCard(t, m, key).Col
		snap := m.snap
		e := snap.board[hostileTask]
		e.State = "blocked"
		snap.board = map[string]bus.BoardEntry{}
		for k, v := range m.snap.board {
			snap.board[k] = v
		}
		snap.board[hostileTask] = e
		snap.requests = boardRequests(snap.board)
		mm, _ := m.Update(pollMsg{snap: snap, at: shellNow})
		m = mm.(Model)
		after := mustCard(t, m, key).Col
		if after == before {
			t.Fatalf("the card stayed in %v", before)
		}
		tr, ok := m.motion.Transition(key, shellNow)
		if st := m.motion.Strip(key); !ok || tr.Primary != primaryShuttle || len(st) == 0 || st[len(st)-1].Kind != motionMove {
			t.Fatalf("%v -> %v: transition %+v %v, strip %v", before, after, tr, ok, st)
		}
	})
}

// The strip's glyphs have an ASCII fallback each.
func TestMotionGlyphsFallBack(t *testing.T) {
	keep := renderMode
	t.Cleanup(func() { renderMode = keep })
	want := map[motionKind][2]string{motionStatus: {GlyphNone, "."}, motionDirective: {GlyphPrompt, ">"},
		motionApprove: {GlyphDone, "+"}, motionChallenge: {GlyphChallenge, "x"}, motionMove: {GlyphMove, "*"}}
	for k, w := range want {
		renderMode = finedraw.ModeFine
		if g := motionGlyph(k); g != w[0] {
			t.Errorf("%v: %q, want %q", k, g, w[0])
		}
	}
	renderMode = finedraw.ModeASCII
	for k, w := range want {
		if g := motionGlyph(k); g != w[1] {
			t.Errorf("%v ascii: %q, want %q", k, g, w[1])
		}
	}
	if l, r := shuttleEnds(); l != "[" || r != "]" {
		t.Errorf("ascii capsule %q %q", l, r)
	}
}

// A newer event on a card settles its own running transition before the
// limits are judged: with three inks running, a new change on one of them
// replaces that ink; it is not counted against itself.
func TestMotionNewerEventIsNotCountedAgainstItself(t *testing.T) {
	s := primed("task:a", "task:b", "task:c")
	now := motionT0.Add(time.Second)
	cards := func(line string) []motionCard {
		return []motionCard{{Key: "task:a", Col: boardInProgress, Line: line, Visible: true},
			{Key: "task:b", Col: boardInProgress, Line: line, Visible: true},
			{Key: "task:c", Col: boardInProgress, Line: line, Visible: true}}
	}
	for _, k := range []string{"task:a", "task:b", "task:c"} {
		s.record(k, mev("first"+k, motionStatus), true)
	}
	s.build("v", cards("y"), now, true)
	if n := s.running(primaryInk, now); n != 3 {
		t.Fatalf("inks %d", n)
	}
	later := now.Add(100 * time.Millisecond)
	s.record("task:a", mev("second", motionStatus), true)
	c := cards("y")
	c[0].Line = "z"
	s.build("v", c, later, true)
	if tr, ok := s.Transition("task:a", later); !ok || tr.EventID != "second" || tr.Primary != primaryInk || !tr.Start.Equal(later) {
		t.Fatalf("a: %+v %v, want its new ink", tr, ok)
	}
}

// A card below its column's scroll window is not drawn: a live event on it
// moves its strip and animates nothing, and takes none of the Board's
// budget; a card inside the window animates (§8, reviewer-codex r1).
func TestMotionClippedCardDoesNotAnimate(t *testing.T) {
	pinLocal(t)
	saved := th
	t.Cleanup(func() { th = saved })
	th, _ = ResolveTheme("dark", "", "", false, 1<<24)
	m, _ := boardShell(t, 236, 30, func(s *snapshot) {
		for i := range 30 {
			task := fmt.Sprintf("clip-%02d", i)
			s.board[task] = bus.BoardEntry{Owner: "coder", State: "accepted", Updated: shellNow.Add(-time.Hour).Unix(),
				Request: &bus.RequestInfo{ID: msID(shellNow.Add(-2 * time.Hour)), From: "master", Target: "coder",
					CreatedAt: shellNow.Add(-2 * time.Hour).UnixMilli(), AcceptedAt: shellNow.Add(-2 * time.Hour).UnixMilli()}}
		}
	})
	m.motion.clock = func() time.Time { return shellNow }
	m.cfg.settings.Animations = true
	m.selectCardKey("task:busmon-charm-b") // the window at In progress's top, not at its other-open fold under the cards
	if m.ui.now.open == nil {
		m.ui.now.open = map[string]bool{}
	}
	for _, cv := range m.boardV.cols { // the coder's group unfolded: its cards fill the column past its window
		for _, r := range cv.rows {
			if strings.HasPrefix(r.key, "grp:") {
				m.ui.now.open[r.key] = true
			}
		}
	}
	m.refresh()
	in, out := "", ""
	for _, cv := range m.boardV.cols {
		for i, r := range cv.rows {
			if !strings.HasPrefix(r.key, "task:clip-") {
				continue
			}
			if i >= cv.top && i < cv.top+m.boardV.boardH-2 {
				if in == "" {
					in = r.key
				}
			} else {
				out = r.key
			}
		}
	}
	if in == "" || out == "" {
		t.Fatalf("no card both in and below the window (in %q, out %q)", in, out)
	}
	at := fmt.Sprintf("%d-0", shellNow.Add(-time.Second).UnixMilli())
	mm, _ := m.Update(tailMsg{events: []bus.Event{{ID: at, Kind: "cmd", Type: "directive", From: "master", Target: "coder", Task: strings.TrimPrefix(out, "task:"), Message: "go"}}})
	m = mm.(Model)
	if tr, ok := m.motion.Transition(out, shellNow); ok {
		t.Fatalf("the clipped card %s animates: %+v", out, tr)
	}
	if st := m.motion.Strip(out); len(st) != 1 {
		t.Fatalf("the clipped card's strip %v", st)
	}
	at = fmt.Sprintf("%d-0", shellNow.Add(-time.Second).UnixMilli()+1)
	mm, _ = m.Update(tailMsg{events: []bus.Event{{ID: at, Kind: "cmd", Type: "directive", From: "master", Target: "coder", Task: strings.TrimPrefix(in, "task:"), Message: "go"}}})
	m = mm.(Model)
	if _, ok := m.motion.Transition(in, shellNow); !ok {
		t.Fatalf("the card %s inside the window does not animate", in)
	}
}

// A running transition ends when its card leaves the view with no new
// event (reviewer-codex r2): visible, then clipped, then visible again
// before the end draws the end state, and the clipped card no longer counts
// in alive or against the Board's limits.
func TestMotionScrolledOutSettles(t *testing.T) {
	s := newMotion()
	card := func(vis bool) []motionCard {
		return []motionCard{{Key: "task:a", Col: boardInProgress, Line: "x", Visible: vis}}
	}
	s.build("v", card(true), motionT0, true) // primes
	s.record("task:a", mev("e1", motionStatus), true)
	s.build("v", card(true), motionT0.Add(10*time.Millisecond), true)
	if _, ok := s.Transition("task:a", motionT0.Add(20*time.Millisecond)); !ok {
		t.Fatal("no transition while drawn")
	}
	s.build("v", card(false), motionT0.Add(30*time.Millisecond), true)
	if _, ok := s.Transition("task:a", motionT0.Add(40*time.Millisecond)); ok || s.alive(motionT0.Add(40*time.Millisecond)) || len(s.trans) != 0 {
		t.Fatalf("the clipped card's transition lives on: %+v", s.trans)
	}
	s.build("v", card(true), motionT0.Add(50*time.Millisecond), true)
	if _, ok := s.Transition("task:a", motionT0.Add(60*time.Millisecond)); ok {
		t.Fatal("back in view mid-transition")
	}
}
