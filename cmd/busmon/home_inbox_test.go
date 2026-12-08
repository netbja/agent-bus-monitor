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
	if r, ok := nextPlanTask(s.planState); !ok || r.Task.ID != "a" {
		t.Errorf("pointer %q %v, want a", r.Task.ID, ok)
	}
}

func TestNextPlanTaskOrder(t *testing.T) {
	for _, c := range []struct {
		name string
		s    snapshot
		want string
	}{
		{"waiting first", planSnap(personTask("u", "u", plan.Upcoming), personTask("b", "b", plan.Blocked), personTask("w", "w", plan.Waiting)), "w"},
		{"then blocked", planSnap(personTask("u", "u", plan.Upcoming), personTask("b", "b", plan.Blocked)), "b"},
		{"then upcoming", planSnap(personTask("d", "d", plan.Done), personTask("u", "u", plan.Upcoming)), "u"},
		{"an agent's task never", planSnap(plan.Row{Task: plan.Task{ID: "c", Owner: "coder"}, State: plan.Waiting}), ""},
		{"none", planSnap(personTask("d", "d", plan.Done)), ""},
		{"no plan", snapshot{}, ""},
	} {
		r, ok := nextPlanTask(c.s.planState)
		if got := map[bool]string{true: r.Task.ID}[ok]; got != c.want {
			t.Errorf("%s: pointer %q, want %q", c.name, got, c.want)
		}
	}
}

// §9 The panel: no unread row, the pointer last; its label equals the
// strip's words for the same items.
func TestForYouPanelRowsAndLabel(t *testing.T) {
	m := rowsFixture(t, false, false)
	if unreadItems(m.forYou) == 0 {
		t.Fatal("fixture has no unread line")
	}
	// One counter (requests-plan-redesign, correction 3): the label is the
	// Work model's, which also counts the person's unblocked plan task the
	// pointer names.
	q := m.work.strip(0)
	if q.decide == 0 || q.merge == 0 || q.decide+q.merge != m.work.youCount() || q.decide != stripOf(m.forYou).decide+1 {
		t.Fatalf("fixture strip %+v, YOU %d, For you %+v", q, m.work.youCount(), stripOf(m.forYou))
	}
	if lbl := forYouLabel(queueStrip{merge: 2, unread: 3}); lbl != "2 merge" {
		t.Errorf("a part at 0 is left out: %q", lbl)
	}
	if lbl := forYouLabel(queueStrip{unread: 3}); lbl != "" {
		t.Errorf("nothing to decide or merge: %q", lbl)
	}
}

// §9 The pointer is not a decision: never in the reminder or the walk;
// Enter opens its task page.
func TestPlanPointerIsNotADecision(t *testing.T) {
	m := rowsFixture(t, false, false)
	for _, it := range decisions(m.forYou) {
		if strings.HasPrefix(it.Key, "plan") {
			t.Errorf("a decision %q", it.Key)
		}
	}
	m = keys(t, m, kT)
	for i := 0; i < 30 && m.rd.open() && m.rd.top().kind != ovTriageSummary; i++ {
		if it, ok := m.walkItem(); ok && strings.HasPrefix(it.Key, "plan") {
			t.Fatalf("the walk visits %q", it.Key)
		}
		m = keys(t, m, 'n')
	}
}

// §3.3 The empty state (the recap's since For you went, busmon-future §4.3):
// what is owed or "Nothing expected", then the pointer; no plan task, no
// pointer line.
func TestForYouEmptyThenPointer(t *testing.T) {
	if got := plainOf(forYouEmpty(planSnap(personTask("w", "pick the order", plan.Waiting)), 0, 0)); got != "Nothing expected from you.\nNext for you: pick the order" {
		t.Errorf("a Waiting task is the pointer, not a reason to say something is owed:\n%s", got)
	}
	if got := plainOf(forYouEmpty(snapshot{}, 0, 0)); got != "Nothing expected from you." {
		t.Errorf("no plan, no pointer:\n%s", got)
	}
}

// The panel draws no unread line, so the recap keeps its unread rows even
// with For you on screen (recapInPanel, foureyes' "only what the panel itself
// lists").
func TestRecapKeepsUnreadRowsBesideThePanel(t *testing.T) {
	r := recapModel{Rows: []recapRow{
		{Section: recapForYou, Title: recapForYou},
		{Key: "unread:1-0", Section: recapForYou, Title: "unread: dispatch paused", Selectable: true},
		{Key: "ask:2-0:q", Section: recapForYou, Title: "master asks", Selectable: true},
	}}
	var titles []string
	for _, row := range recapForScreen(r, true, nil).Rows {
		titles = append(titles, row.Title)
	}
	if got := strings.Join(titles, "|"); got != recapForYou+"|unread: dispatch paused" {
		t.Errorf("recap with the panel on screen: %q", got)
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
