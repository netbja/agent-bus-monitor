package main

import tea "charm.land/bubbletea/v2"

// Triage (busmon-kanban §2): the Triage view and its walk are gone. T and
// /triage jump to the Board's first card with an item, in drawing order.
// The For you column is gone (board-redesign §3.1): a card with an item
// stays in its stage's column, and one with no stage is in In progress
// itself, never in a fold, until step 4 (master's option B; step 4 points T
// at the chat).

// forYouJump is T: the Board focused, its first card with an item the
// cursor's (a group unfolded to show it). On a page T is no key, and
// /triage closes the reader before it runs (palette), as every command does.
func (m *Model) forYouJump() tea.Cmd {
	m.focusPanel(PanelNow)
	you := map[string]bool{}
	for _, c := range m.boardShown(parseBoardFilter(m.ui.now.filter)).You {
		you[c.Row.Key] = true
	}
	if !m.selectNowRow(func(r nowRow) bool { return you[r.Key] }) { // the drawing order, In progress's folds included
		if len(m.inboxOpen()) > 0 { // items with no Board card: master's chat holds them, its oldest focused (board-redesign §4.1)
			m.openMasterChat()
			return nil
		}
		m.ui.flash, m.ui.flashErr = "nothing waits for you", false
	}
	return nil
}
