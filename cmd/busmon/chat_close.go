package main

import (
	"time"

	tea "charm.land/bubbletea/v2"
)

// Closing the chat (busmon-chat-ease §3): the ✕ at the end of its header, Esc
// Esc, c and the chevron of busmon's header all go through closeChat.

// closeChat closes the chat, with the keyboard or without it: its draft is
// saved, the keyboard goes to the page, and beside the page "closed" is
// remembered. With a question's window open it changes nothing and says so.
func (m *Model) closeChat() {
	if m.questionWindow() {
		m.ui.flash, m.ui.flashErr = "a question is open: answer it or close it (esc) first, then close the chat", false
		return
	}
	if c := m.ui.compose; c != nil && c.kind == composeMessage {
		m.closeCompose() // over the page that is all; beside it, the keyboard goes to the page
	}
	if m.ui.beside != nil {
		m.dropBeside()
		m.setChatOpen(false)
	}
}

// escPairFor is how long after an Esc a second one still makes a pair with it.
const escPairFor = 500 * time.Millisecond

// escClock is when an Esc reaches busmon; tests step it.
var escClock = time.Now

// escMark is the last Esc when it counts as the first of a pair: it gave the
// keyboard back a step, or closed the chat over the page. Any other key, a
// click or a paste clears it.
type escMark struct {
	at     time.Time
	closed bool // it closed the chat: the second has nothing left to do
}

// chatEsc is k while it is an Esc of the chat's, prior the Esc before it; done
// false: k is not one, the mode's own table has it. An Esc acts at once, as it
// always did; the second of a pair closes the chat, and the page does not get
// it. The terminal library joins two Esc within 50 ms into one Alt+Esc
// (ultraviolet's input parser): from the chat that is a pair.
func (m *Model) chatEsc(k Key, prior escMark) (cmd tea.Cmd, done bool) {
	if k.Code != keyEscape {
		return nil, false
	}
	now := escClock()
	if !prior.at.IsZero() && now.Sub(prior.at) <= escPairFor {
		if prior.closed {
			return nil, true
		}
		if m.chatState() != nil {
			m.closeChat()
			return nil, true
		}
	}
	c := m.ui.compose
	if c == nil || c.kind != composeMessage {
		return nil, false
	}
	joined := k.Alt
	k.Alt = false
	from, ch, open := c.focus, c.chat, c.chat != nil && !c.chat.cardShut
	cmd = m.modeKey(k)
	if m.ui.compose != c || (from == chatHistory || from == chatDecision) && c.focus != from || open && ch.cardShut { // not one that closed a list or cleared a selection
		m.ui.esc = escMark{at: now, closed: m.chatState() == nil}
	}
	if joined {
		mark := m.ui.esc
		m.ui.esc = escMark{}
		next, ok := m.chatEsc(k, mark)
		if !ok {
			next = m.modeKey(k)
		}
		cmd = tea.Batch(cmd, next)
	}
	return cmd, true
}

// chatCloseX is the ✕'s cell at the end of the chat's header row in pane f.
func chatCloseX(f Rect) int { return f.X + f.W - 3 }

// chatCloseHit: (x, y) is the chat's ✕ or a cell beside it, on a screen that
// draws it (drawChat).
func (m *Model) chatCloseHit(x, y int) bool {
	f := m.chatPane()
	if m.layout.Tier == TierTooSmall || f.W < 12 || f.H < 5 || y != f.Y+1 {
		return false
	}
	return x >= chatCloseX(f)-1 && x <= chatCloseX(f)+1
}

// chatChevron is the header's sign for the chat: which way it will move.
func (m *Model) chatChevron() string {
	if m.chatState() != nil {
		return GlyphChoiceR
	}
	return GlyphChoiceL
}

// chatEscWord is what one Esc does in the chat's input: it closes the chat over
// the page, and beside it gives the page the keyboard.
func (m Model) chatEscWord() string {
	if m.chatWide() {
		return "page"
	}
	return escClose
}

// closeHintOn: Esc Esc is worth a hint, one Esc not closing the chat.
func (m Model) closeHintOn(c *composeState) bool {
	return c.kind == composeMessage && (c.focus != chatCompose || m.chatWide())
}
