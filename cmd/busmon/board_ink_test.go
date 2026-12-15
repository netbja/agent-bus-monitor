package main

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/netbja/agent-bus-monitor/bus"
)

// segText is a line's text, its segments joined.
func segText(l Line) string {
	var sb strings.Builder
	for _, s := range l {
		sb.WriteString(s.Text)
	}
	return sb.String()
}

// The ink's frames (directive §1 B): the old text struck left to right with
// ─ over the first 12%, then the new text on the event's tint drying back in
// 8 steps; the bar's ┃ fades over the same time.
func TestInkFrames(t *testing.T) {
	cur := Line{{Text: " "}, {Text: "working on it", Role: RoleDim}}
	for _, c := range []struct {
		p      float64
		text   string
		tint   int
		struck bool
	}{
		{0, " accepted 2m", 100, true},
		{0.06, " ──────ed 2m", 100, true},
		{0.119, " " + strings.Repeat("─", 11), 100, true},
		{0.12, " working on it", 100, false},
		{0.5, " working on it", 63, false},
		{0.99, " working on it", 13, false},
	} {
		l := inkRow("accepted 2m", cur, 20, c.p, RoleError)
		if got := segText(l); got != c.text {
			t.Errorf("p=%v: text %q, want %q", c.p, got, c.text)
		}
		for _, s := range l {
			if strings.TrimSpace(s.Text) == "" && s.Text == " " && s.Tint == 0 && !c.struck {
				continue
			}
			if !c.struck && (s.Tint != c.tint || s.TintRole != RoleError) {
				t.Errorf("p=%v: %q tint %d role %v, want %d on RoleError", c.p, s.Text, s.Tint, s.TintRole, c.tint)
			}
			if c.struck && s.Tint != 0 {
				t.Errorf("p=%v: the struck text is tinted", c.p)
			}
		}
		if b := inkBar(c.p, RoleError); b.Text != "┃" || b.Role != RoleError || b.Fade < 1 || b.Fade > 100 {
			t.Errorf("p=%v: bar %+v", c.p, b)
		}
	}
	if a, b := inkBar(0.1, RoleOK).Fade, inkBar(0.9, RoleOK).Fade; a <= b {
		t.Errorf("the bar does not fade: %d then %d", a, b)
	}
	if got := inkTint(0.05); got != 100 {
		t.Errorf("the Activity row during the strike: tint %d, want 100", got)
	}
	if got := inkTint(0.5); got != 63 {
		t.Errorf("the Activity row at p 0.5: tint %d, want the card's 63", got)
	}
}

// The transition keeps the line that changed and its old text, whichever
// comes first: the event, then the board's new line (the next build lifts
// the event's strip-only transition to ink), or the line with the event.
func TestInkRecordsTheChangedLine(t *testing.T) {
	now := motionT0.Add(time.Second)
	t.Run("together", func(t *testing.T) {
		s := newMotion()
		s.build("v", []motionCard{{Key: "task:a", Col: boardInProgress, Line: "stage\nold words", Visible: true}}, motionT0, true)
		s.record("task:a", mev("e1", motionDirective), true)
		s.build("v", []motionCard{{Key: "task:a", Col: boardInProgress, Line: "stage\nnew words", Visible: true}}, now, true)
		tr, ok := s.Transition("task:a", now)
		if !ok || tr.Primary != primaryInk || tr.InkRow != 1 || tr.InkOld != "old words" || tr.EventID != "e1" {
			t.Fatalf("%+v %v", tr, ok)
		}
	})
	t.Run("event first", func(t *testing.T) {
		s := newMotion()
		s.build("v", []motionCard{{Key: "task:a", Col: boardInProgress, Line: "old words", Visible: true}}, motionT0, true)
		s.record("task:a", mev("e1", motionStatus), true)
		s.build("v", []motionCard{{Key: "task:a", Col: boardInProgress, Line: "old words", Visible: true}}, motionT0, true)
		if tr, ok := s.Transition("task:a", motionT0); !ok || tr.Primary != primaryNone {
			t.Fatalf("the event alone: %+v %v", tr, ok)
		}
		s.build("v", []motionCard{{Key: "task:a", Col: boardInProgress, Line: "new words", Visible: true}}, now, true)
		tr, ok := s.Transition("task:a", now)
		if !ok || tr.Primary != primaryInk || tr.InkRow != 0 || tr.InkOld != "old words" || tr.EventID != "e1" || !tr.Start.Equal(now) {
			t.Fatalf("the line after its event: %+v %v", tr, ok)
		}
	})
	for _, c := range []struct {
		name  string
		after time.Duration
		ink   bool
	}{{"line first", time.Second, true}, {"line long before", inkJoin + time.Second, false}} {
		t.Run(c.name, func(t *testing.T) {
			s := newMotion()
			s.build("v", []motionCard{{Key: "task:a", Col: boardInProgress, Line: "old words", Visible: true}}, motionT0, true)
			s.build("v", []motionCard{{Key: "task:a", Col: boardInProgress, Line: "new words", Visible: true}}, now, true)
			if _, ok := s.Transition("task:a", now); ok {
				t.Fatal("the line alone animated")
			}
			later := now.Add(c.after)
			s.record("task:a", mev("e1", motionDirective), true)
			s.build("v", []motionCard{{Key: "task:a", Col: boardInProgress, Line: "new words", Visible: true}}, later, true)
			tr, ok := s.Transition("task:a", later)
			if got := ok && tr.Primary == primaryInk && tr.InkOld == "old words" && tr.EventID == "e1"; got != c.ink {
				t.Fatalf("the event %v after its line: %+v %v, want ink %v", c.after, tr, ok, c.ink)
			}
		})
	}
	t.Run("no event", func(t *testing.T) {
		s := primed("task:a")
		s.build("v", []motionCard{{Key: "task:a", Col: boardInProgress, Line: "y", Visible: true}}, now, true)
		if tr, ok := s.Transition("task:a", now); ok {
			t.Fatalf("a line changed with no live event animated: %+v", tr)
		}
	})
}

// Through busmon: a live event whose card's line changed strikes the old
// line on the Board, then tints the new one and the event's Activity row,
// the bar's cell showing ┃; once the ink has dried nothing is tinted.
// Animations off or NO_COLOR: no strike, no tint.
func TestInkInBusmon(t *testing.T) {
	pinLocal(t)
	key := "task:" + hostileTask
	id := fmt.Sprintf("%d-0", shellNow.Add(-time.Second).UnixMilli())
	run := func(t *testing.T, on, noColor bool) (Model, *grid, func(time.Duration) *grid) {
		saved := th
		t.Cleanup(func() { th = saved })
		th, _ = ResolveTheme("dark", "", "", noColor, 1<<24)
		m, _ := boardShell(t, 236, 60, nil)
		clock := shellNow
		m.motion.clock = func() time.Time { return clock }
		m.cfg.settings.Animations = on
		snap := m.snap // the card to In progress, its line "accepted <age>"
		snap.board = map[string]bus.BoardEntry{}
		for k, v := range m.snap.board {
			snap.board[k] = v
		}
		e := snap.board[hostileTask]
		e.State = "accepted"
		snap.board[hostileTask] = e
		snap.requests = boardRequests(snap.board)
		mm, _ := m.Update(pollMsg{snap: snap, at: shellNow})
		m = mm.(Model)
		before := cardText(mustCard(t, m, key))
		// The event, then the board an hour on: the card's line (its age)
		// changes behind its event, as the poll follows the stream.
		mm, _ = m.Update(tailMsg{events: []bus.Event{{ID: id, Kind: "cmd", Type: "verdict", From: "foureyes", Target: "coder", Task: hostileTask, Message: "reject: no"}}})
		m = mm.(Model)
		mm, _ = m.Update(pollMsg{snap: snap, at: shellNow.Add(time.Hour)})
		m = mm.(Model)
		if after := cardText(mustCard(t, m, key)); strings.Join(after, "|") == strings.Join(before, "|") {
			t.Fatalf("the card's line did not change: %q", after)
		}
		at := func(d time.Duration) *grid {
			clock = shellNow.Add(d)
			mm, _ := m.Update(motionTickMsg{gen: m.motion.gen, at: clock})
			m = mm.(Model)
			return m.grid()
		}
		return m, m.grid(), at
	}
	t.Run("on", func(t *testing.T) {
		m, g0, at := run(t, true, false)
		tr, ok := m.motion.Transition(key, shellNow)
		if !ok || tr.Primary != primaryInk {
			t.Fatalf("no ink: %+v %v (did the card's line change?)", tr, ok)
		}
		y, x := inkRowOnScreen(t, m, g0, key, tr.InkRow)
		if c := g0.at(x-1, y); c.text != "┃" || c.st.Role != RoleError {
			t.Errorf("p=0: the bar's cell is %q role %v, want ┃ in the challenge's red", c.text, c.st.Role)
		}
		if g := at(motionTimings.Ink * 6 / 100); g.at(x+1, y).text != "─" || g.at(x+1, y).st.Tint != 0 {
			t.Errorf("p=0.06: the old line is not being struck: %q", g.rowText(y))
		}
		g := at(motionTimings.Ink / 2)
		c := g.at(x+1, y)
		if c.st.Tint == 0 || c.st.TintRole != RoleError {
			t.Errorf("p=0.5: the new line's cell %q is not tinted red: %+v", c.text, c.st)
		}
		if l := activityItem(m, id); l == nil || l[0].Tint != c.st.Tint || l[0].TintRole != RoleError {
			t.Errorf("p=0.5: the event's Activity row is not tinted as the card: %+v", l)
		}
		g = at(motionTimings.Ink + time.Millisecond)
		if anyTint(g) {
			t.Error("after the ink: a cell is still tinted")
		}
		if l := activityItem(m, id); l == nil || l[0].Tint != 0 {
			t.Errorf("after the ink: the Activity row is still tinted: %+v", l)
		}
		if c := g.at(x-1, y); c.text == "┃" {
			t.Error("after the ink: the bar's cell still shows ┃")
		}
	})
	for _, c := range []struct {
		name        string
		on, noColor bool
	}{{"off", false, false}, {"NO_COLOR", true, true}} {
		t.Run(c.name, func(t *testing.T) {
			_, g, _ := run(t, c.on, c.noColor)
			if anyTint(g) {
				t.Error("a tinted cell")
			}
			for y := 0; y < g.h; y++ {
				if strings.Contains(g.rowText(y), "┃") {
					t.Errorf("row %d draws ┃: %q", y, g.rowText(y))
				}
			}
		})
	}
}

// inkRowOnScreen is the screen row and first text cell of the card's
// detail line i (cardText's index), read through the Board's layout.
func inkRowOnScreen(t *testing.T, m Model, g *grid, key string, i int) (int, int) {
	t.Helper()
	for _, cv := range m.boardV.cols {
		hy, hx := -1, -1
		for y := 0; y < g.h && hy < 0; y++ {
			if x := strings.Index(g.rowText(y), cv.col.String()); x >= 0 {
				hy, hx = y, len([]rune(g.rowText(y)[:x])) // the column's x: its bar cell
			}
		}
		for j, r := range cv.rows {
			if r.key == key && r.text == i+1 && r.part == 0 {
				return hy + 2 + j - cv.top, hx + 1 // the line's first cell, after the bar
			}
		}
	}
	t.Fatalf("no detail line %d of %s on screen", i, key)
	return 0, 0
}

func anyTint(g *grid) bool {
	for y := 0; y < g.h; y++ {
		for x := 0; x < g.w; x++ {
			if g.at(x, y).st.Tint > 0 {
				return true
			}
		}
	}
	return false
}

// activityItem is the Activity list's row of the event id, as the fill
// built it (the Activity tab shares the lower panel with the Board).
func activityItem(m Model, id string) Line {
	key := ""
	for _, fl := range m.feed.feed {
		if fl.ev.ID == id {
			key = fl.id
		}
	}
	for _, it := range m.lists.activity.items {
		if key != "" && it.Key == key {
			return it.Line
		}
	}
	return nil
}

// The ink's tint is a background only in true colour; the 16-colour and
// no-colour palettes draw none (their transitions never run either).
func TestInkTintNeedsTrueColour(t *testing.T) {
	for _, c := range []struct {
		colors  int
		noColor bool
		bg      bool
	}{{1 << 24, false, true}, {256, false, false}, {16, false, false}, {1 << 24, true, false}} {
		th, _ := ResolveTheme("dark", "", "", c.noColor, c.colors)
		_, bg, _ := th.termStyle(cellStyle{Role: RoleText, Tint: 100, TintRole: RoleError}).Decompose()
		_, none, _ := th.termStyle(cellStyle{Role: RoleText}).Decompose()
		if got := bg != none; got != c.bg {
			t.Errorf("%d colours, NO_COLOR %v: tint draws a background %v, want %v", c.colors, c.noColor, got, c.bg)
		}
	}
	th, _ := ResolveTheme("dark", "", "", false, 1<<24)
	if th.Tinted(RoleError, 100) == th.Tinted(RoleError, 13) {
		t.Error("the tint does not dry: the same colour at 100 and 13")
	}
}
