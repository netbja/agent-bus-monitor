package main

import (
	"time"

	tea "charm.land/bubbletea/v2"
)

// Enter sends (board-plan-k K4; busmon-kanban §9 "Deferred keys", the
// person's Q4, option 2, input.enter_sends). In the message window's text
// field, Enter and Tab do nothing at once: each becomes a pending key and a
// 50 ms tick. Any input that arrives while a key is pending first turns it
// into text (a new line, four spaces) and starts a run: keys are arriving as
// a paste. The tick acts (Enter sends, Tab as before) only for a key set
// outside a run; one set inside a run is text too. A quiet tick, re-armed by
// each input while the run lasts, ends it. Keys reach Update in the order
// they were read, before any tick started after them (kanban §9 "Why the
// order holds"), so the order holds whatever View costs.

// deferDelay is the pending key's and the run's quiet time: a constant of
// the window, not a setting (kanban §9).
const deferDelay = 50 * time.Millisecond

// pendingKey is an Enter or a Tab not acted on yet.
type pendingKey struct {
	code  KeyCode // keyEnter or keyTab
	seq   int
	inRun bool // set inside a run: text whatever happens
}

// deferTickMsg is a pending key's tick; runTickMsg the run's quiet tick.
type deferTickMsg struct{ seq int }
type runTickMsg struct{ seq int }

// inputClock is when an input reaches the window; tests step it.
var inputClock = time.Now

// enterSends: the setting, as busmon applies it (main, the settings page).
var enterSends bool

// setEnterSends applies input.enter_sends to the window's hints and help.
func setEnterSends(on bool) {
	enterSends = on
	for i := range composeBindings {
		if composeBindings[i].Hint == "new line" { // chat-ui-v2-plan C4: the footer's new line
			composeBindings[i].Keys = "Enter"
			if on {
				composeBindings[i].Keys = "Alt+Enter"
			}
		}
		if composeBindings[i].Act == ActSend {
			composeBindings[i].Keys, composeBindings[i].Help = "Ctrl+S", ""
			if on {
				composeBindings[i].Keys, composeBindings[i].Help = "enter", "send (Ctrl+S too; keys that arrive as a paste never send; input.enter_sends)"
			}
		}
	}
	for i := range panelBindings {
		if panelBindings[i].Act == ActComposeOpen && panelBindings[i].Keys == "I" {
			panelBindings[i].Help = "write in the compose window (several lines, Ctrl+S sends)"
			if on {
				panelBindings[i].Help = "write in the compose window (enter sends; alt+enter or ctrl+j a new line)"
			}
		}
	}
}

// defers: the window's text field takes Enter and Tab as pending keys.
func (m *Model) defers(c *composeState) bool {
	return m.cfg.settings.EnterSends && c.kind == composeMessage && c.at == nil
}

// deferKey makes code the pending key and returns its tick.
func (m *Model) deferKey(c *composeState, code KeyCode) tea.Cmd {
	m.ui.deferSeq++
	seq := m.ui.deferSeq
	c.pend = &pendingKey{code: code, seq: seq, inRun: c.run}
	return tea.Tick(deferDelay, func(time.Time) tea.Msg { return deferTickMsg{seq} })
}

// pendText puts a pending key in the text: a new line for Enter, four
// spaces for Tab (as a bracketed paste's tab becomes, insertPaste).
func (m *Model) pendText(c *composeState, p *pendingKey) {
	s := "\n"
	if p.code == keyTab {
		s = "    "
	}
	c.area.edit("", func() { c.area.insert(s) })
	m.layoutCompose()
}

// composeInput is an input (a key, a paste) reaching the window: a pending
// key becomes text and starts a run, as does an input close on the one
// before; while a run lasts, its quiet tick is started again.
func (m *Model) composeInput() tea.Cmd {
	c := m.ui.compose
	if c == nil {
		return nil
	}
	if p := c.pend; p != nil {
		c.pend = nil
		m.pendText(c, p)
		c.run = true
	}
	// An input within deferDelay of the one before starts a run too: keys
	// that arrive together are a paste, so an Enter that ends one (a copied
	// line and its newline) is text (security r1).
	at := inputClock()
	if m.defers(c) && !m.ui.inputAt.IsZero() && at.Sub(m.ui.inputAt) < deferDelay {
		c.run = true
	}
	m.ui.inputAt = at
	if !c.run {
		return nil
	}
	m.ui.runSeq++
	seq := m.ui.runSeq
	return tea.Tick(deferDelay, func(time.Time) tea.Msg { return runTickMsg{seq} })
}

// deferTick acts on the pending key seq, when it is still pending: text when
// set in a run, else Enter sends and Tab does what it did.
func (m *Model) deferTick(seq int) tea.Cmd {
	c := m.ui.compose
	if c == nil || c.pend == nil || c.pend.seq != seq {
		return nil
	}
	p := c.pend
	c.pend = nil
	switch {
	case p.inRun:
		m.pendText(c, p)
		return nil
	case p.code == keyEnter:
		m.ui.flash, m.ui.flashErr = "", false
		return m.composeSend()
	}
	m.chatTab(c, 1) // a Tab alone: the chat's next state (C5)
	return nil
}

// runTick ends the run when no input came since seq: the person's next
// Enter sends. The first run of a session with no bracketed paste seen says
// once how to make Enter a new line.
func (m *Model) runTick(seq int) {
	c := m.ui.compose
	if c == nil || !c.run || seq != m.ui.runSeq {
		return
	}
	c.run = false
	if !m.ui.sawPaste && !m.ui.burstHinted {
		m.ui.burstHinted = true
		m.ui.flash, m.ui.flashErr = "keys arrived as a paste: if a paste here sends too early, set input.enter_sends to false (Enter a new line, Ctrl+S sends)", false
	}
}

// footHint is the window's note while a run lasts, "" otherwise.
func (c *composeState) footHint() string {
	if c.run {
		return "pasted as keys " + GlyphNone + " enter sends"
	}
	return ""
}
