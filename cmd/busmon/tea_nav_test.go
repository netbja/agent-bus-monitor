package main

import (
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/netbja/agent-bus-monitor/bus"
	"github.com/netbja/agent-bus-monitor/plan"
)

// press sends one key press: a rune, or a named key.
func keys(t testing.TB, m Model, keys ...any) Model {
	t.Helper()
	for _, k := range keys {
		switch k := k.(type) {
		case rune:
			m = step(t, m, tea.KeyPressMsg(tea.Key{Code: k, Text: string(k)}))
		case tea.Key:
			m = step(t, m, tea.KeyPressMsg(k))
		default:
			t.Fatalf("press %T", k)
		}
	}
	return m
}

var (
	kTab      = tea.Key{Code: tea.KeyTab}
	kBacktab  = tea.Key{Code: tea.KeyTab, Mod: tea.ModShift}
	kDown     = tea.Key{Code: tea.KeyDown}
	kUp       = tea.Key{Code: tea.KeyUp}
	kEnter    = tea.Key{Code: tea.KeyEnter}
	kEsc      = tea.Key{Code: tea.KeyEscape}
	kEnd      = tea.Key{Code: tea.KeyEnd}
	kBackspce = tea.Key{Code: tea.KeyBackspace}
)

func clickAt(t testing.TB, m Model, x, y int) Model {
	t.Helper()
	return step(t, m, tea.MouseClickMsg{X: x, Y: y, Button: tea.MouseLeft})
}

func wheelAt(t testing.TB, m Model, x, y int, up bool) Model {
	t.Helper()
	b := tea.MouseWheelDown
	if up {
		b = tea.MouseWheelUp
	}
	return step(t, m, tea.MouseWheelMsg{X: x, Y: y, Button: b})
}

// inside is a cell inside a panel's frame, on its first data row.
func inPanel(m Model, p PanelID) (x, y int) {
	r := m.layout.rect(p)
	return r.X + r.W/2, r.Y + r.H/2
}

func TestShellFocusCycle(t *testing.T) {
	pinLocal(t)
	m := fixtureShell(t, 140, 40)
	var got []PanelID
	for i := 0; i < 4; i++ {
		got = append(got, m.ui.focus)
		m = keys(t, m, kTab)
	}
	// Now first, the focus at start, then the frames in order (busmon-kanban,
	// kanban-5); never the release list, V's overlay (r7 §B10.6)
	if want := []PanelID{PanelNow, PanelPlan, PanelActivity, PanelAgents}; !slices.Equal(got, want) {
		t.Fatalf("wide tab order %v, want %v", got, want)
	}
	if m = keys(t, m, kBacktab); m.ui.focus != PanelAgents { // from Now
		t.Fatalf("shift-tab: focus %d", m.ui.focus)
	}
	// Narrow: Tab walks the four views from Now, the focus at start; the
	// view follows the focus.
	n := fixtureShell(t, 60, 20)
	got = nil
	for i := 0; i <= len(narrowPanels); i++ {
		got = append(got, n.layout.Active)
		n = keys(t, n, kTab)
	}
	if want := append(slices.Clone(narrowPanels), PanelNow); !slices.Equal(got, want) {
		t.Fatalf("narrow views %v, want %v", got, want)
	}
}

func TestShellTabs(t *testing.T) {
	pinLocal(t)
	for _, size := range [][2]int{{140, 40}, {80, 24}} {
		m := fixtureShell(t, size[0], size[1])
		for i, want := range lowerTabs {
			m = keys(t, m, rune('1'+i))
			if m.ui.focus != want || m.layout.Active != want || m.layout.Lower.H == 0 {
				t.Fatalf("%v: key %d: focus %d, active %d", size, i+1, m.ui.focus, m.layout.Active)
			}
		}
		// The focus can leave the tabbed panel; its tab stays. From 130
		// columns the Plan's Releases column is next (plan-tab-r3 item 5).
		if m.layout.Side.W > 0 {
			if m = keys(t, m, kTab); m.ui.focus != PanelReleases {
				t.Fatalf("%v: tab from the Plan: focus %d", size, m.ui.focus)
			}
		}
		m = keys(t, m, kTab)
		if m.ui.focus != PanelAgents || m.layout.Active != lowerTabs[len(lowerTabs)-1] {
			t.Fatalf("%v: after tab: focus %d, active %d", size, m.ui.focus, m.layout.Active)
		}
	}
	n := fixtureShell(t, 60, 20)
	for i, want := range narrowPanels {
		if n = keys(t, n, rune('1'+i)); n.layout.Active != want {
			t.Fatalf("narrow key %d: view %d, want %d", i+1, n.layout.Active, want)
		}
	}
}

// A selected row stays selected by its key when a poll reorders the rows.
func TestShellKeyedSelection(t *testing.T) {
	pinLocal(t)
	m := unfoldAgents(fixtureShell(t, 140, 60))
	m = keys(t, m, kBacktab, kDown, kDown) // Agents, the third row
	sel := m.lists.agents.Selected()
	if sel == "" || sel == m.lists.agents.items[0].Key {
		t.Fatalf("selection %q", sel)
	}
	snap := shellFixture(shellNow)
	for _, a := range snap.agents {
		a.judgedAt = shellNow
	}
	snap.agents[sel].state, snap.agents[sel].openAsk = "waiting", 1 // it moves to the top group
	m = step(t, m, pollMsg{snap: snap, at: shellNow.Add(time.Second)})
	if got := m.lists.agents.Selected(); got != sel {
		t.Fatalf("after the poll the selection is %q, want %q", got, sel)
	}
	if i := m.lists.agents.index(sel); i < 0 || m.lists.agents.items[i].Key != sel {
		t.Fatalf("selected key not in the rows")
	}
}

// Until the person moves in Agents, its selection follows the top row; a
// key, a wheel or a click there stops that.
func TestShellAgentsPinning(t *testing.T) {
	pinLocal(t)
	for name, touch := range map[string]func(Model) Model{
		"key":   func(m Model) Model { return keys(t, m, kBacktab, kDown) },
		"wheel": func(m Model) Model { x, y := inPanel(m, PanelAgents); return wheelAt(t, m, x, y, false) },
		"click": func(m Model) Model { x, y := inPanel(m, PanelAgents); return clickAt(t, m, x, y) },
	} {
		m := unfoldAgents(fixtureShell(t, 140, 60))
		top := m.lists.agents.Selected()
		if top != m.lists.agents.items[0].Key {
			t.Fatalf("%s: untouched selection %q is not the top row", name, top)
		}
		m = touch(m)
		if !m.ui.agentsTouched {
			t.Fatalf("%s: agents not marked touched", name)
		}
		m.lists.agents.Select("docs")
		m = step(t, m, pollMsg{snap: m.snap, at: shellNow})
		if got := m.lists.agents.Selected(); got != "docs" {
			t.Errorf("%s: the poll moved the selection to %q", name, got)
		}
	}
}

// A Tab or a tab digit that only passes through Agents leaves the pinning:
// only a movement, a wheel or a click there is the person's choice.
func TestShellAgentsPinningIgnoresPassingKeys(t *testing.T) {
	pinLocal(t)
	m := fixtureShell(t, 140, 60)
	m = keys(t, m, kBacktab, kTab, kBacktab, '2', kBacktab, kBacktab, 'a', 'a')
	if m.ui.focus != PanelAgents {
		t.Fatalf("focus %d, want Agents", m.ui.focus)
	}
	if m.ui.agentsTouched {
		t.Fatal("passing through Agents marked it touched")
	}
}

// Activity follows the bottom; selecting keeps it live; f pauses it and new
// lines are counted, not shown; a wheel-up leaves it; End resumes.
func TestShellActivityTail(t *testing.T) {
	pinLocal(t)
	m := fixtureShell(t, 140, 40)
	more := func(m Model, n int, from time.Duration) Model {
		var evs []bus.Event
		for i := 0; i < n; i++ {
			evs = append(evs, bus.Event{ID: fmt.Sprintf("%d-0", shellNow.Add(from+time.Duration(i)*time.Second).UnixMilli()),
				Kind: "notify", From: "x", Message: fmt.Sprintf("line %d", i)})
		}
		return step(t, m, tailMsg{events: evs})
	}
	m = more(m, 40, time.Second)
	act := &m.lists.activity
	if !act.Live() || act.top != len(act.items)-act.rows() {
		t.Fatalf("not following the bottom: top %d of %d (%d rows)", act.top, len(act.items), act.rows())
	}
	m = keys(t, m, '1', '3', kUp) // Activity, a line selected
	if !m.lists.activity.Live() {
		t.Fatal("selecting a line left live")
	}
	ax, ay := inPanel(m, PanelActivity)
	m = wheelAt(t, m, ax, ay, true) // a wheel-up pauses (f is the filter now, palette spec §8.2)
	top := m.lists.activity.top
	m = more(m, 5, time.Minute)
	if m.lists.activity.Live() || m.lists.activity.top != top || m.ui.pause.New() != 5 {
		t.Fatalf("paused: live %v, top %d (was %d), new %d", m.lists.activity.Live(), m.lists.activity.top, top, m.ui.pause.New())
	}
	if !strings.Contains(m.grid().plain(), "5 new") {
		t.Error("the frame does not count the new lines")
	}
	m = keys(t, m, kEnd)
	if !m.lists.activity.Live() || m.ui.pause.Paused() {
		t.Fatal("end did not resume")
	}
	x, y := inPanel(m, PanelActivity)
	if m = wheelAt(t, m, x, y, true); m.lists.activity.Live() {
		t.Fatal("a wheel-up kept live")
	}
	m = keys(t, m, 'G')
	if !m.lists.activity.Live() {
		t.Fatal("G did not resume")
	}
	// A click on a line keeps it live.
	if m = clickAt(t, m, x, y); !m.lists.activity.Live() || m.lists.activity.Selected() == "" {
		t.Fatal("a click left live or selected nothing")
	}
}

// a shows and hides the dormant agents; @all never reaches a dormant one,
// the completions follow a.
func TestShellShowAllDormant(t *testing.T) {
	pinLocal(t)
	m := unfoldAgents(fixtureShell(t, 140, 60))
	listed := func(m Model) bool { return m.lists.agents.index("security") >= 0 }
	if listed(m) {
		t.Fatal("a dormant agent is listed")
	}
	m = keys(t, m, kBacktab, 'a')
	if !listed(m) || !m.ui.showAll {
		t.Fatal("a did not show the dormant agent")
	}
	if slices.Contains(agentNamesOf(m.snap.agents, m.snap.pilot, m.cfg.self, false, m.now), "security") {
		t.Error("@all reaches a dormant agent")
	}
	if !slices.Contains(agentNamesOf(m.snap.agents, m.snap.pilot, m.cfg.self, m.ui.showAll, m.now), "security") {
		t.Error("the completions do not follow a")
	}
	if m = keys(t, m, 'a'); listed(m) {
		t.Fatal("a did not hide it again")
	}
}

// f edits the filter in the input line, Enter applies it to Activity, Esc
// clears it after the selection and the pause.
func TestShellFilter(t *testing.T) {
	pinLocal(t)
	m := fixtureShell(t, 140, 40)
	m = keys(t, m, '3', 'f') // Activity's filter (the focus starts on Now since For you went, busmon-future §4.3)
	if m.mode() != ModeFilter || m.ui.focus != PanelActivity || m.layout.Input.H == 0 {
		t.Fatalf("f : mode %d focus %d", m.mode(), m.ui.focus)
	}
	m = keys(t, m, '@', 'c', 'o', 'd', 'e', 'r', 'x', kBackspce)
	if !strings.Contains(m.grid().rowText(m.layout.Input.Y), "filter"+GlyphPrompt+" @coder") {
		t.Fatalf("input row: %q", m.grid().rowText(m.layout.Input.Y))
	}
	m = keys(t, m, kEnter)
	if m.mode() != ModeShell || m.ui.filter.raw != "@coder" || len(m.lists.activity.items) == 0 {
		t.Fatalf("after enter: mode %d filter %q", m.mode(), m.ui.filter.raw)
	}
	for _, it := range m.lists.activity.items {
		if !strings.Contains(strings.ToLower(it.Line.text()), "coder") {
			t.Errorf("filtered row without coder: %q", it.Line.text())
		}
	}
	m = keys(t, m, kUp)
	fx, fy := inPanel(m, PanelActivity)
	m = keys(t, wheelAt(t, m, fx, fy, true), kEsc) // a selection, a pause (wheel up): Esc clears the selection first
	if m.lists.activity.Selected() != "" || m.ui.filter.empty() {
		t.Fatal("esc did not clear the selection first")
	}
	m = keys(t, m, kEsc) // then the pause
	if !m.lists.activity.Live() || m.ui.filter.empty() {
		t.Fatal("esc did not resume second")
	}
	if m = keys(t, m, kEsc); !m.ui.filter.empty() {
		t.Fatal("esc did not clear the filter third")
	}
	// Esc while editing cancels the edit and keeps the applied filter.
	m = keys(t, m, 'f', 'x', kEsc)
	if m.mode() != ModeShell || !m.ui.filter.empty() {
		t.Fatal("esc in the filter line applied it")
	}
}

// u opens the next unread entry, wrapping (dev-review §C 3): the
// dispatcher's notice has no chat, so its page; master's question is in
// master's chat. Activity keeps its selection and the focus stays.
func TestShellNextUnread(t *testing.T) {
	pinLocal(t)
	m := fixtureShell(t, 140, 40)
	var unread []bus.Event
	for _, fl := range m.feed.feed {
		if fl.mark == markUnread {
			unread = append(unread, fl.ev)
		}
	}
	if len(unread) != 2 || unread[0].Kind != "notify" || unread[1].Type != bus.CmdAsk {
		t.Fatalf("fixture: unread %+v", unread)
	}
	sel, focus := m.lists.activity.Selected(), m.ui.focus
	for i := range 3 {
		m = keys(t, m, 'u')
		if i == 1 {
			if c := m.ui.compose; c == nil || c.recipient() != "master" || !strings.Contains(screen(m), unread[1].Message) {
				t.Fatalf("u %d: not master's chat on its question:\n%s", i, screen(m))
			}
			m = closeChat(t, m)
			continue
		}
		if top := m.rd.top(); m.ui.compose != nil || top == nil || top.ev.ID != unread[0].ID {
			t.Fatalf("u %d opened %+v, want the notice's page", i, top)
		}
		m = keys(t, m, kEsc)
		m.markUnreadID(unread[0].ID) // its page read it: unread again for the wrap
		m.refresh()
	}
	if m.lists.activity.Selected() != sel || m.ui.focus != focus {
		t.Errorf("u moved Activity's selection or the focus")
	}
}

// The wheel scrolls the list under the pointer three rows, in every zone,
// without moving the focus.
func TestShellWheelScrollsEveryZone(t *testing.T) {
	pinLocal(t)
	for _, tab := range lowerTabs {
		for _, p := range []PanelID{PanelAgents, tab} { // For you is gone (busmon-future §4.3)
			m := hostileShell(t, 120, 30, false)
			m = keys(t, m, rune('1'+slices.Index(lowerTabs, tab)))
			m.ui.focus = PanelAgents
			m = unfoldAgents(m)
			for n, a := range m.snap.agents { // gates (the person's) and threads enough to scroll For you and Requests
				a.gates = map[string]string{"g1-" + n: m.snap.person + "|y", "g2-" + n: m.snap.person + "|y"} // gates the person opened
			}
			// and a plan long enough to scroll the Plan tab
			ps := planState{loaded: true, file: plan.File{Plan: "p", Goal: "g"}}
			for i := 0; i < 30; i++ {
				task := plan.Task{ID: fmt.Sprintf("t%02d", i), Title: "task", Owner: "coder"}
				ps.file.Tasks = append(ps.file.Tasks, task)
				ps.rows = append(ps.rows, plan.Row{Task: task, State: plan.InProgress})
			}
			m.snap.planState = ps
			for i := 0; i < 30; i++ { // tasks enough to scroll the Board: a gate alone is master's chat's card (board-redesign §3.1)
				m.snap.requests = append(m.snap.requests, tracked(fmt.Sprintf("w%02d", i), "accepted", "coder", shellNow.Add(-time.Hour)))
			}
			for i := 0; i < 30; i++ {
				m.snap.cmdHistory = append(m.snap.cmdHistory, bus.Event{Kind: "cmd", ID: fmt.Sprintf("%d-%d", shellNow.Add(-time.Minute).UnixMilli(), i),
					Type: "directive", From: "a00", Target: fmt.Sprintf("t%02d", i), Message: "t"})
			}
			m.refresh()
			for _, it := range m.board.Cols[boardInProgress] { // the 30 tasks are one group card: unfolded, the Board scrolls (the queued ones are the Queue's, board-v3-plan §4)
				if it.group() {
					m.ui.now.open = map[string]bool{boardGroupKey(it): true}
				}
			}
			m.refresh()
			l := m.lists.of(p)
			if l.top = 0; len(l.items) <= l.rows()+3 {
				t.Fatalf("panel %d has too few rows to scroll: %d", p, len(l.items))
			}
			l.SetTail(false)
			x, y := inPanel(m, p)
			m = wheelAt(t, m, x, y, false)
			if got := m.lists.of(p).top; got != 3 {
				t.Errorf("tab %d, panel %d: wheel-down top %d, want 3", tab, p, got)
			}
			if m = wheelAt(t, m, x, y, true); m.lists.of(p).top != 0 {
				t.Errorf("tab %d, panel %d: wheel-up top %d, want 0", tab, p, m.lists.of(p).top)
			}
			if m.ui.focus != PanelAgents {
				t.Errorf("the wheel moved the focus to %d", m.ui.focus)
			}
		}
	}
}

// A click selects a row, focusing its panel; a click on the selected row
// opens it; a click on the scrollbar column pages towards it.
func TestShellClickSelectsOpensAndPages(t *testing.T) {
	pinLocal(t)
	m := hostileShell(t, 120, 30, false)
	m = keys(t, m, '3') // Activity: many rows
	m.ui.focus = PanelAgents // the click moves the focus to Activity
	m.refresh()
	r := m.layout.Lower
	act := &m.lists.activity
	_, iy, _, _ := act.inner()
	row := iy + 1
	for act.items[act.top+row-iy].Key == "" || !act.items[act.top+row-iy].Selectable { // a line, not a day separator
		row++
	}
	m = clickAt(t, m, r.X+5, row)
	key := act.items[act.top+row-iy].Key
	if m.ui.focus != PanelActivity || act.Selected() != key {
		t.Fatalf("click: focus %d, selected %q, want %q", m.ui.focus, act.Selected(), key)
	}
	if m = clickAt(t, m, r.X+5, row); m.ui.expanded != key {
		t.Fatalf("a click on the selected row did not open it in place: expanded %q", m.ui.expanded)
	}
	m = keys(t, m, kEsc, kEsc)
	top := act.top // the newest rows: a click high on the scrollbar pages up towards it
	if top == 0 {
		t.Fatalf("the fixture does not scroll: %d items", len(act.items))
	}
	if m = clickAt(t, m, r.X+r.W-1, iy+1); act.top >= top {
		t.Fatalf("a click high on the scrollbar did not page up: top %d, was %d", act.top, top)
	}
}

// A click on a tab label focuses that tab; on a frame's title row, its panel;
// on the narrow tab bar, that view.
func TestShellClickTabsAndTitles(t *testing.T) {
	pinLocal(t)
	m := unfoldAgents(fixtureShell(t, 140, 40))
	r := m.layout.Lower
	x := r.X + 3
	for i, s := range tabLabels(lowerTabs, m.layout.Active, r.W-4, nil) {
		want := lowerTabs[i]
		r = m.layout.Lower // where the frame is now
		if m = clickAt(t, m, x+1, r.Y); m.ui.focus != want || m.layout.Active != want {
			t.Fatalf("click on %q: focus %d", s, m.ui.focus)
		}
		x += Width(s)
	}
	for _, p := range []PanelID{PanelAgents} {
		r := m.layout.rect(p)
		if m = clickAt(t, m, r.X+4, r.Y); m.ui.focus != p {
			t.Fatalf("click on %d's title row: focus %d", p, m.ui.focus)
		}
	}
	n := fixtureShell(t, 60, 20)
	x = 0
	for i, s := range tabLabels(narrowPanels, n.layout.Active, 60, nil) {
		if n = clickAt(t, n, x+1, n.layout.Tabs.Y); n.layout.Active != narrowPanels[i] {
			t.Fatalf("narrow click on %q: view %d", s, n.layout.Active)
		}
		x += Width(s)
	}
}

// herdr-style tabs (busmon-tabs, Charlie): every tab a block followed by one
// blank column; the active one a bold pill in its panel's colour, dimmed
// (faded) when the panel has not the focus; the others grey on the tab
// background. Each block has one blank cell on each side, in its own colour
// (busmon-tab-pad, the person: the pill ended on its last letter), so a tab is
// one column wider than before; the click spans are the same segments.
func TestTabsAreHerdrBlocks(t *testing.T) {
	for _, focused := range []bool{true, false} {
		l := tabBarNotes(lowerTabs, PanelNow, 200, focused, nil)
		if len(l) != 2*len(lowerTabs) {
			t.Fatalf("%d segments, want a block and a blank column per tab", len(l))
		}
		for i, p := range lowerTabs {
			block, gap := l[2*i], l[2*i+1]
			if gap.Text != " " || !gap.Tab || gap.Off || gap.Pill {
				t.Errorf("tab %d's separator %+v", i+1, gap)
			}
			inner := strings.TrimPrefix(strings.TrimSuffix(block.Text, " "), " ")
			if !block.Tab || inner != strings.TrimSpace(block.Text) || inner == "" || len(block.Text) != len(inner)+2 {
				t.Errorf("tab %d's block %+v", i+1, block)
			}
			if p == PanelNow {
				wantFade := 0
				if !focused {
					wantFade = frameFade
				}
				if !block.Pill || !block.Bold || block.Role != panelHue[p] || block.Fade != wantFade || block.Off {
					t.Errorf("active tab (focused %v) %+v", focused, block)
				}
			} else if !block.Off || block.Pill || block.Bold || block.Role != RoleMuted {
				t.Errorf("inactive tab %d %+v", i+1, block)
			}
		}
		if got, want := l.Width(), Width(" 1 Board   2 Plan   3 Activity  "); got != want {
			t.Errorf("bar is %d cells, want %d (a padded block and a gap per tab)", got, want)
		}
	}
	// frameTitle leaves the tabs alone: no pill borrowed, nothing recoloured.
	title := frameTitle(tabBarNotes(lowerTabs, PanelNow, 200, true, nil), RoleOK, true)
	for _, s := range title {
		if s.Tab && s.Pill && s.Role != panelHue[PanelNow] {
			t.Errorf("frameTitle pilled an inactive tab: %+v", s)
		}
	}
	if frameTitle(tabBarNotes(lowerTabs, PanelNow, 200, true, nil), RoleOK, true).Width() != tabBarNotes(lowerTabs, PanelNow, 200, true, nil).Width()+2 {
		t.Error("frameTitle changed the bar's width")
	}
}

// The lower panel's title is its tab bar then its own suffix (Activity's
// auto-scroll state): the tabs are fitted to what the suffix leaves, so a
// name shortens rather than being cut by the frame (reviewer-codex).
func TestLowerTitleReservesTheSuffix(t *testing.T) {
	suffix := Line{{Text: "Activity", Role: RoleText}, {Text: "  auto-scroll paused", Role: RoleMuted}}
	short := tabBarNotes(lowerTabs, PanelActivity, 0, true, nil).Width() // every name at its short form
	m := Model{}
	m.layout.Tier = TierMedium
	m.layout.Lower.W = 4 + short + suffix[1:].Width() + 2 // full names fit alone, not with the suffix
	if full := tabBarNotes(lowerTabs, PanelActivity, 1000, true, nil).Width(); full > m.layout.Lower.W-4 {
		t.Fatalf("fixture: the full names (%d) do not fit alone in %d", full, m.layout.Lower.W-4)
	}
	title := m.lowerTitle(PanelActivity, suffix)
	if title.Width() > m.layout.Lower.W-4 {
		t.Errorf("title is %d cells in a budget of %d: the frame will cut a tab", title.Width(), m.layout.Lower.W-4)
	}
	if !strings.Contains(title.text(), "auto-scroll paused") {
		t.Errorf("the suffix is lost: %q", title.text())
	}
}
