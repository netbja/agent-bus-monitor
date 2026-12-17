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
// input (3 lines, growing to 6). Between the recipient row and the hints,
// a pane too short for a thread row and its rule has the input alone (ruleY
// -1, no thread). A card's chip takes the row above the input (§7), when
// the input keeps a row.
func (m *Model) chatZones(c *composeState) (f, thread Rect, ruleY int, input Rect) {
	f = chatRect(m.width, m.height, m.layout.Header.H)
	iw := max(1, f.W-4)
	avail := max(1, f.H-4) // from under the recipient row to above the hints
	inH := min(max(len(c.area.rowsAt(iw)), 3), 6)
	chip := 0
	if cardChipOn(c) && avail >= 2 {
		chip = 1
	}
	if avail < inH+2+chip {
		inH = min(inH, avail-chip)
		return f, Rect{f.X + 2, f.Y + 2, iw, 0}, -1, Rect{f.X + 2, f.Y + 2 + chip, iw, inH}
	}
	input = Rect{f.X + 2, f.Y + f.H - 2 - inH, iw, inH}
	ruleY = input.Y - 1 - chip
	thread = Rect{f.X + 2, f.Y + 2, iw, max(0, ruleY-(f.Y+2))}
	return f, thread, ruleY, input
}

// cardChipOn: the message carries a card's chip (§7).
func cardChipOn(c *composeState) bool { return c.chip != nil && c.chip.card != "" }

// chatChipRow is the card chip's row, above the input; ok false when there
// is none or no room for it (chatZones).
func (m *Model) chatChipRow(c *composeState) (Rect, bool) {
	f, _, _, in := m.chatZones(c)
	if !cardChipOn(c) || in.Y-1 < f.Y+2 {
		return Rect{}, false
	}
	return Rect{in.X, in.Y - 1, in.W, 1}, true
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
	m.drawComposeInput(g, c, in)
	m.drawComposeFootRow(g, c, f)
}
