package main

import tea "charm.land/bubbletea/v2"

// Triage (busmon-kanban §2): the Triage view and its walk are gone. T and
// /triage jump to the Board's first For you card. The For you column keeps
// the walk's order (sortNow: For you's rank, then age), and its cursor moves
// on by itself: a card answered or merged leaves the column, and the list
// selects the card that took its place (listState.SetItems), never the top.

// forYouJump is T: the Board focused, the For you column selected, its first
// card the cursor's (a group unfolded to show it). On a page T is no key, and
// /triage closes the reader before it runs (palette), as every command does.
func (m *Model) forYouJump() tea.Cmd {
	m.focusPanel(PanelNow)
	items := m.boardShown(parseBoardFilter(m.ui.now.filter)).Cols[boardForYou]
	if len(items) == 0 {
		m.boardSelect(boardForYou, "")
		m.ui.flash, m.ui.flashErr = "nothing waits for you", false
		return nil
	}
	m.selectCardKey(items[0].Cards[0].Row.Key)
	return nil
}
