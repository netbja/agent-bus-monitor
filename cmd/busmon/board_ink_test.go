package main

import (
	"fmt"
	"maps"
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
	// r1 (foureyes): polls between the line and its event (same line, no
	// event yet) keep the change: the event 1.5 s on inks, 2.5 s on not.
	for _, c := range []struct {
		name  string
		event time.Duration
		ink   bool
	}{{"line first, a poll between", 1500 * time.Millisecond, true}, {"line first, past the join", inkJoin + 500*time.Millisecond, false}} {
		t.Run(c.name, func(t *testing.T) {
			s := newMotion()
			s.build("v", []motionCard{{Key: "task:a", Col: boardInProgress, Line: "old words", Visible: true}}, motionT0, true)
			s.build("v", []motionCard{{Key: "task:a", Col: boardInProgress, Line: "new words", Visible: true}}, now, true)
			s.build("v", []motionCard{{Key: "task:a", Col: boardInProgress, Line: "new words", Visible: true}}, now.Add(time.Second), true)
			at := now.Add(c.event)
			s.record("task:a", mev("e1", motionDirective), true)
			s.build("v", []motionCard{{Key: "task:a", Col: boardInProgress, Line: "new words", Visible: true}}, at, true)
			tr, ok := s.Transition("task:a", at)
			if got := ok && tr.Primary == primaryInk && tr.InkOld == "old words" && tr.EventID == "e1"; got != c.ink {
				t.Fatalf("the event %v after its line, a poll between: %+v %v, want ink %v", c.event, tr, ok, c.ink)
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
	hy := -1 // the headers' row: the one naming every shown column (the diagnosis line above may name one)
	for y := 0; y < g.h && hy < 0; y++ {
		all := len(m.boardV.cols) > 0
		for _, cv := range m.boardV.cols {
			all = all && strings.Contains(g.rowText(y), cv.col.String())
		}
		if all {
			hy = y
		}
	}
	for _, cv := range m.boardV.cols {
		if hy < 0 {
			break
		}
		row := g.rowText(hy)
		hx := len([]rune(row[:strings.Index(row, cv.col.String())])) // the column's x: its bar cell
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

// r1 (reviewer-codex): the line a card loses is struck where it was drawn.
// board-v3-b1: a card is strictly two lines (title, body; master
// 1797627124775-0), so the lost line is the body's old text, struck on the
// body row, and the card never grows a row to keep it. Through busmon: a
// blocked card with a long reason gets a short reason with its event; at
// p=0.06 the body row shows the old text being struck, the card still on its
// two lines, and after the strike the body row has the new text only. The
// card is selected (finding 2): the ┃ takes the bar's cell on the changed
// row, the row keeping the selection.
func TestInkStrikesALostRow(t *testing.T) {
	pinLocal(t)
	key := "task:quota-fix"
	long := "out of quota until the provider resets the weekly window for every model"
	saved := th
	t.Cleanup(func() { th = saved })
	th, _ = ResolveTheme("dark", "", "", false, 1<<24)
	m, _ := boardShell(t, 236, 60, func(s *snapshot) {
		e := s.board["quota-fix"]
		e.Request.BlockedReason = long
		s.board["quota-fix"] = e
		s.requests = boardRequests(s.board)
	})
	clock := shellNow
	m.motion.clock = func() time.Time { return clock }
	m.cfg.settings.Animations = true
	for range 10 { // to Blocked, its one card selected
		m = keys(t, m, kRight)
	}
	if m.ui.now.col != boardBlocked || m.lists.now.Selected() != key {
		t.Fatalf("column %v selected %q, want Blocked's %q", m.ui.now.col, m.lists.now.Selected(), key)
	}
	inside := func(m Model) int { // the card's rows between its borders
		n := 0
		for _, cv := range m.boardV.cols {
			for _, r := range cv.rows {
				if r.key == key && r.boxed {
					n++
				}
			}
		}
		return n
	}
	if n := inside(m); n != 2 {
		t.Fatalf("the card has %d lines, want 2", n)
	}
	snap := m.snap
	snap.board = maps.Clone(m.snap.board)
	e := snap.board["quota-fix"]
	r := *e.Request
	r.BlockedReason = "out of quota"
	e.Request = &r
	snap.board["quota-fix"] = e
	snap.requests = boardRequests(snap.board)
	id := fmt.Sprintf("%d-0", shellNow.UnixMilli())
	mm, _ := m.Update(tailMsg{events: []bus.Event{{ID: id, Kind: "cmd", Type: "verdict", From: "foureyes", Target: "qa", Task: "quota-fix", Message: "reject: no"}}})
	m = mm.(Model)
	mm, _ = m.Update(pollMsg{snap: snap, at: shellNow})
	m = mm.(Model)
	at := func(d time.Duration) *grid {
		clock = shellNow.Add(d)
		mm, _ := m.Update(motionTickMsg{gen: m.motion.gen, at: clock})
		m = mm.(Model)
		return m.grid()
	}
	if tr, ok := m.motion.Transition(key, shellNow); !ok || tr.Primary != primaryInk || tr.InkRow != 0 {
		t.Fatalf("no ink on the reason: %+v %v", tr, ok)
	}
	g := at(motionTimings.Ink * 6 / 100)
	y, x := inkRowOnScreen(t, m, g, key, 0)
	// The bar's cell is the card's left side now: a border is never in the
	// selection, which fills the inside alone (board-v3-plan §3.2).
	if c := g.at(x-1, y); c.text != "┃" {
		t.Errorf("selected, p=0.06: the bar's cell is %q, want ┃", c.text)
	}
	if c := g.at(x+1, y); !c.st.Selected {
		t.Errorf("selected, p=0.06: the changed row lost the selection: %+v", c.st)
	}
	if n := inside(m); n != 2 {
		t.Fatalf("p=0.06: the card has %d lines, want 2", n)
	}
	if txt := g.rowText(y); !strings.Contains(txt, "─") {
		t.Errorf("p=0.06: the lost text is not being struck on the body row: %q", txt)
	}
	g = at(motionTimings.Ink / 2)
	if n := inside(m); n != 2 {
		t.Errorf("after the strike: the card has %d lines, want 2", n)
	}
	y, _ = inkRowOnScreen(t, m, g, key, 0)
	if txt := g.rowText(y); strings.Contains(txt, "─") || strings.Contains(txt, "until") || !strings.Contains(txt, "out of quota") {
		t.Errorf("after the strike: the body row is %q, want the new reason only", txt)
	}
}

// r1 (foureyes): the ink is on the changed line's row only. A Review card
// (its stage first: an ask on it) changes its stage, review to merge ·
// ready. board-v3-b1: the card's two lines are its title and its body, the
// stage on the body; the title's row is never struck, never tinted, and its
// bar cell never shows ┃.
func TestInkOnlyOnTheChangedRow(t *testing.T) {
	pinLocal(t)
	key := "task:busmon-charm-b"
	saved := th
	t.Cleanup(func() { th = saved })
	th, _ = ResolveTheme("dark", "", "", false, 1<<24)
	m, _ := boardShell(t, 236, 60, func(s *snapshot) {
		s.asks = append(s.asks, bus.Ask{ID: "a9", From: "master", Title: "go?", State: "open", Task: "busmon-charm-b", Questions: []bus.AskQuestionState{{}}})
		e := s.board["busmon-charm-b"]
		e.State = "review"
		s.board["busmon-charm-b"] = e
		s.requests = boardRequests(s.board)
		fe := *s.agents["foureyes"]
		fe.gates = map[string]string{msID(shellNow.Add(-time.Hour)): bus.FormatGateMeta("coder", "busmon-charm-b", "review busmon-charm-b")}
		s.agents["foureyes"] = &fe
	})
	clock := shellNow
	m.motion.clock = func() time.Time { return clock }
	m.cfg.settings.Animations = true
	before := cardText(mustCard(t, m, key))
	snap := m.snap
	snap.mergeQ = bus.MergeQueueRecord{Items: []bus.MergeItem{{Subjects: []string{"busmon-charm-b"}, Head: "c" + strings.Repeat("0", 39), Mergeable: true}}}
	id := fmt.Sprintf("%d-0", shellNow.UnixMilli())
	mm, _ := m.Update(tailMsg{events: []bus.Event{{ID: id, Kind: "cmd", Type: "verdict", From: "foureyes", Target: "coder", Task: "busmon-charm-b", Message: "approve"}}})
	m = mm.(Model)
	mm, _ = m.Update(pollMsg{snap: snap, at: shellNow})
	m = mm.(Model)
	after := cardText(mustCard(t, m, key))
	if len(before) != 2 || len(after) != 2 || before[0] == after[0] || before[1] != after[1] { // two lines shown, the first changed
		t.Fatalf("want two lines, the first changed: %q -> %q", before, after)
	}
	at := func(d time.Duration) *grid {
		clock = shellNow.Add(d)
		mm, _ := m.Update(motionTickMsg{gen: m.motion.gen, at: clock})
		m = mm.(Model)
		return m.grid()
	}
	if tr, ok := m.motion.Transition(key, shellNow); !ok || tr.Primary != primaryInk || tr.InkRow != 0 {
		t.Fatalf("no ink on the stage: %+v %v", tr, ok)
	}
	for _, d := range []time.Duration{motionTimings.Ink * 6 / 100, motionTimings.Ink / 2} {
		g := at(d)
		y0, x := inkRowOnScreen(t, m, g, key, 0)
		y1 := y0 - 1 // the title's row, just above the body
		title := []rune(Preview(nowScrub(mustCard(t, m, key).Row.Subject)))
		title = title[:min(8, len(title))] // its start: a long title is cut
		if !strings.Contains(g.rowText(y1), string(title)) {
			t.Fatalf("%v: the row above the body is %q, want the title %q", d, g.rowText(y1), string(title))
		}
		if c := g.at(x-1, y0); c.text != "┃" {
			t.Errorf("%v: the changed row's bar cell is %q, want ┃", d, c.text)
		}
		if c := g.at(x-1, y1); c.text == "┃" {
			t.Errorf("%v: the unchanged row's bar cell shows ┃", d)
		}
		for cx := x; cx < x+len(title)+1; cx++ {
			if c := g.at(cx, y1); c.st.Tint != 0 || c.text == "─" {
				t.Errorf("%v: the unchanged row is inked at %d: %q %+v (%q)", d, cx, c.text, c.st, g.rowText(y1))
				break
			}
		}
	}
}
