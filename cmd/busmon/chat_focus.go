package main

import "strings"

// Which of the chat's two panes, the messages or the input, has the keyboard
// (busmon-chat-ease §2). It is said on lines the chat already draws: the rule
// under its header and the top of the input's box are the panes' titles. The
// active one has a mark, capitals and a heavy bar at its left, which hold with
// no colour; the other is plain.

// chatInputOn: the keys typed now go in c's input.
func (m Model) chatInputOn(c *composeState) bool {
	return m.ui.compose == c && c.focus == chatCompose
}

// chatThreadWord names what is drawn over or under the messages and has the
// keyboard, "" for none: a selected message has its bar alone.
func (m Model) chatThreadWord(c *composeState) string {
	if m.ui.compose != c {
		return ""
	}
	switch c.focus {
	case chatDecision:
		return "QUESTION"
	case chatPick:
		return "AGENTS"
	}
	return ""
}

// paneTitle is a pane's title on a rule of w cells: word is what has the
// keyboard there, "" when nothing has it, idle the title it then has.
func paneTitle(word, idle string, w int) Line {
	l := Line{{Text: glyphHorizontal + " ", Role: RoleLine}, {Text: idle, Role: RoleMuted}}
	if word != "" {
		l = Line{{Text: GlyphCardFocus + " " + word, Role: RoleAccent, Bold: true}}
	}
	l = append(l, Seg{Text: " "})
	if l.Width() >= w {
		return FitLine(l, w)
	}
	return append(l, Seg{Text: strings.Repeat(glyphHorizontal, w-l.Width()), Role: RoleLine})
}

// drawThreadTitle draws the messages' title on the rule under the header of
// the chat in f, and the bar at the left of what has the keyboard there: the
// question's panel, else the thread's rows tr.
func (m *Model) drawThreadTitle(g *grid, c *composeState, f, tr Rect) {
	word := m.chatThreadWord(c)
	if word == "" {
		drawLine(g, f.X+2, f.Y+2, f.W-4, Line{{Text: strings.Repeat(glyphHorizontal, max(0, f.W-4)), Role: RoleLine}}, false)
		m.drawPickedBar(g, c, tr)
		return
	}
	drawLine(g, f.X+2, f.Y+2, f.W-4, paneTitle(word, "", f.W-4), false)
	if r, ok := m.chatPanelRect(c); ok && c.focus == chatDecision {
		tr = r
	}
	for y := tr.Y; y < tr.Y+tr.H; y++ {
		drawLine(g, f.X+1, y, 1, Line{{Text: GlyphChatBarOn, Role: RoleOK}}, false)
	}
}

// drawPickedBar draws the bar beside the selected message's rows.
func (m *Model) drawPickedBar(g *grid, c *composeState, tr Rect) {
	ch := c.chat
	if ch == nil || m.ui.compose != c || c.focus != chatHistory || ch.sel == "" {
		return
	}
	top := max(0, len(ch.keys)-ch.back-tr.H)
	for i := top; i < len(ch.keys) && i < top+tr.H; i++ {
		if ch.keys[i] == ch.sel && ch.kinds[i] != rowApart {
			drawLine(g, tr.X-1, tr.Y+i-top, 1, Line{{Text: GlyphChatBarOn, Role: RoleOK}}, false)
		}
	}
}
