package main

import (
	"slices"
	"strings"
	"testing"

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

// One request owed reads in the singular (foureyes' nit: owed > 1 survived).
func TestForYouEmptyOneRequestOwed(t *testing.T) {
	text := plainOf(forYouEmpty(snapshot{}, 1, 0))
	if !strings.Contains(text, "Owed by you: 1 request (1 Board)") || strings.Contains(text, "Nothing expected") {
		t.Errorf("one request owed:\n%s", text)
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

