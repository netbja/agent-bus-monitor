package main

import (
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/netbja/agent-bus-monitor/bus"
	"github.com/netbja/agent-bus-monitor/termhost/fake"
)

// board-redesign §3.2, step 2: the detail pane at the right of the columns.

// paneNames: the pane, as drawn, names key's subject on its box's first
// line, under the inspector's title and the box's top (board-v3-plan §3.3).
func paneNames(t *testing.T, m Model, key string) bool {
	t.Helper()
	r, ok := m.nowRowByKey(key)
	if !ok || len(m.boardV.pane) == 0 {
		return false
	}
	return strings.Contains(boardPaneRow(m, 2), Preview(nowScrub(r.Subject)))
}

// boardPaneRow is the pane's row i as drawn: its cells only, the columns left out.
func boardPaneRow(m Model, i int) string {
	rows := strings.Split(m.grid().plain(), "\n")
	y := m.layout.Lower.Y + 1 + m.boardV.y0() + i
	x := m.layout.Lower.X + 1 + m.boardV.paneX
	rs := []rune(rows[y])
	return string(rs[min(x, len(rs)):min(x+m.boardV.paneW, len(rs))])
}

// The pane's width is clamp(w*25/100, 36, 56), a gap of one, the columns
// share the rest with today's rule: one column at 80 cells, three at 120,
// all four from 130, Merge empty and narrow (dev-review §A.1 rule 5)
// (board-v3-plan §3.1's worked counts; 30 %, 40 to 48 before).
func TestBoardDetailPaneWidths(t *testing.T) {
	for _, tc := range []struct{ w, h, cols int }{{80, 30, 1}, {120, 40, 3}, {160, 45, 4}} {
		m, _ := boardShell(t, tc.w, tc.h, nil)
		inner := m.layout.Lower.W - 2
		p := clamp(inner*25/100, 36, 56)
		v := m.boardV
		if v.paneW != p || v.paneX != inner-p {
			t.Errorf("%dx%d: pane at %d, %d wide; want at %d, %d wide (inner %d)", tc.w, tc.h, v.paneX, v.paneW, inner-p, p, inner)
		}
		if len(v.cols) != tc.cols {
			t.Errorf("%dx%d: %d columns shown, want %d", tc.w, tc.h, len(v.cols), tc.cols)
		}
		last := v.cols[len(v.cols)-1]
		if last.x+last.w+boardGap > v.paneX {
			t.Errorf("%dx%d: the last column ends at %d, over the pane at %d", tc.w, tc.h, last.x+last.w, v.paneX)
		}
		if sel := m.lists.now.Selected(); !paneNames(t, m, sel) {
			t.Errorf("%dx%d: the pane does not name the selected %q:\n%s", tc.w, tc.h, sel, m.grid().plain())
		}
	}
}

// It follows the cursor, no enter: every move (j k h l) and every poll.
func TestBoardDetailFollowsTheSelection(t *testing.T) {
	m, poll := selKeyShell(t, nil)
	m.selectCardKey("task:busmon-charm-b")
	m.selectCardKey("task:spec-review")
	m = keys(t, m) // a build
	for i, k := range []rune{'j', 'k', 'k', 'h', 'j', 'l', 'l', 'h'} {
		m = keys(t, m, k)
		sel := m.lists.now.Selected()
		if _, isRow := m.nowRowByKey(sel); isRow && !paneNames(t, m, sel) {
			t.Fatalf("move %d (%c): the pane does not name the selected %q:\n%s", i, k, sel, m.grid().plain())
		}
	}
	m.selectCardKey("task:spec-review")
	m = poll(m, func(s *snapshot) { reviewCard(s, "aaa-first", 4*time.Hour) })
	if sel := m.lists.now.Selected(); sel != "task:spec-review" || !paneNames(t, m, sel) {
		t.Fatalf("after a poll: selection %q, the pane:\n%s", sel, m.grid().plain())
	}
}

// §3.2's invariant (Q6, "Stay on slot"): the selected card A leaves after a
// poll and B is drawn where A was. Nothing is selected in its place, the pane
// says A left with its last stage, every action key runs nothing and says
// so; j then selects B, and m acts on B.
func TestBoardSelectedCardLeftStaysOnSlot(t *testing.T) {
	a := func(s *snapshot) { reviewCard(s, "zzz-other", 5*time.Hour) } // A, drawn above B (spec-review)
	m, poll := selKeyShell(t, a)
	m.selectCardKey("task:zzz-other")
	m = keys(t, m, 'j', 'k') // selected by a movement
	if i, j := m.lists.now.index("task:zzz-other"), m.lists.now.index("task:spec-review"); m.lists.now.Selected() != "task:zzz-other" || j != i+1 {
		t.Fatalf("fixture: selection %q, A at %d, B at %d, want B under A", m.lists.now.Selected(), i, j)
	}
	gone := func(s *snapshot) {} // A's card is gone; B moves up into its slot
	m = poll(m, gone)
	if i := m.lists.now.index("task:spec-review"); i != 0 {
		t.Fatalf("fixture: B at %d after the poll, want A's slot 0", i)
	}
	if sel := m.lists.now.Selected(); sel != "" {
		t.Fatalf("A left: %q selected in its place, want none", sel)
	}
	if p := boardPaneRow(m, 2) + boardPaneRow(m, 3); !strings.Contains(p, "this card left the board") || !strings.Contains(p, "Review") {
		t.Fatalf("A left: the pane says %q, want it left and its last stage", p)
	}
	if m = poll(m, gone); m.lists.now.Selected() != "" {
		t.Fatalf("a second poll selected %q", m.lists.now.Selected())
	}
	acts := []any{kEnter, 'v', '!', 'm', 't', 'w', 'x', '+', '-', 'F', 'r'}
	for _, k := range acts {
		var key tea.Key
		switch k := k.(type) {
		case rune:
			key = tea.Key{Code: k, Text: string(k)}
		case tea.Key:
			key = k
		}
		next, cmd := m.Update(tea.KeyPressMsg(key))
		n := next.(Model)
		if cmd != nil {
			t.Errorf("%v: ran a command", k)
		}
		if n.ui.flash != "the selected card left the board" || !n.ui.flashErr {
			t.Errorf("%v: flash %q, want the selected card left the board", k, n.ui.flash)
		}
		if len(n.rd.pages) != 0 || n.ui.line != lineNone || n.ui.compose != nil || n.ui.dialog != nil {
			t.Errorf("%v: opened something: %d pages, line %v, compose %v, dialog %v", k, len(n.rd.pages), n.ui.line, n.ui.compose != nil, n.ui.dialog != nil)
		}
	}
	m = keys(t, m, 'j')
	if sel := m.lists.now.Selected(); sel != "task:spec-review" || !paneNames(t, m, sel) {
		t.Fatalf("j: selection %q, want B (task:spec-review) in the pane", sel)
	}
	m = keys(t, m, 'm')
	if m.ui.flash == "the selected card left the board" || m.ui.flash == "" {
		t.Fatalf("m on B: flash %q, want m's own answer on B", m.ui.flash)
	}
}

// ← → h l with no column to go to are no movement: the slot of a card that
// left stays selected (Q6), its pane and every action's refusal with it. With
// a column that way, they leave the slot.
func TestBoardSelectedCardLeftStaysOnSlotWhenNothingIsThatWay(t *testing.T) {
	const next = "task:zzz-next" // B, drawn under A in Review
	for name, c := range map[string]struct {
		filter string
		drop   string // no card in Blocked
		stay   []any  // nothing that way
		leave  map[any]boardCol
	}{
		"the last column with a card": {"", "quota-fix", []any{'l', kRight}, map[any]boardCol{'h': boardInProgress, kLeft: boardInProgress}},
		"a card on each side":         {"", "", nil, map[any]boardCol{'h': boardInProgress, kLeft: boardInProgress, 'l': boardBlocked, kRight: boardBlocked}},
		"the only one, filtered":      {"zzz", "", []any{'h', kLeft, 'l', kRight}, nil},
	} {
		without := func(s *snapshot) {
			reviewCard(s, "zzz-next", 4*time.Hour)
			delete(s.board, c.drop)
		}
		left := func() Model { // A selected by a movement, then gone
			m, poll := selKeyShell(t, func(s *snapshot) { without(s); reviewCard(s, "zzz-other", 5*time.Hour) })
			m.ui.now.filter = c.filter
			m.refresh()
			if !m.selectCardKey("task:zzz-other") {
				t.Fatalf("%s: no card A", name)
			}
			m = poll(keys(t, m, 'j', 'k'), without)
			if sel := m.lists.now.Selected(); sel != "" || m.ui.now.col != boardReview || m.lists.now.index(next) < 0 {
				t.Fatalf("%s: fixture: %q selected in %v, B at %d", name, sel, m.ui.now.col, m.lists.now.index(next))
			}
			return m
		}
		m := left()
		pane := boardPaneRow(m, 2) + boardPaneRow(m, 3)
		if !strings.Contains(pane, "this card left the board") {
			t.Fatalf("%s: fixture: the pane says %q", name, pane)
		}
		for _, k := range c.stay {
			m = keys(t, m, k)
			if sel := m.lists.now.Selected(); sel != "" || m.ui.now.col != boardReview {
				t.Fatalf("%s, %v: %q selected in %v, want A's empty slot in Review", name, k, sel, m.ui.now.col)
			}
			if p := boardPaneRow(m, 2) + boardPaneRow(m, 3); p != pane {
				t.Fatalf("%s, %v: the pane went from %q to %q", name, k, pane, p)
			}
			if m = keys(t, m, 'm'); m.ui.flash != "the selected card left the board" || !m.ui.flashErr {
				t.Fatalf("%s, %v then m: flash %q", name, k, m.ui.flash)
			}
		}
		for k, col := range c.leave {
			if m := keys(t, left(), k); m.ui.now.col != col || m.lists.now.Selected() == "" {
				t.Fatalf("%s, %v: %q selected in %v, want a card of %v", name, k, m.lists.now.Selected(), m.ui.now.col, col)
			}
		}
	}
}

// k from the empty slot selects the card above it, never the one now drawn
// in the slot (j's): a card on each side.
func TestBoardSelectedCardLeftKSelectsAbove(t *testing.T) {
	tasks := []string{"aaa-first", "bbb-second", "yyy-before", "zzz-other"}
	cards := func(s *snapshot, skip string) {
		for i, task := range tasks {
			if task == skip {
				continue
			}
			reviewCard(s, task, time.Duration(5-i)*time.Hour)
			e := s.board[task] // one card per agent: no group card folds them
			e.Owner = []string{"coder2", "docs", "foureyes", "reviewer-codex"}[i]
			e.Request.Target = e.Owner
			s.board[task] = e
		}
	}
	m, poll := selKeyShell(t, func(s *snapshot) { cards(s, "") })
	m.selectCardKey("task:bbb-second")
	m = keys(t, m, 'k', 'j') // selected by a movement
	l := m.lists.now
	i := l.index("task:bbb-second")
	if l.Selected() != "task:bbb-second" || i != l.index("task:aaa-first")+1 || l.index("task:yyy-before") != i+1 {
		t.Fatalf("fixture: selection %q at %d, want aaa-first above and yyy-before under", l.Selected(), i)
	}
	m = poll(m, func(s *snapshot) { cards(s, "bbb-second") })
	if m.lists.now.index("task:yyy-before") != i || m.lists.now.Selected() != "" {
		t.Fatalf("fixture: yyy-before at %d, selected %q; want yyy-before in the empty slot %d", m.lists.now.index("task:yyy-before"), m.lists.now.Selected(), i)
	}
	if m = keys(t, m, 'k'); m.lists.now.Selected() != "task:aaa-first" {
		t.Fatalf("k from the slot: %q, want the card above, task:aaa-first", m.lists.now.Selected())
	}
}

// enter on a card opens its window, whatever its first item (redesign plan
// §4.2), and pressed again and again does no more; the item's own key acts
// from there: a question's window is its answer page, m a merge's question, c the
// chat; a card with no item opens too.
func TestBoardEnterOpensTheCard(t *testing.T) {
	still := func(name string, m Model, kind overlayKind) Model {
		t.Helper()
		for range 12 {
			next, cmd := m.Update(tea.KeyPressMsg(kEnter))
			if m = next.(Model); cmd != nil {
				t.Fatalf("%s: enter returned a command", name)
			}
			if len(m.rd.pages) != 1 || m.rd.pages[0].kind != kind || !m.rd.pages[0].win || m.ui.compose != nil || m.ui.merge != nil {
				t.Fatalf("%s: enter: %d pages, compose %v, dialog %v; want its window alone", name, len(m.rd.pages), m.ui.compose != nil, m.ui.merge != nil)
			}
		}
		return m
	}
	m, _ := selKeyShell(t, func(s *snapshot) {
		s.asks = append(s.asks, bus.Ask{ID: msID(shellNow.Add(-time.Minute)), From: "coder", Title: "which head?", Task: "spec-review", State: "open", Questions: []bus.AskQuestionState{{}}})
	})
	m.selectCardKey("task:spec-review")
	still("an ask", m, ovAsk)

	m, _ = selKeyShell(t, func(s *snapshot) {
		s.mergeQ = bus.MergeQueueRecord{Items: []bus.MergeItem{{Number: 9, Title: "t", Branch: "coder/spec-review", Head: specHead,
			Subjects: []string{"spec-review"}, CI: "green", Mergeable: true}}}
	})
	m.selectCardKey("task:spec-review")
	m = still("a merge", m, ovCard)
	if m = keys(t, m, 'm'); m.ui.merge == nil && m.ui.flash == "" {
		t.Fatal("m in a merge's window: no question and no reason")
	}

	m = k3bShell(t, false) // master's reply
	asked, reply := idAt(shellNow, -10*time.Minute), idAt(shellNow, -5*time.Minute)
	m = step(t, m, tailMsg{events: []bus.Event{
		{ID: asked, Kind: "cmd", Type: bus.CmdDirective, From: m.person(), Target: m.masterName(), Message: "is this one stuck?", Context: chipCard},
		{ID: reply, Kind: "cmd", Type: bus.CmdReply, From: m.masterName(), Target: m.person(), Ref: asked, Message: "no, it waits on review"},
	}})
	m.selectCardKey(chipCard)
	m = still("master's reply", m, ovCard)
	if m = keys(t, m, 'c'); m.ui.beside == nil || m.ui.compose != nil || len(m.rd.pages) != 1 {
		t.Fatalf("c in the window: compose %v, %d pages; want the chat beside it", m.ui.compose != nil, len(m.rd.pages))
	}

	m, _ = selKeyShell(t, func(s *snapshot) { reviewCard(s, "zzz-other", 5*time.Hour) })
	m.selectCardKey("task:zzz-other")
	still("no item", m, ovCard)
}

// The narrow tier: no side pane; enter opens the detail full width over the
// list, esc returns.
func TestBoardNarrowDetail(t *testing.T) {
	m, _ := boardShell(t, 70, 30, nil)
	if m.layout.Tier != TierNarrow {
		t.Fatalf("fixture: tier %v", m.layout.Tier)
	}
	if m.boardV.paneW != 0 {
		t.Fatalf("narrow: a side pane %d wide", m.boardV.paneW)
	}
	m.selectCardKey("task:spec-review")
	m = keys(t, m)
	r, _ := m.nowRowByKey("task:spec-review")
	m = keys(t, m, kEnter)
	if !m.ui.now.detail || m.boardV.paneW != m.layout.Lower.W-2 || !paneNames(t, m, "task:spec-review") {
		t.Fatalf("narrow enter: detail %v, pane %d wide, want %q full width:\n%s", m.ui.now.detail, m.boardV.paneW, r.Subject, m.grid().plain())
	}
	m = keys(t, m, kEsc)
	if m.ui.now.detail || m.boardV.paneW != 0 || len(m.boardV.cols) == 0 {
		t.Fatalf("esc: detail %v, pane %d, %d columns", m.ui.now.detail, m.boardV.paneW, len(m.boardV.cols))
	}
}

// The goldens: the three sizes, then j k h l at 120x40.
func TestBoardDetailGoldens(t *testing.T) {
	pinLocal(t)
	for _, s := range [][2]int{{80, 30}, {120, 40}, {160, 45}} {
		m, _ := boardShell(t, s[0], s[1], nil)
		checkGolden(t, "board-detail-"+sizeName(s)+".txt", m.grid().plain()+"\n")
	}
	m, _ := boardShell(t, 120, 40, nil)
	m.selectCardKey("task:spec-review")
	for _, k := range []rune{'j', 'k', 'h', 'l'} {
		m = keys(t, m, k)
		checkGolden(t, "board-detail-"+string(k)+"-120x40.txt", m.grid().plain()+"\n")
	}
}

func sizeName(s [2]int) string { return strconv.Itoa(s[0]) + "x" + strconv.Itoa(s[1]) }

// enter on a wait card opens its window and attaches nothing; t there goes to
// its agent's terminal, offered only when an agent waits in one.
func TestBoardEnterOnAWait(t *testing.T) {
	pinLocal(t)
	h := fake.New()
	startTerm(t, h, "agent-bus-monitor", "coder")
	m, _ := waitCard(t, waitShared(), h)
	m.cfg.agentbusBin = "/nonexistent/agentbus"
	key := ""
	for _, cv := range m.boardV.cols {
		for _, r := range cv.rows {
			if cv.col == boardInProgress && r.key != "" && key == "" {
				key = r.key
			}
		}
	}
	if !m.selectCardKey(key) {
		t.Fatalf("no wait card to select (%q)", key)
	}
	offers := func(m Model) bool {
		m = keys(t, m, kEnter)
		if len(m.rd.pages) != 1 || m.rd.pages[0].kind != ovCard {
			t.Fatalf("enter on a wait card: %d pages, want its window", len(m.rd.pages))
		}
		return slices.ContainsFunc(m.rd.pages[0].btns, func(b pageBtn) bool { return b.act == ActAttach })
	}
	next, cmd := m.Update(tea.KeyPressMsg(kEnter))
	if cmd != nil {
		t.Fatal("enter on the wait card attached")
	}
	if !offers(m) {
		t.Fatal("the window of a wait in coder's terminal has no t")
	}
	if _, cmd := next.(Model).Update(tea.KeyPressMsg{Code: 't', Text: "t"}); cmd == nil {
		t.Fatal("t in the window attached nothing")
	}
	m = keys(t, m, kEsc)
	// the same wait, its record naming no terminal (neither stuck: nor prompt:)
	n := 0
	for _, items := range m.board.Cols {
		for _, it := range items {
			for _, c := range it.Cards {
				if c.Row.Key != key {
					continue
				}
				for i := range c.Row.Records {
					if r := &c.Row.Records[i]; r.Kind == "foryou" && r.Word == "wait" {
						r.ID, n = "other:"+r.ID, n+1
					}
				}
			}
		}
	}
	if n == 0 {
		t.Fatal("fixture: no wait record on the card")
	}
	if slices.ContainsFunc(m.windowActs(&page{kind: ovCard, key: key, card: key, win: true}), func(b binding) bool { return b.Act == ActAttach }) {
		t.Fatal("a wait in no terminal: its window offers t")
	}
}

// A filter that hides the selected card is not the card leaving the board
// (foureyes r1): the list's first matching card is selected, as on dev, and
// no action key flashes; the filter cleared, that card stays selected.
func TestBoardFilterHidingTheCardIsNotGone(t *testing.T) {
	m, poll := selKeyShell(t, func(s *snapshot) { reviewCard(s, "zzz-other", 5*time.Hour) })
	m.selectCardKey("task:zzz-other")
	m = keys(t, m, 'j', 'k') // selected by a movement
	if m.lists.now.Selected() != "task:zzz-other" {
		t.Fatalf("fixture: selection %q", m.lists.now.Selected())
	}
	m.ui.now.setFilter("spec-review")
	m = poll(m, func(s *snapshot) { reviewCard(s, "zzz-other", 5*time.Hour) })
	if sel := m.lists.now.Selected(); m.ui.now.gone != "" || sel != "task:spec-review" || !paneNames(t, m, sel) {
		t.Fatalf("filter hides zzz-other: selected %q gone %q, want task:spec-review in the pane", sel, m.ui.now.gone)
	}
	if p := boardPaneRow(m, 0) + boardPaneRow(m, 1); strings.Contains(p, "left the board") {
		t.Fatalf("filter hides zzz-other: the pane says %q", p)
	}
	if m = keys(t, m, 'm'); m.ui.flash == "the selected card left the board" {
		t.Fatalf("m on the matching card: flash %q", m.ui.flash)
	}
	m.ui.flash, m.ui.flashErr = "", false
	m.ui.now.setFilter("")
	m = poll(m, func(s *snapshot) { reviewCard(s, "zzz-other", 5*time.Hour) })
	if sel := m.lists.now.Selected(); m.ui.now.gone != "" || sel != "task:spec-review" {
		t.Fatalf("filter cleared: selected %q gone %q, want task:spec-review still", sel, m.ui.now.gone)
	}
}

// A card that moves to Done while Done is folded left the board as the
// person sees it (merged, §3.2): its slot stays selected; Done shown, the
// card is found there.
func TestBoardCardIntoFoldedDoneIsGone(t *testing.T) {
	m, poll := selKeyShell(t, func(s *snapshot) { reviewCard(s, "zzz-other", 5*time.Hour) })
	m.selectCardKey("task:zzz-other")
	m = keys(t, m, 'j', 'k')
	if m.lists.now.Selected() != "task:zzz-other" || m.ui.now.done {
		t.Fatalf("fixture: selection %q, Done shown %v", m.lists.now.Selected(), m.ui.now.done)
	}
	done := func(s *snapshot) {
		reviewCard(s, "zzz-other", 5*time.Hour)
		e := s.board["zzz-other"]
		e.State = "done"
		s.board["zzz-other"] = e
	}
	m = poll(m, done)
	if !m.boardHolds("task:zzz-other", boardColsOf(true), boardFilter{}) {
		t.Fatal("fixture: the done card is not in Done")
	}
	if m.ui.now.gone != "task:zzz-other" || m.lists.now.Selected() != "" {
		t.Fatalf("into a folded Done: selected %q gone %q, want its slot", m.lists.now.Selected(), m.ui.now.gone)
	}
}

// boardHolds is the Board the person's filter widens, never narrows
// (foureyes r2): a Hidden row is held only under all or between, a Notice
// only under notices; a word or an @agent that hides a row never unholds it.
func TestBoardHoldsUnderTheViewFlags(t *testing.T) {
	m, _ := selKeyShell(t, nil)
	base, ok := m.nowRowByKey("task:spec-review")
	if !ok {
		t.Fatal("fixture: no spec-review row")
	}
	hidden, notice := base, base
	hidden.Key, hidden.Hidden = "task:hidden-one", true
	notice.Key, notice.Notice = "task:notice-one", true
	m.nowM.Rows = append(m.nowM.Rows, hidden, notice)
	cols := boardColsOf(false)
	for _, c := range []struct {
		key, filter string
		held        bool
	}{
		{hidden.Key, "", false},
		{notice.Key, "", false},
		{hidden.Key, "all", true},
		{hidden.Key, "between", true},
		{hidden.Key, "notices", true}, // notices shows Hidden rows too (nowFilter.shows)
		{notice.Key, "notices", true},
		{notice.Key, "all", false},
		{hidden.Key, "all nomatchword", true},
		{hidden.Key, "all @nobody", true},
		{base.Key, "nomatchword", true},
		{base.Key, GlyphWarn, true},
		{base.Key, "done", true},
		{"task:never-there", "all notices", false},
	} {
		if got := m.boardHolds(c.key, cols, parseBoardFilter(c.filter)); got != c.held {
			t.Errorf("%s under %q: held %v, want %v", c.key, c.filter, got, c.held)
		}
	}
}

// The selected card turning Hidden (an answered thread, now_model.go) or a
// Notice under the default view left the board: its slot stays selected
// (foureyes r2); under f all with a word that hides it, it did not.
func TestBoardCardTurningHiddenIsGone(t *testing.T) {
	for _, c := range []struct {
		name, filter string
		edit         func(*nowRow)
		gone         bool
	}{
		{"hidden", "", func(r *nowRow) { r.Hidden = true }, true},
		{"notice", "", func(r *nowRow) { r.Notice = true }, true},
		{"hidden under all and a word", "all nomatchword", func(r *nowRow) { r.Hidden = true }, false},
	} {
		t.Run(c.name, func(t *testing.T) {
			m, _ := selKeyShell(t, func(s *snapshot) { reviewCard(s, "zzz-other", 5*time.Hour) })
			m.selectCardKey("task:zzz-other")
			m = keys(t, m, 'j', 'k')
			if m.lists.now.Selected() != "task:zzz-other" {
				t.Fatalf("fixture: selection %q", m.lists.now.Selected())
			}
			n := 0
			for i := range m.nowM.Rows {
				if m.nowM.Rows[i].Key == "task:zzz-other" {
					c.edit(&m.nowM.Rows[i])
					n++
				}
			}
			if n != 1 {
				t.Fatalf("fixture: %d zzz-other rows", n)
			}
			m.ui.now.setFilter(c.filter)
			m.fillBoard(200)
			if gone := m.ui.now.gone == "task:zzz-other"; gone != c.gone {
				t.Fatalf("selected %q gone %q, want gone %v", m.lists.now.Selected(), m.ui.now.gone, c.gone)
			}
			if c.gone && m.lists.now.Selected() != "" {
				t.Fatalf("gone, yet %q selected", m.lists.now.Selected())
			}
		})
	}
}
