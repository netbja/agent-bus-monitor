package main

import (
	"fmt"
	"slices"
	"strings"

	"github.com/netbja/agent-bus-monitor/bus"
)

// The chat pane's frame: its rect and zones, the card chip's row, the
// layout of the thread's rows, and drawing it (chat-ui-v2-plan §2).

// chatPercent is chat.width as it is used: 40 to 80, any other value the
// default.
func chatPercent(pct int) int {
	if pct < 40 || pct > 80 {
		return 40
	}
	return pct
}

// chatRect is the pane: beside the page from besideMin columns (besideWidth),
// else over it, the right pct percent (chatPercent, besideChat cells
// at least), from under the header to
// the bottom (§7); a narrow screen's whole width.
func chatRect(w, h, headerH, pct int) Rect {
	if w < mediumMinWidth {
		return composeRect(w, h, headerH)
	}
	bw := max(besideChat, w*chatPercent(pct)/100)
	if w >= besideMin {
		bw = besideWidth(w, pct)
	}
	return Rect{w - bw, headerH, bw, h - headerH}
}

// chatPane is the pane on this screen, at the person's chat.width.
func (m Model) chatPane() Rect {
	return chatRect(m.width, m.height, m.layout.Header.H, m.cfg.settings.ChatWidth)
}

// chatZones are the pane's parts: the thread's rows, the rule under it, the
// composer's box and its text (2 lines, growing to 6: redesign plan §4.3), the footer's rows under it. Between the header's rule and the
// footer, a pane too short for a thread row, its rule and the box has the
// text alone (ruleY -1, no thread, no box). A card's chip takes the row
// above the box (§7), when the text keeps a row. The card of what waits
// (chat_card.go) is right above the box, in place of the rule, and leaves the thread chatCardThread rows;
// folded or with no room, its one line takes that place, or in a pane too short for
// the thread the row above the chip. The agent's status takes the row under the thread.
func (m *Model) chatZones(c *composeState) (f, thread Rect, ruleY int, input Rect) {
	f, thread, ruleY, input, _ = m.chatZonesCard(c)
	return
}

// chatZonesCard is chatZones with the card's height, 0 when it is not drawn.
func (m *Model) chatZonesCard(c *composeState) (f, thread Rect, ruleY int, input Rect, card int) {
	f = m.chatPane()
	iw, tw := max(1, f.W-4), chatTextW(f)
	avail := max(1, f.H-4-m.chatFootN()) // from under the header's rule to above the footer
	inH := min(max(len(c.area.rowsAt(tw)), 2), 6)
	chip := 0
	if cardChipOn(c) && avail >= 2 {
		chip = 1
	}
	card = len(m.chatCardRows(c, iw, avail-(inH+3+chip)-chatCardThread)) // the box's two borders, the status
	band := 0
	if card == 0 && c.chat != nil && len(m.chatItems(c.chat)) > 0 {
		band = 1
	}
	if avail < inH+5+chip+band { // the box's two borders, the rule, the status, one thread row
		if band == 1 && avail >= 2+chip { // the folded card, above the chip
			chip++
		}
		inH = min(inH, avail-chip)
		return f, Rect{f.X + 2, f.Y + chatTop, iw, 0}, -1, Rect{f.X + 6, f.Y + chatTop + chip, tw, inH}, 0
	}
	input = Rect{f.X + 6, f.Y + f.H - 2 - m.chatFootN() - inH, tw, inH}
	ruleY = input.Y - 2 - chip
	thread = Rect{f.X + 2, f.Y + chatTop, iw, max(0, ruleY-max(0, card-1)-band-1-(f.Y+chatTop))} // the card's last row is the rule's
	return f, thread, ruleY, input, card
}

// chatCardThread is what the card leaves of the thread.
const chatCardThread = 4

// chatCardH is the card's height, 0 when it is folded or not drawn.
func (m *Model) chatCardH(c *composeState) int {
	_, _, _, _, h := m.chatZonesCard(c)
	return h
}

// chatTop is the thread's first row in the pane: under its top border, the
// header and the header's rule (chat-ui-v2-plan C1, T§2).
const chatTop = 3

// chatTextW is the composer's text width in pane f: the pane's inner width
// less the box's borders, a space each side and the prompt "❯ ".
func chatTextW(f Rect) int { return max(1, f.W-10) }

// chatFootN is the chat footer's rows (chatFootRows): one, or as many as
// its hints need when they do not fit on one.
func (m Model) chatFootN() int {
	rows, _ := m.chatFootRows(max(1, m.chatPane().W-4))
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
	if !cardChipOn(c) || y < f.Y+chatTop {
		return Rect{}, false
	}
	return Rect{f.X + 2, y, max(1, f.W-4), 1}, true
}

// chatBandRow is the folded card's row: right above the rule, under the thread;
// in a pane too short for the thread, above the card chip, else where the chip
// goes; ok false when nothing waits, the card is drawn, or there is no room
// for the row (chatZones).
func (m *Model) chatBandRow(c *composeState) (Rect, bool) {
	f, _, ruleY, in := m.chatZones(c)
	if c.chat == nil || m.chatCardH(c) > 0 || len(m.chatItems(c.chat)) == 0 {
		return Rect{}, false
	}
	if ruleY >= 0 {
		return Rect{f.X + 2, ruleY - 1, max(1, f.W-4), 1}, true
	}
	y := in.Y - 1
	if _, ok := m.chatChipRow(c); ok {
		y--
	}
	if y < f.Y+chatTop {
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
	m.chatCardSync(c)
	f, tr, _, _ := m.chatZones(c)
	if sig := fmt.Sprint(m.chatWide(), m.chatHidden(ch)) + m.chatAskSig(ch) + m.inboxSig(ch); sig != ch.askSig { // a question asked or answered since the rows were drawn, or an inbox card
		ch.askSig, ch.dirty = sig, true
	}
	moved := ch.back != ch.laidBack // a key or a new message moved the thread since the last layout
	relaid := ch.dirty || ch.rowsW != tr.W
	if relaid {
		before, anchor, off := len(ch.rows), "", 0
		clip := ch.back == 0 && ch.anchor != "" // at the bottom only because a relayout clipped the row the person left
		if clip {
			anchor, off = ch.anchor, ch.anchorOff
		} else if ch.back > 0 && ch.back < len(ch.keys) { // scrolled up: the last row shown, as its message and its row in it
			i := len(ch.keys) - 1 - ch.back
			anchor = ch.keys[i]
			off = i - slices.Index(ch.keys, anchor)
			if !moved && anchor == ch.anchor && ch.anchorOff > off { // only relayouts since: the row the person left, clipped by a narrower message
				off = ch.anchorOff
			}
			ch.anchor, ch.anchorOff = anchor, off
		}
		ch.rows, ch.keys, ch.kinds = m.chatRows(ch, tr.W)
		ch.rowsW, ch.dirty = tr.W, false
		if ch.back > 0 || clip { // scrolled up: what is shown stays put, whatever came or went above or below it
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
	if f == ch.laidPane && tr.H != ch.laidH && ch.back > 0 { // the card, its keys or the input took or gave rows: scrolled up, the first row shown stays where it is
		ch.back = max(0, ch.back+ch.laidH-tr.H)
		ch.anchor, ch.anchorOff = "", 0 // the last row shown is another one now: the next relayout reads it from back
	}
	ch.laidPane, ch.laidH = f, tr.H
	ch.back = min(ch.back, max(0, len(ch.rows)-tr.H))
	switch {
	case ch.back == 0: // the anchor stays: only the person's own move to the bottom drops it (chatBottom)
		ch.fresh = 0
	case moved && !relaid && ch.back < len(ch.keys): // the row the person now reads is the one to keep
		i := len(ch.keys) - 1 - ch.back
		ch.anchor, ch.anchorOff = ch.keys[i], i-slices.Index(ch.keys, ch.keys[i])
	}
	ch.laidBack = ch.back
}

// drawChat draws the pane: the header and its rule, the thread, the card, the rule (new messages below), the input, the
// agent's status and the hints. Without the keyboard its frame is dim.
func (m Model) drawChat(g *grid, c *composeState) {
	typing := m.ui.compose == c
	f, tr, ruleY, in := m.chatZones(c)
	if f.W < 12 || f.H < 5 {
		return
	}
	for y := f.Y; y < f.Y+f.H; y++ {
		drawLine(g, f.X, y, f.W, nil, false)
	}
	hue := panelHue[PanelActivity]
	if c.mode != "" {
		hue = RoleAttention
	}
	drawFrame(g, f.X, f.Y, f.W, f.H, Frame{Focused: typing, Hue: hue})
	m.drawThreadTitle(g, c, f, tr)
	style := borderCell(hue, typing)
	hover := m.chatHoverRow()
	if ch := c.chat; ch != nil && tr.H > 0 { // the thread's and the input's scrollbars on the right border
		drawScrollbar(g, f.X+f.W-1, tr.Y-1, tr.H+2, ScrollState{Total: len(ch.rows), Top: max(0, len(ch.rows)-ch.back-tr.H), Visible: tr.H}, style)
	}
	drawScrollbar(g, f.X+f.W-1, in.Y-1, in.H+2, ScrollState{Total: len(c.area.rowsAt(in.W)), Top: c.area.top, Visible: in.H}, style)
	if ch := c.chat; ch != nil && tr.H > 0 {
		rows := ch.rows
		end := max(0, len(rows)-ch.back)
		start := max(0, end-tr.H)
		for i, l := range rows[start:end] {
			if y := tr.Y + i; y == hover {
				l = selectedLine(l, tr.W)
			}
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
	if c.focus == chatPick { // the agent selector over the thread's rows (C5)
		m.drawChatPick(g, c, tr)
	}
	rule := m.chatRuleLine(c.chat)
	if c.recipient() == "" { // a broadcast: the recipient's row, which says how to pick an agent, takes the header's row
		m.drawComposeTo(g, c, f) // its completions over the header's rule
	} else {
		drawLine(g, f.X+2, f.Y+1, f.W-6, m.chatHeader(c, f.W-6), false)
	}
	drawLine(g, chatCloseX(f)-1, f.Y+1, 2, Line{{Text: " "}, {Text: GlyphRemove, Role: RoleMuted}}, false)
	if ruleY >= 0 {
		if c.chat != nil {
			doing := m.chatDoing(c.chat.agent, f.W-4)
			if m.chatCardH(c) > 0 { // no rule to say it on
				doing = rowRight(doing, rule, f.W-4)
			}
			drawLine(g, f.X+2, tr.Y+tr.H, f.W-4, doing, false)
		}
		line := Line{{Text: strings.Repeat("─", max(0, f.W-4-rule.Width())), Role: RoleLine}}
		drawLine(g, f.X+2, ruleY, f.W-4, append(rule, line...), false)
	}
	if r, ok := m.chatCardRect(c); ok {
		for i, p := range m.chatCardRows(c, r.W, r.H) {
			if r.Y+i == hover {
				p.line = selectedLine(p.line, r.W)
			}
			drawLine(g, r.X, r.Y+i, r.W, p.line, false)
		}
	}
	if r, ok := m.chatChipRow(c); ok {
		l, _ := chipLine(c.chip, r.W)
		drawLine(g, r.X, r.Y, r.W, l, false)
	}
	if r, ok := m.chatBandRow(c); ok {
		drawLine(g, r.X, r.Y, r.W, m.chatFoldedLine(c, r.W), false)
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

// chatHeader is the pane's header row in w cells (chat-ui-v2-plan C1, T§2):
// the mint "Chat" badge, @agent, its client and its context fill, split by
// thin bars, and the mode on the right. What is not known is not drawn. The
// mode always keeps its place: on a narrow pane ctx gives way first, then
// the client, then the agent's name is cut, then it and the badge go. While a
// message is selected it says who wrote it and when.
func (m Model) chatHeader(c *composeState, w int) Line {
	if c.focus == chatHistory && c.chat != nil {
		if p, ok := m.chatPickedOf(c.chat, c.chat.sel); ok {
			return chatPickedHeader(p, w)
		}
	}
	r := c.recipient()
	badge := Line{{Text: " Chat ", Role: RoleOK, Pill: true}}
	agent := "@" + Preview(r)
	sep := Seg{Text: "  " + glyphVertical + "  ", Role: RoleLine}
	var groups []Line // the optional groups, the first to give way last
	if a := m.snap.agents[r]; a != nil {
		if cl := chatClientOf(a); cl != "" {
			groups = append(groups, Line{sep, {Text: cl, Role: RoleAttention, Bold: true}})
		}
		if pct, alert, ok := knownFill(a); ok {
			groups = append(groups, Line{sep, {Text: "ctx ", Role: RoleMuted}, {Text: fmt.Sprintf("%.0f%%", pct), Role: ctxPctRole(pct, alert)}})
		}
	}
	mode := Seg{Text: chatModeLabel(c.mode), Role: RoleMuted}
	if c.mode != "" {
		mode = Seg{Text: chatModeLabel(c.mode), Role: RoleAttention, Bold: true}
	}
	if Width(mode.Text) >= w {
		return Line{{Text: Fit(mode.Text, w), Role: mode.Role, Bold: mode.Bold}}
	}
	room := w - Width(mode.Text) - 1 // a space at least before the mode
	left := Line{}
	switch head := badge.Width() + 2; {
	case room >= head+Width(agent):
		left = append(append(left, badge...), Seg{Text: "  "}, Seg{Text: agent, Role: RoleAccent, Bold: true})
		for _, g := range groups {
			if left.Width()+g.Width() > room {
				break // the rest (ctx after the client) gives way
			}
			left = append(left, g...)
		}
	case room >= head+2: // the agent's name cut: "@c…"
		left = append(append(left, badge...), Seg{Text: "  "}, Seg{Text: Fit(agent, room-head), Role: RoleAccent, Bold: true})
	case room >= badge.Width():
		left = append(left, badge...)
	}
	return append(left, Seg{Text: strings.Repeat(" ", w-left.Width()-Width(mode.Text))}, mode)
}

// chatClientOf is the agent's client as people call it, the name the
// quota line uses ("claude-code" is "Claude"); its raw client when no
// provider is known for it; "" when neither is known.
func chatClientOf(a *agentState) string {
	cl := a.client
	if p := bus.ProviderFor(a.client, a.provider); p != "" {
		cl = providerLabel(p)
	}
	if cl == "" {
		return ""
	}
	return strings.ToUpper(cl[:1]) + cl[1:]
}

// chatModeLabel is the mode as the header shows it: "Directive ▼".
func chatModeLabel(mode string) string {
	w := modeWord(mode)
	return strings.ToUpper(w[:1]) + w[1:] + " " + GlyphDown
}

// drawComposerBox draws the composer's frame around in (chat-ui-v2-plan C4,
// T§8): thin borders (the top, which has the input's title, and the bottom only
// when boxed, the pane having the room) and the prompt ❯ on its first row. With
// the keyboard its left border is the heavy mint bar and its prompt mint
// (busmon-chat-ease §2).
func (m Model) drawComposerBox(g *grid, c *composeState, f, in Rect, boxed bool) {
	x, w := f.X+2, max(1, f.W-4)
	on := m.chatInputOn(c)
	bar, prompt := Seg{Text: GlyphChatBar, Role: RoleLine}, Seg{Text: GlyphChatPrompt, Role: RoleDim}
	if on {
		bar, prompt = Seg{Text: GlyphChatBarOn, Role: RoleOK}, Seg{Text: GlyphChatPrompt, Role: RoleOK, Bold: true}
	}
	if boxed {
		top := append(Line{{Text: glyphTopLeft, Role: RoleLine}}, paneTitle("", "Write", max(0, w-2))...)
		drawLine(g, x, in.Y-1, w, append(top, Seg{Text: glyphTopRight, Role: RoleLine}), false)
		mid := strings.Repeat(glyphHorizontal, max(0, w-2))
		drawLine(g, x, in.Y+in.H, w, Line{{Text: glyphBottomLeft + mid + glyphBottomRight, Role: RoleLine}}, false)
	}
	for y := in.Y; y < in.Y+in.H; y++ {
		l := Line{bar, {Text: "   "}}
		if y == in.Y {
			l = Line{bar, {Text: " "}, prompt, {Text: " "}}
		}
		drawLine(g, x, y, 4, l, false)
		drawLine(g, x+w-2, y, 2, Line{{Text: " "}, {Text: glyphVertical, Role: RoleLine}}, false)
	}
}
