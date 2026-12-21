package main

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/netbja/agent-bus-monitor/bus"
	"github.com/netbja/agent-bus-monitor/termhost/fake"
)

// board-v3-plan §3.1-§3.2 (B1, brief B§1.2-1.5): each card is a rounded box
// of two lines, title and age, then owner · state; its keys row is gone,
// its size never changes with the selection, the columns are 26 cells at
// least beside a pane of a quarter.

// v3Card is where the card key is drawn: its column, its rows' indexes in
// that column, and the column's header row and first cell on g.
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
			if i := strings.Index(row, cv.col.String()); i >= 0 && strings.Contains(row, boardInProgress.String()) {
				return v3Card{cv: cv, rows: rows, hy: y, hx: len([]rune(row[:i]))}
			}
		}
	}
	t.Fatalf("no card %s on the Board", key)
	return v3Card{}
}

// y is the screen row of the card's row i (0 its top border).
func (c v3Card) y(i int) int { return c.hy + 2 + c.rows[i] - c.cv.top }

// The card is four rows on screen: ╭─╮, the title with its age at the
// right, owner · state, ╰─╯; then the blank row between two cards (the
// strip's row before board-plan-chat-r3 §1.3); no keys row anywhere on the Board.
func TestBoardV3CardIsTwoLinesInABox(t *testing.T) {
	pinLocal(t)
	m, _ := boardShell(t, 160, 45, nil)
	g := m.grid()
	for _, key := range []string{"task:spec-review", "task:" + hostileTask, "task:quota-fix"} {
		c := v3CardOf(t, m, g, key)
		if len(c.rows) != 5 {
			t.Fatalf("%s: %d rows, want 5 (border, title, state, border, strip)", key, len(c.rows))
		}
		x0, x1 := c.hx, c.hx+c.cv.w-1
		for i, want := range [][2]string{{glyphTopLeft, glyphTopRight}, {glyphVertical, glyphVertical}, {glyphVertical, glyphVertical}, {glyphBottomLeft, glyphBottomRight}} {
			if l, r := g.at(x0, c.y(i)).text, g.at(x1, c.y(i)).text; l != want[0] || r != want[1] {
				t.Errorf("%s row %d: edges %q %q, want %q %q:\n%s", key, i, l, r, want[0], want[1], g.rowText(c.y(i)))
			}
		}
		card := mustCard(t, m, key)
		if line2 := g.rowText(c.y(2)); !strings.Contains(line2, Preview(card.Owner)+" "+GlyphNone+" ") {
			t.Errorf("%s: line 2 does not start with its owner: %q", key, line2)
		}
		if age := humanAge(m.now.Sub(card.Row.At)); !strings.Contains(g.rowText(c.y(1)), age) {
			t.Errorf("%s: the title line has no age %q: %q", key, age, g.rowText(c.y(1)))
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

// B§1.3, "no layout shift": a card selected has the rows it has unselected;
// its border turns Accent, its inside takes the selection, the border cells
// do not.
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
	if c := g.at(off.hx, off.y(0)); c.st.Role != RoleLine {
		t.Errorf("an unselected border is %v, want the line's role", c.st.Role)
	}
	if !m.selectCardKey(key) {
		t.Fatal("no spec-review card")
	}
	g = m.grid()
	on := v3CardOf(t, m, g, key)
	if len(on.rows) != len(off.rows) {
		t.Fatalf("selected: %d rows, unselected %d", len(on.rows), len(off.rows))
	}
	for i := range on.rows[:4] { // its box; the strip's row is no border
		if c := g.at(on.hx, on.y(i)); c.st.Role != RoleAccent || c.st.Selected {
			t.Errorf("selected row %d: the border cell is %v selected=%v, want Accent, no fill", i, c.st.Role, c.st.Selected)
		}
	}
	if c := g.at(on.hx+2, on.y(1)); !c.st.Selected {
		t.Errorf("selected: the title's cell is not on the selection: %+v", c.st)
	}
}

// A title wider than its card ends in … inside its border (B§ "safe
// truncation"), the age still at the right.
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
	row := []rune(g.rowText(c.y(1)))
	in := string(row[c.hx+1 : c.hx+c.cv.w-1])
	if !strings.Contains(in, GlyphEllipsis) || strings.Contains(in, long) {
		t.Errorf("the title is not cut with %s inside the card: %q", GlyphEllipsis, in)
	}
	if r := g.at(c.hx+c.cv.w-1, c.y(1)).text; r != glyphVertical {
		t.Errorf("the right border is %q, want %q", r, glyphVertical)
	}
}

// §3.1: the pane is a quarter, 36 to 56 cells; three columns of at least
// 26 cells fit from 120 columns on.
func TestBoardV3Widths(t *testing.T) {
	pinLocal(t)
	for _, size := range [][2]int{{120, 35}, {160, 45}, {190, 50}, {220, 60}} {
		m, _ := boardShell(t, size[0], size[1], nil)
		v := m.boardV
		inner := v.paneX + v.paneW
		if want := clamp(inner*25/100, 36, 56); v.paneW != want {
			t.Errorf("%dx%d: pane %d cells, want %d (inner %d)", size[0], size[1], v.paneW, want, inner)
		}
		if len(v.cols) != 3 {
			t.Errorf("%dx%d: %d columns shown, want 3", size[0], size[1], len(v.cols))
		}
		for _, cv := range v.cols {
			if cv.w < 26 {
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

// §2.3 "never colour alone": with no colour, each card's state still reads
// on its line 2: its first word, ✗ in Blocked.
func TestBoardV3StatesReadWithoutColour(t *testing.T) {
	pinLocal(t)
	saved := th
	t.Cleanup(func() { th = saved })
	th, _ = ResolveTheme("dark", "", "", true, 1<<24)
	m, _ := boardShell(t, 160, 45, nil)
	g := m.grid()
	n := 0
	for _, c := range []boardCol{boardInProgress, boardReview, boardBlocked} {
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
			if c == boardBlocked && word != GlyphCross {
				t.Errorf("a Blocked card's line does not start with %s: %q", GlyphCross, txt[0])
			}
			if l := g.rowText(v3CardOf(t, m, g, card.Row.Key).y(2)); !strings.Contains(l, word) {
				t.Errorf("%s: line 2 lacks its state word %q without colour: %q", card.Row.Key, word, l)
			}
			n++
		}
	}
	if n < 3 {
		t.Fatalf("only %d cards checked", n)
	}
}

// B§1.5: a group is a card like the others: › owner · N tasks with its
// newest age, then its cause; its box and the blank row under it.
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
	for _, c := range []boardCol{boardInProgress, boardReview, boardBlocked} {
		for _, it := range m.board.Cols[c] {
			if it.group() && it.Cards[0].Owner == "coder2" {
				group = it
			}
		}
	}
	if !group.group() {
		t.Fatal("no coder2 group in the fixture")
	}
	g := m.grid()
	c := v3CardOf(t, m, g, boardGroupKey(group))
	if len(c.rows) != 5 {
		t.Fatalf("the group card has %d rows, want 5", len(c.rows))
	}
	if l := g.rowText(c.y(1)); !strings.Contains(l, GlyphChoiceR+" coder2 "+GlyphNone+" 3 tasks") {
		t.Errorf("the group's title: %q", l)
	}
	if l, want := g.rowText(c.y(2)), GlyphCross+" "+Preview(nowScrub(group.Cause)); !strings.Contains(l, want) {
		t.Errorf("the group's cause %q is not its line 2: %q", want, l)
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
