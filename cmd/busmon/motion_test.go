package main

import (
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/netbja/agent-bus-monitor/bus"
)

// board-plan-chat-r3 §1.3: the motion model is a column change's 2 s fade,
// drawn by the one tick with a generation.

var motionT0 = time.UnixMilli(1797200000000)

func mcard(key string, col boardCol, vis bool) motionCard {
	return motionCard{Key: key, Col: col, Visible: vis}
}

// primed is a motion state that has recorded the cards once, In progress
// and drawn, so the next build can tell a change.
func primed(keys ...string) *motionState {
	s := newMotion()
	var cards []motionCard
	for _, k := range keys {
		cards = append(cards, mcard(k, boardInProgress, true))
	}
	s.build("v", cards, motionT0, true)
	return s
}

// A column change fades the card from the build's now for 2 s: live just
// before, ended at 2 s, the tint falling from 100 to 1 and 0 at the end. A
// card that stays in its column starts nothing.
func TestMotionColumnChangeFades(t *testing.T) {
	s := primed("task:a", "task:b")
	now := motionT0.Add(time.Second)
	s.build("v", []motionCard{mcard("task:a", boardReview, true), mcard("task:b", boardInProgress, true)}, now, true)
	tr, ok := s.Transition("task:a", now)
	if !ok || tr.Start != now || tr.From != boardInProgress {
		t.Fatalf("no fade from In progress: %+v %v", tr, ok)
	}
	if _, ok := s.Transition("task:b", now); ok {
		t.Fatal("a card that kept its column fades")
	}
	for _, c := range []struct {
		d    time.Duration
		live bool
		tint int
	}{{0, true, 100}, {time.Second, true, 50}, {2*time.Second - time.Millisecond, true, 1}, {2 * time.Second, false, 0}} {
		_, live := s.Transition("task:a", now.Add(c.d))
		if got := tr.fade(now.Add(c.d)); live != c.live || got != c.tint {
			t.Errorf("at %v: live %v tint %d, want %v %d", c.d, live, got, c.live, c.tint)
		}
	}
}

// The first build after startup records the cards only; so does a card's
// first build (a card new on the board), and a card gone is forgotten.
func TestMotionFirstSightDoesNotFade(t *testing.T) {
	s := newMotion()
	s.build("v", []motionCard{mcard("task:a", boardReview, true)}, motionT0, true)
	if len(s.trans) != 0 {
		t.Fatalf("startup: %+v", s.trans)
	}
	s.build("v", []motionCard{mcard("task:a", boardReview, true), mcard("task:new", boardBlocked, true)}, motionT0.Add(time.Second), true)
	if len(s.trans) != 0 {
		t.Fatalf("a new card faded: %+v", s.trans)
	}
	s.build("v", nil, motionT0.Add(2*time.Second), true)
	if len(s.memo) != 0 {
		t.Fatalf("a card gone kept %v", s.memo)
	}
	s.build("v", []motionCard{mcard("task:a", boardBlocked, true)}, motionT0.Add(3*time.Second), true)
	if len(s.trans) != 0 {
		t.Fatalf("a card back after it was gone faded: %+v", s.trans)
	}
}

// Off (the setting, or a palette without the shades) or not drawn, a column
// change starts no fade; the change is still recorded, so the next build
// with the card drawn does not fade it late.
func TestMotionNoFadeWhenOffOrNotDrawn(t *testing.T) {
	for _, c := range []struct {
		name    string
		on, vis bool
	}{{"off", false, true}, {"off screen", true, false}} {
		s := primed("task:a")
		s.build("v", []motionCard{mcard("task:a", boardReview, c.vis)}, motionT0.Add(time.Second), c.on)
		if len(s.trans) != 0 {
			t.Fatalf("%s: %+v", c.name, s.trans)
		}
		s.build("v", []motionCard{mcard("task:a", boardReview, true)}, motionT0.Add(2*time.Second), true)
		if len(s.trans) != 0 {
			t.Fatalf("%s: the change faded late: %+v", c.name, s.trans)
		}
	}
}

// A running fade ends when its card leaves the view (scrolled out, its
// column hidden): drawn, then clipped, then drawn again before the end
// draws the end state, and alive no longer counts it.
func TestMotionScrolledOutSettles(t *testing.T) {
	s := primed("task:a")
	s.build("v", []motionCard{mcard("task:a", boardReview, true)}, motionT0.Add(10*time.Millisecond), true)
	if _, ok := s.Transition("task:a", motionT0.Add(20*time.Millisecond)); !ok {
		t.Fatal("no fade while drawn")
	}
	s.build("v", []motionCard{mcard("task:a", boardReview, false)}, motionT0.Add(30*time.Millisecond), true)
	if s.alive(motionT0.Add(40*time.Millisecond)) || len(s.trans) != 0 {
		t.Fatalf("the clipped card's fade lives on: %+v", s.trans)
	}
	s.build("v", []motionCard{mcard("task:a", boardReview, true)}, motionT0.Add(50*time.Millisecond), true)
	if _, ok := s.Transition("task:a", motionT0.Add(60*time.Millisecond)); ok {
		t.Fatal("back in view mid-fade")
	}
}

// A change of the Board's view (tab, filter, columns shown) settles first:
// no fade crosses it, and the first build in the new view records the
// cards only.
func TestMotionViewChangeSettles(t *testing.T) {
	s := primed("task:a")
	s.build("other", []motionCard{mcard("task:a", boardReview, true)}, motionT0.Add(time.Second), true)
	if len(s.trans) != 0 {
		t.Fatalf("a fade across a view change: %+v", s.trans)
	}
}

// The tick: no frame at rest; one outstanding frame while a fade lives; a
// frame of an old generation is dropped and re-arms nothing; the frame at
// the fade's end leaves the model at rest.
func TestMotionTick(t *testing.T) {
	s := primed("task:a")
	if cmd := s.cmd(motionT0, motionFrame); cmd != nil {
		t.Fatal("a frame at rest")
	}
	now := motionT0.Add(time.Second)
	s.build("v", []motionCard{mcard("task:a", boardReview, true)}, now, true)
	if s.cmd(now, motionFrame) == nil || !s.armed {
		t.Fatal("no frame while a fade lives")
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
	s.build("v", []motionCard{mcard("task:a", boardReview, true)}, now, true) // re-primes after the settle
	s.build("v", []motionCard{mcard("task:a", boardBlocked, true)}, now, true)
	if s.cmd(now, motionFrame) == nil {
		t.Fatal("no frame for the new fade")
	}
	if !s.tick(motionTickMsg{gen: s.gen, at: now.Add(motionFade)}) || s.ticks != 1 {
		t.Fatal("the current frame was dropped")
	}
	if s.alive(now.Add(motionFade)) || s.cmd(now.Add(motionFade), motionFrame) != nil {
		t.Fatal("a frame after the fade ended")
	}
}

// Through busmon: a poll that moves a drawn card to another column fades
// both its lines in Accent and arms the frame; the frames run for at most
// 2 s, then none is armed and no cell is tinted. Off, or under NO_COLOR, the
// move draws its end state and arms nothing. A resize settles and its stale
// frame is dropped.
func TestMotionInBusmon(t *testing.T) {
	pinLocal(t)
	key := "task:" + hostileTask
	run := func(t *testing.T, on, noColor bool) (Model, tea.Cmd, *time.Time) {
		saved := th
		t.Cleanup(func() { th = saved })
		th, _ = ResolveTheme("dark", "", "", noColor, 1<<24)
		m, _ := boardShell(t, 236, 60, nil)
		clock := shellNow
		m.motion.clock = func() time.Time { return clock }
		m.cfg.settings.Animations = on
		before := mustCard(t, m, key).Col
		snap := m.snap
		snap.board = map[string]bus.BoardEntry{}
		for k, v := range m.snap.board {
			snap.board[k] = v
		}
		e := snap.board[hostileTask]
		e.State = "blocked"
		snap.board[hostileTask] = e
		snap.requests = boardRequests(snap.board)
		mm, cmd := m.Update(pollMsg{snap: snap, at: shellNow})
		m = mm.(Model)
		if after := mustCard(t, m, key).Col; after == before {
			t.Fatalf("the card stayed in %v", before)
		}
		return m, cmd, &clock
	}
	tinted := func(g *grid) (rows int, role Role) {
		for y := 0; y < g.h; y++ {
			for x := 0; x < g.w; x++ {
				if c := g.at(x, y); c.st.Tint > 0 {
					rows, role = rows+1, c.st.TintRole
					break
				}
			}
		}
		return rows, role
	}

	t.Run("on", func(t *testing.T) {
		m, _, clock := run(t, true, false)
		if _, ok := m.motion.Transition(key, shellNow); !ok || !m.motion.armed {
			t.Fatalf("no fade, or no frame armed: armed %v", m.motion.armed)
		}
		if rows, role := tinted(m.grid()); rows != 2 || role != RoleAccent {
			t.Fatalf("p=0: %d tinted rows in %v, want the card's 2 lines in Accent", rows, role)
		}
		frames := 0 // the fade's 50 ms frames; a working card's shimmer then keeps the 160 ms one (board_progress.go)
		for m.motion.armed && m.motion.frame(*clock, motionFrame) == motionFrame && frames < 100 {
			*clock = clock.Add(motionFrame)
			mm, _ := m.Update(motionTickMsg{gen: m.motion.gen, at: *clock})
			m = mm.(Model)
			frames++
		}
		if elapsed := clock.Sub(shellNow); elapsed > motionFade || m.motion.armed && !m.motion.shimmer {
			t.Fatalf("frames ran %v (%d), armed %v: want at most %v, then none but the shimmer's", elapsed, frames, m.motion.armed, motionFade)
		}
		if _, ok := m.motion.Transition(key, *clock); ok {
			t.Fatalf("the fade still runs after %v", motionFade)
		}
		if rows, _ := tinted(m.grid()); rows != 0 {
			t.Fatalf("after the fade: %d tinted rows", rows)
		}
	})
	for _, c := range []struct {
		name        string
		on, noColor bool
	}{{"off", false, false}, {"NO_COLOR", true, true}} {
		t.Run(c.name, func(t *testing.T) {
			m, _, _ := run(t, c.on, c.noColor)
			if _, ok := m.motion.Transition(key, shellNow); ok || m.motion.armed {
				t.Fatal("a fade, or a frame armed")
			}
			if rows, _ := tinted(m.grid()); rows != 0 {
				t.Fatalf("%d tinted rows", rows)
			}
		})
	}
	t.Run("resize", func(t *testing.T) {
		m, _, _ := run(t, true, false)
		gen := m.motion.gen
		mm, _ := m.Update(tea.WindowSizeMsg{Width: 200, Height: 60})
		m = mm.(Model)
		if _, ok := m.motion.Transition(key, shellNow); ok || m.motion.gen == gen || m.motion.armed && !m.motion.shimmer {
			t.Fatal("the resize did not settle") // a working card's shimmer re-arms under the new generation
		}
		mm, _ = m.Update(motionTickMsg{gen: gen, at: shellNow.Add(motionFrame)})
		if m = mm.(Model); m.motion.ticks != 0 || m.motion.armed && !m.motion.shimmer {
			t.Fatalf("the stale frame was taken: ticks %d", m.motion.ticks)
		}
	})
}

// The tint draws a background in true colour only: 256 and 16 colours and
// NO_COLOR draw the end state (moved from the ink's test, board-plan I).
func TestFadeTintNeedsTrueColour(t *testing.T) {
	for _, c := range []struct {
		colors  int
		noColor bool
		bg      bool
	}{{1 << 24, false, true}, {256, false, false}, {16, false, false}, {1 << 24, true, false}} {
		th, _ := ResolveTheme("dark", "", "", c.noColor, c.colors)
		_, bg, _ := th.termStyle(cellStyle{Role: RoleText, Tint: 100, TintRole: RoleAccent}).Decompose()
		_, none, _ := th.termStyle(cellStyle{Role: RoleText}).Decompose()
		if got := bg != none; got != c.bg {
			t.Errorf("%d colours, NO_COLOR %v: tint draws a background %v, want %v", c.colors, c.noColor, got, c.bg)
		}
	}
	th, _ := ResolveTheme("dark", "", "", false, 1<<24)
	if th.Tinted(RoleAccent, 100) == th.Tinted(RoleAccent, 13) {
		t.Error("the tint does not fade: the same colour at 100 and 13")
	}
}
