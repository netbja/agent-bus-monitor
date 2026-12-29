package main

import tea "charm.land/bubbletea/v2"

// Triage (busmon-kanban §2): the Triage view and its walk are gone. T and
// /triage walk the For you line (redesign plan §4.1).

// forYouJump is T: the next entry of the For you line. On a page T is no key,
// and /triage closes the reader before it runs (palette), as every command
// does.
func (m *Model) forYouJump() tea.Cmd { return m.youNext() }
