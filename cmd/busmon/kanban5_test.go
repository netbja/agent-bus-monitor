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

// forYouKeys is the For you column's cards, in order, a group's members
// included.
func forYouKeys(m Model) []string {
	var out []string
	for _, it := range m.boardShown(parseBoardFilter(m.ui.now.filter)).Cols[boardForYou] {
		for _, c := range it.Cards {
			out = append(out, c.Row.Key)
		}
	}
	return out
}

func TestTriageJumpsToTheFirstForYouCard(t *testing.T) {
	for name, run := range map[string]func(Model) Model{
		"T":       func(m Model) Model { return keys(t, m, 'T') },
		"/triage": func(m Model) Model { return palette(t, m, "/triage", kEnter) },
	} {
		m := rowsFixture(t, false, false)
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
		if m.ui.focus != PanelNow || m.ui.now.col != boardForYou || m.lists.now.Selected() != cards[0] {
			t.Fatalf("%s: focus %v column %v selected %q, want the Board, For you, %q", name, m.ui.focus, m.ui.now.col, m.lists.now.Selected(), cards[0])
		}
	}
}

// From a page (the reader open), /triage closes it and lands on the card.
func TestTriageJumpLeavesThePage(t *testing.T) {
	m := rowsFixture(t, false, false)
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
	m.ui.now.col = boardInProgress // the cursor elsewhere: T still selects the empty column
	m = keys(t, m, 'T')
	if m.rd.open() || m.ui.focus != PanelNow || m.ui.now.col != boardForYou || m.ui.flash != "nothing waits for you" {
		t.Fatalf("reader %v focus %v column %v flash %q", m.rd.open(), m.ui.focus, m.ui.now.col, m.ui.flash)
	}
}

// The cursor's auto-advance: the selected For you card answered (gone from
// the column), the cursor is on the card after it, never back at the top.
func TestForYouCursorMovesToTheNextCard(t *testing.T) {
	m := rowsFixture(t, false, false)
	m = keys(t, m, 'T', kDown)
	cards := forYouKeys(m)
	if m.lists.now.Selected() != cards[1] {
		t.Fatalf("fixture: selected %q, want %q", m.lists.now.Selected(), cards[1])
	}
	gone := cards[1]
	if !strings.HasPrefix(gone, "wait:") {
		t.Fatalf("fixture: the second card %q is no agent's wait", gone)
	}
	s := m.snap // the agent answered: it waits no more
	agent := strings.Split(gone, ":")[1]
	s.agents[agent].state, s.agents[agent].stateAt = "working", shellNow
	m = step(t, m, pollMsg{snap: s, at: shellNow})
	if slices.Contains(forYouKeys(m), gone) {
		t.Fatalf("fixture: %q still in For you %v", gone, forYouKeys(m))
	}
	if got := m.lists.now.Selected(); got != cards[2] {
		t.Fatalf("after %q left: selected %q, want the next card %q", gone, got, cards[2])
	}
}

// The Triage view and its walk are gone: no page, no place in a title.
func TestNoTriagePage(t *testing.T) {
	m := rowsFixture(t, false, false)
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
		m.ui.releases = -1 // the Plan's Releases column hidden: TestTabThroughReleases has it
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

// The Plan tab's Releases column, when shown, is part of the Plan's frame:
// Tab goes Plan › Releases › Activity (plan-tab-r3 item 5 keeps its focus).
func TestTabThroughReleases(t *testing.T) {
	m := keys(t, planShellWith(t, shortPlan(), 160, 40, releasesFixture), '2', kTab)
	if m.ui.focus != PanelReleases {
		t.Fatalf("tab from the Plan: %v, want Releases", m.ui.focus)
	}
	if m = keys(t, m, kTab); m.ui.focus != PanelActivity {
		t.Fatalf("tab from Releases: %v, want Activity", m.ui.focus)
	}
	if m = keys(t, m, kBacktab, kBacktab); m.ui.focus != PanelPlan {
		t.Fatalf("shift-tab twice from Activity: %v, want the Plan", m.ui.focus)
	}
}

// foureyes K2: For you's first item a group (two asks from one agent): T
// selects its first member with the group unfolded, never the folded group.
func TestTriageJumpUnfoldsAGroup(t *testing.T) {
	ask := func(id string) bus.Ask {
		return bus.Ask{ID: id, From: "coder", State: "open", CreatedAt: shellNow.Add(-time.Minute).UnixMilli(),
			Questions: []bus.AskQuestionState{{AskQuestion: bus.AskQuestion{ID: "q", Header: "go", Question: "Ship " + id + "?",
				Options: []bus.AskOption{{Label: "yes"}, {Label: "no"}}}}}}
	}
	m, _ := boardShell(t, 160, 45, func(s *snapshot) { s.asks = []bus.Ask{ask("a1"), ask("a2")} })
	items := m.boardShown(parseBoardFilter("")).Cols[boardForYou]
	if len(items) == 0 || !items[0].group() {
		t.Fatalf("fixture: For you's first item is no group: %+v", items)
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
	m := rowsFixture(t, false, false)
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
