package main

import (
	"fmt"
	"slices"
	"strings"
)

// The chat pane's frame: its rect and zones, the card chip's row, the
// layout of the thread's rows, and drawing it (chat-ui-v2-plan §2).

// chatRect is the pane: the right three fifths, from under the header to
// the bottom (§7); a narrow screen's whole width.
func chatRect(w, h, headerH int) Rect {
	if w < mediumMinWidth {
		return composeRect(w, h, headerH)
	}
	bw := w * 3 / 5
	return Rect{w - bw, headerH, bw, h - headerH}
}

// chatZones are the pane's parts: the thread's rows, the rule under it, the
// composer's box and its text (2 lines, growing to 8: chat-ui-v2-plan C4,
// T§8), the footer's one or two rows under it. Between the recipient row
// and the footer, a pane too short for a thread row, its rule and the box
// has the text alone (ruleY -1, no thread, no box). A card's chip takes the
// row above the box (§7), when the text keeps a row.
func (m *Model) chatZones(c *composeState) (f, thread Rect, ruleY int, input Rect) {
	f = chatRect(m.width, m.height, m.layout.Header.H)
	iw, tw := max(1, f.W-4), chatTextW(f)
	avail := max(1, f.H-3-m.chatFootN()) // from under the recipient row to above the footer
	inH := min(max(len(c.area.rowsAt(tw)), 2), 8)
	chip := 0
	if cardChipOn(c) && avail >= 2 {
		chip = 1
	}
	if avail < inH+4+chip { // the box's two borders, the rule, one thread row
		inH = min(inH, avail-chip)
		return f, Rect{f.X + 2, f.Y + 2, iw, 0}, -1, Rect{f.X + 6, f.Y + 2 + chip, tw, inH}
	}
	input = Rect{f.X + 6, f.Y + f.H - 2 - m.chatFootN() - inH, tw, inH}
	ruleY = input.Y - 2 - chip
	thread = Rect{f.X + 2, f.Y + 2, iw, max(0, ruleY-(f.Y+2))}
	return f, thread, ruleY, input
}

// chatTextW is the composer's text width in pane f: the pane's inner width
// less the box's borders, a space each side and the prompt "❯ ".
func chatTextW(f Rect) int { return max(1, f.W-10) }

// chatFootN is the chat footer's rows (chatFootRows): one, or as many as
// its hints need when they do not fit on one.
func (m Model) chatFootN() int {
	f := chatRect(m.width, m.height, m.layout.Header.H)
	rows, _ := m.chatFootRows(max(1, f.W-4))
	return len(rows)
}

// cardChipOn: the message carries a card's chip (§7).
func cardChipOn(c *composeState) bool { return c.chip != nil && c.chip.card != "" }

// chatChipRow is the card chip's row, above the input; ok false when there
// is none or no room for it (chatZones).
func (m *Model) chatChipRow(c *composeState) (Rect, bool) {
	f, _, ruleY, in := m.chatZones(c)
	y := in.Y - 1
	if ruleY >= 0 { // above the box
		y = in.Y - 2
	}
	if !cardChipOn(c) || y < f.Y+2 {
		return Rect{}, false
	}
	return Rect{f.X + 2, y, max(1, f.W-4), 1}, true
}

// chipLine is the card chip drawn in w cells, "⌗ <words>" filling the row
// and ✕ at its end: the words cut so the ✕ always shows; x is the ✕'s first
// cell.
func chipLine(ch *contextChip, w int) (l Line, x int) {
	lead := GlyphChipCard + " "
	tail := " " + GlyphRemove
	words := Fit(ch.card, max(1, w-Width(lead)-Width(tail)))
	l = Line{{Text: lead + words, Role: RoleAccent, Bold: true}, {Text: tail, Role: RoleMuted}}
	return l, Width(lead+words) + 1
}

// chipRemoveAt: (x, y) is the card chip's ✕.
func (m *Model) chipRemoveAt(c *composeState, x, y int) bool {
	r, ok := m.chatChipRow(c)
	if !ok || y != r.Y {
		return false
	}
	_, cx := chipLine(c.chip, r.W)
	return x >= r.X+cx && x < r.X+cx+Width(GlyphRemove)
}

// chatLayout builds the thread's rows when they changed or the width did,
// and keeps the scroll inside them. The update path only: View draws rows.
func (m *Model) chatLayout(c *composeState) {
	ch := c.chat
	if ch == nil {
		return
	}
	_, tr, _, _ := m.chatZones(c)
	if sig := askSigOf(m.chatAsks(ch.agent)); sig != ch.askSig { // a question asked or answered since the rows were drawn
		ch.askSig, ch.dirty = sig, true
	}
	if ch.dirty || ch.rowsW != tr.W {
		before, anchor, off := len(ch.rows), "", 0
		if ch.back > 0 && ch.back < len(ch.keys) { // scrolled up: the last row shown, as its message and its row in it
			i := len(ch.keys) - 1 - ch.back
			anchor = ch.keys[i]
			off = i - slices.Index(ch.keys, anchor)
		}
		ch.rows, ch.keys = m.chatRows(ch, tr.W)
		ch.rowsW, ch.dirty = tr.W, false
		if ch.back > 0 { // scrolled up: what is shown stays put, whatever came or went above or below it
			if first := slices.Index(ch.keys, anchor); anchor != "" && first >= 0 {
				n := 1
				for first+n < len(ch.keys) && ch.keys[first+n] == anchor {
					n++
				}
				ch.back = len(ch.keys) - 1 - (first + min(off, n-1))
			} else {
				ch.back += max(0, len(ch.rows)-before) // its message gone: as many rows up as were added
			}
		}
	}
	ch.back = min(ch.back, max(0, len(ch.rows)-tr.H))
	if ch.back == 0 {
		ch.fresh = 0
	}
}

// drawChat draws the pane: the title, the recipient row, the thread, the
// rule (new messages below, the agent at work), the input and its hints.
func (m Model) drawChat(g *grid) {
	c := m.ui.compose
	f, tr, ruleY, in := m.chatZones(c)
	if f.W < 12 || f.H < 5 {
		return
	}
	for y := f.Y; y < f.Y+f.H; y++ {
		drawLine(g, f.X, y, f.W, nil, false)
	}
	title := Line{{Text: "Chat", Role: RoleText}}
	if r := c.recipient(); r != "" && !c.onTo {
		title = append(title, Seg{Text: " " + GlyphNone + " ", Role: RoleMuted}, Seg{Text: "@" + Preview(r), Role: RoleAccent})
	}
	hue := panelHue[PanelActivity]
	label := Line{{Text: modeWord(c.mode) + " " + GlyphDown, Role: RoleMuted}}
	if c.mode != "" {
		hue = RoleAttention
		label = Line{{Text: modeWord(c.mode) + " " + GlyphDown, Role: RoleAttention, Bold: true}}
	}
	drawFrame(g, f.X, f.Y, f.W, f.H, Frame{Title: title, Label: label, Focused: true, Hue: hue})
	style := borderCell(hue, true)
	if ch := c.chat; ch != nil && tr.H > 0 { // the thread's and the input's scrollbars on the right border
		drawScrollbar(g, f.X+f.W-1, tr.Y-1, tr.H+2, ScrollState{Total: len(ch.rows), Top: max(0, len(ch.rows)-ch.back-tr.H), Visible: tr.H}, style)
	}
	drawScrollbar(g, f.X+f.W-1, in.Y-1, in.H+2, ScrollState{Total: len(c.area.rowsAt(in.W)), Top: c.area.top, Visible: in.H}, style)
	if ch := c.chat; ch != nil && tr.H > 0 {
		rows := ch.rows
		end := max(0, len(rows)-ch.back)
		start := max(0, end-tr.H)
		for i, l := range rows[start:end] {
			drawLine(g, tr.X, tr.Y+i, tr.W, l, false)
		}
		if len(rows) == 0 {
			note := fmt.Sprintf("no message with %s in the last %d days", ch.agent, ch.days)
			if !ch.loaded {
				note = "reading the thread" + GlyphEllipsis
			}
			drawLine(g, tr.X, tr.Y, tr.W, Line{{Text: note, Role: RoleDim}}, false)
		}
	}
	rule := m.chatStatusLine(c.chat)
	m.drawComposeTo(g, c, f) // its completions over the thread's first row
	if ruleY >= 0 {
		line := Line{{Text: strings.Repeat("─", max(0, f.W-4-rule.Width())), Role: RoleLine}}
		drawLine(g, f.X+2, ruleY, f.W-4, append(rule, line...), false)
	}
	if r, ok := m.chatChipRow(c); ok {
		l, _ := chipLine(c.chip, r.W)
		drawLine(g, r.X, r.Y, r.W, l, false)
	}
	m.drawComposerBox(g, c, f, in, ruleY >= 0)
	m.drawComposeInput(g, c, in)
	if m.cfg.settings.ChatBackgrounds { // T§8, T§11: the composer's inside, the pair of the person's block
		for y := in.Y; y < in.Y+in.H; y++ {
			for x := f.X + 3; x < f.X+f.W-3; x++ { // between the box's left bar and its right border
				if x >= 0 && x < g.w && y >= 0 && y < g.h {
					g.cells[y*g.w+x].st.Block = BlockComposer
				}
			}
		}
	}
	m.drawAtPopupOf(g, c)
	m.drawComposeFootRow(g, c, f)
}

// drawComposerBox draws the composer's frame around in (chat-ui-v2-plan C4,
// T§8): thin borders (the top and bottom only when boxed, the pane having
// the room), the left one a mint bar while the text has the focus, and the
// mint prompt ❯ on its first row.
func (m Model) drawComposerBox(g *grid, c *composeState, f, in Rect, boxed bool) {
	x, w := f.X+2, max(1, f.W-4)
	if boxed {
		mid := strings.Repeat(glyphHorizontal, max(0, w-2))
		drawLine(g, x, in.Y-1, w, Line{{Text: glyphTopLeft + mid + glyphTopRight, Role: RoleLine}}, false)
		drawLine(g, x, in.Y+in.H, w, Line{{Text: glyphBottomLeft + mid + glyphBottomRight, Role: RoleLine}}, false)
	}
	bar := Seg{Text: glyphVertical, Role: RoleLine}
	if !c.onTo {
		bar = Seg{Text: GlyphChatBar, Role: RoleOK}
	}
	for y := in.Y; y < in.Y+in.H; y++ {
		l := Line{bar, {Text: "   "}}
		if y == in.Y {
			l = Line{bar, {Text: " "}, {Text: GlyphChatPrompt, Role: RoleOK, Bold: true}, {Text: " "}}
		}
		drawLine(g, x, y, 4, l, false)
		drawLine(g, x+w-2, y, 2, Line{{Text: " "}, {Text: glyphVertical, Role: RoleLine}}, false)
	}
}
