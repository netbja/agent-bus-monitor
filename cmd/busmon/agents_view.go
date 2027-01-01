package main

import (
	"fmt"
	"slices"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/netbja/agent-bus-monitor/bus"
)

// The agents' strip (redesign build plan §6.1), over every tab: its line, with
// the counts and the three views E steps through, then the view's rows. An
// agent opens under its row. The narrow tier has no strip: its tab 4 is the
// framed list of every agent.

// agentsView is what the strip shows, the person's pick on every tab, kept in
// the local file.
type agentsView int

const (
	agentsLine agentsView = iota // the counts, then who is held and why
	agentsWork                   // the held, then those at work
	agentsAll
)

// agentsViewWords are the views as the line writes them, agentsViewNames as the
// local file does.
var (
	agentsViewWords = [...]string{agentsLine: "one line", agentsWork: "at work", agentsAll: "all"}
	agentsViewNames = []string{agentsLine: "line", agentsWork: "work", agentsAll: "all"}
)

// standing is where an agent stands for the person, in the rows' order.
type standing int

const (
	standHeld    standing = iota // something stops it: the reason follows its name
	standWorking                 // it declared a turn, and nothing stops it
	standFree
	standUnknown // no state it declared, or one busmon does not know: never free
	standOff     // its terminal is closed and nothing waits for it
)

var standings = [...]struct {
	sign, word, count string
	role              Role
}{
	standHeld:    {"!", "held", "held", RoleAttention},
	standWorking: {GlyphWorking, "working", "working", RoleOK},
	standFree:    {GlyphIdle, "free", "free", RoleMuted},
	standUnknown: {"?", "unknown", "not measured", RoleMuted},
	standOff:     {GlyphEnDash, "off", "off", RoleMuted},
}

// standingOf is a's standing, and for one held or off, why. Lost, with no
// terminal and something owed or required, is held; stopped and parked are off.
// A paused project holds only who would be free: it stops the wakes, not a turn.
func standingOf(a *agentState, now time.Time) (standing, string) {
	said := func(why string) string { // with what the agent said, when it said something
		if msg := cardLine(a.message); msg != "" {
			return why + ": " + msg
		}
		return why
	}
	switch p, why := presenceOf(a); p {
	case bus.PresenceLost:
		if why != "" {
			return standHeld, "no terminal, " + Preview(why)
		}
		return standHeld, "no terminal"
	case bus.PresenceStopped:
		return standOff, "no terminal, nothing waits for it"
	case bus.PresenceParked:
		return standOff, "parked, work brings it back"
	}
	switch _, word, _, _ := stateLook(a); word {
	case "blocked":
		if promptBlocked(a) {
			return standHeld, "waits at a prompt in its terminal"
		}
		return standHeld, said("blocked")
	case "stuck":
		return standHeld, "its terminal has not changed for " + humanAge(a.obsAt.Sub(a.obsScreenSince))
	case "waiting":
		if a.openAsk == 0 { // it asked nothing
			return standHeld, said("waiting")
		}
		return standHeld, said("waits for you")
	case "quota":
		if a.heldUntil.After(now) {
			return standHeld, "no quota left, back at " + headerClock(a.heldUntil, now)
		}
		return standHeld, "no quota left"
	case "paused":
		switch a.state {
		case "working":
			return standWorking, ""
		case "idle":
			return standHeld, "the project is paused"
		}
		return standUnknown, ""
	case "working":
		return standWorking, ""
	case "idle", "done", "answered":
		return standFree, ""
	}
	return standUnknown, ""
}

// agentRoster is the strip's agents at one moment: every one listed with its
// standing, the view's rows, and the counts, the same in the three views.
type agentRoster struct {
	names  []string // the view's rows, in order
	held   []string // who is held, whatever the view
	why    map[string]string
	count  [len(standings)]int
	hidden int    // the dormant ones left out (a shows them)
	key    string // changes with the rows, or a standing
}

// agentRoster is view v's roster at m.now. The opened agent keeps its row in
// "at work" when it turns free: what is read never closes by itself, only once
// the keyboard leaves the strip (syncAgentOpen).
func (m *Model) agentRoster(v agentsView) agentRoster {
	names, hidden := visibleAgents(m.snap.agents, m.snap.pilot, m.ui.showAll, m.now)
	r := agentRoster{hidden: hidden, why: map[string]string{}}
	by := [len(standings)][]string{}
	for _, n := range names {
		st, why := standingOf(m.snap.agents[n], m.now)
		by[st] = append(by[st], n)
		r.why[n] = why
	}
	var key strings.Builder
	for st, ns := range by {
		r.count[st] = len(ns)
		for _, n := range ns {
			fmt.Fprintf(&key, "%d%s\x00%s\x00", st, n, r.why[n])
			if v == agentsAll || v == agentsWork && (standing(st) <= standWorking || n == m.ui.agentOpen) {
				r.names = append(r.names, n)
			}
		}
	}
	r.held, r.key = by[standHeld], key.String()
	return r
}

// agentsShown is the view drawn: the narrow tier's tab 4 lists every agent.
func (m *Model) agentsShown() agentsView {
	if m.layout.Tier == TierNarrow {
		return agentsAll
	}
	return m.ui.agentsView
}

// agentsDrawn: the strip is on this screen (the narrow tier and the Plan full
// screen have none).
func (m *Model) agentsDrawn() bool {
	return m.layout.Tier != TierNarrow && slices.Contains(m.layout.Visible, PanelAgents)
}

// setAgentsView picks view v and keeps it in the local file.
func (m *Model) setAgentsView(v agentsView) {
	if v != agentsWork && v != agentsAll {
		v = agentsLine
	}
	m.ui.agentsView = v
	m.cache_().AgentsView = agentsViewNames[v]
	m.sig.readDirty = true // saved at the end of this update (afterUpdate)
	m.refresh()
	if ag := &m.lists.agents; m.ui.focus == PanelAgents && ag.Selected() == "" { // the rows are back: one is selected
		ag.First()
	}
}

// agentsKey is E, X, and the keys of an agent's row in the strip.
func (m *Model) agentsKey(act Action) (tea.Cmd, bool) {
	switch act {
	case ActAgentsView, ActAgentsMore:
		if act == ActAgentsMore && m.layout.Tier == TierNarrow && m.ui.focus == PanelAgents {
			m.ui.agentsMore = !m.ui.agentsMore
			return nil, true
		}
		switch {
		case !m.agentsDrawn():
			m.ui.flash, m.ui.flashErr = "the agents are not on this screen", true
		case act == ActAgentsView:
			m.setAgentsView((m.ui.agentsView + 1) % agentsView(len(agentsViewWords)))
		case m.ui.agentsView == agentsLine:
			m.ui.flash, m.ui.flashErr = "X adds columns to the agents' rows: E shows them", false
		default:
			m.ui.agentsMore = !m.ui.agentsMore
		}
		return nil, true
	}
	if !m.agentsDrawn() {
		return nil, false
	}
	if m.ui.focus != PanelAgents {
		if act == ActUp && m.atPageTop() { // up from the page's first row
			m.focusPanel(PanelAgents)
			m.ui.agentsTouched = true
			m.lists.agents.Last()
			return nil, true
		}
		return nil, false
	}
	ag := &m.lists.agents
	sel := ag.Selected()
	switch act {
	case ActDown: // from the last one back to the page
		if sel == "" && len(ag.items) > 0 && ag.lastSelectable() >= 0 || sel != "" && ag.index(sel) < ag.lastSelectable() {
			return nil, false
		}
		m.ui.agentOpen = ""
		m.focusPanel(m.ui.tab)
		return nil, true
	case ActOpen:
		switch {
		case m.ui.agentsView == agentsLine:
			m.setAgentsView(agentsWork)
		case sel != "":
			m.toggleAgent(sel)
		}
		return nil, true
	case ActNowPage:
		if sel == "" {
			return nil, true
		}
		return m.openTracked(PanelAgents, false), true // n and p step the rows
	case ActAskOrWrite: // the opened agent's own button; else today's w
		if sel == "" || m.ui.agentOpen != sel {
			return nil, false
		}
		return m.panelKey(ActComposeOpen), true
	case ActEscape:
		if m.ui.agentOpen == "" {
			return nil, false
		}
		m.ui.agentOpen = ""
		return nil, true
	}
	return nil, false
}

// atPageTop: the focused tab's selection is on its first row, or the tab has
// no row to select.
func (m *Model) atPageTop() bool {
	if !isLowerTab(m.ui.focus) || m.ui.focus == PanelNow && (m.ui.now.qFocus || m.ui.now.gone != "") {
		return false
	}
	l := m.lists.of(m.ui.focus)
	first := l.nearestSelectable(0)
	return first < 0 || l.Selected() != "" && l.index(l.Selected()) == first
}

// toggleAgent opens agent name under its row, or closes it.
func (m *Model) toggleAgent(name string) {
	if m.ui.agentOpen == name {
		m.ui.agentOpen = ""
		return
	}
	m.ui.agentOpen, m.ui.agentsTouched = name, true
}

// syncAgentOpen closes the opened agent once its row is not the selected one, or
// the strip has not the keyboard: the page, or the chat beside it, took it.
// Called before the layout, which counts its lines.
func (m *Model) syncAgentOpen() {
	n := m.ui.agentOpen
	if n == "" {
		return
	}
	left := (m.ui.focus != PanelAgents || m.chatTyping()) && !m.ui.agentHeld
	if left || m.ui.agentsView == agentsLine || m.snap.agents[n] == nil || m.lists.agents.Selected() != n {
		m.ui.agentOpen = ""
	}
}

// holdAgentOpen keeps the opened agent's lines until what runs is done: a click
// acts on what is drawn, which closing them would move, and the chat opened
// by c has the keyboard only on the way. The func returned lets go, and
// closes them if the keyboard went elsewhere.
func (m *Model) holdAgentOpen() (release func()) {
	if m.ui.agentOpen == "" || m.ui.agentHeld {
		return func() {}
	}
	m.ui.agentHeld = true
	return func() {
		m.ui.agentHeld = false
		m.refresh()
	}
}

// agentButtonsW is the opened agent's three buttons and their gaps.
const agentButtonsW = 60

// agentOpenRows is how many lines an opened agent takes under its row.
const agentOpenRows = 3

// The strip's places a click acts on.
type agentsHit int

const (
	hitAgentsFold agentsHit = iota + 1 // ▾ Agents
	hitAgentsView
	hitAgentsMore
	hitAgentAct // a button of the opened agent
)

type agentsSpan struct {
	hit  agentsHit
	x, w int
	view agentsView
	act  Action
}

func spanAt(spans []agentsSpan, x int) agentsSpan {
	for _, s := range spans {
		if x >= s.x && x < s.x+s.w {
			return s
		}
	}
	return agentsSpan{}
}

// agentsHead is the strip's line in w cells, and its places. The counts lose
// their words, then X its word, before a view's word is cut.
func (m *Model) agentsHead(r agentRoster, w int) (Line, []agentsSpan) {
	view, focused := m.ui.agentsView, m.ui.focus == PanelAgents
	mark := GlyphOpened
	if view == agentsLine {
		mark = GlyphCardFocus
	}
	title := Line{S(RoleMuted, " "+mark+" "), {Text: "Agents", Role: panelHue[PanelAgents], Bold: true, Pill: focused}}
	counts := func(words bool) Line {
		var l Line
		for _, st := range []standing{standWorking, standFree, standHeld, standUnknown, standOff} {
			n, s := r.count[st], standings[st]
			if n == 0 && st != standWorking && st != standFree {
				continue
			}
			text := fmt.Sprintf("%s %d", s.sign, n)
			if words {
				text = fmt.Sprintf("%d %s", n, s.count)
				if st == standWorking {
					text = s.sign + " " + text
				}
			}
			role := s.role
			if n == 0 {
				role = RoleMuted
			}
			l = append(l, Seg{Text: "   ", Role: RoleMuted}, S(role, text))
		}
		return l
	}
	extra := ""
	if view != agentsLine {
		if r.hidden > 0 {
			extra = fmt.Sprintf("   %d dormant (a shows)", r.hidden)
		} else if m.ui.showAll {
			extra = "   a hides the dormant"
		}
		switch sc := m.lists.agents.Scroll(); {
		case m.layout.Agents.H == 1:
			extra += "   no room for the rows"
		case sc.Total > sc.Visible && sc.Visible > 0:
			first, last, total := m.agentsInView(sc)
			extra += fmt.Sprintf("   %d-%d of %d", first, last, total)
		}
	}
	more := ""
	if view != agentsLine && m.layout.Agents.H > 1 {
		if more = " more"; m.ui.agentsMore {
			more = " less"
		}
	}
	viewsW := 3 + 2 // "E" and its blanks, one after the last word
	for _, v := range agentsViewWords {
		viewsW += Width(v) + 2
	}
	left, moreW := append(slices.Clone(title), counts(true)...), 0
	fits := func() bool { return left.Width()+moreW+2+viewsW <= w }
	if more != "" {
		moreW = 1 + Width(more) + 3
	}
	if !fits() {
		left = append(slices.Clone(title), counts(false)...)
	}
	if !fits() {
		more, moreW = "", 0
	}
	room := w - left.Width() - moreW - 2 - viewsW
	switch {
	case view == agentsLine && len(r.why) == 0:
		left = append(left, S(RoleMuted, Truncate("   no agent has published yet", max(0, room))))
	case view == agentsLine:
		left = append(left, heldWords(r, room)...)
	case Width(extra) <= room:
		left = append(left, S(RoleMuted, extra))
	}
	spans := []agentsSpan{{hit: hitAgentsFold, x: 1, w: 2 + Width("Agents")}}
	l := append(left, Seg{Text: strings.Repeat(" ", max(2, w-left.Width()-moreW-viewsW)), Role: RoleMuted})
	if more != "" {
		spans = append(spans, agentsSpan{hit: hitAgentsMore, x: l.Width(), w: 1 + Width(more)})
		l = append(l, S(RoleAccent, "X"), S(RoleMuted, more+"   "))
	}
	l = append(l, S(RoleAccent, "E"), S(RoleMuted, " "))
	for v, word := range agentsViewWords {
		spans = append(spans, agentsSpan{hit: hitAgentsView, x: l.Width(), w: Width(word) + 2, view: agentsView(v)})
		seg := Seg{Text: " " + word + " ", Role: RoleMuted}
		if agentsView(v) == view {
			seg = Seg{Text: " " + word + " ", Role: RoleAccent, Bold: true, Pill: true}
		}
		l = append(l, seg)
	}
	return FitLine(l, w), spans
}

// agentsInView is the first and the last agent the rows show, and how many
// they are, an opened agent's own lines not counted.
func (m *Model) agentsInView(sc ScrollState) (first, last, total int) {
	for i, it := range m.lists.agents.items {
		if !it.Selectable {
			continue
		}
		total++
		if i < sc.Top {
			first = total
		}
		if i < sc.Top+sc.Visible {
			last = total
		}
	}
	return min(first+1, last), last, total
}

// heldLeast is the least a held agent's name and reason are cut to.
const heldLeast = 24

// heldWords is who is held and why in room cells: whole when all fit, else each
// cut to its share, and the ones with no room counted.
func heldWords(r agentRoster, room int) Line {
	const gap = "   "
	whole := 0
	for _, n := range r.held {
		whole += Width(gap + Preview(n) + ": " + r.why[n])
	}
	shown, share := len(r.held), room
	if whole > room {
		if shown*(heldLeast+len(gap)) > room {
			shown = max(0, room-Width(gap+"+99")) / (heldLeast + len(gap))
			room -= Width(gap + "+99")
		}
		if share = 0; shown > 0 {
			share = room/shown - len(gap)
		}
	}
	var l Line
	for _, n := range r.held[:shown] {
		name := Preview(n) + ": "
		l = append(l, S(RoleText, gap+Truncate(name, share)))
		if left := share - Width(name); left > 0 {
			l = append(l, S(RoleAttention, Truncate(r.why[n], left)))
		}
	}
	if n := len(r.held) - shown; n > 0 && shown > 0 {
		l = append(l, S(RoleAttention, fmt.Sprintf("%s+%d", gap, n)))
	}
	return l
}

// agentOpened is what an opened agent shows under its row, in width cells: how
// full its conversation is, for how long it has been so, what its row leaves
// out, then its buttons, and an empty line.
func agentOpened(a *agentState, icons string, width int, now time.Time) ([]Line, []agentsSpan) {
	c := agentColsFor(TierWide)
	indent := c.glyph + c.name
	if icons != iconsOff && icons != "" {
		indent += 2
	}
	if width < indent+agentButtonsW { // about 80 columns: the buttons whole, from the left
		indent = 0
	}
	say := "How full its conversation is: not measured."
	if pct, _, ok := knownFill(a); ok {
		say = fmt.Sprintf("Its conversation is %.0f%% full.", pct)
	}
	if at := stateSince(a); at.IsZero() {
		say += " It declared no state."
	} else {
		say += " In this state for " + humanAge(now.Sub(at)) + "."
	}
	if clientOutdated(a, now) {
		say += " It runs an older client than the one installed."
	}
	st, why := standingOf(a, now)
	if msg := cardLine(a.message); msg != "" && (st == standHeld || st == standOff) && !strings.HasSuffix(why, ": "+msg) {
		say += " It said: " + msg
	}
	pad := Seg{Text: strings.Repeat(" ", indent), Role: RoleText}
	buttons := Line{pad}
	var spans []agentsSpan
	add := func(act Action, seg Seg) {
		if len(spans) > 0 || len(buttons) > 1 {
			buttons = append(buttons, Seg{Text: "  ", Role: RoleText})
		}
		if act != ActNone {
			spans = append(spans, agentsSpan{hit: hitAgentAct, x: buttons.Width(), w: Width(seg.Text), act: act})
		}
		buttons = append(buttons, seg)
	}
	if p, _ := presenceOf(a); p == bus.PresenceRunning {
		add(ActAttach, Seg{Text: " t  See its terminal ", Role: RoleAccent, Pill: true})
	} else {
		add(ActNone, S(RoleMuted, "It has no terminal."))
	}
	add(ActAskOrWrite, Seg{Text: " w  Write to it ", Role: RoleText, Off: true})
	add(ActNowPage, Seg{Text: " v  Its whole page ", Role: RoleText, Off: true})
	return []Line{FitLine(Line{pad, S(RoleText, Truncate(say, max(0, width-indent)))}, width), FitLine(buttons, width), nil}, spans
}

// stateSince is since when a stands as it is shown: its own word, the person's
// answer, or the prompt or the still screen seen in its terminal.
func stateSince(a *agentState) time.Time {
	switch {
	case promptBlocked(a) && !a.obsSince.IsZero():
		return a.obsSince
	case screenStuck(a):
		return a.obsScreenSince
	case answered(a):
		return a.answeredAt
	}
	return a.stateAt
}

// agentsClick is a click at (x, y) in the strip, whose frame is r.
func (m *Model) agentsClick(r Rect, x, y int) tea.Cmd {
	ag := &m.lists.agents
	if y == r.Y {
		_, spans := m.agentsHead(m.agentRoster(m.ui.agentsView), r.W)
		switch s := spanAt(spans, x-r.X); {
		case s.hit == hitAgentsView:
			m.setAgentsView(s.view)
		case s.hit == hitAgentsMore:
			m.agentsKey(ActAgentsMore)
		case m.ui.agentsView == agentsLine:
			m.focusPanel(PanelAgents)
			m.setAgentsView(agentsWork)
		case s.hit == hitAgentsFold:
			m.focusPanel(PanelAgents)
			m.setAgentsView(agentsLine)
		default:
			m.focusPanel(PanelAgents)
		}
		m.refresh()
		return nil
	}
	m.focusPanel(PanelAgents)
	i, ok := ag.itemAt(x, y)
	if !ok { // the scrollbar, the columns' names, under the last row
		ag.click(x, y)
		m.refresh()
		return nil
	}
	if isExpandKey(ag.items[i].Key) {
		a := m.snap.agents[m.ui.agentOpen]
		if a == nil || ag.items[i].Key != expandKey(1) {
			m.refresh()
			return nil
		}
		_, spans := agentOpened(a, m.cfg.settings.Icons, listRowW(r), m.now)
		s := spanAt(spans, x-r.X-1-listGutter)
		m.refresh()
		if s.hit == 0 {
			return nil
		}
		cmd := m.runPanelAct(s.act)
		m.refresh()
		return cmd
	}
	flag := m.flagTarget(x, y)
	ag.setSel(i)
	if flag.hit != hitNone { // its label alone: the lines under the row would hide it
		cmd := m.showHover(flag)
		m.refresh()
		return cmd
	}
	m.toggleAgent(ag.Selected())
	m.refresh()
	return nil
}
