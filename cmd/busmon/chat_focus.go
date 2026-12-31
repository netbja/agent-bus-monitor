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

// chatThreadWord is what of the messages has the keyboard, "" when they do not.
func (m Model) chatThreadWord(c *composeState) string {
	if m.ui.compose != c {
		return ""
	}
	switch c.focus {
	case chatHistory:
		return "MESSAGES"
	case chatReview:
		return "REPORT"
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
	if c.chat == nil && word == "" { // a broadcast: there is no thread
		drawLine(g, f.X+2, f.Y+2, f.W-4, Line{{Text: strings.Repeat(glyphHorizontal, max(0, f.W-4)), Role: RoleLine}}, false)
		return
	}
	drawLine(g, f.X+2, f.Y+2, f.W-4, paneTitle(word, "Messages", f.W-4), false)
	if word == "" {
		return
	}
	if r, ok := m.chatPanelRect(c); ok && c.focus == chatDecision {
		tr = r
	}
	for y := tr.Y; y < tr.Y+tr.H; y++ {
		drawLine(g, f.X+1, y, 1, Line{{Text: GlyphChatBarOn, Role: RoleOK}}, false)
	}
}
