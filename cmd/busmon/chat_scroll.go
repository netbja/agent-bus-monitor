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
