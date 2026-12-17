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
		ch.fresh = 0
	}
}

// chatLatest is End in the chat (T§10, decided A): the thread back to its
// newest message, "↓ N new" cleared. The key still moves the cursor to the
// line's end; Shift+End, a selection, leaves the thread where it is.
func (m *Model) chatLatest(c *composeState, k Key) {
	if c.chat == nil || k.Code != keyEnd || k.Shift {
		return
	}
	c.chat.back, c.chat.fresh = 0, 0
}
