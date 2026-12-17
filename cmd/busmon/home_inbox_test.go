package main

import (
	"strings"
	"testing"

	"github.com/netbja/agent-bus-monitor/plan"
)

// home-inbox-drawer §3, step 1 (home-inbox): For you is an inbox that can
// empty. Plan tasks leave it; one muted pointer stays; unread lines leave the
// panel, not the model.

func personTask(id, title string, st plan.State) plan.Row {
	return plan.Row{Task: plan.Task{ID: id, Title: title, Owner: plan.Person}, State: st}
}

func planSnap(rows ...plan.Row) snapshot {
	s := snapshot{}
	s.planState.loaded = true
	s.planState.rows = rows
	return s
}

// §9 Membership: no plan row, no decision; the pointer is the first Waiting
// person task in file order, then Blocked, then Upcoming; none, or no plan,
// no pointer.
func TestForYouHasNoPlanRows(t *testing.T) {
	s := planSnap(
		plan.Row{Task: plan.Task{ID: "c1", Title: "build", Owner: "coder"}, State: plan.Waiting},
		personTask("a", "first", plan.Waiting),
		personTask("b", "second", plan.Waiting),
		personTask("c", "third", plan.Waiting),
	)
	items := forYou(s, nil)
	for _, it := range items {
		if strings.HasPrefix(it.Key, "plan") {
			t.Errorf("a plan row in For you: %+v", it)
		}
	}
	if n := len(decisions(items)); n != 0 {
		t.Errorf("decisions count %d plan tasks", n)
	}
}

// §9 The pointer is not a decision: never in the reminder;
// Enter opens its task page.
func TestPlanPointerIsNotADecision(t *testing.T) {
	m := rowsFixture(t, false, false)
	for _, it := range decisions(m.forYou) {
		if strings.HasPrefix(it.Key, "plan") {
			t.Errorf("a decision %q", it.Key)
		}
	}
}

// The welcome page's For you line changed (unread lines and plan tasks left
// it): a person who saw version 3 sees it again (reviewer-codex).
func TestTourWelcomeIsSeenAgain(t *testing.T) {
	if tourVersion < 4 {
		t.Fatalf("tourVersion %d, want at least 4", tourVersion)
	}
	for _, i := range pagesSince(tourBook, 3) {
		if tourBook[i].title == "Welcome to busmon" {
			return
		}
	}
	t.Fatal("a person who saw version 3 does not see the welcome page again")
}
