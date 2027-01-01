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

// chatScrollBy moves the thread n lines (the wheel, chat-v3-plan §5): n < 0
// up, follow off and arrivals counted in "↓ N new"; back at the bottom,
// follow on again.
func (m *Model) chatScrollBy(c *composeState, n int) {
	ch := c.chat
	if ch == nil {
		return
	}
	_, tr, _, _ := m.chatZones(c)
	ch.back = max(0, min(ch.back-n, max(0, len(ch.rows)-tr.H)))
	if ch.back == 0 {
		ch.bottom()
	}
}

// chatNewAt is the cell of "↓ N new" on the rule above the input, a button to the
// newest message; false when it is not drawn.
func (m *Model) chatNewAt() (x, y int, ok bool) {
	c := m.chatState()
	if c == nil || c.kind != composeMessage || c.chat == nil || c.chat.fresh == 0 {
		return 0, 0, false
	}
	f, tr, ruleY, _ := m.chatZones(c)
	if ruleY < 0 {
		return 0, 0, false
	}
	if m.chatCardH(c) > 0 { // at the end of the agent's status
		return f.X + 3 + max(0, f.W-4-m.chatRuleLine(c.chat).Width()), tr.Y + tr.H, true
	}
	return f.X + 3, ruleY, true // inside the " ↓ N new " segment, the rule's first
}

// chatNewHit: (x, y) is on "↓ N new".
func (m *Model) chatNewHit(x, y int) bool {
	c := m.chatState()
	nx, ny, ok := m.chatNewAt()
	if !ok || y != ny {
		return false
	}
	w := m.chatRuleLine(c.chat)[0].Text
	return x >= nx-1 && x < nx-1+Width(w)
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
