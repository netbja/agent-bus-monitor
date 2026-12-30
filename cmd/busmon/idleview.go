package main

import (
	tea "charm.land/bubbletea/v2"
)

// The idle view (spec docs/superpowers/specs/2026-11-08-busmon-idle-view-design.md,
// layout A chosen by the person): after display.idle_view_after without input,
// a calm screen replaces the dashboard; the first input only wakes it.

// isInput is the person: a key, a paste, a click, the wheel, a motion, or
// coming back to the window. A tick, a tail batch, a resize, a fade frame, a
// blur or a release is not. A motion counts only while the idle view is up
// (it wakes it; Update takes every other one to the header labels): a
// pointer resting over the window would otherwise hold off the idle view
// and Activity's follow resume forever (busmon-kanban §7.2).
func isInput(msg tea.Msg) bool {
	switch msg.(type) {
	case tea.KeyPressMsg, tea.PasteMsg, tea.MouseClickMsg, tea.MouseWheelMsg, tea.MouseMotionMsg, tea.FocusMsg:
		return true
	}
	return false
}

// enterIdle shows the idle view when it is on, its delay has passed since the
// last input, nothing modal is open, and the screen is not too small.
func (m *Model) enterIdle() {
	after := m.cfg.settings.IdleView
	if m.ui.idle || after <= 0 || m.ui.lastInput.IsZero() || m.now.Sub(m.ui.lastInput) < after ||
		m.width == 0 || m.layout.Tier == TierTooSmall || m.busyForModal() {
		return
	}
	m.ui.idle, m.ui.idleSince, m.ui.idleBlurred = true, m.now, false
}

// idleFocus handles the focus reports while the view is shown, and says
// whether it took msg. A terminal reports the current focus as soon as the
// reports are turned on (Ghostty, foureyes), so a focus is the person only
// after a blur: they left the window and came back.
func (m *Model) idleFocus(msg tea.Msg) bool {
	switch msg.(type) {
	case tea.BlurMsg:
		m.ui.idleBlurred = true
		return true
	case tea.FocusMsg:
		return !m.ui.idleBlurred // the initial report: nothing; after a blur, isInput wakes the view
	}
	return false
}

// resumeFollow is follow-resume: Activity scrolled away from its tail goes
// back to auto-scroll once display.follow_resume_after has passed since the
// last input, as G does (an expanded line closes with it). Nothing
// moves while it is 0, auto-scroll is off (no follow to return to), or a
// modal waits for the person.
func (m *Model) resumeFollow() {
	act := &m.lists.activity
	after := m.cfg.settings.FollowResume
	if after <= 0 || act.Live() || !act.Follows() || m.ui.lastInput.IsZero() || m.now.Sub(m.ui.lastInput) < after || m.busyForModal() {
		return
	}
	act.Resume() // its row no longer selected, keepExpansion closes an Activity expansion, as after G
	m.syncPause()
	m.refresh()
}

// leaveIdle returns to the dashboard as the person left it.
func (m *Model) leaveIdle() tea.Cmd {
	m.ui.idle, m.ui.lastInput = false, m.now
	return m.chatSeenAdvance() // the chat beside the page shows what came meanwhile
}
