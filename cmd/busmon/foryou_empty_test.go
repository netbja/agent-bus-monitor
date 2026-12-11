package main

import (
	"slices"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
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
	for _, w := range []string{"Owed by you: 2 requests (1 Board)", "Next for you: Pick the notifications order"} {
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
	if !strings.Contains(text, "Owed by you: 1 request (1 Board)") || strings.Contains(text, "Nothing expected") {
		t.Errorf("one request owed:\n%s", text)
	}
}

// For you is gone (busmon-future §4.3): the recap lists the person's items
// at every tier, and a resize never drops them.
func TestRecapRefiltersOnResize(t *testing.T) {
	rec := recapModel{Rows: []recapRow{
		{Section: recapForYou, Title: recapForYou},
		{Key: "ask:1:q", Section: recapForYou, Title: "master asks · go?", Selectable: true},
		{Section: "Agents", Title: "Agents"},
		{Key: "agent:coder", Section: "Agents", Title: "coder · working", Selectable: true},
	}}
	has := func(m Model) bool {
		for _, row := range m.rd.top().recap.Rows {
			if row.Key == "ask:1:q" {
				return true
			}
		}
		return false
	}
	for _, w := range []int{140, 100, 70} {
		m := reqShell(t, w, 40, nil)
		m.gotRecap(recapMsg{model: rec})
		m.maybeOpenRecap()
		if p := m.rd.top(); p == nil || p.kind != ovRecap || !has(m) {
			t.Fatalf("%d columns: the recap lacks the ask", w)
		}
		for _, w2 := range []int{70, 140} {
			if m = step(t, m, tea.WindowSizeMsg{Width: w2, Height: 40}); !has(m) {
				t.Errorf("%d then %d columns: the ask is missing", w, w2)
			}
		}
	}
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


// views-redesign §6: For you never says "Nothing expected from you." while
// the strip counts decisions. With the plan's decisions counted and no row
// owed, the first line names them and where they are (tab 3, Work), in the
// attention role; the pointer stays under it. "Nothing expected" only when
// the strip counts nothing.
func TestForYouEmptyCountsThePlanDecisions(t *testing.T) {
	s := planSnap(personTask("w", "pick the order", plan.Waiting))
	rows := forYouEmptyRows(s, 0, 10)
	if got := plainOf(forYouEmpty(s, 0, 10)); got != "10 decisions in the plan (1 Board)\nNext for you: pick the order" {
		t.Fatalf("ten decisions:\n%s", got)
	}
	if rows[0].line[0].Role != RoleAttention || rows[0].key != "" {
		t.Fatalf("the line: %+v", rows[0])
	}
	if got := plainOf(forYouEmpty(s, 0, 1)); !strings.HasPrefix(got, "1 decision in the plan (1 Board)\n") {
		t.Fatalf("one decision:\n%s", got)
	}
	if got := plainOf(forYouEmpty(s, 2, 3)); got != "Owed by you: 2 requests (1 Board)\n3 decisions in the plan (1 Board)\nNext for you: pick the order" {
		t.Fatalf("owed and decisions:\n%s", got)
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
	// The empty state the recap shows (For you's panel is gone, busmon-future §4.3).
	got := strings.Split(plainOf(forYouEmpty(m.snap, m.lists.reqView.count(secOwed), m.nowM.decideCount())), "\n")
	want := []string{"Owed by you: 1 request (1 Board)", "1 decision in the plan (1 Board)", "Next for you: Decide: notifications order"}
	if !slices.Equal(got, want) {
		t.Fatalf("empty state %q, want %q", got, want)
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
	if !slices.Contains(titles, "1 decision in the plan (1 Board)") || slices.Contains(titles, "Nothing expected from you.") {
		t.Fatalf("recap For you: %q", titles)
	}
}
