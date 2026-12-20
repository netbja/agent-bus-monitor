package main

import (
	"bufio"
	"fmt"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"
)

// capEvent is one event of the capture (testdata/motion_capture.txt).
type capEvent struct {
	at   time.Duration
	card int
	kind motionKind
	to   boardCol
	move bool
}

func loadMotionCapture(t *testing.T) []capEvent {
	t.Helper()
	f, err := os.Open("testdata/motion_capture.txt")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	kinds := map[string]motionKind{"status": motionStatus, "directive": motionDirective, "approve": motionApprove, "challenge": motionChallenge}
	cols := map[string]boardCol{"progress": boardInProgress, "review": boardReview, "merge": boardReview} // Merge is drawn in Review (board-redesign §3.1)
	var out []capEvent
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		l := sc.Text()
		if l == "" || strings.HasPrefix(l, "#") {
			continue
		}
		var ms, card int
		var kind, to string
		if _, err := fmt.Sscan(l, &ms, &card, &kind, &to); err != nil {
			t.Fatalf("%q: %v", l, err)
		}
		k, ok := kinds[kind]
		if !ok {
			t.Fatalf("%q: kind %q", l, kind)
		}
		c, move := cols[to]
		out = append(out, capEvent{at: time.Duration(ms) * time.Millisecond, card: card, kind: k, to: c, move: move})
	}
	return out
}

// timingResult is what one timing set did with the capture.
type timingResult struct {
	events, first   int // events, and those that only placed a new card
	strips, inks    int // transitions started: the strip alone, with an ink
	shuttles        int
	coalesced       int // drawn as their end state at once: past the global limits
	cut             int // a running transition a newer event on its card settled
	ticks           int // motion frames
	maxInks, maxFly int
}

// replayMotion runs the capture through the Board's motion model at 50 ms
// frames, as busmon would (every card drawn, animations on), with timings.
func replayMotion(evs []capEvent, timings struct{ Strip, Ink, Shuttle time.Duration }) timingResult {
	saved := motionTimings
	motionTimings = timings
	defer func() { motionTimings = saved }()
	var r timingResult
	s := newMotion()
	t0 := motionT0
	now := t0
	type card struct {
		col  boardCol
		line string
	}
	cards := map[int]*card{}
	order := []int{}
	view := func() []motionCard {
		out := make([]motionCard, 0, len(order))
		for _, n := range order {
			c := cards[n]
			out = append(out, motionCard{Key: "c" + strconv.Itoa(n), Col: c.col, Line: c.line, Visible: true})
		}
		return out
	}
	frames := func(until time.Time) {
		for s.alive(now) && !now.Add(motionFrame).After(until) {
			now = now.Add(motionFrame)
			s.tick(motionTickMsg{gen: s.gen, at: now})
			r.ticks++
			r.maxInks = max(r.maxInks, s.running(primaryInk, now))
			r.maxFly = max(r.maxFly, s.running(primaryShuttle, now))
		}
	}
	s.build("board", nil, now, true)
	for i, e := range evs {
		at := t0.Add(e.at)
		frames(at)
		now = at
		r.events++
		key := "c" + strconv.Itoa(e.card)
		c, seen := cards[e.card]
		if !seen {
			col := boardInProgress
			if e.move {
				col = e.to
			}
			cards[e.card] = &card{col: col, line: "0"}
			order = append(order, e.card)
			s.build("board", view(), now, true) // a new card is placed, never animated
			r.first++
			continue
		}
		if old, ok := s.trans[key]; ok && old.live(now) {
			r.cut++
		}
		id := fmt.Sprintf("e%d", i)
		s.record(key, motionEvent{ID: id, Kind: e.kind, At: at}, true)
		moved := e.move && c.col != e.to
		if moved {
			c.col = e.to
		}
		if e.kind != motionStatus {
			c.line = id // the step line changes with the event
		}
		s.build("board", view(), now, true)
		tr, ok := s.trans[key]
		switch {
		case !ok || !tr.Start.Equal(now):
			r.coalesced++
		case tr.Primary == primaryShuttle:
			r.shuttles++
		case tr.Primary == primaryInk:
			r.inks++
		default:
			r.strips++
		}
		r.maxInks = max(r.maxInks, s.running(primaryInk, now))
		r.maxFly = max(r.maxFly, s.running(primaryShuttle, now))
	}
	frames(now.Add(time.Hour))
	return r
}

// burstCapture is acceptance B3 repeated: ten cards placed, then each
// second for four seconds five moves and eight updates at once, two of the
// updates on one card.
func burstCapture() []capEvent {
	var out []capEvent
	for c := 1; c <= 10; c++ {
		out = append(out, capEvent{card: c, kind: motionStatus, to: boardInProgress, move: true})
	}
	cols := []boardCol{boardReview, boardBlocked}
	for b := range 4 {
		at := time.Minute + time.Duration(b)*time.Second
		for c := 1; c <= 5; c++ {
			out = append(out, capEvent{at: at, card: c, kind: motionApprove, to: cols[(b+c)%2], move: true})
		}
		for _, c := range []int{6, 7, 8, 9, 10, 6, 7, 8} {
			out = append(out, capEvent{at: at, card: c, kind: motionDirective})
		}
	}
	return out
}

// The timing comparison of board-plan J (§8): the first timings, 1200/2600/
// 1150 ms (strip/ink/shuttle), against 800/1600/850 on the same captured
// events. Run with -v for the table; the PR note reads it. Either set keeps
// the global limits (one shuttle, three inks) and starts the same
// transitions; the shorter one cuts fewer and spends fewer frames.
func TestMotionTimingComparison(t *testing.T) {
	evs := loadMotionCapture(t)
	if len(evs) < 100 {
		t.Fatalf("the capture has %d events", len(evs))
	}
	sets := []struct {
		name    string
		timings struct{ Strip, Ink, Shuttle time.Duration }
	}{
		{"1200/2600/1150", struct{ Strip, Ink, Shuttle time.Duration }{1200 * time.Millisecond, 2600 * time.Millisecond, 1150 * time.Millisecond}},
		{"800/1600/850", struct{ Strip, Ink, Shuttle time.Duration }{800 * time.Millisecond, 1600 * time.Millisecond, 850 * time.Millisecond}},
	}
	if motionTimings != sets[0].timings {
		t.Fatalf("the default timings are %+v, want the approved first set", motionTimings)
	}
	for _, sc := range []struct {
		name string
		evs  []capEvent
	}{{"capture", evs}, {"B3 burst x4", burstCapture()}} {
		t.Run(sc.name, func(t *testing.T) { compareTimings(t, sc.evs, sets) })
	}
}

func compareTimings(t *testing.T, evs []capEvent, sets []struct {
	name    string
	timings struct{ Strip, Ink, Shuttle time.Duration }
}) {
	var res []timingResult
	t.Logf("%-15s %6s %6s %6s %5s %8s %9s %4s %6s %8s %7s", "timings", "events", "placed", "strip", "ink", "shuttle", "coalesced", "cut", "frames", "max ink", "max fly")
	for _, set := range sets {
		r := replayMotion(evs, set.timings)
		res = append(res, r)
		t.Logf("%-15s %6d %6d %6d %5d %8d %9d %4d %6d %8d %7d", set.name, r.events, r.first, r.strips, r.inks, r.shuttles, r.coalesced, r.cut, r.ticks, r.maxInks, r.maxFly)
		if r.maxInks > motionInks || r.maxFly > motionFlies {
			t.Errorf("%s: %d inks and %d shuttles at once, past the limits", set.name, r.maxInks, r.maxFly)
		}
		if r.strips+r.inks+r.shuttles+r.coalesced+r.first != r.events {
			t.Errorf("%s: %+v does not add up", set.name, r)
		}
	}
	if a, b := res[0], res[1]; b.ticks >= a.ticks || b.cut > a.cut || b.coalesced > a.coalesced {
		t.Errorf("the shorter timings do not spend fewer frames, cut or coalesce less: %+v vs %+v", a, b)
	}
}
