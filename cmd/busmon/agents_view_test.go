package main

import (
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/netbja/agent-bus-monitor/bus"
)

// The agents' strip (redesign build plan §6.1).

// stripAgents is one agent of each standing, two at work.
func stripAgents() map[string]*agentState {
	ago := func(d time.Duration) time.Time { return shellNow.Add(-d) }
	mk := func(state, msg string, f func(*agentState)) *agentState {
		a := &agentState{state: state, message: msg, stateAt: ago(6 * time.Minute), lastSeen: ago(time.Minute), registered: true, judgedAt: shellNow}
		if f != nil {
			f(a)
		}
		return a
	}
	gone := func(owes ...string) func(*agentState) {
		return func(a *agentState) {
			a.pane = "k/t2"
			a.host = hostFacts{termsRead: true}
			a.presence = presenceFacts{owesRead: true, rolesRead: true, owes: bus.Owes{Tasks: owes}}
		}
	}
	return map[string]*agentState{
		"coder": mk("working", "runs the suite", nil), "tester": mk("working", "reads", nil),
		"coder2": mk("idle", "nothing in hand", nil), "docs": mk("blocked", "needs the notes", nil),
		"kimi":    mk("idle", "waits for a diff", func(a *agentState) { a.held, a.heldUntil = true, shellNow.Add(time.Hour) }),
		"prompt":  mk("working", "reads a diff", func(a *agentState) { a.obsPrompt, a.obsAt, a.obsSince = true, shellNow, ago(time.Minute) }),
		"lost":    mk("idle", "bye", gone("fix-x (accepted)")),
		"stopped": mk("idle", "bye", gone()), "mute": mk("", "", nil),
	}
}

func stripShell(t *testing.T, w, h int, cache *busmonCache) Model {
	t.Helper()
	pinLocal(t)
	if cache == nil {
		cache = &busmonCache{Project: "agent-bus-monitor"}
	}
	cache.ChatOpen = new(bool) // closed: the strip has the whole width
	snap := shellFixture(shellNow)
	snap.pause, snap.agents, snap.pilot = nil, stripAgents(), ""
	return step(t, shellWith(t, w, h, shellConfig{cache: cache}, false), pollMsg{snap: snap, at: shellNow})
}

// agentRow is a row with X's columns.
func agentRow(icons, name string, a *agentState, pilot bool, tier Tier, width int, now time.Time) Line {
	l, _ := agentRowCell(icons, name, a, pilot, tier, width, now, true)
	return l
}

func screenLine(m Model, y int) string { return strings.Split(m.grid().plain(), "\n")[y] }

func listedAgents(m Model) (out []string) {
	for _, it := range m.lists.agents.items {
		if it.Selectable {
			out = append(out, it.Key)
		}
	}
	return out
}

func TestStandingOf(t *testing.T) {
	as := stripAgents()
	extra := func(name, state string, f func(*agentState)) {
		a := &agentState{state: state, message: "m", stateAt: shellNow, registered: true, judgedAt: shellNow}
		f(a)
		as[name] = a
	}
	extra("asks", "working", func(a *agentState) { a.openAsk = 1 })
	extra("paused", "idle", func(a *agentState) { a.paused = true })
	extra("paused-working", "working", func(a *agentState) { a.paused = true }) // a pause stops the wakes, not a turn
	extra("paused-blocked", "blocked", func(a *agentState) { a.paused = true })
	extra("paused-mute", "", func(a *agentState) { a.paused = true })
	extra("stuck", "", func(a *agentState) { *a = *stuckAgent(20 * time.Minute); a.state, a.message = "", "" })
	extra("done", "done", func(*agentState) {})
	extra("odd", "a-word-of-its-own", func(*agentState) {})
	extra("parked", "idle", func(a *agentState) {
		a.pane, a.host = "k/t2", hostFacts{termsRead: true}
		a.presence = presenceFacts{owesRead: true, rolesRead: true, parked: true}
	})
	for name, want := range map[string]struct {
		st  standing
		why string
	}{
		"coder": {standWorking, ""}, "coder2": {standFree, ""}, "done": {standFree, ""},
		"docs":   {standHeld, "blocked: needs the notes"},
		"kimi":   {standHeld, "no quota left, back at " + headerClock(shellNow.Add(time.Hour), shellNow)},
		"prompt": {standHeld, "waits at a prompt in its terminal"},
		"lost":   {standHeld, "no terminal, owns fix-x (accepted)"},
		"asks":   {standHeld, "waits for you: m"}, "paused": {standHeld, "the project is paused"},
		"paused-working": {standWorking, ""}, "paused-blocked": {standHeld, "blocked: m"}, "paused-mute": {standUnknown, ""},
		"stuck": {standHeld, "its terminal has not changed for 20m"},
		"mute":  {standUnknown, ""}, "odd": {standUnknown, ""}, // never free
		"stopped": {standOff, "no terminal, nothing waits for it"}, "parked": {standOff, "parked, work brings it back"},
	} {
		if st, why := standingOf(as[name], shellNow); st != want.st || why != want.why {
			t.Errorf("%s: %v %q, want %v %q", name, st, why, want.st, want.why)
		}
	}
	as["kimi"].heldUntil = time.Time{}
	if _, why := standingOf(as["kimi"], shellNow); why != "no quota left" {
		t.Errorf("no reset known: %q", why)
	}
}

// One line the first time; E: at work, all, one line. Held first, then working.
func TestAgentsViews(t *testing.T) {
	m := stripShell(t, 236, 60, &busmonCache{Project: "agent-bus-monitor"})
	held, work := []string{"docs", "kimi", "lost", "prompt"}, []string{"coder", "tester"}
	check := func(what string, rows ...string) {
		t.Helper()
		got := listedAgents(m)
		if len(got) != len(rows) {
			t.Errorf("%s: rows %v, want %v", what, got, rows)
			return
		}
		for _, part := range [][2]int{{0, 4}, {4, 6}} { // each standing's rows together
			if part[1] <= len(rows) {
				a, b := slices.Sorted(slices.Values(got[part[0]:part[1]])), slices.Sorted(slices.Values(rows[part[0]:part[1]]))
				if !slices.Equal(a, b) {
					t.Errorf("%s: rows %v, want %v", what, got, rows)
				}
			}
		}
	}
	first := screenLine(m, m.layout.Agents.Y)
	for _, want := range []string{"▸ Agents", "● 2 working", "1 free", "4 held", "1 not measured", "1 off", "docs: blocked: needs the notes", "E  one line  at work  all"} {
		if !strings.Contains(first, want) {
			t.Errorf("one line has no %q: %q", want, first)
		}
	}
	check("the first time")
	if m.layout.Agents.H != 1 {
		t.Errorf("one line takes %d rows", m.layout.Agents.H)
	}
	m = keys(t, m, 'E')
	check("E once", append(slices.Clone(held), work...)...)
	if l := screenLine(m, m.layout.Agents.Y); !strings.Contains(l, "▾ Agents") || strings.Contains(l, "docs") || !strings.Contains(l, "4 held") {
		t.Errorf("at work's line: %q", l)
	}
	if l := screenLine(m, m.layout.Agents.Y+m.layout.Agents.H); strings.TrimSpace(l) != "" {
		t.Errorf("no empty line under the rows: %q", l)
	}
	m = keys(t, m, 'E')
	if got := listedAgents(m); len(got) != 9 || !slices.Equal(got[6:], []string{"coder2", "mute", "stopped"}) {
		t.Errorf("all: %v, want the free, the not measured and the off last", got)
	}
	if m = keys(t, m, 'E'); screenLine(m, m.layout.Agents.Y) != first {
		t.Errorf("E three times: %q, was %q", screenLine(m, m.layout.Agents.Y), first)
	}
}

// The held who do not fit are counted, never dropped in silence.
func TestAgentsLineRoom(t *testing.T) {
	for _, w := range []int{80, 100, 130, 180, 236} {
		m := stripShell(t, w, 45, nil)
		l := screenLine(m, m.layout.Agents.Y)
		if !strings.Contains(l, "E  one line  at work  all") || !strings.Contains(l, "Agents") {
			t.Errorf("%d columns: the views are cut: %q", w, l)
		}
		if w >= 130 && !strings.Contains(l, "+") && strings.Count(l, ": ") < 4 {
			t.Errorf("%d columns: held agents left out unsaid: %q", w, l)
		}
		for _, sign := range []string{"● 2", "4", "1"} {
			if !strings.Contains(l, sign) {
				t.Errorf("%d columns: no %q: %q", w, sign, l)
			}
		}
	}
}

// The view is kept in the local file, on every tab; an unknown word is one line.
func TestAgentsViewRemembered(t *testing.T) {
	path := filepath.Join(t.TempDir(), "p.json")
	cache := &busmonCache{Project: "agent-bus-monitor"}
	m := stripShell(t, 236, 60, cache)
	m.cfg.cachePath = path
	m, cmd := pressCmd(t, m, 'E')
	m = run(t, m, cmd) // the key alone writes the file
	for _, tab := range []rune{'2', '3', '1'} {
		if m = keys(t, m, tab); m.ui.agentsView != agentsWork || len(listedAgents(m)) != 6 {
			t.Errorf("tab %c: view %v rows %v", tab, m.ui.agentsView, listedAgents(m))
		}
	}
	got, err := loadBusmonCache(path, "agent-bus-monitor")
	if err != nil {
		t.Fatal(err)
	}
	if n := stripShell(t, 236, 60, got); n.ui.agentsView != agentsWork {
		t.Errorf("started again: view %v", n.ui.agentsView)
	}
	if n := stripShell(t, 236, 60, &busmonCache{Project: "agent-bus-monitor", AgentsView: "sideways"}); n.ui.agentsView != agentsLine {
		t.Errorf("an unknown view: %v", n.ui.agentsView)
	}
}

// A click on a view's word picks it and leaves the focus; on the line itself it
// opens the rows, on ▾ Agents it closes them.
func TestAgentsViewClicks(t *testing.T) {
	m := stripShell(t, 236, 60, nil)
	at := func(word string) int {
		l := screenLine(m, m.layout.Agents.Y)
		return Width(l[:strings.LastIndex(l, word)])
	}
	y := m.layout.Agents.Y
	for _, c := range []struct {
		word string
		view agentsView
	}{{"all", agentsAll}, {"at work", agentsWork}, {"one line", agentsLine}} {
		if m = clickAt(t, m, at(c.word), y); m.ui.agentsView != c.view || m.ui.focus != PanelNow {
			t.Errorf("a click on %q: view %v focus %v", c.word, m.ui.agentsView, m.ui.focus)
		}
	}
	if m = clickAt(t, m, at("held"), y); m.ui.agentsView != agentsWork || m.ui.focus != PanelAgents {
		t.Errorf("a click on the line: view %v focus %v", m.ui.agentsView, m.ui.focus)
	}
	if m = clickAt(t, m, at("X more"), y); !m.ui.agentsMore {
		t.Error("a click on X more adds nothing")
	}
	if m = clickAt(t, m, at("Agents"), y); m.ui.agentsView != agentsLine {
		t.Errorf("a click on ▾ Agents: view %v", m.ui.agentsView)
	}
}

// X adds five columns to the rows, and takes them away; on one line nothing.
func TestAgentsMore(t *testing.T) {
	m := stripShell(t, 236, 60, nil)
	if m = keys(t, m, 'X'); m.ui.agentsMore {
		t.Error("X on one line changed the rows it does not show")
	}
	m = keys(t, m, 'E')
	before := m.grid().plain()
	if m.lists.agents.header != nil {
		t.Errorf("columns named before X: %q", m.lists.agents.header.text())
	}
	m = keys(t, m, 'X')
	head := screenLine(m, m.layout.Agents.Y+1)
	for _, h := range []string{"agent", "state", "context", "since", "client", "waiting", "memory", "cpu", "flags", "doing"} {
		if !strings.Contains(head, h) {
			t.Errorf("no column %q: %q", h, head)
		}
	}
	if m = keys(t, m, 'X'); m.grid().plain() != before {
		t.Error("X twice does not give back the same screen")
	}
	for _, w := range []int{80, 100, 120} { // nothing past the edge, every column named
		m = keys(t, stripShell(t, w, 45, nil), 'E', 'X')
		if head := screenLine(m, m.layout.Agents.Y+1); !strings.Contains(head, "cpu") || !strings.Contains(head, "flags") || Width(head) > w {
			t.Errorf("%d columns: %q", w, head)
		}
	}
}

// The context: ten cells, then the figure; not measured is ? and no cell.
func TestAgentContextCell(t *testing.T) {
	alert := 50.0
	a := stripAgents()["coder"]
	a.ctxFill = &bus.ContextFill{Pct: 37, Session: "s", ObservedAt: shellNow.UnixMilli(), At: shellNow.UnixMilli(), Alert: &alert}
	bar := 0
	for _, s := range ctxGauge(37, 50) {
		bar += Width(s.Text)
	}
	if bar != 10 {
		t.Errorf("the bar has %d cells", bar)
	}
	if row := agentRow(iconsOff, "coder", a, false, TierWide, 160, shellNow).text(); !strings.Contains(row, "  37%") {
		t.Errorf("no figure: %q", row)
	}
	a.ctxFill = nil
	if row := agentRow(iconsOff, "coder", a, false, TierWide, 160, shellNow).text(); strings.Contains(row, "%") || !strings.Contains(row, "  ?  ") {
		t.Errorf("not measured: %q", row)
	}
}

// Up from the page's first row goes to the last agent, down from there back;
// the tabs and one line too. Enter opens under the row, v its page, Esc closes.
func TestUpToTheAgents(t *testing.T) {
	for _, tab := range []rune{'1', '2', '3'} {
		m := keys(t, stripShell(t, 236, 60, nil), 'E', tab)
		page := m.ui.focus
		m = keys(t, m, 'g')
		sel := m.lists.of(page).Selected()
		if m.ui.focus != page {
			t.Fatalf("tab %c: g left the page", tab)
		}
		m = keys(t, m, kUp)
		rows := listedAgents(m)
		if m.ui.focus != PanelAgents || m.lists.agents.Selected() != rows[len(rows)-1] {
			t.Errorf("tab %c: up: focus %v on %q, want %q", tab, m.ui.focus, m.lists.agents.Selected(), rows[len(rows)-1])
		}
		if m = keys(t, m, kDown); m.ui.focus != page || m.lists.of(page).Selected() != sel {
			t.Errorf("tab %c: down: focus %v on %q, want %q", tab, m.ui.focus, m.lists.of(page).Selected(), sel)
		}
	}
	m := keys(t, stripShell(t, 236, 60, nil), 'g', kUp)
	if m.ui.focus != PanelAgents || m.lists.agents.Selected() != "" {
		t.Fatalf("up to one line: focus %v on %q", m.ui.focus, m.lists.agents.Selected())
	}
	for _, k := range []rune{'d', 't', 'y'} { // no row is drawn: nothing to act on
		if n, cmd := pressCmd(t, m, k); cmd != nil || n.ui.dialog != nil {
			t.Errorf("%c on one line acts on a hidden agent", k)
		}
	}
	if m = keys(t, m, kEnter); m.ui.agentsView != agentsWork || m.lists.agents.Selected() == "" || m.rd.open() {
		t.Errorf("enter on the line: view %v selected %q", m.ui.agentsView, m.lists.agents.Selected())
	}
	m = keys(t, stripShell(t, 236, 60, nil), 'E')
	m.snap.planState = goldenPlan()
	if m = keys(t, m, 'p', 'g', kUp); !m.ui.planFull || m.ui.focus != PanelPlan {
		t.Errorf("up on the Plan full screen: full %v focus %v, want it to stay", m.ui.planFull, m.ui.focus)
	}
}

func TestAgentOpensInPlace(t *testing.T) {
	build := func() Model { return keys(t, stripShell(t, 236, 60, nil), 'E', 'g', kUp) } // each case its own: a list is shared by a model's copies
	m := build()
	sel := m.lists.agents.Selected()
	y := m.layout.Agents.Y + 1 + m.lists.agents.index(sel)
	row := screenLine(m, y)
	opened := func() Model { return keys(t, build(), kEnter) }
	m = opened()
	if m.rd.open() || m.ui.agentOpen != sel || screenLine(m, y) != row {
		t.Fatalf("enter: open %q, row %q was %q", m.ui.agentOpen, screenLine(m, y), row)
	}
	under := screenLine(m, y+1) + "\n" + screenLine(m, y+2)
	for _, want := range []string{"In this state for 6m", "t  See its terminal", "w  Write to it", "v  Its whole page"} {
		if !strings.Contains(under, want) {
			t.Errorf("under %s no %q:\n%s", sel, want, under)
		}
	}
	if n := keys(t, opened(), kEsc); n.ui.agentOpen != "" || n.ui.focus != PanelAgents || n.lists.agents.Selected() != sel {
		t.Errorf("esc: open %q focus %v on %q", n.ui.agentOpen, n.ui.focus, n.lists.agents.Selected())
	}
	if n := keys(t, opened(), kEnter); n.ui.agentOpen != "" || n.rd.open() {
		t.Error("enter again does not close it")
	}
	if n := keys(t, opened(), kUp); n.ui.agentOpen != "" || n.lists.agents.Selected() == sel {
		t.Error("the selection moved and the agent stayed open")
	}
	if n := keys(t, opened(), kDown); n.ui.agentOpen != "" || n.ui.focus != PanelNow {
		t.Error("down from the last one, open, does not go back to the page")
	}
	n := keys(t, opened(), 'v')
	if !n.rd.open() || n.rd.top().kind != ovAgent || n.rd.top().key != sel {
		t.Error("v does not open its page")
	} else if n = keys(t, n, 'p'); n.rd.top().key == sel {
		t.Error("p on the page does not step to the row above")
	}
	if n := keys(t, opened(), 'w'); n.ui.compose == nil || n.ui.compose.recipient() != sel {
		t.Errorf("w does not write to %s", sel)
	}
	// it leaves "at work" while open: its row stays until it is closed
	snap := shellFixture(shellNow)
	snap.pause, snap.agents, snap.pilot = nil, stripAgents(), ""
	snap.agents[sel].state = "idle"
	n = step(t, opened(), pollMsg{snap: snap, at: shellNow})
	if n.ui.agentOpen != sel || !slices.Contains(listedAgents(n), sel) {
		t.Errorf("%s turned free while open: open %q rows %v", sel, n.ui.agentOpen, listedAgents(n))
	}
	if n = keys(t, n, kEsc); slices.Contains(listedAgents(n), sel) {
		t.Errorf("%s is free and closed, still at work: %v", sel, listedAgents(n))
	}
	delete(snap.agents, sel)
	if n = step(t, opened(), pollMsg{snap: snap, at: shellNow}); n.ui.agentOpen != "" {
		t.Errorf("%s is gone and still open", sel)
	}
}

// One click opens an agent, one more closes it; its buttons act on it alone.
func TestAgentClickOpens(t *testing.T) {
	name, y := "", 0
	open := func() Model { // each case its own: a list is shared by a model's copies
		t.Helper()
		m := keys(t, stripShell(t, 236, 60, nil), 'E')
		name, y = listedAgents(m)[1], m.layout.Agents.Y+2
		if m = clickAt(t, m, 8, y); m.ui.agentOpen != name || m.ui.focus != PanelAgents {
			t.Fatalf("a click opens %q, want %q", m.ui.agentOpen, name)
		}
		return m
	}
	press := func(word string, dx int) Model {
		t.Helper()
		m := open()
		l := screenLine(m, y+2)
		at := strings.Index(l, word)
		if at < 0 {
			t.Fatalf("no %q in %q", word, l)
		}
		return clickAt(t, m, Width(l[:at])+dx, y+2)
	}
	if n := press("Write to it", 0); n.ui.compose == nil || n.ui.compose.recipient() != name {
		t.Error("a click on Write to it opens nothing")
	}
	if n := press("Its whole page", 0); !n.rd.open() || n.rd.top().key != name {
		t.Error("a click on Its whole page opens nothing")
	}
	if n := press("Its whole page", 40); n.ui.agentOpen != name || n.rd.open() {
		t.Error("a click beside the buttons acts")
	}
	if n := clickAt(t, open(), 8, y); n.ui.agentOpen != "" {
		t.Error("a second click does not close it")
	}
}

// An agent with no terminal says so; it offers none.
func TestAgentWithNoTerminal(t *testing.T) {
	m := keys(t, stripShell(t, 236, 60, nil), 'E')
	i := slices.Index(listedAgents(m), "lost")
	y := m.layout.Agents.Y + 1 + i
	if l := screenLine(m, y); !strings.Contains(l, "! lost") || !strings.Contains(l, "held") || !strings.Contains(l, "no terminal") {
		t.Errorf("its row: %q", l)
	}
	m = clickAt(t, m, 8, y)
	if l := screenLine(m, y+2); strings.Contains(l, "See its terminal") || !strings.Contains(l, "It has no terminal") {
		t.Errorf("opened: %q", l)
	}
}

// The opened agent at the list's end stays whole in a strip too short for all.
func TestOpenedAgentInView(t *testing.T) {
	m := keys(t, stripShell(t, 120, 30, nil), 'E', 'E', 'g', kUp, kEnter)
	if txt := m.grid().plain(); !strings.Contains(txt, "Write to it") {
		t.Errorf("its buttons are out of view:\n%s", txt)
	}
}

// A short screen keeps the page: the rows give way, then the strip is its line.
func TestAgentsOnAShortScreen(t *testing.T) {
	for h := 8; h <= 45; h++ {
		a, b := stripShell(t, 120, h, nil), keys(t, stripShell(t, 120, h, nil), 'E', 'E')
		if a.layout.Tier != b.layout.Tier {
			t.Errorf("120x%d: the view changes the tier, %v then %v", h, a.layout.Tier, b.layout.Tier)
		}
		if b.layout.Tier == TierNarrow || b.layout.Tier == TierTooSmall {
			continue
		}
		if l := b.layout.Lower; l.H < minShellLowerMed || l.Y+l.H != b.layout.Input.Y {
			t.Errorf("120x%d: the page has %+v", h, l)
		}
	}
}

// Narrow keeps its tab 4, every agent; E says why it does nothing there.
func TestAgentsNarrowTab(t *testing.T) {
	m := keys(t, stripShell(t, 60, 30, nil), '4')
	if got := listedAgents(m); len(got) != 9 {
		t.Errorf("tab 4 has %v", got)
	}
	if n := keys(t, m, 'E'); n.ui.agentsView != agentsLine || n.ui.flash == "" {
		t.Errorf("E on a narrow screen: view %v, says %q", n.ui.agentsView, n.ui.flash)
	}
	if n := keys(t, m, kEnter); !n.rd.open() {
		t.Error("enter on tab 4 opens no page")
	}
	if n := step(t, m, tea.WindowSizeMsg{Width: 236, Height: 60}); n.layout.Agents.H != 1 {
		t.Errorf("wide again: the strip takes %d rows, want its line", n.layout.Agents.H)
	}
}

// Without colour the view picked and the standings still show.
func TestAgentsViewWithoutColour(t *testing.T) {
	withPalette(t, "dark", true, 1)
	m := keys(t, stripShell(t, 236, 60, nil), 'E')
	picked := 0
	for _, s := range m.lists.agents.title {
		if s.Pill {
			picked++
			if strings.TrimSpace(s.Text) != "at work" {
				t.Errorf("picked %q", s.Text)
			}
		}
	}
	if picked != 1 {
		t.Errorf("%d words picked", picked)
	}
	for _, want := range []string{"! docs", "● coder"} {
		if !strings.Contains(m.grid().plain(), want) {
			t.Errorf("no %q", want)
		}
	}
}

// At 80 columns an opened agent keeps its three buttons whole, where a click
// presses them; the head counts agents, not the lines under the opened one.
func TestOpenedAgentAt80Columns(t *testing.T) {
	open := func(w int, more ...any) Model {
		return keys(t, stripShell(t, w, 24, nil), append(more, 'g', kUp, kEnter)...)
	}
	m := open(80, 'E')
	line := -1
	for y, l := range strings.Split(m.grid().plain(), "\n") {
		if strings.Contains(l, " t  See its terminal    w  Write to it    v  Its whole page ") {
			line = y
		}
	}
	if line < 0 {
		t.Fatalf("a button is cut:\n%s", m.grid().plain())
	}
	l := screenLine(m, line)
	if n := clickAt(t, m, Width(l[:strings.Index(l, "Its whole")]), line); !n.rd.open() || n.rd.top().key != m.ui.agentOpen {
		t.Error("a click on the page's button does not open it")
	}
	m = open(130, 'E', 'E')
	total := len(listedAgents(m))
	if head := screenLine(m, m.layout.Agents.Y); !strings.Contains(head, fmt.Sprintf("-%d of %d ", total, total)) {
		t.Errorf("the last of %d agents is open, head %q", total, head)
	}
}

// Up from the Queue's first row goes to the columns, as before; w on an agent that is not
// opened keeps its meaning: the open question, else master.
func TestAgentsKeysLeaveTheRestAlone(t *testing.T) {
	m := keys(t, queueShell(t, 160, 45, nil), 'E', 'Q')
	if !m.ui.now.qFocus {
		t.Fatal("Q does not focus the Queue")
	}
	if m = keys(t, m, kUp); m.ui.focus != PanelNow {
		t.Errorf("up in the Queue: focus %v", m.ui.focus)
	}
	m = stripShell(t, 236, 60, nil)
	m.snap.asks = nil
	m = keys(t, m, 'E', 'g', kUp, 'w')
	if m.ui.compose == nil || m.ui.compose.recipient() != "master" {
		t.Errorf("w on an agent not opened: compose %v", m.ui.compose != nil)
	}
}
