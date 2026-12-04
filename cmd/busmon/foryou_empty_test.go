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

// When nothing is expected from the person, For you says so, and the next
// decision to come (the person: "I must always know what is expected"), from
// the plan; what is in progress is the Agents panel's, never repeated here
// (foryou-no-progress).
func TestForYouEmptyState(t *testing.T) {
	s := snapshot{agents: map[string]*agentState{
		"coder":    {state: "working", message: "pages step 4: recap"},
		"foureyes": {state: "idle", message: "reviewed"},
	}}
	s.planState.loaded = true
	s.planState.rows = []plan.Row{
		{Task: plan.Task{ID: "pages-4", Title: "Recap and For you", Owner: "coder"}, State: plan.InProgress},
		{Task: plan.Task{ID: "notifications-order", Title: "Decide: notifications order", Owner: plan.Person}, State: plan.Upcoming},
	}
	text := plainOf(forYouEmpty(s, 0, 0))
	if text != "Nothing expected from you.\nNext for you: Decide: notifications order" {
		t.Errorf("empty state:\n%s", text)
	}
	for _, w := range []string{"In progress", "coder", "pages-4", "foureyes"} {
		if strings.Contains(text, w) {
			t.Errorf("the empty state repeats the Agents panel (%q):\n%s", w, text)
		}
	}
	// No plan: it still says what it knows.
	text = plainOf(forYouEmpty(snapshot{}, 0, 0)) // no pointer (home-inbox-drawer §3.3)
	if text != "Nothing expected from you." {
		t.Errorf("bare empty state:\n%s", text)
	}
}

// Through the shell: an empty For you shows its line whole (the
// Requests fixture's shell has nothing for the person), no In progress.
func TestForYouPanelShowsTheEmptyState(t *testing.T) {
	m := reqShell(t, 120, 40, nil)
	if len(m.forYou) != 0 {
		t.Fatalf("fixture has %d for-you items", len(m.forYou))
	}
	screen := m.grid().plain()
	if !strings.Contains(screen, "Nothing expected from you.") {
		t.Errorf("For you lacks its line:\n%s", screen)
	}
	if strings.Contains(screen, "Next for you:") { // no plan, no pointer (home-inbox-drawer §3.3)
		t.Errorf("a pointer without a plan:\n%s", screen)
	}
	var fy strings.Builder // For you's own rows: Now below has its In progress (busmon-three-tabs §4)
	for _, it := range m.lists.forYou.items {
		fy.WriteString(it.Line.text() + "\n")
	}
	if strings.Contains(fy.String(), "In progress") {
		t.Errorf("For you repeats the Agents panel:\n%s", fy.String())
	}
}

// The recap's For you section shows only when the For you panel is not on
// screen (the person's answer); shown and empty, it carries the empty state.
func TestRecapForYouOnlyWithoutThePanel(t *testing.T) {
	r := recapModel{Rows: []recapRow{
		{Section: recapForYou, Title: recapForYou},
		{Key: "ask:1:q", Section: recapForYou, Title: "master asks · go?", Selectable: true},
		{Section: "Agents", Title: "Agents"},
		{Key: "agent:coder", Section: "Agents", Title: "coder · working", Selectable: true},
	}}
	empty := forYouEmpty(snapshot{}, 0, 0)
	text := func(m recapModel) string {
		var b strings.Builder
		for _, row := range m.Rows {
			b.WriteString(row.Section + "|" + row.Title + "\n")
		}
		return b.String()
	}
	if got := text(recapForScreen(r, true, empty)); strings.Contains(got, recapForYou) || !strings.Contains(got, "coder") {
		t.Errorf("panel on screen, the recap repeats For you:\n%s", got)
	}
	if got := text(recapForScreen(r, false, empty)); !strings.Contains(got, "master asks") || strings.Contains(got, "Nothing expected") {
		t.Errorf("panel absent, the recap lost For you:\n%s", got)
	}
	r.Rows = append(r.Rows[:1], r.Rows[2:]...) // nothing for the person
	got := text(recapForScreen(r, false, empty))
	if !strings.Contains(got, recapForYou+"|Nothing expected from you.") || strings.Index(got, "Nothing expected") > strings.Index(got, "Agents|") {
		t.Errorf("panel absent and nothing expected: the empty state should lead the section:\n%s", got)
	}
}

// "Nothing expected" only when nothing is: a request owed to the person is
// named instead (foureyes). A plan task waiting for the person is no row and
// nothing owed: it is the pointer, "Next for you" (home-inbox-drawer §3.3).
func TestForYouEmptyNamesWhatIsOwed(t *testing.T) {
	s := snapshot{}
	s.planState.loaded = true
	s.planState.rows = []plan.Row{
		{Task: plan.Task{ID: "pick", Title: "Pick the notifications order", Owner: plan.Person}, State: plan.Waiting},
		{Task: plan.Task{ID: "tag", Title: "Reinstall and tag", Owner: plan.Person}, State: plan.Upcoming},
	}
	text := plainOf(forYouEmpty(s, 2, 0))
	if items := forYou(s, nil); len(items) != 0 {
		t.Errorf("the waiting plan task as an item: %+v", items)
	}
	for _, w := range []string{"Owed by you: 2 requests (1 Now)", "Next for you: Pick the notifications order"} {
		if !strings.Contains(text, w) {
			t.Errorf("lacks %q:\n%s", w, text)
		}
	}
	if strings.Contains(text, "Nothing expected") {
		t.Errorf("says nothing is expected while something is:\n%s", text)
	}
}

// With the panel on screen the recap keeps what the panel does not list
// (owed directives, blocked agents, plan tasks, read errors) under its
// heading (foureyes).
func TestRecapKeepsWhatThePanelDoesNotList(t *testing.T) {
	r := recapModel{Rows: []recapRow{
		{Section: recapForYou, Title: recapForYou},
		{Key: "ask:1:q", Section: recapForYou, Title: "master asks · go?", Selectable: true},
		{Key: "cmd:9-0", Section: recapForYou, Title: "master → charlie · 2h", Selectable: true},
		{Key: "blocked:docs", Section: recapForYou, Title: "docs blocked", Selectable: true},
		{Section: recapForYou, Title: "Open asks unavailable"},
	}}
	var b strings.Builder
	for _, row := range recapForScreen(r, true, nil).Rows {
		b.WriteString(row.Title + "\n")
	}
	got := b.String()
	for _, w := range []string{recapForYou + "\n", "master → charlie", "docs blocked", "Open asks unavailable"} {
		if !strings.Contains(got, w) {
			t.Errorf("the recap lost %q:\n%s", w, got)
		}
	}
	if strings.Contains(got, "master asks") {
		t.Errorf("an ask the panel lists shows twice:\n%s", got)
	}
}

// One request owed reads in the singular (foureyes' nit: owed > 1 survived).
func TestForYouEmptyOneRequestOwed(t *testing.T) {
	text := plainOf(forYouEmpty(snapshot{}, 1, 0))
	if !strings.Contains(text, "Owed by you: 1 request (1 Now)") || strings.Contains(text, "Nothing expected") {
		t.Errorf("one request owed:\n%s", text)
	}
}

// The recap page re-filters its For you section at every build for the
// current tier: opened wide then narrowed, the section comes back; opened
// narrow then widened beside the panel, it goes (reviewer-codex).
func TestRecapRefiltersOnResize(t *testing.T) {
	rec := recapModel{Rows: []recapRow{
		{Section: recapForYou, Title: recapForYou},
		{Key: "ask:1:q", Section: recapForYou, Title: "master asks · go?", Selectable: true},
		{Section: "Agents", Title: "Agents"},
		{Key: "agent:coder", Section: "Agents", Title: "coder · working", Selectable: true},
	}}
	open := func(w int) Model {
		m := reqShell(t, w, 40, nil)
		m.gotRecap(recapMsg{model: rec})
		m.maybeOpenRecap()
		if p := m.rd.top(); p == nil || p.kind != ovRecap {
			t.Fatalf("recap page not open at %d columns", w)
		}
		return m
	}
	has := func(m Model) bool {
		for _, row := range m.rd.top().recap.Rows {
			if row.Key == "ask:1:q" {
				return true
			}
		}
		return false
	}
	m := open(140)
	if has(m) {
		t.Fatalf("wide: the recap repeats an ask the panel lists")
	}
	if m = step(t, m, tea.WindowSizeMsg{Width: 70, Height: 40}); m.layout.Tier != TierNarrow || !has(m) {
		t.Errorf("wide then narrow (tier %v): the ask is missing from the recap", m.layout.Tier)
	}
	m = open(70)
	if !has(m) {
		t.Fatalf("narrow: the recap lost the ask")
	}
	m.rd.top().sel = 1 // the cursor on the ask
	if m = step(t, m, tea.WindowSizeMsg{Width: 140, Height: 40}); has(m) {
		t.Errorf("narrow then wide: the ask shows twice")
	}
	if p := m.rd.top(); p.sel < 0 || p.sel >= len(p.recap.Rows) || !p.recap.Rows[p.sel].Selectable {
		t.Errorf("the cursor left the selectable rows: %d", p.sel)
	}
	if m = step(t, m, tea.WindowSizeMsg{Width: 70, Height: 40}); !has(m) {
		t.Errorf("wide again then narrow: the ask is missing")
	}
}

// The For you frame is sized from the Requests view of this fill, never the
// previous one: when the owed count changes, the empty state's rows and the
// frame agree at once (reviewer-codex).
func TestForYouSizedFromTheCurrentOwedCount(t *testing.T) {
	m := reqShell(t, 100, 40, nil)
	snap := m.snap
	snap.planState.loaded = true
	snap.planState.rows = []plan.Row{{Task: plan.Task{ID: "pick", Title: "Pick the order", Owner: plan.Person}, State: plan.Upcoming}} // a waiting one is a For you item now
	plain := snap.cmdHistory
	owed := append(append([]bus.Event(nil), plain...), bus.Event{Kind: "cmd", ID: fmt.Sprintf("%d-0", shellNow.Add(-time.Minute).UnixMilli()),
		Type: bus.CmdDirective, From: "master", Target: "charlie", Message: "pick one"})
	check := func(label string) {
		t.Helper()
		if m.layout.Tier != TierMedium {
			t.Fatalf("%s: tier %v", label, m.layout.Tier)
		}
		if want := strings.Contains(label, "owed"); (m.lists.reqView.count(secOwed) > 0) != want {
			t.Fatalf("%s: owed count %d", label, m.lists.reqView.count(secOwed))
		}
		if n := len(m.lists.forYou.items); m.layout.ForYouRows != n {
			t.Errorf("%s: frame sized for %d rows, the empty state has %d", label, m.layout.ForYouRows, n)
		}
		if screen := m.grid().plain(); !strings.Contains(screen, "Next for you:") { // owed and waiting: four lines, all drawn at the medium tier (foureyes)
			t.Errorf("%s: the medium tier cuts the empty state:\n%s", label, screen)
		}
	}
	snap.cmdHistory = owed
	m = step(t, m, pollMsg{snap: snap, at: shellNow})
	check("owed")
	snap.cmdHistory = plain
	m = step(t, m, pollMsg{snap: snap, at: shellNow})
	check("nothing")
	snap.cmdHistory = owed
	m = step(t, m, pollMsg{snap: snap, at: shellNow})
	check("owed again")
}

// A resize keeps the cursor on its own row when a row before it is dropped
// (foureyes: the key branch of recapKeepCursor was unpinned).
func TestRecapCursorKeepsItsRowOnResize(t *testing.T) {
	rec := recapModel{Rows: []recapRow{
		{Section: recapForYou, Title: recapForYou},
		{Key: "ask:1:q", Section: recapForYou, Title: "master asks · go?", Selectable: true},
		{Key: "cmd:9-0", Section: recapForYou, Title: "master → charlie · 2h", Selectable: true},
		{Section: "Agents", Title: "Agents"},
		{Key: "agent:coder", Section: "Agents", Title: "coder · working", Selectable: true},
	}}
	m := reqShell(t, 70, 40, nil)
	m.gotRecap(recapMsg{model: rec})
	m.maybeOpenRecap()
	p := m.rd.top()
	p.sel = 2 // the owed directive, after the ask the panel will list
	m = step(t, m, tea.WindowSizeMsg{Width: 140, Height: 40})
	if p = m.rd.top(); p.recap.Rows[p.sel].Key != "cmd:9-0" {
		t.Errorf("the cursor moved to %q", p.recap.Rows[p.sel].Key)
	}
}

// The pointer opens the plan task's page, Upcoming or Waiting alike; a
// Waiting task is never a decision, so never in the reminder
// (home-inbox-drawer §3.3).
func TestForYouEmptyRowsOpen(t *testing.T) {
	m := reqShell(t, 120, 40, nil)
	snap := m.snap
	snap.agents["coder"].state = "working"
	snap.planState.loaded = true
	snap.planState.rows = []plan.Row{{Task: plan.Task{ID: "tag", Title: "Reinstall and tag", Owner: plan.Person}, State: plan.Upcoming}}
	for _, st := range []plan.State{plan.Upcoming, plan.Waiting} {
		snap.planState.rows[0].State = st
		n := step(t, m, pollMsg{snap: snap, at: shellNow})
		if d := decisions(n.forYou); len(d) != 0 {
			t.Errorf("%v: decisions %+v", st, d)
		}
		n.focusPanel(PanelForYou)
		n.lists.forYou.Select(planNextPrefix + "tag")
		if n.lists.forYou.Selected() != planNextPrefix+"tag" {
			t.Fatalf("%v: the pointer is not a selectable row", st)
		}
		n.open(PanelForYou)
		if top := n.rd.top(); top == nil || top.kind != ovPlanTask || top.key != "tag" {
			t.Errorf("%v: the pointer opened %+v", st, top)
		}
	}
}

// views-redesign §6: For you never says "Nothing expected from you." while
// the strip counts decisions. With the plan's decisions counted and no row
// owed, the first line names them and where they are (tab 3, Work), in the
// attention role; the pointer stays under it. "Nothing expected" only when
// the strip counts nothing.
func TestForYouEmptyCountsThePlanDecisions(t *testing.T) {
	s := planSnap(personTask("w", "pick the order", plan.Waiting))
	rows := forYouEmptyRows(s, 0, 10)
	if got := plainOf(forYouEmpty(s, 0, 10)); got != "10 decisions in the plan (1 Now)\nNext for you: pick the order" {
		t.Fatalf("ten decisions:\n%s", got)
	}
	if rows[0].line[0].Role != RoleAttention || rows[0].key != "" {
		t.Fatalf("the line: %+v", rows[0])
	}
	if got := plainOf(forYouEmpty(s, 0, 1)); !strings.HasPrefix(got, "1 decision in the plan (1 Now)\n") {
		t.Fatalf("one decision:\n%s", got)
	}
	if got := plainOf(forYouEmpty(s, 2, 3)); got != "Owed by you: 2 requests (1 Now)\n3 decisions in the plan (1 Now)\nNext for you: pick the order" {
		t.Fatalf("owed and decisions:\n%s", got)
	}
	// In the shell: the label's decide count and the line agree.
	m := rowsFixture(t, false, true)
	snap := m.snap
	snap.planState.rows = slices.Clone(snap.planState.rows)
	snap.planState.rows[0].State = plan.Waiting // the person's task, nothing blocks it: decide
	m = step(t, m, pollMsg{snap: snap, at: shellNow})
	if lbl, first := forYouLabel(m.work.strip(0)), tabText(m.lists.forYou.items[0].Line); lbl != "1 decide" || first != "1 decision in the plan (1 Now)" {
		t.Fatalf("label %q, first line %q", lbl, first)
	}
}

// foureyes: an owed request is counted once, as owed, never again as a plan
// decision. The work fixture owes one directive and has one waiting plan task:
// the strip says 2 decide, the panel splits them.
func TestForYouEmptyOwedIsNoPlanDecision(t *testing.T) {
	m := workShell(t, 140, 40)
	if lbl := forYouLabel(m.work.strip(0)); lbl != "2 decide" {
		t.Fatalf("label %q", lbl)
	}
	var got []string
	for _, it := range m.lists.forYou.items {
		got = append(got, tabText(it.Line))
	}
	want := []string{"Owed by you: 1 request (1 Now)", "1 decision in the plan (1 Now)", "Next for you: Decide: notifications order"}
	if !slices.Equal(got, want) {
		t.Fatalf("panel %q, want %q", got, want)
	}
}

// foureyes: the recap page's For you section, at the narrow tier (no panel
// beside it), says the plan's decisions too, never "Nothing expected".
func TestRecapEmptyForYouNamesTheDecisions(t *testing.T) {
	st := workShared()
	st.cmdHistory = nil // nothing owed: the plan's decision alone
	m := workShellOf(t, st, 70, 40)
	if m.layout.Tier != TierNarrow {
		t.Fatalf("tier %v", m.layout.Tier)
	}
	m.gotRecap(recapMsg{model: recapModel{Rows: []recapRow{{Section: recapForYou, Title: recapForYou}}}})
	m.maybeOpenRecap()
	p := m.rd.top()
	if p == nil || p.kind != ovRecap {
		t.Fatal("recap page not open")
	}
	var titles []string
	for _, r := range p.recap.Rows {
		titles = append(titles, r.Title)
	}
	if !slices.Contains(titles, "1 decision in the plan (1 Now)") || slices.Contains(titles, "Nothing expected from you.") {
		t.Fatalf("recap For you: %q", titles)
	}
}
