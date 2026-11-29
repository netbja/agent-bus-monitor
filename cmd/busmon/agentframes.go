package main

import (
	"github.com/netbja/agent-bus-monitor/config"
)

// The agent page in two frames (agent-detail-frames §1): the agent's
// terminal on top, read-only and bottom-anchored, about 60 % of the rows;
// Info under it, at least infoMinRows, with the status message and the
// facts. Each scrolls on its own; tab gives the focus to the other one.

// infoMinRows is the Info frame's least height, its borders included.
const infoMinRows = 6

// screenShare is the screen frame's share of the page's rows, in percent.
const screenShare = 60

// framesFit: the reader's rectangle holds both frames; else the agent page
// is one body, its Screen section first, as before.
func (m *Model) framesFit() bool {
	r := m.readerRect()
	return r.W >= 6 && screenHeight(r.H) >= 3
}

// screenHeight is the screen frame's rows, borders included, of a page of h
// rows: its share, less what Info needs.
func screenHeight(h int) int {
	s := h * screenShare / 100
	if h-s < infoMinRows {
		s = h - infoMinRows
	}
	return s
}

// agentFrames splits the reader's rectangle for an agent page with a
// terminal: the screen frame and Info; ok false when the page has no screen
// to show, or the rows cannot hold both.
func (m *Model) agentFrames(p *page) (scr, info Rect, ok bool) {
	if p == nil || p.kind != ovAgent || p.screen == nil {
		return Rect{}, Rect{}, false
	}
	r := m.readerRect()
	h := screenHeight(r.H)
	if h < 3 || r.W < 6 {
		return Rect{}, Rect{}, false
	}
	return Rect{r.X, r.Y, r.W, h}, Rect{r.X, r.Y + h, r.W, r.H - h}, true
}

// screenRows is the screen frame's text rows (0 without the frame).
func (m *Model) screenRows(p *page) int {
	scr, _, ok := m.agentFrames(p)
	if !ok {
		return 0
	}
	return scr.H - 2
}

// clampScreen keeps the screen's scroll (lines up from its tail) inside it.
func (m *Model) clampScreen(p *page) {
	p.screenUp = clamp(p.screenUp, 0, max(0, len(p.screen)-m.screenRows(p)))
}

// termScreen is the screen frame's lines and its label: the read's lines,
// through Preview, each cut to width (no byte the program printed reaches
// busmon's terminal); a blocked or stuck agent's words lead the label.
func termScreen(v termView, width int) (lines []Line, label Line) {
	for _, l := range v.lines {
		lines = append(lines, Line{S(RoleText, Truncate(Preview(l), max(1, width)))})
	}
	if lines == nil {
		lines = []Line{}
	}
	how := "read-only; t attaches"
	if v.prefix != "" {
		how += ", then " + config.AttachKeyLabel(v.prefix) + " d detaches"
	}
	if v.heading != "" {
		label = Line{S(RoleAttention, v.heading), S(RoleMuted, " "+GlyphNone+" "+how)}
	} else {
		label = Line{S(RoleMuted, how)}
	}
	return lines, label
}

// drawAgentFrames draws the agent page as its two frames.
func (m Model) drawAgentFrames(g *grid, p *page, scr, info Rect, title, hints Line) {
	sr := scr.H - 2
	drawFrame(g, scr.X, scr.Y, scr.W, scr.H, Frame{Title: title, Label: p.screenLabel, Focused: p.focusScreen,
		Scroll: ScrollState{Total: len(p.screen), Top: max(0, len(p.screen)-sr-p.screenUp), Visible: sr}, Hue: RoleAccent})
	// Bottom-anchored: the last line shown sits on the frame's last row.
	end := len(p.screen) - p.screenUp
	for i := 0; i < sr; i++ {
		var l Line
		if j := end - sr + i; j >= 0 && j < end {
			l = p.screen[j]
		}
		drawLine(g, scr.X+2, scr.Y+1+i, scr.W-4, l, false)
	}
	rows := info.H - 2
	drawFrame(g, info.X, info.Y, info.W, info.H, Frame{Title: Line{S(RoleText, "Info")}, Label: hints, Focused: !p.focusScreen,
		Scroll: ScrollState{Total: len(p.body), Top: p.top, Visible: rows}, Hue: RoleAccent})
	for i := 0; i < rows; i++ {
		var l Line
		if j := p.top + i; j < len(p.body) {
			l = p.body[j]
		}
		drawLine(g, info.X+2, info.Y+1+i, info.W-4, l, false)
	}
}
