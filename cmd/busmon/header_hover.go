package main

import (
	"fmt"
	"time"

	tea "charm.land/bubbletea/v2"
)

// Header hover labels (busmon-kanban §7.2): a pointer resting on a service's
// icon, or a click on it, draws a one-line label just below it. The label is
// fixed busmon words plus the state word: never agent text.

// hoverFor is how long a label stays without a move.
const hoverFor = 4 * time.Second

// hoverState is the label shown: the hovered item's hit and place (header
// row and x), when it showed, and a serial its timer names.
type hoverState struct {
	hit    headerHit
	x, row int
	at     time.Time
	seq    int
}

// hoverExpireMsg ends the label of hover seq, if it is still the one shown.
type hoverExpireMsg struct{ seq int }

// labelled says hit is an item with a hover label.
func labelled(hit headerHit) bool {
	switch hit {
	case hitBus, hitHealth, hitDispatch, hitMissions:
		return true
	}
	return false
}

// headerTarget is the labelled header item under (x, y): its hit, x and
// header row; hitNone off the header, or while a window over the screen
// owns the mouse (overScreen; the reader and the input line leave the
// header free).
func (m *Model) headerTarget(x, y int) (headerHit, int, int) {
	l := m.layout
	if m.width == 0 || l.Tier == TierTooSmall || l.Header.H == 0 || y < l.Header.Y || y >= l.Header.Y+l.Header.H || m.overScreen() {
		return hitNone, 0, 0
	}
	_, spans := headerLayout(m.headerData(), m.width, l.Tier, l.Header.H)
	for _, s := range spans {
		if labelled(s.hit) && s.row == y-l.Header.Y && x >= s.x && x < s.x+s.w {
			return s.hit, s.x, s.row
		}
	}
	return hitNone, 0, 0
}

// hoverMove takes a motion in the normal view: it changes the model only
// when the hovered target changes, and says so (the frame is reused
// otherwise, §7.2 "the cost").
func (m *Model) hoverMove(ms tea.Mouse) (bool, tea.Cmd) {
	hit, x, row := m.headerTarget(ms.X, ms.Y)
	h := m.ui.hover
	if hit == h.hit && (hit == hitNone || (x == h.x && row == h.row)) {
		return false, nil
	}
	return true, m.setHover(hit, x, row)
}

// hoverTick arms a label's timer (tea.Tick; a test reads its duration).
var hoverTick = tea.Tick

// setHover shows hit's label (hitNone clears it) and arms its timer; never
// while a window is over the screen (a click's label too).
func (m *Model) setHover(hit headerHit, x, row int) tea.Cmd {
	if hit != hitNone && m.overScreen() {
		return nil
	}
	seq := m.ui.hover.seq + 1
	if hit == hitNone {
		m.ui.hover = hoverState{seq: seq}
		return nil
	}
	m.ui.hover = hoverState{hit: hit, x: x, row: row, at: m.now, seq: seq}
	return hoverTick(hoverFor, func(time.Time) tea.Msg { return hoverExpireMsg{seq: seq} })
}

// clearHover takes the label away (a key, its timer, 4 s of the poll's clock).
func (m *Model) clearHover() {
	if m.ui.hover.hit != hitNone {
		m.ui.hover = hoverState{seq: m.ui.hover.seq + 1}
	}
}

// expireHover clears a label shown hoverFor ago by the poll's clock: the
// timer's backstop (a fake clock in tests).
func (m *Model) expireHover() {
	if h := m.ui.hover; h.hit != hitNone && !m.now.Before(h.at.Add(hoverFor)) {
		m.clearHover()
	}
}

// hoverLabel is hit's label from the header's facts: fixed words and the
// state word only.
func hoverLabel(hit headerHit, d headerData) string {
	sep := " " + GlyphDash + " "
	switch hit {
	case hitBus:
		if d.health.ok {
			return "bus" + sep + "Redis broker reachable (ok)"
		}
		state := "down"
		if a := busDownAge(d.health, d.now); a != "" {
			state += " " + a
		}
		return "bus" + sep + "Redis broker unreachable (" + state + ")"
	case hitHealth:
		return "health" + sep + healthLabel(d.guardian) + " " + GlyphNone + " " + tourKeys(tourRef{m: ModeShell, act: ActHealth})
	case hitDispatch:
		return "dispatch" + sep + "delivers messages to agents (" + serviceText(d.dispatch) + ")"
	case hitMissions:
		return "missions" + sep + missionsLabel(d)
	}
	return ""
}

func healthLabel(s guardianSummary) string {
	checks := func(n int) string {
		if n == 1 {
			return "1 check"
		}
		return fmt.Sprintf("%d checks", n)
	}
	switch {
	case s.Total == 0:
		return "no check measured"
	case s.ToDo > 0:
		return checks(s.ToDo) + " to do"
	case s.Unmeasured > 0:
		return checks(s.Unmeasured) + " not measured yet"
	case s.InHand > 0:
		return checks(s.InHand) + " in hand"
	}
	return "all checks fine"
}

func missionsLabel(d headerData) string {
	state := d.missions
	if state == "" {
		state = "down"
	}
	if _, ok := serviceWord(state); !ok {
		return "mission runner (" + serviceText(state) + ")"
	}
	switch {
	case d.run != nil:
		return fmt.Sprintf("mission runner: lease live, %d running %s tests %d/%d", d.run.total-d.run.passed, GlyphNone, d.run.passed, d.run.total)
	case d.missionsArmed:
		return "mission runner: lease live, 0 running"
	}
	return "mission runner: no lease held (disarmed)"
}

// serviceText is a service state as the header writes it (serviceSeg's
// words); "not measured yet" unknown.
func serviceText(state string) string {
	if state == "" {
		return "not measured yet"
	}
	if w, ok := serviceWord(state); !ok {
		return w
	}
	return state
}

// drawHover draws the label on the line under its item, kept on screen.
func (m Model) drawHover(g *grid, d headerData) {
	h := m.ui.hover
	if h.hit == hitNone || m.overScreen() { // a window opened since: it stays on top
		return
	}
	text := " " + hoverLabel(h.hit, d) + " "
	w := Width(text)
	x := max(0, min(h.x, m.width-w))
	drawLine(g, x, m.layout.Header.Y+h.row+1, min(w, m.width-x), Line{{Text: text, Role: RoleText, Reverse: true}}, false)
}
