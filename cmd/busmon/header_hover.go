package main

import (
	"fmt"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
)

// Hover labels (busmon-kanban §7.2): a pointer resting on a service's icon,
// a gauge's provider icon or an agent's flags cell, or a click on it, draws
// a label just below it, one line but for the lsp badge's. The label is fixed
// busmon words plus the state word, never agent text; the lsp badge's alone
// quotes the relays' records, filtered (lspLabel).

// hoverFor is how long a label stays without a move.
const hoverFor = 4 * time.Second

// hoverTarget is what a label is about: its hit, its place on the screen
// (x, y) and, for a gauge or a flags cell, its provider or agent.
type hoverTarget struct {
	hit  headerHit
	x, y int
	key  string
}

// hoverState is the label shown: its target, when it showed, and a serial
// its timer names.
type hoverState struct {
	hoverTarget
	at  time.Time
	seq int
}

// hoverExpireMsg ends the label of hover seq, if it is still the one shown.
type hoverExpireMsg struct{ seq int }

// labelled says hit is an item with a hover label.
func labelled(hit headerHit) bool {
	switch hit {
	case hitBus, hitHealth, hitDispatch, hitMissions, hitProvider, hitLSP, hitTheme, hitChevron:
		return true
	}
	return false
}

// hoverTargetAt is the labelled item under (x, y): a header item, else an
// agent's flags cell; none while a window over the screen owns the mouse
// (overScreen; the reader and the input line leave the header free, the
// reader covers its own rect).
func (m *Model) hoverTargetAt(x, y int) hoverTarget {
	l := m.layout
	if m.width == 0 || l.Tier == TierTooSmall || m.overScreen() {
		return hoverTarget{}
	}
	if l.Header.H > 0 && y >= l.Header.Y && y < l.Header.Y+l.Header.H {
		_, spans := headerLayout(m.headerData(), m.width, m.headTier(), l.Header.H)
		for _, s := range spans {
			if labelled(s.hit) && s.row == y-l.Header.Y && x >= s.x && x < s.x+s.w {
				return hoverTarget{hit: s.hit, x: s.x, y: y, key: s.key}
			}
		}
		return hoverTarget{}
	}
	return m.flagTarget(x, y)
}

// flagTarget is the agent's flags cell under (x, y), if it shows a flag.
func (m *Model) flagTarget(x, y int) hoverTarget {
	if m.rd.open() && m.readerRect().contains(x, y) {
		return hoverTarget{}
	}
	if p, ok := m.panelAt(x, y); !ok || p != PanelAgents {
		return hoverTarget{}
	}
	lst := &m.lists.agents
	i, ok := lst.itemAt(x, y)
	if !ok {
		return hoverTarget{}
	}
	name := lst.items[i].Key
	cx, cy, w, ok := m.flagCellOf(name) // cy is y: itemAt and flagCellOf read the same rows
	if !ok || x < cx || x >= cx+w {
		return hoverTarget{}
	}
	return hoverTarget{hit: hitFlags, x: cx, y: cy, key: name}
}

// agentCell is name's row's flags cell, as fillLists draws the row.
func (m Model) agentCell(name string) (flagsCell, bool) {
	a := m.snap.agents[name]
	if a == nil {
		return flagsCell{}, false
	}
	_, fc := agentRowCell(m.cfg.settings.Icons, name, a, name == m.snap.pilot, m.layout.Tier, listRowW(m.layout.Agents), m.now, m.ui.agentsMore)
	return fc, fc.w > 0
}

// flagCellOf is name's flags cell on the screen: x, y and width; false when
// its row is not in view or shows no flag.
func (m Model) flagCellOf(name string) (x, y, w int, ok bool) {
	lst := &m.lists.agents
	ix, iy, iw, ih := lst.inner()
	for i, it := range lst.items {
		if it.Key != name || i < lst.top || i-lst.top >= ih {
			continue
		}
		fc, ok := m.agentCell(name)
		if !ok {
			return 0, 0, 0, false
		}
		x0 := ix + min(listGutter, iw) + fc.x
		return x0, iy + i - lst.top, max(0, min(fc.w, ix+iw-1-x0)), fc.w > 0 && x0 < ix+iw-1
	}
	return 0, 0, 0, false
}

// hoverMove takes a motion in the normal view: it changes the model only
// when the hovered target changes, and says so (the frame is reused
// otherwise, §7.2 "the cost").
func (m *Model) hoverMove(ms tea.Mouse) (bool, tea.Cmd) {
	was := m.chatHoverRow()
	m.ui.pointer = [2]int{ms.X, ms.Y}
	row := m.chatHoverRow() != was
	t := m.hoverTargetAt(ms.X, ms.Y)
	if t == m.ui.hover.hoverTarget {
		return row, nil
	}
	return true, m.showHover(t)
}

// chatHoverRow is the screen row of the chat a click under the pointer acts
// on, highlighted (D§PR8): a report, a long message, an open question or an
// option of the card. -1 for none, and while anything is over the chat.
func (m *Model) chatHoverRow() int {
	c := m.chatState()
	x, y := m.ui.pointer[0], m.ui.pointer[1]
	if c == nil || c.kind != composeMessage || c.chat == nil || c.focus == chatPick || c.at != nil || m.overChat() {
		return -1
	}
	if f := m.chatPane(); x <= f.X || x >= f.X+f.W-1 {
		return -1
	}
	if i := m.chatRowAt(c, y); i >= 0 && c.chat.kinds[i] == rowHot {
		return y
	}
	if d, ok := m.chatCardOf(c); ok {
		if i, _ := m.cardButtonAt(c, x, y); i >= 0 && d.buttons[i].act == cardOption {
			return y
		}
	}
	return -1
}

// hoverTick arms a label's timer (tea.Tick; a test reads its duration).
var hoverTick = tea.Tick

// setHover shows the label of a header item at x on header row row.
func (m *Model) setHover(hit headerHit, x, row int) tea.Cmd {
	return m.showHover(hoverTarget{hit: hit, x: x, y: m.layout.Header.Y + row})
}

// showHover shows t's label (hitNone clears it) and arms its timer; never
// while a window is over the screen (a click's label too).
func (m *Model) showHover(t hoverTarget) tea.Cmd {
	if t.hit != hitNone && m.overScreen() {
		return nil
	}
	seq := m.ui.hover.seq + 1
	if t.hit == hitNone {
		m.ui.hover = hoverState{seq: seq}
		return nil
	}
	m.ui.hover = hoverState{hoverTarget: t, at: m.now, seq: seq}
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
		return "health" + sep + healthLabel(d.guardian, d.dispatch) + " " + GlyphNone + " " + tourKeys(tourRef{m: ModeShell, act: ActHealth})
	case hitDispatch:
		return "dispatch" + sep + "delivers messages to agents (" + serviceText(d.dispatch) + ")"
	case hitMissions:
		return "missions" + sep + missionsLabel(d)
	case hitTheme:
		return themeLabel(d.theme)
	case hitChevron:
		if d.chevron == GlyphChoiceR {
			return "close the chat (c)"
		}
		return "open the chat (c)"
	}
	return ""
}

// healthLabel says why the checks are not measured while the dispatcher, which
// measures them, does not run (project-switch-ux item 2).
func healthLabel(s guardianSummary, dispatch string) string {
	checks := func(n int) string {
		if n == 1 {
			return "1 check"
		}
		return fmt.Sprintf("%d checks", n)
	}
	switch why := unknownWhy(dispatch); {
	case why != "":
		return "not measured (" + why + ")"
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

// serviceText is a service state as the header writes it (serviceWord's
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

// hoverText is t's label: a header item's, a gauge's or a flags cell's.
func (m Model) hoverText(t hoverTarget, d headerData) string {
	switch t.hit {
	case hitProvider:
		return providerLabelText(t.key, d)
	case hitFlags:
		if fc, ok := m.agentCell(t.key); ok {
			return flagsLabel(fc.flags, fc.badge)
		}
		return ""
	}
	return hoverLabel(t.hit, d)
}

// providerLabelText is a gauge icon's label: the provider as people call it
// (an icon names a known provider only) and its state word, never a
// window's name.
func providerLabelText(provider string, d headerData) string {
	b := d.budgets[provider]
	state := "not measured yet"
	if until, ok := held(d.holds, provider, d.now); ok {
		state = "held until " + headerClock(until, d.now)
	} else if b.Unlimited {
		state = "unlimited"
	} else if !b.Unknown {
		w, ok := tightestWindow(freshWindows(b, d.now), d.now)
		if !ok {
			w, ok = tightestWindow(b.Windows, d.now)
		}
		if ok {
			state = fmt.Sprintf("busiest window %.0f%% used", w.UsedPct)
		}
	}
	return providerLabel(provider) + " " + GlyphDash + " usage quota of its accounts (" + state + ")"
}

// flagsLabel is a flags cell's label: each flag drawn, by its fixed words.
func flagsLabel(fs []agentFlag, badge bool) string {
	var parts []string
	for _, f := range fs {
		parts = append(parts, f.Help)
	}
	if badge {
		parts = append(parts, "bg: background work it runs, bg? when not read")
	}
	if len(parts) == 0 {
		return ""
	}
	return "flags " + GlyphDash + " " + strings.Join(parts, " "+GlyphNone+" ")
}

// drawHover draws the label on the line under its item (above it on the
// last line), kept on screen.
func (m Model) drawHover(g *grid, d headerData) {
	h := m.ui.hover
	if h.hit == hitNone || m.overScreen() { // a window opened since: it stays on top
		return
	}
	lines := []string{m.hoverText(h.hoverTarget, d)}
	if h.hit == hitLSP {
		lines = lspLabel(m.snap.lsp, m.snap.agents, m.now)
	}
	if len(lines) == 0 || lines[0] == "" {
		return
	}
	w := 0
	for _, l := range lines {
		w = max(w, Width(l)+2)
	}
	x := max(0, min(h.x, m.width-w))
	y := h.y + 1
	if y >= m.height {
		y = h.y - 1
	}
	w = min(w, m.width-x)
	for i, l := range lines {
		drawLine(g, x, y+i, w, Line{{Text: Fit(" "+l, w), Role: RoleText, Reverse: true}}, false)
	}
}
