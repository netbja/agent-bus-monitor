package main

import tea "charm.land/bubbletea/v2"

// Triage (busmon-kanban §2): the Triage view and its walk are gone. T and
// /triage open master's chat, the inbox (board-redesign §4.1, §6, step 4).

// forYouJump is T: the chat on master at its oldest open card. On a page T
// is no key, and /triage closes the reader before it runs (palette), as
// every command does.
func (m *Model) forYouJump() tea.Cmd {
	if len(m.inboxOpen()) == 0 {
		m.ui.flash, m.ui.flashErr = "nothing waits for you", false
		return nil
	}
	return m.openInbox()
}
