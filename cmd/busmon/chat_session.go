package main

import "strings"

// The chat session (chat-v3-plan §2.1, step C1): the chat outlives what it
// opens. A page, the promotion's dialog or the ask panel opened from the
// chat suspends it whole (chatSuspend); once they are closed the same window
// comes back (chatResume); the person going elsewhere drops it, its draft
// saved first (chatDropAway). Drafts are kept one per recipient, with their
// cursor, and each agent's thread view is kept while busmon runs.

// chatAway is the chat window suspended by what it opened: the whole state
// (both fields, their cursor and undo, mode, chip, the thread with its
// scroll, unfold, forms and focus), and the reader's depth when it left.
type chatAway struct {
	state *composeState
	depth int     // len(m.rd.pages) when it was suspended: a page above it is the one it opened
	modal awayVia // what it opened
}

// awayVia is what the suspended chat opened (chat-v3-plan §2.1).
type awayVia int

const (
	awayPage    awayVia = iota // a card's page
	awayPromote                // the promotion's dialog
	awayAsk                    // the ask's page or panel: an answer window it starts keeps the chat suspended
)

// chatSuspend keeps the open chat while what it opens is over the screen:
// called in place of saveMessageCompose and dropping the window, before
// the page or dialog opens.
func (m *Model) chatSuspend(via awayVia) {
	c := m.ui.compose
	if c == nil || c.kind != composeMessage {
		return
	}
	if m.chatWide() { // beside what it opens: it stays, without the keyboard (chat_beside.go)
		m.chatBlur()
		return
	}
	m.chatDropAway() // one suspended chat at most: an older one's draft is saved
	m.ui.chatAway = &chatAway{state: c, depth: len(m.rd.pages), modal: via}
	m.ui.compose = nil
	if c.chat != nil {
		c.chat.panelKey = "" // out of sight: its question's clicks are armed anew
	}
}

// chatResume brings the suspended chat back, the same window, once nothing
// it opened is over the screen: no window open, the reader at or below its
// depth, no dialog (overScreen). Called once at the end of every update
// (afterUpdate).
func (m *Model) chatResume() {
	a := m.ui.chatAway
	if a == nil || m.ui.compose != nil || len(m.rd.pages) > a.depth || m.overScreen() {
		return
	}
	m.ui.chatAway = nil
	m.ui.compose = a.state
	if m.ui.line != lineNone {
		m.leaveLine(true)
	}
	m.layoutCompose()
}

// chatDropAway: the person went elsewhere (another tab, another window, a
// project switch, quit). The suspended chat's draft is saved, so it is
// never lost, then the chat is forgotten; its thread stays in m.ui.chats.
func (m *Model) chatDropAway() {
	a := m.ui.chatAway
	if a == nil {
		return
	}
	m.ui.chatAway = nil
	m.chatLeaveStates(a.state) // it opens again in Compose (chat-v3-plan §2.2)
	m.saveDraftOf(a.state)
}

// draftSlot is a draft's key: its recipient's name, "all", or "" for a
// broadcast.
func draftSlot(to string) string { return strings.TrimPrefix(strings.TrimSpace(to), "@") }

// draftOf is the draft kept for key (empty when none): what the chat beside the
// page holds for that recipient, else the slot's. Its input left empty is no
// draft, a recipient alone neither: that chat is open whether or not the person
// chose it.
func (m *Model) draftOf(key string) composeDraft {
	if c := m.ui.beside; c != nil && c.recipient() == key {
		if d := c.draft(); !d.empty() {
			return d
		} else if c.slot == key {
			return composeDraft{}
		}
	}
	return m.ui.drafts[key]
}

// draft is what c's window holds, with its cursor.
func (c *composeState) draft() composeDraft {
	return composeDraft{to: c.to.value(), body: c.area.value(), chip: c.chip, tail: len(c.area.text) - c.area.cur}
}

// putDraft keeps d in its recipient's slot; an empty draft frees the slot,
// a recipient alone stays (the person's, reviewer-codex: no quote put in).
func (m *Model) putDraft(d composeDraft) {
	key := draftSlot(d.to)
	if d.empty() && key == "" {
		delete(m.ui.drafts, key)
		return
	}
	if m.ui.drafts == nil {
		m.ui.drafts = map[string]composeDraft{}
	}
	m.ui.drafts[key] = d
}

// spendDraft frees key's slot (its draft sent or answered) and opens the
// next draft held for that recipient.
func (m *Model) spendDraft(key string) {
	delete(m.ui.drafts, key)
	m.nextHeldDraft(key)
}

// anyDraft: a draft is kept in some slot, held, or in a suspended chat.
func (m *Model) anyDraft() bool {
	for _, d := range m.ui.drafts {
		if !d.empty() {
			return true
		}
	}
	if a := m.ui.chatAway; a != nil && (strings.TrimSpace(a.state.area.value()) != "" || a.state.chip != nil) {
		return true
	}
	if c := m.ui.beside; c != nil && (strings.TrimSpace(c.area.value()) != "" || c.chip != nil) {
		return true
	}
	return len(m.ui.heldDrafts) > 0
}

// heldSlot is the slot of a window whose draft went to the held queue: it
// owns no slot.
const heldSlot = "\x00held"

// saveDraftOf writes c's message draft to the slot it owns (c.slot, claimed
// when it opened), with its cursor. A draft moved to another recipient frees
// the slot it came from; onto a slot that holds another draft it is held,
// never written over it (§2.1: a draft is never overwritten).
func (m *Model) saveDraftOf(c *composeState) {
	if c == nil || c.kind != composeMessage {
		return
	}
	d := c.draft()
	key := draftSlot(d.to)
	if c.slot != key {
		if c.slot != heldSlot {
			m.spendDraft(c.slot)
		}
		c.slot = key
		if _, taken := m.ui.drafts[key]; taken && !d.empty() {
			m.ui.heldDrafts = append(m.ui.heldDrafts, d)
			m.ui.lastDraft, c.slot = key, heldSlot
			return
		}
	}
	if d.empty() {
		m.spendDraft(key)
		if _, held := m.ui.drafts[key]; held {
			m.ui.lastDraft = key
			return // the next held draft took the slot
		}
	}
	m.putDraft(d)
	m.ui.lastDraft = key // the window closed last: an opener with no recipient opens it again
}

// dropOwnSlot frees the slot c owns, its draft spent while the window stays
// open (a chat's send, its text answered in the ask panel): no held draft is
// brought in, which the window's own save would then write over.
func (m *Model) dropOwnSlot(c *composeState) {
	if c.slot != heldSlot {
		delete(m.ui.drafts, c.slot)
	}
}

// chatViewOf is the kept thread with agent, nil when none was open yet.
func (m *Model) chatViewOf(agent string) *chatView { return m.ui.chats[agent] }

// keepChatView keeps ch as its agent's thread for the next open.
func (m *Model) keepChatView(ch *chatView) {
	if ch == nil {
		return
	}
	if m.ui.chats == nil {
		m.ui.chats = map[string]*chatView{}
	}
	m.ui.chats[ch.agent] = ch
}
