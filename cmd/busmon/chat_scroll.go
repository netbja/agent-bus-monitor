package main

// The chat thread's scroll (chat-ui-v2-plan §2).

// chatScroll moves the thread a page up (dir -1) or down.
func (m *Model) chatScroll(c *composeState, dir int) {
	ch := c.chat
	if ch == nil {
		return
	}
	_, tr, _, _ := m.chatZones(c)
	page := max(1, tr.H-1)
	ch.back = max(0, min(ch.back-dir*page, max(0, len(ch.rows)-tr.H)))
	if ch.back == 0 {
		ch.bottom()
	}
}

// bottom is the person's own move to the newest message (End, PgDn, a sent
// message): back 0, nothing new below, and no anchor kept, which a relayout
// clipping back to 0 keeps (chatLayout).
func (ch *chatView) bottom() {
	ch.back, ch.fresh = 0, 0
	ch.anchor, ch.anchorOff = "", 0
}

// chatLatest is End in the chat (T§10, decided A): the thread back to its
// newest message. The key still moves the cursor to the line's end; Shift+End,
// a selection, leaves the thread where it is. End takes the full path (a
// line edit, not a field edit), whose chatLayout clears "↓ N new" at the
// bottom.
func (m *Model) chatLatest(c *composeState, k Key) {
	if c.chat == nil || k.Code != keyEnd || k.Shift {
		return
	}
	c.chat.bottom()
}
