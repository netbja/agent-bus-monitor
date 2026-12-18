package main

import (
	"slices"
	"strings"
	"testing"
	"time"
)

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

// The selected card answered (gone from the Board): the selection stays on
// its empty slot (board-redesign §3.2, Q6 "Stay on slot", which replaces the
// cursor's auto-advance); j then selects the card after it, never the top.
func TestForYouCursorMovesToTheNextCard(t *testing.T) {
	m := linkedTriage(t)
	cards := forYouKeys(m)
	m = keys(t, m, '1')
	m.selectCardKey(cards[1])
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
