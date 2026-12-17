package main

import (
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/netbja/agent-bus-monitor/bus"
)

// busmon-kanban §2 (kanban-5): the Triage view is gone. T and /triage jump to
// the first For you card; the For you column keeps the walk's order (For
// you's rank, then age), and the cursor moves on to the next card by itself
// when the one it is on leaves the column (an answer, a merge).

// forYouKeys are the Board's cards with an item, in drawing order (each
// column's cards, a group's members included, In progress's folds under its
// cards), board-redesign §3.1: in their stage's columns.
func forYouKeys(m Model) []string {
	b := m.boardShown(parseBoardFilter(m.ui.now.filter))
	var out []string
	for _, c := range boardColsOf(m.ui.now.done) {
		var cards []boardCard
		for _, it := range b.Cols[c] {
			cards = append(cards, it.Cards...)
		}
		if c == boardInProgress {
			cards = append(append(cards, b.Queued...), b.Other...)
		}
		for _, cd := range cards {
			if len(cd.Attn) > 0 {
				out = append(out, cd.Row.Key)
			}
		}
	}
	return out
}

func TestTriageJumpsToTheFirstForYouCard(t *testing.T) {
	for name, run := range map[string]func(Model) Model{
		"T":       func(m Model) Model { return keys(t, m, 'T') },
		"/triage": func(m Model) Model { return palette(t, m, "/triage", kEnter) },
	} {
		m := linkedTriage(t)
		cards := forYouKeys(m)
		if len(cards) < 2 {
			t.Fatalf("fixture: %d For you cards", len(cards))
		}
		m = keys(t, m, '3') // away from the Board, its cursor elsewhere
		m.ui.now.col = boardInProgress
		m = run(m)
		if m.rd.open() {
			t.Fatalf("%s: a page opened: %v", name, m.rd.top().kind)
		}
		if col, _ := m.boardColOfKey(cards[0]); m.ui.focus != PanelNow || m.ui.now.col != col || m.lists.now.Selected() != cards[0] {
			t.Fatalf("%s: focus %v column %v selected %q, want the Board, %v, %q", name, m.ui.focus, m.ui.now.col, m.lists.now.Selected(), col, cards[0])
		}
	}
}

// From a page (the reader open), /triage closes it and lands on the card.
func TestTriageJumpLeavesThePage(t *testing.T) {
	m := linkedTriage(t)
	m = keys(t, m, '?')
	if !m.rd.open() {
		t.Fatal("fixture: no page")
	}
	if m = palette(t, m, "/triage", kEnter); m.rd.open() || m.ui.focus != PanelNow || m.lists.now.Selected() != forYouKeys(m)[0] {
		t.Fatalf("reader %v selected %q", m.rd.open(), m.lists.now.Selected())
	}
}

func TestTriageJumpEmpty(t *testing.T) {
	m := rowsFixture(t, false, true)
	if n := len(forYouKeys(m)); n != 0 {
		t.Fatalf("fixture: %d For you cards", n)
	}
	m = keys(t, m, '3')
	m.boardSelect(boardReview, "") // the cursor elsewhere: T moves nothing
	m = keys(t, m, 'T')
	if m.rd.open() || m.ui.focus != PanelNow || m.ui.now.col != boardReview || m.ui.flash != "nothing waits for you" {
		t.Fatalf("reader %v focus %v column %v flash %q", m.rd.open(), m.ui.focus, m.ui.now.col, m.ui.flash)
	}
}

// The selected card answered (gone from the Board): the selection stays on
// its empty slot (board-redesign §3.2, Q6 "Stay on slot", which replaces the
// cursor's auto-advance); j then selects the card after it, never the top.
func TestForYouCursorMovesToTheNextCard(t *testing.T) {
	m := linkedTriage(t)
	m = keys(t, m, 'T', kDown)
	cards := forYouKeys(m)
	if m.lists.now.Selected() != cards[1] {
		t.Fatalf("fixture: selected %q, want %q", m.lists.now.Selected(), cards[1])
	}
	gone := cards[1]
	card, _ := m.boardCardOf(gone)
	if len(card.Attn) != 1 || card.Attn[0].Need != "wait" {
		t.Fatalf("fixture: the second card %q is no agent's wait alone: %+v", gone, card.Attn)
	}
	s := m.snap // the agent answered and its task closed: the card leaves the Board
	agent := card.Attn[0].Agent
	s.agents[agent].state, s.agents[agent].stateAt, s.agents[agent].obsPrompt = "working", shellNow, false
	task := strings.TrimPrefix(gone, "task:")
	s.requests = slices.DeleteFunc(slices.Clone(s.requests), func(r request) bool { return r.Task == task })
	m = step(t, m, pollMsg{snap: s, at: shellNow})
	if _, on := m.boardCardOf(gone); on || slices.Contains(forYouKeys(m), gone) {
		t.Fatalf("fixture: %q still on the Board %v", gone, forYouKeys(m))
	}
	if got := m.lists.now.Selected(); got != "" {
		t.Fatalf("after %q left: selected %q, want its empty slot", gone, got)
	}
	if m = keys(t, m, 'j'); m.lists.now.Selected() != cards[2] {
		t.Fatalf("j from the slot: selected %q, want the next card %q", m.lists.now.Selected(), cards[2])
	}
}

// The Triage view and its walk are gone: no page, no place in a title.
func TestNoTriagePage(t *testing.T) {
	m := linkedTriage(t)
	m = keys(t, m, 'T', kEnter)
	if got := m.grid().plain(); strings.Contains(got, "Triage: ") || strings.Contains(got, "triage 1/") {
		t.Fatalf("the triage view still shows:\n%s", got)
	}
}

// Tab cycles the frames Agents › Board › Plan › Activity › Agents at every
// width; shift-tab goes back; the digits stay direct jumps.
func TestTabCyclesTheFrames(t *testing.T) {
	pinLocal(t)
	for _, size := range [][2]int{{80, 30}, {120, 40}, {160, 45}} {
		m := fixtureShell(t, size[0], size[1])
		m.focusPanel(PanelAgents)
		var got []PanelID
		for range 5 {
			m = keys(t, m, kTab)
			got = append(got, m.ui.focus)
		}
		if want := []PanelID{PanelNow, PanelPlan, PanelActivity, PanelAgents, PanelNow}; !slices.Equal(got, want) {
			t.Errorf("%v: tab order %v, want %v", size, got, want)
		}
		got = nil
		for range 4 {
			m = keys(t, m, kBacktab)
			got = append(got, m.ui.focus)
		}
		if want := []PanelID{PanelAgents, PanelActivity, PanelPlan, PanelNow}; !slices.Equal(got, want) {
			t.Errorf("%v: shift-tab order %v, want %v", size, got, want)
		}
		for d, want := range map[rune]PanelID{'1': PanelNow, '2': PanelPlan, '3': PanelActivity} {
			if n := keys(t, m, d); n.ui.focus != want {
				t.Errorf("%v: %c focuses %v, want %v", size, d, n.ui.focus, want)
			}
		}
	}
}

// foureyes K2: For you's first item a group (two asks from one agent): T
// selects its first member with the group unfolded, never the folded group.
func TestTriageJumpUnfoldsAGroup(t *testing.T) {
	ask := func(id, task string) bus.Ask {
		return bus.Ask{ID: id, From: "qa", State: "open", Task: task, CreatedAt: shellNow.Add(-time.Minute).UnixMilli(),
			Questions: []bus.AskQuestionState{{AskQuestion: bus.AskQuestion{ID: "q", Header: "go", Question: "Ship " + id + "?",
				Options: []bus.AskOption{{Label: "yes"}, {Label: "no"}}}}}}
	}
	// two of qa's tasks blocked for one reason, an ask on each: one group card in Blocked
	m, _ := boardShell(t, 160, 45, func(s *snapshot) {
		for _, task := range []string{"quota-a", "quota-b"} {
			e := s.board["quota-fix"]
			r := *e.Request
			e.Request = &r
			s.board[task] = e
		}
		s.asks = []bus.Ask{ask("1793026800001-0", "quota-a"), ask("1793026800002-0", "quota-b")}
		fe := *s.agents["foureyes"] // the fixture's other items gone: the group holds the first
		fe.state = "working"
		s.agents["foureyes"] = &fe
		co := *s.agents["coder"]
		co.gates = nil
		s.agents["coder"] = &co
	})
	if keys := forYouKeys(m); len(keys) == 0 || !strings.HasPrefix(keys[0], "task:quota-") {
		t.Fatalf("fixture: the first card with an item %v, want the group's", keys)
	}
	b := m.boardShown(parseBoardFilter(""))
	var items []boardItem
	for _, col := range b.Cols {
		for _, it := range col {
			if it.group() && len(it.Cards[0].Attn) > 0 {
				items = append(items, it)
			}
		}
	}
	if len(items) == 0 {
		t.Fatalf("fixture: no group of cards with an item: %+v", b.You)
	}
	group, first := boardGroupKey(items[0]), items[0].Cards[0].Row.Key
	m = keys(t, m, '3', 'T')
	if got := m.lists.now.Selected(); got != first || !m.ui.now.open[group] {
		t.Fatalf("selected %q (group %s open %v), want its first member %q", got, group, m.ui.now.open[group], first)
	}
}

// foureyes K3: T reads the Board's filter: the first card it shows, not a
// card the filter hides.
func TestTriageJumpUnderAFilter(t *testing.T) {
	m := linkedTriage(t)
	all := forYouKeys(m)
	m.ui.now.setFilter("wait")
	shown := forYouKeys(m)
	if len(shown) < 2 || shown[0] == all[0] {
		t.Fatalf("fixture: the filter keeps %v of %v", shown, all)
	}
	m = keys(t, m, '1')
	m.selectCardKey(shown[1]) // the cursor off the first shown card: T must move it there
	m = keys(t, m, '3', 'T')
	if got := m.lists.now.Selected(); got != shown[0] {
		t.Fatalf("selected %q, want the first card the filter shows %q", got, shown[0])
	}
}

// linkedTriage is rowsFixture with its items on Board tasks: each waiting
// agent holds one, master's ask names one. An item with no task is master's
// chat's card, no Board card (board-redesign §3.1, step 3); T walks the
// Board's.
func linkedTriage(t *testing.T) Model {
	t.Helper()
	m := rowsFixture(t, false, false)
	s := m.snap
	s.requests = append(slices.Clone(s.requests), tracked("fx-width", "accepted", "foureyes", shellNow.Add(-time.Hour)),
		tracked("sc-scan", "accepted", "scout", shellNow.Add(-2*time.Hour)))
	s.asks = slices.Clone(s.asks)
	s.asks[0].Task = "busmon-charm-b"
	return step(t, m, pollMsg{snap: s, at: shellNow})
}
