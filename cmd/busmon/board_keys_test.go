package main

import (
	"fmt"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/netbja/agent-bus-monitor/bus"
)

// busmon-kanban §10 step 4: the Board's keys, its drawer, its fold of
// Agents, and its goldens.

// hostileTask is a task name holding a newline, a screen clear and a bidi
// control: what the card draws and what c and w write in must be inert.
const hostileTask = "evil\nname\x1b[2J\u202ex"

// boardShell is nowSnap's Board with a writer, plus an unclosed review of
// coder's whose task name is hostileTask (no gate, no verdict, no merge).
func boardShell(t *testing.T, w, h int, edit func(*snapshot)) (Model, *fakeWriter) {
	t.Helper()
	fw := &fakeWriter{}
	snap := nowSnap(shellNow)
	snap.pause = nil
	snap.board[hostileTask] = bus.BoardEntry{Owner: "coder", State: "review", Updated: shellNow.Add(-2 * time.Hour).Unix(),
		Request: &bus.RequestInfo{ID: msID(shellNow.Add(-3 * time.Hour)), From: "master", Target: "coder",
			CreatedAt: shellNow.Add(-3 * time.Hour).UnixMilli(), AcceptedAt: shellNow.Add(-3 * time.Hour).UnixMilli()}}
	if edit != nil {
		edit(&snap)
	}
	snap.requests = boardRequests(snap.board)
	m := step(t, shellWith(t, w, h, shellConfig{w: fw}, false), pollMsg{snap: snap, at: shellNow})
	return keys(t, m, '1'), fw
}

// cleanDraft: a draft holds no newline, no control and no bidi control.
func cleanDraft(t *testing.T, what, s string) {
	t.Helper()
	for _, r := range s {
		if r == '\n' || r == '\r' || removedControl(r) {
			t.Errorf("%s: the draft holds %U: %q", what, r, s)
		}
	}
}

// c on an unclosed review writes its suggested act to its owner, on one
// line, and sends nothing; the send key then sends exactly the draft the
// person sees. w writes "nudge: <the ⚠ text>" the same way.
func TestBoardCAndWPrefill(t *testing.T) {
	pinLocal(t)
	m, fw := boardShell(t, 160, 45, nil)
	key := "task:" + hostileTask
	c, ok := m.boardCardOf(key)
	if !ok || c.Col != boardReview || !cardUnclosed(c) {
		t.Fatalf("the hostile unclosed review: %+v", c)
	}
	if !m.selectCardKey(key) || m.ui.now.col != boardReview {
		t.Fatalf("not selected: column %v, selected %q", m.ui.now.col, m.lists.now.Selected())
	}
	m = press(t, m, 'c')
	cm := m.ui.compose
	if cm == nil || cm.to.value() != "@coder" {
		t.Fatalf("c: %+v", cm)
	}
	draft := cm.area.value()
	cleanDraft(t, "c", draft)
	if !strings.HasPrefix(draft, "close evil name[2J") || !strings.HasSuffix(draft, " if merged, else challenge a reviewer") {
		t.Fatalf("c's draft %q", draft)
	}
	if sentBy(fw) != "" {
		t.Fatalf("c sent before the send key: %s", sentBy(fw))
	}
	m = sendCompose(t, m)
	if got, want := sentBy(fw), "cmd coder "+draft; !strings.HasPrefix(got, want) {
		t.Fatalf("the send key sent %q, want the visible draft %q", got, want)
	}

	m, fw = boardShell(t, 160, 45, nil)
	m.selectCardKey(key)
	m = press(t, m, 'w')
	cm = m.ui.compose
	if cm == nil || cm.to.value() != "@coder" || !strings.HasPrefix(cm.area.value(), "nudge: review with no gate open") {
		t.Fatalf("w: %+v", cm)
	}
	cleanDraft(t, "w", cm.area.value())
	if sentBy(fw) != "" {
		t.Fatalf("w sent before the send key: %s", sentBy(fw))
	}
}

// The card draws the hostile name inert: no escape, no bidi control, no
// newline reach the cells.
func TestBoardCardInert(t *testing.T) {
	pinLocal(t)
	m, _ := boardShell(t, 160, 45, nil)
	m.selectCardKey("task:" + hostileTask)
	text := cardShown(m, "task:"+hostileTask, 60)
	if !strings.Contains(text, "evil name[2J") {
		t.Fatalf("the card:\n%s", text)
	}
	for _, r := range text {
		if r != '\n' && removedControl(r) {
			t.Fatalf("the card draws %U:\n%q", r, text)
		}
	}
	if strings.Count(text, "\n") != len(m.cardOf(mustCard(t, m, "task:"+hostileTask), 60))-1 {
		t.Fatalf("the name's newline made a line of its own:\n%s", text)
	}
}

func mustCard(t *testing.T, m Model, key string) boardCard {
	t.Helper()
	c, ok := m.boardCardOf(key)
	if !ok {
		t.Fatalf("no card %s", key)
	}
	return c
}

// ↑ ↓ move inside the column, ← → between columns (nothing at the edge),
// each column keeps its selection for the return; enter opens the drawer
// under the board and closes it again; esc closes it.
func TestBoardMoves(t *testing.T) {
	pinLocal(t)
	m, _ := boardShell(t, 236, 60, nil)
	if m.ui.now.col != boardInProgress || m.lists.now.Selected() == "" {
		t.Fatalf("start: column %v, selected %q", m.ui.now.col, m.lists.now.Selected())
	}
	m.selectCardKey("task:busmon-charm-b") // In progress's first card: the start is its other-open fold (the items')
	first := m.lists.now.Selected()
	m = keys(t, m, kDown)
	second := m.lists.now.Selected()
	if second == first || second == "" {
		t.Fatalf("↓ stayed on %q", first)
	}
	m = keys(t, m, 'l')
	if m.ui.now.col != boardReview {
		t.Fatalf("l: column %v", m.ui.now.col)
	}
	m = keys(t, m, 'h')
	if m.ui.now.col != boardInProgress || m.lists.now.Selected() != second {
		t.Fatalf("h: column %v selected %q, want In progress's %q again", m.ui.now.col, m.lists.now.Selected(), second)
	}
	m = keys(t, m, kLeft)
	if m.ui.now.col != boardInProgress || m.ui.focus != PanelNow {
		t.Fatalf("← at the edge: column %v focus %v", m.ui.now.col, m.ui.focus)
	}
	for range 10 {
		m = keys(t, m, kRight)
	}
	if m.ui.now.col != boardBlocked {
		t.Fatalf("→ to the edge: column %v, want Blocked", m.ui.now.col)
	}
	m = keys(t, m, 'h') // Review: a card, never a fold
	sel := m.lists.now.Selected()
	if m = keys(t, m, kEnter); m.ui.now.drawer != sel || len(m.boardV.drawer) < 2 || m.rd.open() {
		t.Fatalf("enter on %q: drawer %q (%d lines)", sel, m.ui.now.drawer, len(m.boardV.drawer))
	}
	if plain := m.grid().plain(); !strings.Contains(plain, "enter close") {
		t.Fatalf("the drawer's keys are not on screen:\n%s", plain)
	}
	if m = keys(t, m, kEsc); m.ui.now.drawer != "" || len(m.boardV.drawer) != 0 {
		t.Fatalf("esc: drawer %q", m.ui.now.drawer)
	}
}

// A card's drawer stays under the board, at most half the panel; the
// columns keep the rows above it (§4.3).
func TestBoardDrawerUnderTheBoard(t *testing.T) {
	pinLocal(t)
	m, _ := boardShell(t, 160, 45, nil)
	m.selectCardKey("task:spec-review")
	m = keys(t, m, kEnter)
	inner := m.layout.Lower.H - 2 - m.boardV.y0() // under the bottleneck line
	if n := len(m.boardV.drawer); n == 0 || n > inner/2 || m.boardV.boardH != inner-n {
		t.Fatalf("drawer %d lines, board %d rows, inside %d", n, m.boardV.boardH, inner)
	}
	rows := strings.Split(m.grid().plain(), "\n")
	y := m.layout.Lower.Y + 1 + m.boardV.y0() + m.boardV.boardH
	if !strings.Contains(rows[y], "spec-review") {
		t.Fatalf("the drawer's rule (row %d) does not name the task:\n%s", y, strings.Join(rows, "\n"))
	}
}

// space folds and unfolds a group card; elsewhere it says what it folds.
func TestBoardSpaceFoldsAGroup(t *testing.T) {
	pinLocal(t)
	m, _ := boardShell(t, 160, 45, func(s *snapshot) {
		for i := range 3 {
			task := fmt.Sprintf("sec-%d", i)
			s.board[task] = bus.BoardEntry{Owner: "security", State: "blocked", Updated: shellNow.Add(-time.Duration(i+1) * time.Hour).Unix(),
				Request: &bus.RequestInfo{ID: msID(shellNow.Add(-5 * time.Hour)), From: "master", Target: "security", CreatedAt: shellNow.Add(-5 * time.Hour).UnixMilli(),
					BlockedReason: fmt.Sprintf("dispatch failing %d", i)}}
		}
	})
	group := nowGroupKey + attentionGroup("security", "blocked")
	if !m.selectCardKey(group) {
		t.Fatal("no group card")
	}
	count := func() int {
		n := 0
		for _, it := range m.lists.now.items {
			if strings.HasPrefix(it.Key, "task:sec-") {
				n++
			}
		}
		return n
	}
	if m = keys(t, m, ' '); count() != 3 || !m.selectedItem(PanelNow).Expanded {
		t.Fatalf("space unfolded %d cards", count())
	}
	if m = keys(t, m, ' '); count() != 0 {
		t.Fatalf("space again left %d cards", count())
	}
	m.selectCardKey("task:spec-review")
	if m = keys(t, m, ' '); !m.ui.flashErr || !strings.Contains(m.ui.flash, "group card") {
		t.Fatalf("space on a card: flash %q", m.ui.flash)
	}
}

// + and - set the selected card's request priority; x on a card that is no
// untracked thread says why not.
func TestBoardPriorityAndClose(t *testing.T) {
	pinLocal(t)
	m, fw := boardShell(t, 160, 45, nil)
	m.selectCardKey("task:spec-review")
	m, cmd := pressCmd(t, m, '+')
	m = run(t, m, cmd)
	if !strings.Contains(sentBy(fw), "spec-review") && !strings.Contains(m.ui.flash, "spec-review") {
		t.Fatalf("+ on spec-review: sent %q flash %q", sentBy(fw), m.ui.flash)
	}
	m.selectCardKey("task:spec-review")
	if m = keys(t, m, 'x'); !m.ui.flashErr || !strings.Contains(m.ui.flash, "x closes an untracked thread") {
		t.Fatalf("x on a task: flash %q", m.ui.flash)
	}
}

// d adds the Done column, last, and selects it; d again hides it.
func TestBoardDoneColumn(t *testing.T) {
	pinLocal(t)
	m, _ := boardShell(t, 236, 60, nil)
	if m = keys(t, m, 'd'); !m.ui.now.done || m.ui.now.col != boardDone {
		t.Fatalf("d: done %v column %v", m.ui.now.done, m.ui.now.col)
	}
	if plain := m.grid().plain(); !strings.Contains(plain, "Done ") {
		t.Fatalf("no Done column:\n%s", plain)
	}
	if m = keys(t, m, 'd'); m.ui.now.done || m.ui.now.col == boardDone {
		t.Fatalf("d again: done %v column %v", m.ui.now.done, m.ui.now.col)
	}
}

// f ⚠ keeps the marked cards only; the column headers count what is shown.
func TestBoardMarkedFilter(t *testing.T) {
	pinLocal(t)
	m, _ := boardShell(t, 236, 60, nil)
	m = keys(t, m, 'f')
	m = typeText(t, m, "warn")
	m = keys(t, m, kEnter)
	if m.ui.now.filter != "warn" {
		t.Fatalf("filter %q", m.ui.now.filter)
	}
	b := m.boardShown(parseBoardFilter(m.ui.now.filter))
	n := 0
	for _, items := range b.Cols {
		for _, it := range items {
			for _, c := range it.Cards { // every member, a group's included (reviewer-codex r1)
				if len(c.Marks) == 0 {
					t.Errorf("an unmarked card under ⚠: %s", c.Row.Key)
				}
				n++
			}
		}
	}
	if n == 0 {
		t.Fatal("no marked card in the fixture")
	}
	if len(b.Queued)+len(b.Other) != 0 {
		t.Errorf("folds under ⚠: %d queued, %d other", len(b.Queued), len(b.Other))
	}
	if !strings.Contains(m.grid().plain(), "filter: warn") {
		t.Errorf("the title does not say the filter:\n%s", m.grid().plain())
	}
}

// A click on a card selects it and its column; a click on the selected card
// opens its drawer.
func TestBoardClick(t *testing.T) {
	pinLocal(t)
	m, _ := boardShell(t, 236, 60, nil)
	r := m.layout.Lower
	var cv boardColView
	for _, c := range m.boardV.cols {
		if c.col == boardReview {
			cv = c
		}
	}
	key, y := "", -1
	for i, row := range cv.rows {
		if row.bar && row.key != "" {
			key, y = row.key, r.Y+1+m.boardV.y0()+2+i-cv.top // under the bottleneck line
			break
		}
	}
	if key == "" {
		t.Fatal("no card in Review")
	}
	x := r.X + 1 + cv.x + 3
	if m = clickAt(t, m, x, y); m.ui.now.col != boardReview || m.lists.now.Selected() != key {
		t.Fatalf("click: column %v selected %q, want Review's %q", m.ui.now.col, m.lists.now.Selected(), key)
	}
	if m = clickAt(t, m, x, y); m.ui.now.drawer != key {
		t.Fatalf("click on the selected card: drawer %q", m.ui.now.drawer)
	}
}

// While the Board cannot show all its columns Agents is its one line; enter
// on it or a click unfolds it until the next resize; with every column shown,
// or on another tab, it is the panel (§4.2).
func TestBoardFoldsAgents(t *testing.T) {
	pinLocal(t)
	for _, c := range []struct {
		w, h int
		fold bool
	}{{80, 30, true}, {111, 40, true}, {112, 40, false}, {160, 45, false}, {236, 60, false}} { // three columns need 110 cells inside the frame
		m, _ := boardShell(t, c.w, c.h, nil)
		if got := m.layout.agentsFolded(); got != c.fold {
			t.Errorf("%dx%d: Agents folded %v, want %v", c.w, c.h, got, c.fold)
			continue
		}
		if !c.fold {
			continue
		}
		line := strings.Split(m.grid().plain(), "\n")[m.layout.Agents.Y]
		if !strings.Contains(line, "Agents") || !strings.Contains(line, "agents "+GlyphNone) || strings.Contains(line, GlyphEllipsis) || (c.w > 80) != strings.Contains(line, "unfolds") {
			t.Errorf("%dx%d: the folded line %q", c.w, c.h, line)
		}
		if n := keys(t, m, '2'); n.layout.agentsFolded() {
			t.Errorf("%dx%d: Agents folded on the Plan", c.w, c.h)
		}
		n := clickAt(t, m, 2, m.layout.Agents.Y)
		if n.layout.agentsFolded() || n.ui.focus != PanelAgents {
			t.Errorf("%dx%d: a click left Agents folded (focus %v)", c.w, c.h, n.ui.focus)
		}
		if n = step(t, n, tea.WindowSizeMsg{Width: c.w, Height: c.h}); !n.layout.agentsFolded() {
			t.Errorf("%dx%d: a resize did not fold Agents again", c.w, c.h)
		}
		n = keys(t, n, kBacktab) // the Board's frame before Agents (kanban-5)
		for n.ui.focus != PanelAgents {
			n = keys(t, n, kBacktab)
		}
		if n = keys(t, n, kEnter); n.layout.agentsFolded() || n.rd.open() {
			t.Errorf("%dx%d: enter on the line: folded %v reader %v", c.w, c.h, n.layout.agentsFolded(), n.rd.open())
		}
	}
}

// The strip names every column when not all are shown, the shown ones
// between ‹ and ›, in the Board's title; none with all three.
func TestBoardStripInTheTitle(t *testing.T) {
	pinLocal(t)
	for _, c := range []struct {
		w     int
		shown int
	}{{80, 2}, {111, 2}, {112, 3}, {236, 3}} {
		m, _ := boardShell(t, c.w, 45, nil)
		if len(m.boardV.cols) != c.shown {
			t.Errorf("%d cols: %d columns shown, want %d", c.w, len(m.boardV.cols), c.shown)
		}
		title := strings.Split(m.grid().plain(), "\n")[m.layout.Lower.Y]
		has := strings.Contains(title, GlyphChoiceL+" In progress")
		if has != (c.shown < 3) {
			t.Errorf("%d cols: strip in the title %v:\n%s", c.w, has, title)
		}
	}
}

// The column headers count each column's cards, a group's members counted;
// no header is For you's or Merge's, and the header strip counts the cards
// with an item (§3.4, one source; board-redesign §3.1).
func TestBoardHeadersCount(t *testing.T) {
	pinLocal(t)
	m, _ := boardShell(t, 236, 60, nil)
	head := strings.Split(m.grid().plain(), "\n")[m.layout.Lower.Y+1+m.boardV.y0()] // under the bottleneck line
	for _, cv := range m.boardV.cols {
		want := fmt.Sprintf("%s %d", cv.col, m.board.count(cv.col))
		if !strings.Contains(strings.Join(strings.Fields(head), " "), want) {
			t.Errorf("the headers %q lack %q", head, want)
		}
	}
	if f := strings.Join(strings.Fields(head), " "); strings.Contains(f, "For you") || strings.Contains(f, "Merge") {
		t.Errorf("a removed column's header: %q", head)
	}
	q := m.board.strip(0)
	if q.decide+q.merge != len(m.board.You) || len(m.board.You) == 0 {
		t.Errorf("strip %d+%d, %d cards with an item", q.decide, q.merge, len(m.board.You))
	}
}

// The goldens: 80x30, 120x40, 160x45 (Agents folded, the strip), and
// 236x60 (five columns); one with a drawer open.
func TestBoardGoldens(t *testing.T) {
	pinLocal(t)
	for _, size := range [][2]int{{80, 30}, {120, 40}, {160, 45}, {236, 60}} {
		m, _ := boardShell(t, size[0], size[1], nil)
		checkGolden(t, fmt.Sprintf("board-%dx%d.txt", size[0], size[1]), m.grid().plain()+"\n")
	}
	m, _ := boardShell(t, 160, 45, nil)
	m.selectCardKey("task:spec-review")
	m = keys(t, m, kEnter)
	checkGolden(t, "board-drawer-160x45.txt", m.grid().plain()+"\n")
	withPalette(t, "dark", false, 1<<24)
	m.paint = newPainter(th)
	checkGolden(t, "board-drawer-160x45.ansi", m.View().Content+"\n")
}

// foureyes r2 F1: a drawer longer than the panel is cut to half of it: the
// board keeps its top rows (§4.3), the selected card in view above it.
func TestBoardDrawerAtMostHalf(t *testing.T) {
	pinLocal(t)
	m := nowReadShell(t, 100, 18) // a short panel, Agents folded (two of three columns): the thread's drawer is longer than half of it
	if !m.selectCardKey("task:acl-sync-3") {
		t.Fatal("no acl-sync-3 card")
	}
	m = keys(t, m, kEnter)
	h := m.layout.Lower.H - 2 - m.boardV.y0() // under the bottleneck line
	r, _ := m.nowRowByKey("task:acl-sync-3")
	if full := len(m.boardDrawer(r, m.layout.Lower.W-2)); full <= h/2 {
		t.Fatalf("the fixture's drawer (%d lines) fits half the panel (%d rows): nothing to cut", full, h)
	}
	if n := len(m.boardV.drawer); n > h/2 || m.boardV.boardH < h-h/2 {
		t.Fatalf("drawer %d lines, board %d rows, inside %d: the board lost its top rows", n, m.boardV.boardH, h)
	}
	found := false
	for _, cv := range m.boardV.cols {
		if cv.col != m.ui.now.col {
			continue
		}
		for i, row := range cv.rows {
			if row.key != "task:acl-sync-3" || !row.bar {
				continue
			}
			found = true
			if i < cv.top || i >= cv.top+m.boardV.boardH-2 {
				t.Fatalf("the selected card's row %d is out of view (top %d, %d rows)", i, cv.top, m.boardV.boardH-2)
			}
		}
	}
	if !found { // reviewer-codex r3: the check must not pass on a card the column lost
		t.Fatalf("the selected column (%v) draws no row of acl-sync-3", m.ui.now.col)
	}
}

// foureyes r2 F2: w nudges only an agent; the ACL drift card in Blocked is
// the person's, so w there keeps its meaning (answer, or write to master),
// never "@<person> nudge".
func TestBoardWNudgesOnlyAnAgent(t *testing.T) {
	f := &aclFake{answers: map[string][]aclAnswer{}}
	m := aclShell(t, f, nil, "", nil)
	snap := m.snap
	snap.acl = aclViewOf(t, aclJSONGuarded)
	m = step(t, m, pollMsg{snap: snap, at: shellNow})
	if !m.selectCardKey(aclNowKey) || m.ui.now.col != boardBlocked {
		t.Fatalf("the guarded drift: column %v selected %q", m.ui.now.col, m.lists.now.Selected())
	}
	if c, _ := m.boardCardOf(aclNowKey); cardNudge(c, c.Row.Phrase) == "" {
		t.Fatal("the fixture's card has nothing to nudge: the guard is not what stops w")
	}
	m = press(t, m, 'w')
	if c := m.ui.compose; c != nil && (c.to.value() == "@"+m.cfg.self || strings.HasPrefix(c.area.value(), "nudge:")) {
		t.Fatalf("w nudged the person: to %q text %q", c.to.value(), c.area.value())
	}
}

// foureyes r2 nit B12: a group card offers w only when its owner is an
// agent w can write to.
func TestGroupNudgeKeyNeedsAnAgent(t *testing.T) {
	m := fixtureShell(t, 160, 45)
	card := func(key string, agent bool) boardCard {
		c := boardCard{Row: nowRow{Key: key, Owner: "coder", Phrase: "blocked: x"}, Owner: "coder", Col: boardBlocked}
		if agent {
			c.Row.Actions = []string{"i nudge coder"}
		}
		return c
	}
	for _, agent := range []bool{true, false} {
		it := groupCards([]boardCard{card("task:a", agent), card("task:b", agent)})[0]
		var text []string
		for _, r := range m.groupOf(it, false, 50) {
			text = append(text, r.line.text())
		}
		if got := strings.Contains(strings.Join(text, "\n"), "w nudge"); got != agent {
			t.Errorf("agent owner %v: w nudge offered %v:\n%s", agent, got, strings.Join(text, "\n"))
		}
	}
}

// Board round 2 item 4: an open drawer is bound to the selected card. Moved
// with j k h l (and the arrows), it follows the selection to the new card,
// or closes on a line that has no drawer; it never shows another card.
func TestBoardDrawerFollowsTheSelection(t *testing.T) {
	pinLocal(t)
	m, _ := boardShell(t, 236, 60, nil)
	m.selectCardKey("task:spec-review")
	m = keys(t, m, kEnter)
	if m.ui.now.drawer != "task:spec-review" {
		t.Fatalf("enter: drawer %q", m.ui.now.drawer)
	}
	moves := []rune{'j', 'j', 'k', 'l', 'j', 'h', 'l', 'l', 'k', 'h', 'h'}
	followed := 0
	for i, k := range moves {
		before := m.ui.now.drawer
		m = keys(t, m, k)
		sel, d := m.lists.now.Selected(), m.ui.now.drawer
		if d != "" && d != sel {
			t.Fatalf("move %d (%c): the drawer shows %q, the selection is %q", i, k, d, sel)
		}
		if d == "" {
			if len(m.boardV.drawer) != 0 {
				t.Fatalf("move %d (%c): closed but %d drawer lines drawn", i, k, len(m.boardV.drawer))
			}
			m = keys(t, m, kEnter) // reopen where it can, to keep testing the follow
			if m.ui.now.drawer != "" && m.ui.now.drawer != m.lists.now.Selected() {
				t.Fatalf("reopened on %q, selection %q", m.ui.now.drawer, m.lists.now.Selected())
			}
			continue
		}
		if d != before {
			followed++
		}
		r, ok := m.nowRowByKey(d)
		if !ok {
			t.Fatalf("move %d: drawer %q is no row", i, d)
		}
		rows := strings.Split(m.grid().plain(), "\n")
		y := m.layout.Lower.Y + 1 + m.boardV.y0() + m.boardV.boardH // under the Stuck line
		if !strings.Contains(rows[y], Preview(nowScrub(r.Subject))) {
			t.Fatalf("move %d (%c): the drawer's rule (row %d) does not name the selected %q:\n%s", i, k, y, r.Subject, strings.Join(rows, "\n"))
		}
	}
	if followed < 1 {
		t.Fatal("the drawer never followed a move")
	}
	// Within a column: k from Review's last card, the drawer on the card above.
	m, _ = boardShell(t, 236, 60, func(s *snapshot) { // Blocked's one card gone: an empty column to step into
		delete(s.board, "quota-fix")
		s.requests = boardRequests(s.board)
	})
	m.selectCardKey("task:busmon-charm-b") // In progress keeps a card, not its other-open fold, for the return
	m.selectCardKey("task:spec-review")
	m = keys(t, m, kEnter, 'k')
	if d := m.ui.now.drawer; d == "task:spec-review" || d != m.lists.now.Selected() {
		t.Fatalf("k: drawer %q, selection %q", d, m.lists.now.Selected())
	}
	// Across into a column with cards: h from Review, the drawer on In progress's selection.
	m = keys(t, m, 'h')
	if m.ui.now.col != boardInProgress || m.ui.now.drawer == "" || m.ui.now.drawer != m.lists.now.Selected() {
		t.Fatalf("h: column %v drawer %q selection %q", m.ui.now.col, m.ui.now.drawer, m.lists.now.Selected())
	}
	// Into an empty column: closed, nothing drawn; back, it stays closed.
	m = keys(t, m, 'l') // the open drawer follows back to Review's selection
	if m.ui.now.col != boardReview || m.ui.now.drawer == "" || m.ui.now.drawer != m.lists.now.Selected() {
		t.Fatalf("l back to Review: column %v drawer %q selection %q", m.ui.now.col, m.ui.now.drawer, m.lists.now.Selected())
	}
	m = keys(t, m, 'l')
	if m.ui.now.col != boardBlocked || m.ui.now.drawer != "" || len(m.boardV.drawer) != 0 {
		t.Fatalf("l into the empty Blocked: column %v drawer %q (%d lines)", m.ui.now.col, m.ui.now.drawer, len(m.boardV.drawer))
	}
	if m = keys(t, m, 'h'); m.ui.now.drawer != "" {
		t.Fatalf("back in Review the drawer reopened by itself: %q", m.ui.now.drawer)
	}
}

// The golden: the drawer opened on spec-review (Review's last card), then
// k: it shows the card selected now.
func TestBoardDrawerMovedGolden(t *testing.T) {
	pinLocal(t)
	m, _ := boardShell(t, 160, 45, nil)
	m.selectCardKey("task:spec-review")
	m = keys(t, m, kEnter, 'k')
	if m.ui.now.drawer != m.lists.now.Selected() || m.ui.now.drawer == "task:spec-review" {
		t.Fatalf("after k: drawer %q, selection %q", m.ui.now.drawer, m.lists.now.Selected())
	}
	checkGolden(t, "board-drawer-moved-160x45.txt", m.grid().plain()+"\n")
}
