package main

import (
	"fmt"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/netbja/agent-bus-monitor/internal/finedraw"

	"github.com/netbja/agent-bus-monitor/bus"
)

// A column change records where the card came from and the card that
// followed it there: the shuttle folds it in place (board-plan J).
func TestShuttleRecordsItsSource(t *testing.T) {
	s := newMotion()
	s.build("v", []motionCard{
		{Key: "task:a", Col: boardReview, Line: "x", Visible: true, Next: "task:b"},
		{Key: "task:b", Col: boardReview, Line: "y", Visible: true},
	}, motionT0, true)
	now := motionT0.Add(time.Second)
	s.build("v", []motionCard{
		{Key: "task:a", Col: boardInProgress, Line: "x", Visible: true},
		{Key: "task:b", Col: boardReview, Line: "y", Visible: true},
	}, now, true)
	tr, ok := s.Transition("task:a", now)
	if !ok || tr.Primary != primaryShuttle || tr.From != boardReview || tr.Next != "task:b" {
		t.Fatalf("%+v %v, want a shuttle from Review before task:b", tr, ok)
	}
}

// The shuttle's phases (directive §1 D): the card folds to one line where it
// stood (0-25%), rides the rail under the headers as ▐ title ▌ with a ━ wake
// (25-70%), then unfolds in its new column (70-100%). Counts follow what is
// drawn, the card in flight counted once; other cards reflow; the list's
// selection never moves; no ink runs during the flight.
func TestShuttleInBusmon(t *testing.T) {
	pinLocal(t)
	key := "task:" + hostileTask
	stood, before := -1, 0 // the card's first row in Review before it moved, and its rows
	run := func(t *testing.T, on, noColor bool) (*Model, map[boardCol]int, int, func(time.Duration) *grid) {
		saved := th
		t.Cleanup(func() { th = saved })
		th, _ = ResolveTheme("dark", "", "", noColor, 1<<24)
		m, _ := boardShell(t, 236, 60, nil)
		clock := shellNow
		m.motion.clock = func() time.Time { return clock }
		m.cfg.settings.Animations = on
		if c, _ := m.boardColOfKey(key); c != boardReview {
			t.Fatalf("the card starts in %v, want Review", c)
		}
		before = len(rowsOf(m, boardReview, key))
		stood = firstRow(m, boardReview, func(r boardLine) bool { return r.key == key })
		snap := m.snap
		snap.board = map[string]bus.BoardEntry{}
		for k, v := range m.snap.board {
			snap.board[k] = v
		}
		e := snap.board[hostileTask]
		e.State = "accepted" // Review -> In progress
		snap.board[hostileTask] = e
		snap.requests = boardRequests(snap.board)
		mm, _ := m.Update(pollMsg{snap: snap, at: shellNow})
		m = mm.(Model)
		if c, _ := m.boardColOfKey(key); c != boardInProgress {
			t.Fatalf("the card is in %v after the poll, want In progress (the move applies at once)", c)
		}
		final := map[boardCol]int{}
		total := 0
		for _, c := range boardColsOf(m.ui.now.done) {
			final[c] = m.board.count(c)
			total += final[c]
		}
		if before == 0 {
			t.Fatal("the card had no rows in Review")
		}
		mp := &m // the frames move this model on: the subtests read it here
		at := func(d time.Duration) *grid {
			clock = shellNow.Add(d)
			mm, _ := mp.Update(motionTickMsg{gen: mp.motion.gen, at: clock})
			*mp = mm.(Model)
			return mp.grid()
		}
		return mp, final, total, at
	}
	frac := func(p float64) time.Duration { return time.Duration(p * float64(motionTimings.Shuttle)) }

	t.Run("on", func(t *testing.T) {
		mp, final, total, at := run(t, true, false)
		tr, ok := mp.motion.Transition(key, shellNow)
		if !ok || tr.Primary != primaryShuttle || tr.From != boardReview {
			t.Fatalf("no shuttle: %+v %v", tr, ok)
		}
		sel := mp.lists.now.Selected()

		// Fold: a ghost in Review, nothing yet in In progress; Review still counts it.
		g := at(frac(0.1))
		if n := len(ghostRowsOf(*mp, boardReview, key)); n == 0 {
			t.Errorf("p=0.1: no folding ghost in Review")
		}
		if n := len(rowsOf(*mp, boardInProgress, key)); n != 0 {
			t.Errorf("p=0.1: %d rows already in In progress", n)
		}
		if mp.boardV.counts[boardReview] != final[boardReview]+1 || mp.boardV.counts[boardInProgress] != final[boardInProgress]-1 {
			t.Errorf("p=0.1: counts %v, want Review %d and In progress %d (as drawn)", mp.boardV.counts, final[boardReview]+1, final[boardInProgress]-1)
		}
		g10 := len(ghostRowsOf(*mp, boardReview, key))
		if at := firstRow(*mp, boardReview, func(r boardLine) bool { return r.ghost == key }); at != stood {
			t.Errorf("p=0.1: the ghost folds at row %d of Review, the card stood at %d", at, stood)
		}
		at(frac(0.2))
		if g20 := len(ghostRowsOf(*mp, boardReview, key)); g20 >= g10 || g20 < 1 || g10 >= before {
			t.Errorf("the ghost does not fold: %d rows standing, %d at p=0.1, %d at p=0.2", before, g10, g20)
		}
		if n := len(rowsOf(*mp, boardReview, key)); n != 0 { // the ghost holds no key: no click or selection lands on it
			t.Errorf("p=0.2: %d rows in Review carry the card's key", n)
		}

		// Rail: the capsule on the rule line, in neither column; counted once.
		g = at(frac(0.5))
		if len(ghostRowsOf(*mp, boardReview, key)) != 0 || len(rowsOf(*mp, boardInProgress, key)) != 0 {
			t.Errorf("p=0.5: the card is drawn in a column during its flight")
		}
		y, x := railCapsule(g)
		if y < 0 {
			t.Fatalf("p=0.5: no capsule ▐ on screen")
		}
		if c := g.at(x, y); c.st.Role != RoleAccent {
			t.Errorf("p=0.5: the capsule's end is role %v, want the accent", c.st.Role)
		}
		if !strings.Contains(g.rowText(y), GlyphFocusBar) {
			t.Errorf("p=0.5: no ━ wake on the rail: %q", g.rowText(y))
		}
		if mp.boardV.counts[boardReview] != final[boardReview] || mp.boardV.counts[boardInProgress] != final[boardInProgress]-1 {
			t.Errorf("p=0.5: counts %v", mp.boardV.counts)
		}
		if !frameHas(g, fmt.Sprintf("%d card", total)) {
			t.Errorf("p=0.5: the frame does not count the card in flight once (%d cards)", total)
		}
		x50 := x
		railMid, railY := []rune(g.rowText(y)), y
		capEnd := -1 // the capsule's right end
		for i := x; i < len(railMid); i++ {
			if string(railMid[i]) == GlyphEighth4 {
				capEnd = i
				break
			}
		}
		mid := colRows(*mp, boardInProgress)
		g = at(frac(0.6))
		if _, x60 := railCapsule(g); x60 >= x50 {
			t.Errorf("the capsule does not ride towards In progress (left of Review): x %d then %d", x50, x60)
		}

		// Unfold: In progress grows its rows back, the ghost gone.
		at(frac(0.8))
		u80 := len(rowsOf(*mp, boardInProgress, key))
		if u80 == 0 {
			t.Errorf("p=0.8: the card does not unfold in In progress")
		}
		g = at(frac(0.95))
		if u95 := len(rowsOf(*mp, boardInProgress, key)); u95 < u80 {
			t.Errorf("the card folds back: %d rows at p=0.8, %d at p=0.95", u80, u95)
		}
		if y, _ := railCapsule(g); y >= 0 {
			t.Errorf("p=0.95: the capsule still on the rail")
		}

		// End: the layout at rest, counts as the board's, no ink ever.
		g = at(motionTimings.Shuttle + motionTimings.Strip)
		n := len(rowsOf(*mp, boardInProgress, key))
		if n <= u80 {
			t.Errorf("after the flight: %d rows, not more than at p=0.8 (%d): no unfold", n, u80)
		}
		if capEnd < 0 {
			t.Error("p=0.5: the capsule has no right end")
		} else {
			from := capEnd + 1
			for from < len(railMid) && string(railMid[from]) == GlyphFocusBar { // its wake (the flight runs left)
				from++
			}
			if rest := []rune(g.rowText(railY)); string(railMid[from:]) != string(rest[from:]) { // the rail draws its own cells only
				t.Errorf("p=0.5: the rule right of the capsule is not the rule at rest:\n mid %q\nrest %q", string(railMid[from:]), string(rest[from:]))
			}
		}
		if rest := colRows(*mp, boardInProgress); mid != rest-n { // the other cards closed up: no blank where it lands
			t.Errorf("In progress had %d rows mid-flight, want %d (%d at rest less the card's %d)", mid, rest-n, rest, n)
		}
		for c, n := range final {
			if mp.boardV.counts[c] != n {
				t.Errorf("after the flight: %v counts %d, want %d", c, mp.boardV.counts[c], n)
			}
		}
		if anyTint(g) {
			t.Error("an ink ran during the shuttle")
		}
		if mp.lists.now.Selected() != sel {
			t.Errorf("the selection moved: %q then %q", sel, mp.lists.now.Selected())
		}
	})
	for _, c := range []struct {
		name        string
		on, noColor bool
	}{{"off", false, false}, {"NO_COLOR", true, true}} {
		t.Run(c.name, func(t *testing.T) {
			mp, _, _, at := run(t, c.on, c.noColor)
			g := at(frac(0.5))
			if y, _ := railCapsule(g); y >= 0 {
				t.Error("a capsule on the rail")
			}
			if len(rowsOf(*mp, boardInProgress, key)) == 0 {
				t.Error("the card is not at its end state at once")
			}
		})
	}
	// ASCII drawing: the capsule's ends are [ ] and its wake =.
	t.Run("ascii", func(t *testing.T) {
		withRendering(t, finedraw.ModeASCII)
		_, _, _, at := run(t, true, false)
		g := at(frac(0.5))
		rail := -1
		for y := 0; y < g.h; y++ {
			if row := g.rowText(y); strings.Contains(row, "[ ") && strings.Contains(row, "=") {
				rail = y
			}
			if row := g.rowText(y); strings.Contains(row, GlyphCapsuleL) || strings.Contains(row, GlyphFocusBar) {
				t.Errorf("row %d draws a non-ASCII shuttle glyph: %q", y, row)
			}
		}
		if rail < 0 {
			t.Error("no ASCII capsule [ title ] with its = wake")
		}
	})
	// A resize settles the flight: the next frame is the end state (§8).
	t.Run("resize", func(t *testing.T) {
		mp, _, _, _ := run(t, true, false)
		mm, _ := mp.Update(motionTickMsg{gen: mp.motion.gen, at: shellNow.Add(frac(0.5))})
		m := step(t, mm.(Model), tea.WindowSizeMsg{Width: 230, Height: 58})
		if y, _ := railCapsule(m.grid()); y >= 0 {
			t.Error("a capsule after the resize")
		}
		if len(rowsOf(m, boardInProgress, key)) == 0 {
			t.Error("the card not in In progress after the resize")
		}
	})
}

// The ghost folds before the card that followed it; with none (the last
// card, or one that stood in a group), before the column's tail folds
// (queued, other open), never under them.
func TestShuttleGhostPlace(t *testing.T) {
	pinLocal(t)
	m, _ := boardShell(t, 236, 60, nil)
	key := "task:" + hostileTask
	rows := []boardLine{{key: "task:x", bar: true}, {key: "task:y", bar: true}, {key: boardFoldQueued, bar: true}, {key: boardFoldOther, bar: true}}
	for _, c := range []struct {
		next string
		at   int
	}{{"task:y", 1}, {"", 2}, {"task:gone", 2}} {
		out := m.ghostRows(rows, flight{key: key, tr: transition{Next: c.next}, p: 0.1}, 30)
		at := -1
		for i, r := range out {
			if r.ghost == key {
				at = i
				break
			}
		}
		if at != c.at {
			t.Errorf("next %q: the ghost at row %d, want %d", c.next, at, c.at)
		}
	}
}

// A source column scrolled out of the Board enters from its own side: from
// the right at the right edge, riding left with its wake to the right of the
// capsule; from the left at 0, riding right with its wake to the left (r2,
// foureyes). The destination, Review, is shown.
func TestShuttleRailFromOffScreen(t *testing.T) {
	pinLocal(t)
	m, _ := boardShell(t, 236, 60, nil)
	key := "task:" + hostileTask
	if c, _ := m.boardColOfKey(key); c != boardReview {
		t.Fatalf("the card is in %v, want Review", c)
	}
	const w = 80
	all := boardColsOf(false)
	l, r := shuttleEnds()
	for _, c := range []struct {
		name  string
		from  boardCol
		shown []boardColView
		edge  func(x, cw int) bool
	}{
		{"from the right", boardBlocked, []boardColView{{col: boardInProgress, x: 0, w: 39}, {col: boardReview, x: 40, w: 39}},
			func(x, cw int) bool { return x == w-cw }},
		{"from the left", boardInProgress, []boardColView{{col: boardReview, x: 0, w: 39}, {col: boardBlocked, x: 40, w: 39}},
			func(x, cw int) bool { return x == 0 }},
	} {
		t.Run(c.name, func(t *testing.T) {
			shown := c.shown
			f := flight{key: key, tr: transition{From: c.from}}
			f.p = shuttleFold + 0.001 // the rail's first frame
			x, line, ok := m.railLine(f, shown, all, w)
			if !ok {
				t.Fatal("no rail")
			}
			cw := Width(l) + Width(r) + 2 + Width(Truncate(Preview(nowScrub(mustCard(t, m, key).Row.Subject)), shuttleTitle))
			if c.from == boardBlocked {
				if line[0].Text != l || !c.edge(x, cw) {
					t.Errorf("enters at x %d (line %q), want the capsule first at %d", x, segText(line), w-cw)
				}
			} else if !c.edge(x, cw) {
				t.Errorf("enters at x %d, want 0", x)
			}
			f.p = 0.5
			x, line, _ = m.railLine(f, shown, all, w)
			first, last := line[0].Text, line[len(line)-1].Text
			if c.from == boardBlocked && (first != l || last != GlyphFocusBar) {
				t.Errorf("p=0.5 from the right: %q at %d, want the capsule then its wake (riding left)", segText(line), x)
			}
			if c.from == boardInProgress && (first != GlyphFocusBar || last != r) {
				t.Errorf("p=0.5 from the left: %q at %d, want the wake then the capsule (riding right)", segText(line), x)
			}
		})
	}
}

// rowsOf are the card's own rows in column c as the fill laid them out.
func rowsOf(m Model, c boardCol, key string) []boardLine {
	var out []boardLine
	for _, cv := range m.boardV.cols {
		if cv.col != c {
			continue
		}
		for _, r := range cv.rows {
			if r.key == key {
				out = append(out, r)
			}
		}
	}
	return out
}

// firstRow is the index of column c's first row that is, -1 none.
func firstRow(m Model, c boardCol, is func(boardLine) bool) int {
	for _, cv := range m.boardV.cols {
		if cv.col != c {
			continue
		}
		for i, r := range cv.rows {
			if is(r) {
				return i
			}
		}
	}
	return -1
}

// colRows is how many rows column c has in the fill's layout.
func colRows(m Model, c boardCol) int {
	for _, cv := range m.boardV.cols {
		if cv.col == c {
			return len(cv.rows)
		}
	}
	return -1
}

// ghostRowsOf are the folding rows the card left in column c.
func ghostRowsOf(m Model, c boardCol, key string) []boardLine {
	var out []boardLine
	for _, cv := range m.boardV.cols {
		if cv.col != c {
			continue
		}
		for _, r := range cv.rows {
			if r.ghost == key {
				out = append(out, r)
			}
		}
	}
	return out
}

// railCapsule is the screen cell of the capsule's left end, -1 none.
func railCapsule(g *grid) (int, int) {
	for y := 0; y < g.h; y++ {
		for x := 0; x < g.w; x++ {
			if g.at(x, y).text == GlyphCapsuleL {
				return y, x
			}
		}
	}
	return -1, -1
}

func frameHas(g *grid, s string) bool {
	for y := 0; y < g.h; y++ {
		if strings.Contains(g.rowText(y), s) {
			return true
		}
	}
	return false
}
