package main

import (
	"cmp"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/netbja/agent-bus-monitor/bus"
	"github.com/netbja/agent-bus-monitor/termhost/fake"
)

// board-plan-chat-r3 §1.1 (D§PR2, replacing board-v3-plan §3.2's box):
// each card is two lines, title and age, then owner · state, with no
// border and a blank spacer row under it (dev-review §A.1); a ▌ bar in its state's role on both lines; only
// the selected card has a rounded frame in its bar's colour, its borders on the spacers
// around it, so no card moves with the selection.

// v3Card is where the card key is drawn: its column, its rows' indexes in
// that column, the column's header row and its first cell on g (the frame's
// cell; the bar is the next, the header two cells in).
type v3Card struct {
	cv     boardColView
	rows   []int
	hy, hx int
}

func v3CardOf(t *testing.T, m Model, g *grid, key string) v3Card {
	t.Helper()
	for _, cv := range m.boardV.cols {
		var rows []int
		for j, r := range cv.rows {
			if r.cardKey() == key {
				rows = append(rows, j)
			}
		}
		if len(rows) == 0 {
			continue
		}
		for y := 0; y < g.h; y++ {
			row := g.rowText(y)
			if strings.Contains(row, GlyphChoiceL+" ") { // the frame's column strip, not the headers' row
				continue
			}
			if i := strings.Index(row, cv.col.String()); i >= 0 && strings.Contains(row, boardInProgress.String()) {
				return v3Card{cv: cv, rows: rows, hy: y, hx: len([]rune(row[:i])) - 2}
			}
		}
	}
	t.Fatalf("no card %s on the Board", key)
	return v3Card{}
}

// y is the screen row of the card's row i (0 its title).
func (c v3Card) y(i int) int { return c.hy + boardColHead + c.rows[i] - c.cv.top }

// frameGlyphs are every glyph a card's frame or a box could draw.
const frameGlyphs = "╭╮╰╯│─"

// The card is two rows on screen: the title with its age at the right, then
// owner · state; a ▌ bar in its state's role left of both; no border cell;
// no keys row anywhere on the Board.
func TestBoardCardIsTwoBarredLines(t *testing.T) {
	pinLocal(t)
	m, _ := boardShell(t, 160, 45, nil)
	if !m.selectCardKey("task:quota-fix") {
		t.Fatal("no quota-fix card")
	}
	g := m.grid()
	for _, key := range []string{"task:spec-review", "task:" + hostileTask} {
		c := v3CardOf(t, m, g, key)
		if len(c.rows) != 2 || c.rows[1] != c.rows[0]+1 {
			t.Fatalf("%s: rows %v, want two consecutive (title, state)", key, c.rows)
		}
		card := mustCard(t, m, key)
		for i := range 2 {
			if b := g.at(c.hx+1, c.y(i)); b.text != GlyphCardBar || b.st.Role != cardBarRole(card) {
				t.Errorf("%s row %d: bar %q in %v, want %q in %v:\n%s", key, i, b.text, b.st.Role, GlyphCardBar, cardBarRole(card), g.rowText(c.y(i)))
			}
			for _, x := range []int{c.hx, c.hx + c.cv.w - 1} {
				if e := g.at(x, c.y(i)).text; e != "" && strings.Contains(frameGlyphs, e) {
					t.Errorf("%s row %d: an unselected card has a frame cell %q", key, i, e)
				}
			}
		}
		if line2 := g.rowText(c.y(1)); !strings.Contains(line2, Preview(card.Owner)+" "+GlyphNone+" ") {
			t.Errorf("%s: line 2 does not start with its owner: %q", key, line2)
		}
		if age := humanAge(m.now.Sub(card.Row.At)); !strings.Contains(g.rowText(c.y(0)), age) {
			t.Errorf("%s: the title line has no age %q: %q", key, age, g.rowText(c.y(0)))
		}
	}
	for _, cv := range m.boardV.cols { // the footer keeps the keys; the cards do not repeat them (B§1.8)
		for _, r := range cv.rows {
			for _, keysRow := range []string{"v page", "c chat", "enter unfold", "w nudge"} {
				if strings.Contains(plainOf(r.line), keysRow) {
					t.Errorf("%v: a card's keys row (%q) is still drawn: %q", cv.col, keysRow, plainOf(r.line))
				}
			}
		}
	}
}

// Each column's bar role (D§PR2): In progress green, Review blue, Blocked
// red, a card with an item for the person amber.
func TestBoardCardBarRoles(t *testing.T) {
	for _, c := range []struct {
		card boardCard
		want Role
	}{
		{boardCard{Col: boardInProgress}, RoleOK},
		{boardCard{Col: boardReview}, RolePlanReview},
		{boardCard{Col: boardBlocked}, RoleError},
		{boardCard{Col: boardDone}, RoleDone},
		{boardCard{Col: boardInProgress, Attn: []attnItem{{Kind: "ask"}}}, RoleAttention},
		{boardCard{Col: boardReview, Attn: []attnItem{{Kind: "merge"}}}, RoleAttention},
	} {
		if got := cardBarRole(c.card); got != c.want {
			t.Errorf("%v attn %d: bar %v, want %v", c.card.Col, len(c.card.Attn), got, c.want)
		}
	}
}

// D§PR2, "no layout shift": the selected card has the rows it has
// unselected; its frame is in its bar's colour in its own first and last cells, its
// two lines between its sides, its top border on the spacer above, its bottom
// one on the spacer below, no ▌ (dev-review §A.1 rule 2); its inside takes the
// selection, the frame cells do not.
func TestBoardV3SelectedCardKeepsItsSize(t *testing.T) {
	pinLocal(t)
	saved := th
	t.Cleanup(func() { th = saved })
	th, _ = ResolveTheme("dark", "", "", false, 1<<24)
	m, _ := boardShell(t, 160, 45, nil)
	key, other := "task:spec-review", "task:"+hostileTask
	if !m.selectCardKey(other) {
		t.Fatal("no hostile card")
	}
	g := m.grid()
	off := v3CardOf(t, m, g, key)
	if bar := g.at(off.hx+1, off.y(0)); bar.text != GlyphCardBar || bar.st.Role != RolePlanReview {
		t.Fatalf("unselected, its bar is %q %v, want Review's", bar.text, bar.st.Role)
	}
	if !m.selectCardKey(key) {
		t.Fatal("no spec-review card")
	}
	g = m.grid()
	on := v3CardOf(t, m, g, key)
	if len(on.rows) != len(off.rows) || on.y(0) != off.y(0) {
		t.Fatalf("selected: rows %v at %d, unselected %v at %d", on.rows, on.y(0), off.rows, off.y(0))
	}
	x0, x1 := on.hx, on.hx+on.cv.w-1
	for i, want := range []string{glyphTopLeft + glyphHorizontal + glyphTopRight, glyphVertical + " " + glyphVertical,
		glyphVertical + " " + glyphVertical, glyphBottomLeft + glyphHorizontal + glyphBottomRight} { // from the spacer above to the one below
		y, w := on.y(0)-1+i, []rune(want)
		for j, x := range []int{x0, x0 + 1, x1} {
			if c := g.at(x, y); cmp.Or(c.text, " ") != string(w[j]) || w[j] != ' ' && (c.st.Role != RolePlanReview || c.st.Selected) {
				t.Errorf("selected, row %d of its frame: cell %d is %q %v selected=%v, want %q in Review's blue, no fill", i, j, c.text, c.st.Role, c.st.Selected, w[j])
			}
		}
	}
	if c := g.at(on.hx+3, on.y(0)); !c.st.Selected {
		t.Errorf("selected: the title's cell is not on the selection: %+v", c.st)
	}
}

// board-a-followup: the selected entry's frame has the colour of the bar it
// replaces, all around: its column's, amber where an item waits on the person,
// and a group's line its first member's.
func TestBoardFrameTakesItsBarsColour(t *testing.T) {
	pinLocal(t)
	m, _ := boardShell(t, 236, 60, func(s *snapshot) {
		for i := range 3 { // a group in Blocked
			s.board[fmt.Sprintf("held-%d", i)] = bus.BoardEntry{Owner: "coder", State: "blocked", Updated: shellNow.Add(-time.Hour).Unix()}
		}
		blockedCard(s, "green-card", "coder2", "working", time.Hour) // in progress, with no entry
		blockedCard(s, "amber-card", "coder2", "working", time.Hour)
		s.asks = append(s.asks, askOn("amber-card", "1700000000000-0")...)
	})
	seen := map[Role]string{}
	entries := 0
	for _, c := range boardColsOf(false) {
		for _, it := range m.board.Cols[c] {
			key := it.Cards[0].Row.Key
			if it.group() {
				key = boardGroupKey(it)
			}
			other := "task:spec-review"
			if key == other {
				other = "task:busmon-charm-b"
			}
			m.selectCardKey(other)
			g := m.grid()
			off := v3CardOf(t, m, g, key)
			bar := g.at(off.hx+1, off.y(0))
			if bar.text != GlyphCardBar {
				t.Fatalf("%s: no bar unselected: %q", key, bar.text)
			}
			m.selectCardKey(key)
			g = m.grid()
			on := v3CardOf(t, m, g, key)
			cells := 0
			for y := on.y(0) - 1; y <= on.y(len(on.rows)-1)+1; y++ {
				for x := on.hx; x < on.hx+on.cv.w; x++ {
					side := x == on.hx || x == on.hx+on.cv.w-1 || y == on.y(0)-1 || y == on.y(len(on.rows)-1)+1
					if c := g.at(x, y); side && strings.Contains(frameGlyphs, cmp.Or(c.text, " ")) {
						cells++
						if c.st.Role != bar.st.Role {
							t.Errorf("%s: frame cell %q at %d,%d is %v, its bar %v", key, c.text, x-on.hx, y-on.y(0), c.st.Role, bar.st.Role)
						}
					}
				}
			}
			if want := 2*on.cv.w + 2*len(on.rows); cells != want {
				t.Errorf("%s: %d frame cells, want %d", key, cells, want)
			}
			seen[bar.st.Role] = key
			entries++
			if it.group() {
				seen[-1] = key
			}
		}
	}
	for _, role := range []Role{RoleAttention, RoleOK, RolePlanReview, RoleError, -1} {
		if seen[role] == "" {
			t.Errorf("no entry with a bar in role %v among the %d: the test proves nothing for it", role, entries)
		}
	}
}

// A title wider than its card ends in … inside the card (B§ "safe
// truncation"), its frame cell kept.
func TestBoardV3LongTitleEndsInsideItsBorder(t *testing.T) {
	pinLocal(t)
	long := "a-task-name-of-forty-cells-exactly-12345"
	if Width(long) != 40 {
		t.Fatal(Width(long))
	}
	m, _ := boardShell(t, 120, 35, func(s *snapshot) {
		s.board[long] = bus.BoardEntry{Owner: "coder", State: "review", Updated: shellNow.Add(-time.Hour).Unix(),
			Request: &bus.RequestInfo{ID: msID(shellNow.Add(-2 * time.Hour)), From: "master", Target: "coder",
				CreatedAt: shellNow.Add(-2 * time.Hour).UnixMilli(), AcceptedAt: shellNow.Add(-2 * time.Hour).UnixMilli()}}
	})
	if !m.selectCardKey("task:" + long) {
		t.Fatal("no long card")
	}
	g := m.grid()
	c := v3CardOf(t, m, g, "task:"+long)
	row := []rune(g.rowText(c.y(0)))
	in := string(row[c.hx+1 : c.hx+c.cv.w-1])
	if !strings.Contains(in, GlyphEllipsis) || strings.Contains(in, long) {
		t.Errorf("the title is not cut with %s inside the card: %q", GlyphEllipsis, in)
	}
	if r := g.at(c.hx+c.cv.w-1, c.y(0)).text; r != glyphVertical {
		t.Errorf("the frame's right side is %q, want %q", r, glyphVertical)
	}
}

// §3.1: the pane is a quarter, 36 to 56 cells; three columns fit at 120
// columns, all four from 130, a full one 26 cells at
// least; an empty one is narrow, its
// header and "empty" (board-plan-chat-r3 §1.1), and the full ones share
// what it leaves.
func TestBoardV3Widths(t *testing.T) {
	pinLocal(t)
	for _, size := range [][2]int{{120, 35}, {160, 45}, {190, 50}, {220, 60}} {
		m, _ := boardShell(t, size[0], size[1], nil)
		v := m.boardV
		inner := v.paneX + v.paneW
		if want := clamp(inner*25/100, 36, 56); v.paneW != want {
			t.Errorf("%dx%d: pane %d cells, want %d (inner %d)", size[0], size[1], v.paneW, want, inner)
		}
		if want := map[int]int{120: 3}[size[0]]; len(v.cols) != cmp.Or(want, 4) {
			t.Errorf("%dx%d: %d columns shown, want %d", size[0], size[1], len(v.cols), cmp.Or(want, 4))
		}
		for _, cv := range v.cols {
			if cv.w < 26 && cv.col != boardMerge { // empty here
				t.Errorf("%dx%d: %v is %d cells, under 26", size[0], size[1], cv.col, cv.w)
			}
		}
	}
	for _, c := range []struct{ w, want int }{{52, 1}, {53, 2}, {79, 2}, {80, 3}, {106, 3}, {107, 4}} { // k columns need 27k-1 cells
		if k := boardShownCols(c.w, 4); k != c.want {
			t.Errorf("%d cells hold %d columns of 26, want %d", c.w, k, c.want)
		}
	}
}

// board-plan-chat-r3 §1.1: an empty column is narrow, its header and
// "empty"; the full ones take the cells it leaves.
func TestBoardEmptyColumnIsNarrow(t *testing.T) {
	pinLocal(t)
	m, _ := boardShell(t, 160, 45, func(s *snapshot) {
		for k, e := range s.board {
			if e.State == "blocked" {
				delete(s.board, k)
			}
		}
	})
	if n := len(m.board.Cols[boardBlocked]); n != 0 {
		t.Fatalf("Blocked holds %d items", n)
	}
	v := m.boardV
	var blocked, full boardColView
	for _, cv := range v.cols {
		switch cv.col {
		case boardBlocked:
			blocked = cv
		case boardInProgress:
			full = cv
		}
	}
	if want := boardNarrowW(boardBlocked, 0); blocked.w != want || blocked.w >= full.w {
		t.Errorf("empty Blocked %d cells (want %d), In progress %d", blocked.w, want, full.w)
	}
	if len(blocked.rows) != 1 || plainOf(blocked.rows[0].line) != "empty" {
		t.Errorf("empty Blocked's rows: %+v", blocked.rows)
	}
	g := m.grid()
	found := false
	for y := 0; y < g.h; y++ {
		if strings.Contains(g.rowText(y), "empty") {
			found = true
		}
	}
	if !found {
		t.Errorf("\"empty\" is not drawn:\n%s", g.plain())
	}
	if w := boardColWidthsFor(100, []int{0, 11, 0}); w[1] != 11 || w[0]+w[2]+11+2 != 100 {
		t.Errorf("boardColWidthsFor(100, narrow middle) = %v", w)
	}
}

// §2.3 "never colour alone": with no colour, each card's state still reads
// on its line 2: its first word, ✗ in Blocked.
func TestBoardV3StatesReadWithoutColour(t *testing.T) {
	pinLocal(t)
	saved := th
	t.Cleanup(func() { th = saved })
	th, _ = ResolveTheme("dark", "", "", true, 1<<24)
	m, _ := boardShell(t, 200, 45, nil) // wide enough for a step's name beside the owner and the bar
	g := m.grid()
	n := 0
	for _, c := range []boardCol{boardInProgress, boardReview, boardMerge, boardBlocked} {
		for _, it := range m.board.Cols[c] {
			if it.group() {
				continue
			}
			card := it.Cards[0]
			txt := cardText(card)
			if len(txt) == 0 {
				continue
			}
			word, _, _ := strings.Cut(txt[0], " ")
			if p := card.Row.progress; c == boardInProgress && p != nil { // a tracked card's line 2 names its step under way (board-plan-chat-r3 D§PR5)
				word = progressSteps[p.current()]
			}
			if c == boardBlocked && word != GlyphCross {
				t.Errorf("a Blocked card's line does not start with %s: %q", GlyphCross, txt[0])
			}
			if l := g.rowText(v3CardOf(t, m, g, card.Row.Key).y(1)); !strings.Contains(l, word) {
				t.Errorf("%s: line 2 lacks its state word %q without colour: %q", card.Row.Key, word, l)
			}
			n++
		}
	}
	if n < 3 {
		t.Fatalf("only %d cards checked", n)
	}
}

// board-plan-chat-r3 §1.1: a group is one line, "▸ <cause>  n", its bar
// the column's role; owner-free, so qa's quota-fix, blocked too, joins
// coder2's three.
func TestBoardV3GroupCard(t *testing.T) {
	pinLocal(t)
	m, _ := boardShell(t, 160, 45, func(s *snapshot) {
		for i := range 3 {
			name := fmt.Sprintf("grouped-%d", i)
			s.board[name] = bus.BoardEntry{Owner: "coder2", State: "blocked", Updated: shellNow.Add(-time.Hour).Unix(),
				Request: &bus.RequestInfo{ID: msID(shellNow.Add(-2 * time.Hour)), From: "master", Target: "coder2", BlockedReason: "waits on the same thing",
					CreatedAt: shellNow.Add(-2 * time.Hour).UnixMilli(), AcceptedAt: shellNow.Add(-2 * time.Hour).UnixMilli()}}
		}
	})
	var group boardItem
	for _, it := range m.board.Cols[boardBlocked] {
		if it.group() {
			group = it
		}
	}
	if !group.group() || group.Cause != "blocked" || len(group.Cards) != 4 {
		t.Fatalf("Blocked's group: %+v, want blocked's four", group)
	}
	g := m.grid()
	c := v3CardOf(t, m, g, boardGroupKey(group))
	if len(c.rows) != 1 {
		t.Fatalf("the group has %d rows, want 1", len(c.rows))
	}
	if l := g.rowText(c.y(0)); !strings.Contains(l, GlyphCardFocus+" blocked  4") {
		t.Errorf("the group's line: %q", l)
	}
	if r := g.at(c.hx+1, c.y(0)); r.text != GlyphCardBar {
		t.Errorf("the group's bar cell %q, want %q", r.text, GlyphCardBar)
	}
}

// §3.2: a card waiting in its terminal keeps its item on line 2; its last
// screen lines are no longer on the two-line card but in the inspector.
func TestBoardV3WaitScreenInTheInspector(t *testing.T) {
	pinLocal(t)
	h := fake.New()
	tm := startTerm(t, h, "agent-bus-monitor", "coder")
	h.SetScreen(tm.ID, "Allow this command?", "  rm -rf build", "", "  1. Yes  2. No", "\x1b[31m> \x1b[0m", "")
	m, _ := waitCard(t, waitShared(), h)
	col := cardShown(m, "task:waits-here", 40) // the card alone: waitCard reads the pane too
	if strings.Contains(col, "rm -rf build") {
		t.Fatalf("the screen is still on the card:\n%s", col)
	}
	if !strings.Contains(col, GlyphGate+" prompt") {
		t.Fatalf("the card lost its item:\n%s", col)
	}
	if !m.selectCardKey("task:waits-here") {
		t.Fatal("no waits-here card")
	}
	var pane []string
	for _, l := range m.boardV.pane {
		pane = append(pane, plainOf(l))
	}
	p := strings.Join(pane, "\n")
	for _, want := range []string{"rm -rf build", "1. Yes  2. No"} {
		if !strings.Contains(p, want) {
			t.Errorf("the inspector lacks %q:\n%s", want, p)
		}
	}
	if strings.ContainsRune(p, '\x1b') {
		t.Errorf("a control byte reached the inspector:\n%q", p)
	}
}

// board-v3-plan §3.1: the Board at B§'s 120×35, 160×45, 190×50 and 220×60,
// and at 80×30, the narrow tier, Agents open and folded. Agents folds only
// while the Board cannot show all its columns (busmon-kanban §4.2): at the
// four wide sizes it is open, at 80×30 folded, and open again once enter
// unfolds it.
func TestBoardV3Goldens(t *testing.T) {
	pinLocal(t)
	for _, c := range []struct {
		w, h       int
		fold, open bool // folded at first; unfolded for a second golden
	}{{120, 35, false, false}, {160, 45, false, false}, {190, 50, false, false}, {220, 60, false, false}, {80, 30, true, true}} {
		m, _ := boardShell(t, c.w, c.h, nil)
		if got := m.layout.agentsFolded(); got != c.fold {
			t.Fatalf("%dx%d: Agents folded %v, want %v", c.w, c.h, got, c.fold)
		}
		state := map[bool]string{true: "folded", false: "open"}[c.fold]
		checkGolden(t, fmt.Sprintf("board-v3-%dx%d-agents-%s.txt", c.w, c.h, state), m.grid().plain()+"\n")
		if !c.open {
			continue
		}
		if m = unfoldAgents(m); m.layout.agentsFolded() {
			t.Fatalf("%dx%d: Agents still folded once unfolded", c.w, c.h)
		}
		checkGolden(t, fmt.Sprintf("board-v3-%dx%d-agents-open.txt", c.w, c.h), m.grid().plain()+"\n")
	}
}
