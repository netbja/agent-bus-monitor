package main

import tea "charm.land/bubbletea/v2"

// Triage (busmon-kanban §2): the Triage view and its walk are gone. T and
// /triage jump to the Board's first card with an item, in the walk's order
// (sortNow: the items' rank, then age). The For you column is gone
// (board-redesign §3.1): a card with an item stays in its stage's column,
// and one with no stage is not on the Board (step 4 points T at the chat).

// forYouJump is T: the Board focused, its first card with an item the
// cursor's (a group unfolded to show it). On a page T is no key, and
// /triage closes the reader before it runs (palette), as every command does.
func (m *Model) forYouJump() tea.Cmd {
	m.focusPanel(PanelNow)
	b := m.boardShown(parseBoardFilter(m.ui.now.filter))
	for _, c := range b.You {
		if c.onBoard() {
			m.selectCardKey(c.Row.Key)
			return nil
		}
	}
	m.ui.flash, m.ui.flashErr = "nothing waits for you", false
	if len(b.You) > 0 { // items with no card: the chat's (board-redesign §4)
		m.ui.flash = "nothing on the Board waits for you"
	}
	return nil
}
