package main

import (
	"reflect"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/netbja/agent-bus-monitor/bus"
)

// dev-review §B, redesign plan §4.2: a click on a card selects it, in every
// column; on the card already selected it opens its window. A click on its ◆
// mark acts at once: a prompt's opens its agent's terminal, an ask's or a
// merge's the card's window, an answer's the chat at it.

// cardCells is the card keyed key as drawn: its column's cells on its two
// lines, the first one's row and the column's left cell.
func cardCells(t *testing.T, m Model, key string) (x, y int, one, two string) {
	t.Helper()
	r := m.layout.Lower
	rows := strings.Split(m.grid().plain(), "\n")
	for _, cv := range m.boardV.cols {
		for i, row := range cv.rows {
			if row.card != 1 || row.key != key || i < cv.top || i >= cv.top+cv.vis {
				continue
			}
			x, y = r.X+1+cv.x, r.Y+1+m.boardV.y0()+boardColHead+i-cv.top
			cut := func(l string) string { rs := []rune(l); return string(rs[x : x+cv.w]) }
			return x, y, cut(rows[y]), cut(rows[y+1])
		}
	}
	t.Fatalf("no card %s on the Board:\n%s", key, m.grid().plain())
	return 0, 0, "", ""
}

// markCells are the first and last cells of the card's ◆ mark as drawn, and
// its words.
func markCells(t *testing.T, m Model, key string) (first, last, y int, words string) {
	t.Helper()
	x, y, _, two := cardCells(t, m, key)
	before, words, ok := strings.Cut(two, GlyphGate)
	if !ok {
		t.Fatalf("%s has no mark: %q", key, two)
	}
	words = GlyphGate + strings.TrimRight(strings.TrimRight(words, " "+glyphVertical+GlyphWarn), " ")
	first = x + len([]rune(before))
	return first, first + len([]rune(words)) - 1, y + 1, words
}

// clickEntry clicks the For you line's entry of row key.
func clickEntry(t *testing.T, m Model, key string) Model {
	t.Helper()
	for _, s := range m.boardV.you {
		if strings.HasPrefix(s.key, key+"\x00") {
			m, cmd := clickCmd(t, m, m.layout.Lower.X+1+s.x, m.layout.Lower.Y+1+m.boardV.youY)
			return chatRun(t, m, cmd)
		}
	}
	t.Fatalf("%s has no entry on the line: %+v", key, m.boardV.you)
	return m
}

// onACard is c's build with its item about task tc, on the Board: a wait joins
// the one task its agent holds, an ask names it.
func onACard(c inboxCase, item attnItem) func(*testing.T, *snapshot, *Model) {
	return func(t *testing.T, s *snapshot, m *Model) {
		if c.build != nil {
			c.build(t, s, m)
		}
		at := shellNow.Add(-2 * time.Hour)
		s.board = map[string]bus.BoardEntry{"tc": {Owner: "coder", State: "accepted", Updated: at.Unix(), Request: &bus.RequestInfo{ID: msID(at), From: "master", Target: "coder", CreatedAt: at.UnixMilli(), AcceptedAt: at.UnixMilli()}}}
		s.requests = boardRequests(s.board)
		if item.Kind == "ask" {
			s.asks[0].Task = "tc"
		}
	}
}

// attachedTo is the agent the command opens the terminal of, "" none.
func attachedTo(t *testing.T, cmd tea.Cmd) string {
	t.Helper()
	if cmd == nil {
		return ""
	}
	v := reflect.ValueOf(cmd()) // tea.ExecProcess's message, unexported: read, never run
	if v.Kind() != reflect.Struct || !v.FieldByName("cmd").IsValid() {
		return ""
	}
	args := v.FieldByName("cmd").Elem().Elem().Field(0).Elem().FieldByName("Args")
	if n := args.Len(); n > 1 && args.Index(n-2).String() == "attach" {
		return args.Index(n - 1).String()
	}
	return ""
}

// nothingOpened: no page, dialog, chat, line or flash, no command.
func nothingOpened(m Model, cmd tea.Cmd) bool {
	return cmd == nil && len(m.rd.pages) == 0 && m.ui.compose == nil && m.ui.dialog == nil && m.ui.merge == nil &&
		m.ui.promote == nil && m.ui.base == nil && m.ui.acl == nil && !m.ui.planDraft && m.ui.line == lineNone && m.ui.flash == "" && !m.ui.now.detail
}

// One click selects a card; a click on the card already selected opens its
// window, and does no more (redesign plan §4.2).
func TestBoardClickSelectsThenOpens(t *testing.T) {
	pinLocal(t)
	all := func(s *snapshot) { // a card in every column, For you's with an ask
		s.asks = append(s.asks, bus.Ask{ID: "1700000000500-0", From: "coder", Title: "go?", State: "open", CreatedAt: shellNow.Add(-time.Minute).UnixMilli(),
			Questions: []bus.AskQuestionState{{AskQuestion: bus.AskQuestion{ID: "q1", Question: "Ship it?", Options: []bus.AskOption{{Label: "yes"}, {Label: "no"}}}}}})
	}
	firsts := 0
	for _, size := range [][2]int{{236, 60}, {80, 45}} {
		m, _ := boardShell(t, size[0], size[1], all)
		seen := map[boardCol]bool{}
		for _, c := range boardColsOf(false) {
			if len(m.board.Cols[c]) == 0 {
				continue
			}
			it := m.board.Cols[c][0]
			if it.group() {
				continue
			}
			key := it.Cards[0].Row.Key
			if !m.selectCardKey(key) { // selected, never clicked: the first click on it is not Enter
				t.Fatalf("no card %s", key)
			}
			x, y, _, _ := cardCells(t, m, key)
			var cmd tea.Cmd
			for i, at := range [][2]int{{x, y}, {x + 4, y}, {x + 4, y + 1}} { // selected: any cell of it opens its window, and that alone
				m, cmd = clickCmd(t, m, at[0], at[1])
				if p := m.rd.top(); m.lists.now.Selected() != key || cmd != nil || p == nil || !p.win || p.card != key || len(m.rd.pages) != 1 {
					t.Fatalf("%v, %v: click %d on the selected %s: %+v, want its window", size, c, i, key, p)
				}
				if m = keys(t, m, kEsc); !nothingOpened(m, nil) {
					t.Fatalf("%v, %v: esc left something open", size, c)
				}
			}
			for _, o := range boardColsOf(false) { // another card selected: the first click only selects
				if o == c || len(m.board.Cols[o]) == 0 || !m.selectCardKey(m.board.Cols[o][0].Cards[0].Row.Key) {
					continue
				}
				if !slices.ContainsFunc(m.boardV.cols, func(v boardColView) bool { return v.col == c }) {
					continue // too narrow for both columns
				}
				x, y, _, _ := cardCells(t, m, key)
				if m, cmd = clickCmd(t, m, x, y); m.lists.now.Selected() != key || m.ui.now.col != c || !nothingOpened(m, cmd) {
					t.Fatalf("%v, %v: the first click on %s: selected %q in %v, more than a selection: %v", size, c, key, m.lists.now.Selected(), m.ui.now.col, !nothingOpened(m, cmd))
				}
				firsts++
				break
			}
			seen[c] = true
		}
		for _, c := range []boardCol{boardInProgress, boardReview, boardBlocked} {
			if !seen[c] {
				t.Errorf("%v: fixture: no card clicked in %v", size, c)
			}
		}
	}
}

// One click on the mark of every kind of item, on its first and last cell, the
// card selected or not; the cells beside it only select.
func TestBoardClickOnAMark(t *testing.T) {
	cases := inboxCases()
	cases = append(cases, inboxCase{name: "a prompt seen on its screen", kind: "foryou", build: func(t *testing.T, s *snapshot, m *Model) {
		a := &agentState{state: "working", stateAt: shellNow, lastSeen: shellNow, registered: true, pid: 10,
			obsPrompt: true, obsState: "blocked", obsAt: shellNow, obsSince: shellNow.Add(-time.Minute), obsScreenSince: shellNow.Add(-time.Minute), obsOwnPID: true}
		st := bnShared(t)
		st.agents["coder"] = a
		*s = takeSnapshot(st, shellNow)
	}}, inboxCase{name: "a retro prompt", kind: "foryou", build: func(t *testing.T, s *snapshot, m *Model) {
		s.agents["coder"] = atPrompt(&agentState{state: "waiting", message: "retro prompt: y/n/x", stateAt: shellNow, lastSeen: shellNow, registered: true}, shellNow, shellNow)
	}}, inboxCase{name: "a report --needs from an agent on the bus", kind: "report", evs: cases[8].evs, build: func(t *testing.T, s *snapshot, m *Model) {
		s.agents["docs"] = &agentState{state: "idle", stateAt: shellNow, lastSeen: shellNow, registered: true}
	}}, inboxCase{name: "master's report --needs", kind: "report", evs: []bus.Event{{Kind: "report", ID: msID(shellNow.Add(-40 * time.Second)), Agent: "master", RKind: "report",
		Message: "Which order for the notes?", Needs: bus.NeedsAnswer, To: "charlie"}}},
		inboxCase{name: "a report older than its agent's thread", kind: "report", evs: []bus.Event{{Kind: "report", ID: msID(shellNow.AddDate(0, 0, -400)), Agent: "docs", RKind: "note",
			Message: "Which order for the notes?", Needs: bus.NeedsAnswer, To: "charlie"}}, build: func(t *testing.T, s *snapshot, m *Model) {
			s.agents["docs"] = &agentState{state: "idle", stateAt: shellNow, lastSeen: shellNow, registered: true}
		}},
		inboxCase{name: "an ask and a merge on one card", kind: "ask", build: func(t *testing.T, s *snapshot, m *Model) {
			at := shellNow.Add(-time.Hour)
			s.board["tp"] = bus.BoardEntry{Owner: "coder", State: "accepted", Updated: at.Unix(), Request: &bus.RequestInfo{ID: msID(at), From: "master", Target: "coder", CreatedAt: at.UnixMilli(), AcceptedAt: at.UnixMilli()}}
			s.requests = boardRequests(s.board)
			cases[5].build(t, s, m)
			s.mergeQ.Items[0].Subjects = []string{"tp"}
			cases[0].build(t, s, m)
			s.asks[0].Task = "tp"
		}})
	words, line := map[string]int{}, 0
	for _, c := range cases {
		m := keys(t, closeChat(t, inboxShell(t, c)), '1')
		if m.ui.compose != nil || len(m.board.You) != 1 {
			t.Fatalf("%s: fixture: chat open %v, %d cards for the person", c.name, m.ui.compose != nil, len(m.board.You))
		}
		key, item := m.board.You[0].Row.Key, m.board.You[0].Attn[0]
		if _, ok := m.boardCardOf(key); !ok { // no card: its entry on the line opens the chat at it
			line++
			if n := clickEntry(t, m, key); n.ui.compose == nil || n.ui.compose.chat == nil || len(n.rd.pages) != 0 {
				t.Errorf("%s: a click on its entry: compose %v, %d pages", c.name, n.ui.compose != nil, len(n.rd.pages))
			} else if n.ui.compose.chat.agent == "master" && inboxFocus(n.ui.compose.chat, n.inboxOpen()) != item.Kind+":"+item.Key {
				t.Errorf("%s: the chat is at %q, want %s:%s", c.name, inboxFocus(n.ui.compose.chat, n.inboxOpen()), item.Kind, item.Key)
			}
			if item.Kind != "ask" && item.Kind != "report" && item.Kind != "foryou" {
				continue // never about a task
			}
			c.build = onACard(c, item)
			if c.evs = slices.Clone(c.evs); len(c.evs) > 0 {
				c.evs[0].Task = "tc"
			} // the same item with its task on the Board: its mark
			m = keys(t, closeChat(t, inboxShell(t, c)), '1')
			if len(m.board.You) != 1 {
				t.Fatalf("%s: fixture on a card: %d", c.name, len(m.board.You))
			}
			key, item = m.board.You[0].Row.Key, m.board.You[0].Attn[0]
			if _, ok := m.boardCardOf(key); !ok {
				continue // it names no task: the line alone
			}
		}
		first, last, y, mark := markCells(t, m, key)
		word := strings.Fields(mark)[1]
		words[word]++
		if n := len(m.board.You[0].Attn); n > 1 && !strings.HasSuffix(mark, " +"+strconv.Itoa(n-1)) {
			t.Fatalf("%s: fixture: %d items, the mark %q", c.name, n, mark)
		} else if n > 1 {
			words["+N"]++
		}
		for _, at := range []int{first - 1, last + 1} {
			if n, cmd := clickCmd(t, clickCol(t, m, boardBlocked), at, y); !nothingOpened(n, cmd) {
				t.Errorf("%s: a click at %d, beside the mark (%d to %d), acted", c.name, at, first, last)
			}
		}
		for _, selected := range []bool{true, false} {
			for _, x := range []int{first, last} {
				from := m
				if !selected {
					if from = clickCol(t, m, boardBlocked); from.lists.now.Selected() == key {
						t.Fatalf("%s: fixture: the card is still selected", c.name)
					}
				}
				n, cmd := clickCmd(t, from, x, y)
				if n.lists.now.Selected() != key {
					t.Errorf("%s: the card is not selected after a click on its mark", c.name)
				}
				if word == "ask" && item.Kind != "ask" {
					word = "answer" // a request with no question: the chat
				}
				switch word {
				case "merge", "ask": // the card's window: what it merges, or the question
					want := ovCard
					if word == "ask" {
						want = ovAsk
					}
					if p := n.rd.top(); cmd != nil || p == nil || !p.win || p.kind != want || p.card != key || n.ui.merge != nil || n.ui.compose != nil {
						t.Errorf("%s: a click on ◆ %s: %+v, want its window alone", c.name, word, p)
					}
					n.closeReader() // the models share their reader
				case "prompt":
					if got := attachedTo(t, cmd); got != "coder" || n.ui.compose != nil || len(n.rd.pages) != 0 {
						t.Errorf("%s: the click opens %q's terminal, want coder's", c.name, got)
					}
				case "answer", "yours":
					want := "master"
					if strings.Contains(c.name, "on the bus") {
						want = "docs" // its report is read and answered in its own thread
					}
					if c := n.ui.compose; c == nil || c.chat == nil || c.chat.agent != want || len(n.rd.pages) != 0 {
						t.Errorf("%s: not the chat with %s: %+v", item.Key, want, c)
						continue
					}
					if want == "master" && inboxFocus(n.ui.compose.chat, n.inboxOpen()) != item.Kind+":"+item.Key {
						t.Errorf("%s: the chat is at %q, want %s:%s", c.name, inboxFocus(n.ui.compose.chat, n.inboxOpen()), item.Kind, item.Key)
					}
					again := n
					if again.refresh(); screen(again) != screen(n) {
						t.Errorf("%s: the screen is stale after the click:\n%s\nwant:\n%s", c.name, screen(n), screen(again))
					}
					pane := strings.Join(paneText(n), "\n")
					for name, text := range map[string]string{"an open ask": "Ship it?", "a report --needs from an agent on the bus": "Which order for the notes?", "master's report --needs": "Which order for the notes?"} {
						if name == c.name && !strings.Contains(pane, text) {
							t.Errorf("%s: %q is not on screen:\n%s", c.name, text, pane)
						}
					}
				default:
					t.Fatalf("%s: a mark this test does not know: %q", c.name, mark)
				}
			}
		}
	}
	for _, w := range []string{"ask", "answer", "yours", "prompt", "merge", "+N"} {
		if words[w] == 0 {
			t.Errorf("fixture: no ◆ %s", w)
		}
	}
	if line < 8 {
		t.Errorf("fixture: %d entries with no card clicked", line)
	}
	if words["prompt"] != 3 {
		t.Errorf("fixture: %d kinds of ◆ prompt, want seen, declared and retro", words["prompt"])
	}
}

// The window opens at the question clicked, whole on screen, no option
// chosen: not at the oldest, not at the one the person had chosen in the chat,
// and wherever its thread was left.
func TestBoardClickOnAnAskMarkOpensItsWindow(t *testing.T) {
	build := func(t *testing.T, s *snapshot, m *Model) {
		for i, name := range []string{"before", "clicked", "after"} {
			agent := []string{"coder", "docs", "qa"}[i] // each has a thread of its own
			s.agents[agent] = &agentState{state: "idle", stateAt: shellNow, lastSeen: shellNow, registered: true}
			s.asks = append(s.asks, bus.Ask{ID: "170000000050" + strconv.Itoa(i) + "-0", From: agent, Title: name, Task: "t-" + name, State: "open",
				CreatedAt: shellNow.Add(time.Duration(i-30) * time.Minute).UnixMilli(),
				Questions: []bus.AskQuestionState{{AskQuestion: bus.AskQuestion{ID: "q1", Question: name + "?", Options: []bus.AskOption{{Label: name + "-left"}, {Label: name + "-right"}}}}}})
			at := shellNow.Add(-time.Hour)
			s.board["t-"+name] = bus.BoardEntry{Owner: agent, State: "accepted", Updated: at.Unix(), Request: &bus.RequestInfo{ID: msID(at), From: "master", Target: agent, CreatedAt: at.UnixMilli(), AcceptedAt: at.UnixMilli()}}
			s.requests = boardRequests(s.board)
		}
	}
	var evs []bus.Event
	for i := range 60 { // half of them after the question
		evs = append(evs, bus.Event{Kind: "cmd", ID: msID(shellNow.Add(time.Duration(i-60) * time.Minute)), Type: bus.CmdReply, From: "master", Target: "charlie", Message: "line " + strconv.Itoa(i)})
	}
	key := "task:t-clicked"
	m := keys(t, closeChat(t, step(t, inboxShell(t, inboxCase{build: build}), tailMsg{events: evs})), '1')
	where := map[string]bool{}
	for back := 0; back < 150; back += 5 { // the thread as left: its question above the view, in it, under it
		for _, left := range [][]any{nil, {kCtrlT}} { // the focus as left: on another, on it
			n := keys(t, openChat(t, m, "master"), left...)
			c := n.ui.compose
			n.chatScrollBy(c, len(c.chat.rows))
			n.chatScrollBy(c, -back)
			if len(left) > 0 {
				where[strconv.FormatBool(strings.Contains(threadRows(n), "clicked?"))] = true
			}
			if n = keys(t, closeChat(t, n), '1'); n.ui.compose != nil {
				t.Fatal("fixture: the chat is still open")
			}
			first, _, y, _ := markCells(t, n, key)
			if n, _ = clickCmd(t, n, first, y); n.ui.compose != nil || !n.inWindow() || n.rd.top().ask.opt != noOption {
				t.Fatal("not the question's window with nothing chosen")
			}
			pane := n.grid().plain()
			for _, want := range []string{"clicked?", "clicked-left", "clicked-right"} {
				if !strings.Contains(pane, want) {
					t.Fatalf("left %d rows up by %v: %q is not on screen:\n%s", back, left, want, pane)
				}
			}
			if strings.Contains(pane, "before-left") || strings.Contains(pane, "after-left") {
				t.Fatalf("another question is open:\n%s", pane)
			}
			n.closeReader() // the models share their reader
		}
	}
	if !where["true"] || !where["false"] {
		t.Errorf("fixture: the question was never in the view, or never out of it: %v", where)
	}
}

// Master's reply on a card's exchange is a ◆ answer: its click opens the chat
// at the reply, the card's chip on, as c does.
func TestBoardClickOnAReplyMark(t *testing.T) {
	m := k3bShell(t, false)
	asked, reply := idAt(shellNow, -10*time.Minute), idAt(shellNow, -9*time.Minute)
	evs := []bus.Event{
		{ID: asked, Kind: "cmd", Type: bus.CmdDirective, From: m.person(), Target: m.masterName(), Message: "is this one stuck?", Context: chipCard},
		{ID: reply, Kind: "cmd", Type: bus.CmdReply, From: m.masterName(), Target: m.person(), Ref: asked, Message: "no, it waits on review"},
	}
	for i := range 40 { // the reply is far above the last message
		evs = append(evs, bus.Event{Kind: "cmd", ID: idAt(shellNow, time.Duration(i-400)*time.Second), Type: bus.CmdDirective, From: m.person(), Target: m.masterName(), Message: "line " + strconv.Itoa(i)})
	}
	m = step(t, m, tailMsg{events: evs})
	first, _, y, mark := markCells(t, m, chipCard)
	if !strings.HasPrefix(mark, GlyphGate+" answer") {
		t.Fatalf("fixture: the mark %q", mark)
	}
	m, cmd := clickCmd(t, m, first, y)
	again := m
	if again.refresh(); screen(again) != screen(m) {
		t.Errorf("the screen is stale after the click:\n%s\nwant:\n%s", screen(m), screen(again))
	}
	m = chatRun(t, m, cmd)
	c := m.ui.compose
	if c == nil || c.chat == nil || c.chat.agent != "master" || c.chip == nil {
		t.Fatalf("not the chat on master with the card's chip: %+v", c)
	}
	if pane := strings.Join(paneText(m), "\n"); !strings.Contains(pane, "  no, it waits on review") {
		t.Fatalf("the reply is not on screen:\n%s", pane)
	}
}

// The thread that lists every question is the pilot's, whatever its name: a
// click on a mark ends on a chat that shows what was clicked, once the thread
// is read, whether or not who asked has a status, and however old it is. A
// report its author's own thread holds opens there: the reply goes to them.
func TestBoardClickOnAMarkUnderAnyPilot(t *testing.T) {
	on := func() *agentState {
		return &agentState{state: "idle", stateAt: shellNow, lastSeen: shellNow, registered: true}
	}
	report := func(from string, at time.Time) []bus.Event {
		return []bus.Event{{Kind: "report", ID: msID(at), Agent: from, RKind: "note", Message: "Which order for the notes?", Needs: bus.NeedsAnswer, To: "charlie"}}
	}
	recent, old := shellNow.Add(-40*time.Second), shellNow.AddDate(0, 0, -400)
	ask := inboxCases()[0]
	for _, pilot := range []string{"master", "lead"} {
		other := map[string]string{"master": "lead", "lead": "master"}[pilot]
		for _, c := range []struct {
			name, asker string
			status      bool
			evs         []bus.Event
			chat, text  string
		}{
			{"an ask", "coder", true, nil, pilot, "Ship it?"},
			{"an ask, no status", "coder", false, nil, pilot, "Ship it?"},
			{"a report", "docs", true, report("docs", recent), "docs", "Which order for the notes?"},
			{"a report, no status", "docs", false, report("docs", recent), pilot, "Which order for the notes?"},
			{"an old report", "docs", true, report("docs", old), pilot, "Which order for the notes?"},
			{"an old report, no status", "docs", false, report("docs", old), pilot, "Which order for the notes?"},
			{"the pilot's report", pilot, true, report(pilot, recent), pilot, "Which order for the notes?"},
			{"a report from " + other + ", not the pilot", other, true, report(other, recent), other, "Which order for the notes?"},
		} {
			name := pilot + ": " + c.name
			m := keys(t, closeChat(t, inboxShell(t, inboxCase{evs: c.evs, build: func(t *testing.T, s *snapshot, m *Model) {
				s.pilot = pilot
				s.agents[pilot] = on()
				if c.evs == nil {
					ask.build(t, s, m)
				}
				if delete(s.agents, c.asker); c.status {
					s.agents[c.asker] = on()
				}
			}})), '1')
			if len(m.board.You) != 1 || (m.snap.agents[c.asker] != nil) != c.status {
				t.Fatalf("%s: fixture: %d cards for the person, %s's status %v", name, len(m.board.You), c.asker, m.snap.agents[c.asker])
			}
			m = clickEntry(t, m, m.board.You[0].Row.Key) // it names no task: no card
			w := m.ui.compose
			if w == nil || w.chat == nil || w.chat.agent != c.chat || !w.chat.loaded {
				t.Errorf("%s: not %s's chat, read: %+v", name, c.chat, w)
				continue
			}
			pane := strings.Join(paneText(m), "\n")
			if !strings.Contains(pane, c.text) {
				t.Errorf("%s: %q is not on screen:\n%s", name, c.text, pane)
			}
			if inbox := strings.Contains(pane, GlyphGate+" 1 pending"); inbox != (c.chat == pilot) { // one thread lists the cards, the pilot's
				t.Errorf("%s: %s's thread lists the open cards: %v\n%s", name, c.chat, inbox, pane)
			}
		}
	}
}

// T opens the pilot's thread on its oldest open card, whatever its name, and
// Ctrl+R there takes that card; a click on the mark of the pilot's own report
// makes it the one Ctrl+R takes, older cards or not.
func TestInboxUnderAnyPilot(t *testing.T) {
	for _, pilot := range []string{"master", "lead"} {
		id := msID(shellNow.Add(-40 * time.Second))
		m := keys(t, closeChat(t, inboxShell(t, inboxCase{evs: []bus.Event{{Kind: "report", ID: id, Agent: pilot, RKind: "note", Message: "Which order?", Needs: bus.NeedsAnswer, To: "charlie"}}, build: func(t *testing.T, s *snapshot, m *Model) {
			s.pilot = pilot
			for i, q := range []string{"Oldest?", "Newer?"} {
				s.asks = append(s.asks, bus.Ask{ID: "170000000050" + strconv.Itoa(i) + "-0", From: "coder", Title: q, State: "open", CreatedAt: shellNow.Add(time.Duration(i-9) * time.Minute).UnixMilli(),
					Questions: []bus.AskQuestionState{{AskQuestion: bus.AskQuestion{ID: "q1", Question: q, Options: []bus.AskOption{{Label: q + "-yes"}, {Label: "no"}}}}}})
			}
		}})), '1')
		i := slices.IndexFunc(m.board.You, func(c boardCard) bool { return c.Attn[0].Key == "report:"+id })
		if i < 0 || len(m.board.You) < 2 {
			t.Fatalf("%s: fixture: %d cards for the person, the report's at %d", pilot, len(m.board.You), i)
		}
		if n := clickEntry(t, m, m.board.You[i].Row.Key); n.ui.compose == nil || n.ui.compose.chat == nil || inboxFocus(n.ui.compose.chat, n.inboxOpen()) != "report:report:"+id {
			t.Errorf("%s: the click is not on the report: %+v", pilot, n.ui.compose)
		}
		m = keys(t, m, 'T')
		pane := strings.Join(paneText(m), "\n")
		if c := m.ui.compose; c == nil || c.chat == nil || c.chat.agent != pilot || !strings.Contains(pane, "Oldest?-yes") || strings.Contains(pane, "Newer?-yes") {
			t.Fatalf("%s: T is not on the oldest question:\n%s", pilot, pane)
		}
		if m = keys(t, m, kCtrlR); m.ui.compose.chat.decide != "1700000000500-0\x00q1" {
			t.Errorf("%s: Ctrl+R holds %q, want the oldest question", pilot, m.ui.compose.chat.decide)
		}
	}
}

// A mark drawn cut, or with "+N" or ⚠ beside it: its cells are the ones drawn.
func TestBoardMarkCells(t *testing.T) {
	c := boardCard{Owner: "coder", Attn: []attnItem{{Kind: "ask"}, {Kind: "merge"}}, Marks: []boardMark{{Word: "stale"}}}
	var p cardProgress
	for w := 4; w < 60; w++ {
		for name, f := range map[string]func() (Line, markSpan){
			"words": func() (Line, markSpan) { return cardBody(c, w) },
			"bar":   func() (Line, markSpan) { return stepsCardLine(c, p, w) },
		} {
			l, at := f()
			cells := []rune(strings.TrimSuffix(linesPlain([]Line{l}), "\n"))
			if len(cells) != w {
				t.Fatalf("%s at %d: %d cells", name, w, len(cells))
			}
			i := slices.Index(cells, []rune(GlyphGate)[0])
			if i < 0 {
				if at.w != 0 {
					t.Errorf("%s at %d: a mark at %+v, none drawn: %q", name, w, at, string(cells))
				}
				continue
			}
			whole := []rune(GlyphGate + " ask +1")
			n := min(len(whole), w-i)
			if at.x != i || at.w != n {
				t.Errorf("%s at %d: the mark at %+v, drawn at %d in %d cells: %q", name, w, at, i, n, string(cells))
			}
		}
	}
	if _, at := cardBody(boardCard{Owner: "coder"}, 40); at.w != 0 {
		t.Errorf("no item, a mark at %+v", at)
	}
}
