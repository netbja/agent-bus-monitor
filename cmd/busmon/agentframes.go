package main

import (
	"fmt"
	"strings"
	"time"

	"github.com/rivo/uniseg"

	"github.com/netbja/agent-bus-monitor/config"
	guardian "github.com/netbja/agent-bus-monitor/health"
)

// The agent page in two frames (agent-detail-frames, spec
// docs/superpowers/specs/2026-11-29-agent-detail-frames-design.md): the
// agent's terminal on top, read-only and bottom-anchored, about 60 % of the
// rows; Info under it, at least infoMinRows, with the status message and
// the facts. Each scrolls on its own; f gives the focus to the other one
// (the person's Q2: tab keeps choosing links, and a link it chooses gives
// Info the focus). busmon never writes to the terminal (Q1): each row is
// clipped to the frame, a clipped row ends in a dim ›, the title names the
// terminal's size when it is wider, and ←/→ pan the focused screen.

// infoMinRows is the Info frame's least height, its borders included.
const infoMinRows = 6

// screenShare is the screen frame's share of the page's rows, in percent.
const screenShare = 60

// clipMark ends a row the frame cuts (Q1).
const clipMark = "›"

// screenPan is how many cells ←/→ move the focused screen.
const screenPan = 8

// foldBelow: in a terminal of fewer rows, Info folds to one line under the
// screen frame (the person's Q3); z opens it, z folds it again.
const foldBelow = 30

// infoFolded: p's Info is one line (a short terminal, not opened by z).
func (m *Model) infoFolded(p *page) bool {
	return p != nil && p.kind == ovAgent && m.height < foldBelow && !p.infoOpen
}

// framesFit: the reader's rectangle holds the screen frame and Info (one
// line when folded); else the agent page is one body, its Screen section
// first, as before.
func (m *Model) framesFit(p *page) bool {
	r := m.readerRect()
	if m.infoFolded(p) {
		return r.W >= 6 && r.H-1 >= 3
	}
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
	if m.infoFolded(p) { // Info one line under the screen (Q3)
		h = r.H - 1
	}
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

// screenCols is the screen frame's text columns (0 without the frame).
func (m *Model) screenCols(p *page) int {
	scr, _, ok := m.agentFrames(p)
	if !ok {
		return 0
	}
	return scr.W - 4
}

// screenWidth is the terminal's width: its holder's report, else the
// widest line read (an older holder).
func screenWidth(p *page) int {
	if p.screenSize[0] > 0 {
		return p.screenSize[0]
	}
	w := 0
	for _, l := range p.screen {
		w = max(w, Width(l))
	}
	return w
}

// clampScreen keeps the screen's scroll (lines up from its tail) and its
// pan inside it.
func (m *Model) clampScreen(p *page) {
	p.screenUp = clamp(p.screenUp, 0, max(0, len(p.screen)-m.screenRows(p)))
	p.screenLeft = clamp(p.screenLeft, 0, max(0, screenWidth(p)-m.screenCols(p)))
}

// termScreen is the screen frame's lines and its label: the read's lines,
// through Preview (no byte the program printed reaches busmon's terminal);
// a blocked or stuck agent's words lead the label, and its screen is, as on
// the one-body page, its last blockedLines non-blank lines, redacted
// (agent-screen-blocked §3; foureyes, reviewer-codex on agent-detail-frames-1).
func termScreen(v termView) (lines []string, label Line) {
	lines = []string{}
	src := v.lines
	if v.heading != "" {
		src = lastNonBlank(v.lines, blockedLines)
	}
	for _, l := range src {
		if v.heading != "" {
			l = guardian.Redact(l)
		}
		lines = append(lines, Preview(l))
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

// takeCells is s's first n cells; a wide cluster that would cross n is left out.
func takeCells(s string, n int) string {
	var b strings.Builder
	used := 0
	g := uniseg.NewGraphemes(s)
	for g.Next() {
		if used+g.Width() > n {
			break
		}
		b.WriteString(g.Str())
		used += g.Width()
	}
	return b.String()
}

// screenRow is one terminal line in w cells, panned left cells: clipped,
// with a dim › in its last cell when more of it lies to the right.
func screenRow(text string, left, w int) Line {
	l := dropCells(Line{S(RoleText, text)}, left)
	if l.Width() <= w {
		return l
	}
	return Line{S(RoleText, takeCells(l.text(), w-1)), S(RoleMuted, clipMark)}
}

// drawAgentFrames draws the agent page as its two frames.
func (m Model) drawAgentFrames(g *grid, p *page, scr, info Rect, title, hints Line) {
	sr, sw := scr.H-2, scr.W-4
	if cols := screenWidth(p); cols > sw { // wider than the frame: its size, read-only (Q1)
		rows := p.screenSize[1]
		if rows == 0 {
			rows = len(p.screen)
		}
		title = append(append(Line{}, title...), S(RoleMuted, fmt.Sprintf(" %s read-only %s %dx%d", GlyphNone, GlyphNone, cols, rows)))
	}
	drawFrame(g, scr.X, scr.Y, scr.W, scr.H, Frame{Title: title, Label: p.screenLabel, Focused: m.screenFocused(p),
		Scroll: ScrollState{Total: len(p.screen), Top: max(0, len(p.screen)-sr-p.screenUp), Visible: sr}, Hue: RoleAccent})
	// Bottom-anchored: the last line shown sits on the frame's last row.
	end := len(p.screen) - p.screenUp
	for i := 0; i < sr; i++ {
		var l Line
		if j := end - sr + i; j >= 0 && j < end {
			l = screenRow(p.screen[j], p.screenLeft, sw)
		}
		drawLine(g, scr.X+2, scr.Y+1+i, sw, l, false)
	}
	if m.infoFolded(p) { // one line: the state, its flags, the status
		drawLine(g, info.X+1, info.Y, info.W-2, p.infoLine, false)
		return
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

// screenFocused: the screen frame takes the keys (focused, or the only
// frame while Info is folded).
func (m *Model) screenFocused(p *page) bool { return p.focusScreen || m.infoFolded(p) }

// agentInfoLine is folded Info's one line: the state's glyph and word, the
// background badge, the status message's first line.
func agentInfoLine(a *agentState, now time.Time) Line {
	glyph, word, role, _ := stateLook(a)
	l := Line{S(role, glyph+" "+word)}
	if bg := bgBadge(a, now); len(bg) > 0 {
		l = append(append(l, S(RoleText, " ")), bg...)
	}
	msg, _, _ := strings.Cut(strings.TrimSpace(a.message), "\n")
	if msg != "" {
		l = append(l, S(RoleMuted, " "+GlyphNone+" "), S(RoleText, Preview(msg)))
	}
	return l
}
