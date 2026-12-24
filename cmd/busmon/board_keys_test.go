package main

import (
	"fmt"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/netbja/agent-bus-monitor/bus"
	"github.com/netbja/agent-bus-monitor/plan"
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

// ↑ ↓ move inside the column, ← → between the columns with a card,
// each column keeps its selection for the return; the detail pane on the
// selected card, its keys on screen (board-redesign §3.2).
func TestBoardMoves(t *testing.T) {
	pinLocal(t)
	m, _ := boardShell(t, 236, 60, nil)
	if m.ui.now.col != boardInProgress || m.lists.now.Selected() == "" {
		t.Fatalf("start: column %v, selected %q", m.ui.now.col, m.lists.now.Selected())
	}
	m.selectCardKey("task:busmon-charm-b") // In progress's one card: ↓ past it is the Queue's line (board-v3-plan §2.6)
	first := m.lists.now.Selected()
	if m = keys(t, m, kDown); !m.ui.now.qFocus || m.lists.now.Selected() != queueLineKey {
		t.Fatalf("↓ past In progress's last card: focus in the Queue %v, selected %q", m.ui.now.qFocus, m.lists.now.Selected())
	}
	if m = keys(t, m, kUp); m.ui.now.qFocus || m.lists.now.Selected() != first {
		t.Fatalf("↑ from the Queue's line: focus in it %v, selected %q, want %q", m.ui.now.qFocus, m.lists.now.Selected(), first)
	}
	m = keys(t, m, 'l')
	if m.ui.now.col != boardReview {
		t.Fatalf("l: column %v", m.ui.now.col)
	}
	top := m.lists.now.Selected()
	m = keys(t, m, kDown)
	second := m.lists.now.Selected()
	if second == top || second == "" {
		t.Fatalf("↓ stayed on %q", top)
	}
	m = keys(t, m, 'h')
	if m.ui.now.col != boardInProgress || m.lists.now.Selected() != first {
		t.Fatalf("h: column %v selected %q, want In progress's %q again", m.ui.now.col, m.lists.now.Selected(), first)
	}
	m = keys(t, m, 'l')
	if m.ui.now.col != boardReview || m.lists.now.Selected() != second {
		t.Fatalf("l: column %v selected %q, want Review's %q again", m.ui.now.col, m.lists.now.Selected(), second)
	}
	m = keys(t, m, 'h')
	m = keys(t, m, kLeft, kLeft, kLeft)
	if m.ui.now.col != boardForYou || m.ui.focus != PanelNow {
		t.Fatalf("← at the edge: column %v focus %v", m.ui.now.col, m.ui.focus)
	}
	for range 10 {
		m = keys(t, m, kRight)
	}
	if m.ui.now.col != boardBlocked {
		t.Fatalf("→ to the edge: column %v, want Blocked", m.ui.now.col)
	}
	m = keys(t, m, 'h') // over Merge, empty, to Review: a card, never a fold
	sel := m.lists.now.Selected()
	if len(m.boardV.pane) < 2 || !drawerNames(t, m, sel) || m.rd.open() { // the detail pane on it, no enter (board-redesign §3.2)
		t.Fatalf("%q selected: %d pane lines", sel, len(m.boardV.pane))
	}
	if plain := m.grid().plain(); !strings.Contains(plain, "v page") {
		t.Fatalf("the pane's keys are not on screen:\n%s", plain)
	}
}

// The detail pane is at the right of the columns, from their first row
// (board-redesign §3.2, was the drawer under the board, §4.3): the columns
// keep every row; its box's first line names the selected task (the
// inspector, board-v3-plan §3.3).
func TestBoardDrawerUnderTheBoard(t *testing.T) {
	pinLocal(t)
	m, _ := boardShell(t, 160, 45, nil)
	m.selectCardKey("task:spec-review")
	inner := m.layout.Lower.H - 2 - m.boardV.y0() // under the bottleneck line; the Queue's line under the columns (board-v3-plan §4)
	if n := len(m.boardV.pane); n == 0 || n > inner || m.boardV.boardH+len(m.boardV.queue) != inner {
		t.Fatalf("pane %d lines, board %d rows, inside %d", n, m.boardV.boardH, inner)
	}
	if row := boardPaneRow(m, 2); !strings.Contains(row, "spec-review") {
		t.Fatalf("the inspector's box does not name the task: %q\n%s", row, m.grid().plain())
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
	group := nowGroupKey + boardGroupID(boardBlocked, "blocked")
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
			key, y = row.key, r.Y+1+m.boardV.y0()+boardColHead+i-cv.top // under the bottleneck line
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
	if m = clickAt(t, m, x, y); m.lists.now.Selected() != key || m.rd.open() || !drawerNames(t, m, key) { // enter's act: a card with no item, nothing
		t.Fatalf("click on the selected card: selected %q page %v", m.lists.now.Selected(), m.rd.open())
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
	}{{80, 30, true}, {108, 40, true}, {109, 40, false}, {160, 45, false}, {236, 60, false}} { // the four columns but Merge need 107 cells inside the frame (board-v3-plan §3.1)
		m, _ := boardShell(t, c.w, c.h, nil)
		if got := m.layout.agentsFolded(); got != c.fold {
			t.Errorf("%dx%d: Agents folded %v, want %v", c.w, c.h, got, c.fold)
			continue
		}
		if !c.fold {
			continue
		}
		line := strings.Split(m.grid().plain(), "\n")[m.layout.Agents.Y]
		if !strings.Contains(line, "Agents") || !strings.Contains(line, "agents "+GlyphNone) || strings.Contains(line, GlyphEllipsis) || c.w < 82 && strings.Contains(line, "unfolds") { // under 82 cells: no room for the hint
			t.Errorf("%dx%d: the folded line %q", c.w, c.h, line)
		}
		if l := plainOf(m.agentsFoldLine(160)); !strings.Contains(l, "unfolds") { // the hint where it fits
			t.Errorf("%dx%d: the folded line has no hint with room: %q", c.w, c.h, l)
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
// between ‹ and ›, in the Board's title; none with all five. The columns
// share what the detail pane leaves (board-redesign §3.2): one up to 91
// cells, two from 92, three from 103, four from 130 and five from 160, with
// Merge empty and narrow (board-v3-plan §3.1's widths; dev-review §A.1 rule 5).
func TestBoardStripInTheTitle(t *testing.T) {
	pinLocal(t)
	for _, c := range []struct {
		w     int
		shown int
	}{{80, 1}, {91, 1}, {92, 2}, {102, 2}, {103, 3}, {129, 3}, {130, 4}, {159, 4}, {160, 5}, {236, 5}} {
		m, _ := boardShell(t, c.w, 45, nil)
		if len(m.boardV.cols) != c.shown {
			t.Errorf("%d cols: %d columns shown, want %d", c.w, len(m.boardV.cols), c.shown)
		}
		title := strings.Split(m.grid().plain(), "\n")[m.layout.Lower.Y]
		has := strings.Contains(title, GlyphChoiceL+" ") && strings.Contains(title, " "+GlyphChoiceR)
		if has != (c.shown < 5) {
			t.Errorf("%d cols: strip in the title %v:\n%s", c.w, has, title)
		}
	}
}

// The column headers count each column's cards, a group's members counted;
// For you has its header (board-plan-chat-r3 §6 Q1 A), Merge its own (dev-review §A.1 rule 5), and the
// header strip counts the cards with an item (§3.4, one source).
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
	if f := strings.Join(strings.Fields(head), " "); !strings.Contains(f, fmt.Sprintf("For you %d", m.board.forYouCount())) || !strings.Contains(f, "Merge 0") {
		t.Errorf("the headers %q: want For you's count %d, and Merge 0", head, m.board.forYouCount())
	}
	q := m.inboxStrip(0) // board-redesign §4.2: the header counts master's chat's open cards
	if q.decide+q.merge != len(m.inboxOpen()) || len(m.inboxOpen()) == 0 {
		t.Errorf("strip %d+%d, %d open cards", q.decide, q.merge, len(m.inboxOpen()))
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
	checkGolden(t, "board-drawer-160x45.txt", m.grid().plain()+"\n")
	withPalette(t, "dark", false, 1<<24)
	m.paint = newPainter(th)
	checkGolden(t, "board-drawer-160x45.ansi", m.View().Content+"\n")
}

// foureyes r2 F1, now the detail pane (board-redesign §3.2): on a short
// panel the drawer stays inside the pane's rows, at the right; the board
// keeps all its rows, the selected card in view.
func TestBoardDrawerAtMostHalf(t *testing.T) {
	pinLocal(t)
	m := nowReadShell(t, 100, 18) // a short panel, Agents folded: the thread's drawer is longer than the panel
	if !m.selectCardKey("task:acl-sync-3") {
		t.Fatal("no acl-sync-3 card")
	}
	h := m.layout.Lower.H - 2 - m.boardV.y0() // under the bottleneck line; the Queue's line under the columns (board-v3-plan §4)
	if n := len(m.boardV.pane); n == 0 || n > h || m.boardV.boardH+len(m.boardV.queue) != h {
		t.Fatalf("pane %d lines, board %d rows, inside %d", n, m.boardV.boardH, h)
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
			if i < cv.top || i >= cv.top+cv.vis {
				t.Fatalf("the selected card's row %d is out of view (top %d, %d rows)", i, cv.top, cv.vis)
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
// agent w can write to. Its card has no keys row now (board-v3-plan §3.2,
// B§1.8): w itself, pressed on the group, nudges an agent owner only.
func TestGroupNudgeKeyNeedsAnAgent(t *testing.T) {
	pinLocal(t)
	for _, c := range []struct {
		owner string
		agent bool
	}{{"coder", true}, {plan.Person, false}} { // the person's own: nobody to nudge (nowBuilder.actions)
		m, _ := boardShell(t, 160, 45, func(s *snapshot) {
			delete(s.board, "quota-fix") // qa's, blocked too: the group would have two owners
			for _, name := range []string{"grp-a", "grp-b", "grp-c"} {
				s.board[name] = bus.BoardEntry{Owner: c.owner, State: "blocked", Updated: shellNow.Add(-time.Hour).Unix(),
					Request: &bus.RequestInfo{ID: msID(shellNow.Add(-2 * time.Hour)), From: "master", Target: c.owner, BlockedReason: "x",
						CreatedAt: shellNow.Add(-2 * time.Hour).UnixMilli(), AcceptedAt: shellNow.Add(-2 * time.Hour).UnixMilli()}}
			}
		})
		key := ""
		for _, it := range m.board.Cols[boardBlocked] {
			if it.group() && it.Cards[0].Owner == c.owner {
				key = boardGroupKey(it)
			}
		}
		if key == "" || !m.selectCardKey(key) {
			t.Fatalf("%s: no group card %q to select", c.owner, key)
		}
		m = press(t, m, 'w')
		cm := m.ui.compose
		nudged := cm != nil && cm.to.value() == "@"+c.owner && strings.HasPrefix(cm.area.value(), "nudge: ")
		if nudged != c.agent {
			t.Errorf("owner %s, an agent %v: w nudged %v (%+v)", c.owner, c.agent, nudged, cm)
		}
	}
}

// Board round 2 item 4, now the detail pane (board-redesign §3.2): bound to
// the selected card, moved with j k h l (and the arrows) it follows the
// selection to the new card; on a column with no card it draws nothing; it
// never shows another card.
func TestBoardDrawerFollowsTheSelection(t *testing.T) {
	pinLocal(t)
	m, _ := boardShell(t, 236, 60, nil)
	m.selectCardKey("task:spec-review")
	moves := []rune{'j', 'j', 'k', 'l', 'j', 'h', 'l', 'l', 'k', 'h', 'h'}
	followed, before := 0, m.lists.now.Selected()
	for i, k := range moves {
		m = keys(t, m, k)
		sel := m.lists.now.Selected()
		if _, isRow := m.nowRowByKey(sel); !isRow {
			continue // the Queue's line: no card
		}
		if !drawerNames(t, m, sel) {
			t.Fatalf("move %d (%c): the pane does not name the selected %q:\n%s", i, k, sel, m.grid().plain())
		}
		if sel != before {
			followed++
		}
		before = sel
	}
	if followed < 1 {
		t.Fatal("the pane never followed a move")
	}
	// An empty column, by a click: nothing drawn; back, the pane on the card again.
	m, _ = boardShell(t, 236, 60, func(s *snapshot) { // Blocked's one card gone: an empty column to click
		delete(s.board, "quota-fix")
		s.requests = boardRequests(s.board)
	})
	m.selectCardKey("task:spec-review")
	m = clickCol(t, m, boardBlocked)
	if m.ui.now.col != boardBlocked || len(m.boardV.pane) != 0 {
		t.Fatalf("a click in the empty Blocked: column %v, %d pane lines", m.ui.now.col, len(m.boardV.pane))
	}
	if m = keys(t, m, 'h'); m.ui.now.col != boardReview || !drawerNames(t, m, m.lists.now.Selected()) {
		t.Fatalf("back in Review: column %v, the pane not on %q", m.ui.now.col, m.lists.now.Selected())
	}
}

// clickCol clicks column c's first row, "empty" when it has no card.
func clickCol(t *testing.T, m Model, c boardCol) Model {
	t.Helper()
	for y, row := range strings.Split(m.grid().plain(), "\n") {
		if i := strings.Index(row, c.String()); i >= 0 && strings.Contains(row, boardInProgress.String()) && !strings.Contains(row, GlyphChoiceL+" ") {
			return clickAt(t, m, len([]rune(row[:i])), y+boardColHead)
		}
	}
	t.Fatalf("no column %v", c)
	return m
}

// board-a-followup: ← → and h l go to the previous or next column that holds a
// card, over the empty ones; with none that way they do nothing, the selection
// where it was. What is empty is judged as the Board shows it: under its
// filter, a note with no card counting as none.
func TestBoardStepsOverEmptyColumns(t *testing.T) {
	pinLocal(t)
	const review = "task:spec-review"
	drop := func(tasks ...string) func(*snapshot) {
		return func(s *snapshot) {
			for _, task := range tasks {
				delete(s.board, task)
			}
		}
	}
	filter := func(f string) func(*testing.T, Model) Model {
		return func(t *testing.T, m Model) Model { m.ui.now.filter = f; m.refresh(); return m }
	}
	click := func(c boardCol) func(*testing.T, Model) Model {
		return func(t *testing.T, m Model) Model { return clickCol(t, m, c) }
	}
	for name, c := range map[string]struct {
		edit  func(*snapshot)
		start string // the card selected first
		then  func(*testing.T, Model) Model
		next  []boardCol // after each →
		prev  []boardCol // after each ← from there
	}{
		"one empty column between": {nil, "task:busmon-charm-b", nil,
			[]boardCol{boardReview, boardBlocked, boardBlocked}, []boardCol{boardReview, boardInProgress, boardForYou, boardForYou}},
		"two side by side at the end": {drop("quota-fix"), review, nil,
			[]boardCol{boardReview}, []boardCol{boardInProgress}},
		"two between": {drop("spec-review", hostileTask), "task:busmon-charm-b", nil,
			[]boardCol{boardBlocked}, []boardCol{boardInProgress}},
		"In progress empty": {drop("busmon-charm-b"), review, nil,
			[]boardCol{boardBlocked}, []boardCol{boardReview, boardForYou}},
		"the filter keeps one card": {nil, review, filter("spec-review"),
			[]boardCol{boardReview}, []boardCol{boardReview}},
		"Done shown": {nil, "task:quota-fix", func(t *testing.T, m Model) Model {
			m = keys(t, m, 'd')
			m.selectCardKey("task:quota-fix")
			return m
		}, []boardCol{boardDone, boardDone}, []boardCol{boardBlocked, boardReview}},
		"Done shown, empty": {drop("grok-adapter"), "task:quota-fix", func(t *testing.T, m Model) Model {
			m = keys(t, m, 'd')
			m.selectCardKey("task:quota-fix")
			return m
		}, []boardCol{boardBlocked}, []boardCol{boardReview}},
		"from an empty one, clicked": {nil, review, click(boardMerge),
			[]boardCol{boardBlocked}, []boardCol{boardReview}},
		"back from an empty one, clicked": {nil, review, click(boardMerge),
			nil, []boardCol{boardReview}},
	} {
		for _, k := range [][2]any{{kLeft, kRight}, {'h', 'l'}} {
			m, _ := boardShell(t, 236, 60, c.edit)
			if !m.selectCardKey(c.start) {
				t.Fatalf("%s: no card %s", name, c.start)
			}
			if c.then != nil {
				m = c.then(t, m)
			}
			for i, step := range []struct {
				key  any
				want []boardCol
			}{{k[1], c.next}, {k[0], c.prev}} {
				for j, want := range step.want {
					was, sel := m.ui.now.col, m.lists.now.Selected()
					m = keys(t, m, step.key)
					if m.ui.now.col != want || len(m.board.Cols[want]) > 0 && m.lists.now.Selected() == "" {
						t.Fatalf("%s, %v: move %d of way %d: column %v, selected %q, want %v", name, k, j, i, m.ui.now.col, m.lists.now.Selected(), want)
					}
					if want == was && m.lists.now.Selected() != sel {
						t.Fatalf("%s, %v: nothing that way, and the selection went from %q to %q", name, k, sel, m.lists.now.Selected())
					}
				}
			}
		}
	}

	// A column that empties while it is selected stays so until the next key.
	m, _ := boardShell(t, 236, 60, nil)
	m.selectCardKey("task:quota-fix")
	snap := m.snap
	snap.board = map[string]bus.BoardEntry{}
	for k, v := range m.snap.board {
		if k != "quota-fix" {
			snap.board[k] = v
		}
	}
	snap.requests = boardRequests(snap.board)
	m = step(t, m, pollMsg{snap: snap, at: shellNow})
	if m.ui.now.col != boardBlocked {
		t.Fatalf("emptied: column %v", m.ui.now.col)
	}
	if m = keys(t, m, 'h'); m.ui.now.col != boardReview {
		t.Fatalf("h from the emptied Blocked: %v", m.ui.now.col)
	}

	// In progress with its note and no card: nothing to select there.
	st := bnShared(t, "coder/review")
	st.agents["coder"] = &agentState{state: "working", stateAt: shellNow, lastSeen: shellNow, registered: true}
	m, _, _ = bnScreen(t, st)
	if col := boardColText(m, boardInProgress); !strings.Contains(col, "nothing confirmed") || len(m.board.Cols[boardReview]) == 0 {
		t.Fatalf("fixture: In progress:\n%s", col)
	}
	m.selectCardKey(m.board.Cols[boardReview][0].Cards[0].Row.Key)
	if m = keys(t, m, 'h'); m.ui.now.col != boardReview {
		t.Fatalf("h into a column with a note alone: %v", m.ui.now.col)
	}
}

// The golden: the drawer opened on spec-review (Review's last card), then
// k: it shows the card selected now.
func TestBoardDrawerMovedGolden(t *testing.T) {
	pinLocal(t)
	m, _ := boardShell(t, 160, 45, nil)
	m.selectCardKey("task:spec-review")
	m = keys(t, m, 'k')
	if sel := m.lists.now.Selected(); sel == "task:spec-review" || !drawerNames(t, m, sel) {
		t.Fatalf("after k: selection %q, the pane not on it", sel)
	}
	checkGolden(t, "board-drawer-moved-160x45.txt", m.grid().plain()+"\n")
}

// board-plan-chat-r3 §1.1: a click on a group's one line unfolds it at
// once, selected or not; a second, on the selected line, folds it.
func TestBoardClickUnfoldsAGroup(t *testing.T) {
	pinLocal(t)
	m, _ := boardShell(t, 236, 60, func(s *snapshot) {
		s.board = map[string]bus.BoardEntry{} // the group alone: selected from the start, as in the acceptance world
		s.asks, s.mergeQ, s.planState = nil, bus.MergeQueueRecord{}, planState{}
		for i := range 4 {
			task := fmt.Sprintf("fold-%d", i)
			s.board[task] = bus.BoardEntry{Owner: fmt.Sprintf("agent%d", i), State: "blocked", Updated: shellNow.Add(-time.Duration(i+1) * time.Hour).Unix()}
		}
	})
	members := func(m Model) int {
		n := 0
		for _, l := range strings.Split(m.grid().plain(), "\n") {
			for i := range 4 {
				if strings.Contains(l, GlyphCardBar+" "+fmt.Sprintf("fold-%d ", i)) { // a card's title, not the pane's
					n++
				}
			}
		}
		return n
	}
	if n := members(m); n != 0 {
		t.Fatalf("folded group draws %d members", n)
	}
	x, y := -1, -1
	for i, l := range strings.Split(m.grid().plain(), "\n") {
		if j := strings.Index(l, GlyphCardFocus+" blocked"); j >= 0 {
			x, y = len([]rune(l[:j])), i
		}
	}
	if y < 0 {
		t.Fatalf("no group line:\n%s", m.grid().plain())
	}
	if m = clickAt(t, m, x, y); members(m) != 4 || !strings.HasPrefix(m.lists.now.Selected(), nowGroupKey) {
		t.Fatalf("a click on the group line: %d members, selected %q:\n%s", members(m), m.lists.now.Selected(), m.grid().plain())
	}
	if m = clickAt(t, m, x, y); members(m) != 0 { // selected now: enter's act, which folds
		t.Fatalf("a second click left %d members:\n%s", members(m), m.grid().plain())
	}
}
