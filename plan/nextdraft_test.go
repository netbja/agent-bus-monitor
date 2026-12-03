package plan

import (
	"slices"
	"strings"
	"testing"

	"github.com/netbja/agent-bus-monitor/bus"
)

// plan-lifecycle §A4 (step 3b): the next plan's draft carries the current
// plan's tasks not done, the plan:next items and NEXT-DIRECTIONS.md's first
// items; the drafter fills what the skeleton leaves blank.
func TestReleaseDraftCarriesTheRemainingWork(t *testing.T) {
	f := File{Plan: "v0.36", Goal: "the old goal", Checks: ChecksRequired,
		Groups: []Group{{ID: "plan", Title: "Plan"}, {ID: "old", Title: "Old"}, {ID: "ui", Title: "UI"}},
		Tasks: []Task{
			{ID: "a", Title: "A", Owner: "coder", Group: "plan", Check: "go test ./a/"},
			{ID: "b", Title: "B", Owner: "coder2", Group: "plan", After: []string{"a"}, Check: "go test ./b/", Priority: bus.PriorityHigh},
			{ID: "c", Title: "C", Owner: "coder", Group: "ui", After: []string{"b"}, Check: "go test ./c/"},
			{ID: "d", Title: "D", Owner: Person},
			{ID: "e", Title: "E", Owner: "coder", Group: "old", Check: "go test ./e/"},
		}}
	rows := []Row{{Task: f.Tasks[0], State: Done}, {Task: f.Tasks[1], State: InProgress},
		{Task: f.Tasks[2], State: Upcoming}, {Task: f.Tasks[3], State: Waiting}, {Task: f.Tasks[4], State: Done}}
	next := []bus.PlanNextItem{{Item: "pr:461", Title: "a follow-up\nin two lines", PR: 461}, {Item: "req:wip-limit-step1", Title: "WIP limit"}, {Item: "pr:7"}}
	md := []byte("# Next directions\n\nintro\n\n## v1\n- Export to CSV — acceptance: the export opens in a spreadsheet\n- Dark mode\n* Sync — acceptance: two hosts agree\n\n## v2\n- Later thing — acceptance: x\n")
	dirs := Directions(md, 5)
	if len(dirs) != 3 || dirs[0].Title != "Export to CSV" || dirs[0].Acceptance != "the export opens in a spreadsheet" || dirs[1].Title != "Dark mode" || dirs[1].Acceptance != "" || dirs[2].Title != "Sync" {
		t.Fatalf("directions: %+v", dirs)
	}
	if got := Directions(md, 2); len(got) != 2 {
		t.Errorf("max 2: %+v", got)
	}

	out, carry, err := NextDraft(f, rows, next, dirs)
	if err != nil {
		t.Fatal(err)
	}
	if out.Plan != "v0.37" || out.Goal != "" || out.Checks != ChecksRequired {
		t.Errorf("head: %q %q %q", out.Plan, out.Goal, out.Checks)
	}
	ids := func(ts []Task) []string {
		var s []string
		for _, x := range ts {
			s = append(s, x.ID)
		}
		return s
	}
	want := []string{"b", "c", "d", "pr-461", "wip-limit-step1", "pr-7", "export-to-csv", "dark-mode", "sync"}
	if got := ids(out.Tasks); !slices.Equal(got, want) {
		t.Fatalf("tasks %v, want %v", got, want)
	}
	if !slices.Equal(carry.Carried, []string{"b", "c", "d"}) || !slices.Equal(carry.Next, []string{"pr-461", "wip-limit-step1", "pr-7"}) ||
		!slices.Equal(carry.Directions, []string{"export-to-csv", "dark-mode", "sync"}) {
		t.Errorf("carry %+v", carry)
	}
	b, c := out.Tasks[0], out.Tasks[1]
	if b.After != nil || b.Priority != bus.PriorityHigh || b.Check != "go test ./b/" || b.Owner != "coder2" || b.Group != "plan" {
		t.Errorf("b keeps its fields, after cut of done a: %+v", b)
	}
	if !slices.Equal(c.After, []string{"b"}) {
		t.Errorf("c waits on carried b: %+v", c)
	}
	if len(out.Groups) != 2 || !slices.Equal([]string{out.Groups[0].ID, out.Groups[1].ID}, []string{"plan", "ui"}) { // old: all done
		t.Errorf("groups %+v", out.Groups)
	}
	pr := out.Tasks[3]
	if pr.Title != "a follow-up in two lines" || pr.Owner != "" || pr.Group != "" {
		t.Errorf("a next item's task: %+v", pr)
	}
	if out.Tasks[5].Title != "" {
		t.Errorf("an item with no title leaves it for the drafter: %+v", out.Tasks[5])
	}
	csv := out.Tasks[6]
	if csv.Title != "Export to CSV" || csv.Check != "the export opens in a spreadsheet" || csv.Owner != "" {
		t.Errorf("a direction's task: %+v", csv)
	}
	if out.Tasks[7].Check != "" {
		t.Errorf("no acceptance, no check: %+v", out.Tasks[7])
	}
	// The skeleton is the drafter's to finish: plan draft refuses it until
	// every owner (and here every check) is filled.
	if err := Validate(out); err == nil || !strings.Contains(err.Error(), "owner") {
		t.Errorf("an unfilled skeleton validated: %v", err)
	}
}

// A row whose read failed is never read as done or as not in hand: the
// skeleton is refused rather than drop or carry it unseen.
func TestReleaseDraftRefusesAnUnknownRow(t *testing.T) {
	f := File{Plan: "v1", Tasks: []Task{{ID: "a", Title: "A", Owner: "coder"}}}
	if _, _, err := NextDraft(f, []Row{{Task: f.Tasks[0], State: Unknown}}, nil, nil); err == nil || !strings.Contains(err.Error(), "a") {
		t.Errorf("an unknown row: %v", err)
	}
	if _, _, err := NextDraft(f, nil, nil, nil); err == nil {
		t.Error("rows missing for a task: accepted")
	}
}

// Ids never collide: a next item or a direction whose id is taken gets a
// suffix; a slug that is no valid name falls back to its position.
func TestReleaseDraftIDs(t *testing.T) {
	f := File{Plan: "release", Tasks: []Task{{ID: "pr-5", Title: "A", Owner: "coder"}, {ID: "sync", Title: "S", Owner: "coder"}}}
	rows := []Row{{Task: f.Tasks[0], State: Upcoming}, {Task: f.Tasks[1], State: Upcoming}}
	out, _, err := NextDraft(f, rows, []bus.PlanNextItem{{Item: "pr:5"}}, []Direction{{Title: "Sync"}, {Title: "Ça marche !"}, {Title: "42 things"},
		{Title: strings.Repeat("long ", 20)}})
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, x := range out.Tasks {
		got = append(got, x.ID)
		if !bus.ValidName(x.ID) {
			t.Errorf("invalid id %q", x.ID)
		}
	}
	if want := []string{"pr-5", "sync", "pr-5-2", "sync-2", "a-marche", "direction-3", "long-long-long-long-long-long"}; !slices.Equal(got, want) {
		t.Errorf("ids %v, want %v", got, want)
	}
	if out.Plan != "release-next" {
		t.Errorf("plan %q", out.Plan)
	}
	for in, want := range map[string]string{"v0.36": "v0.37", "v0": "v1", "v1.2.3": "v1.3", "v2-beta": "v3", "x" + strings.Repeat("y", 31): "x" + strings.Repeat("y", 26) + "-next"} {
		if got := NextPlanName(in); got != want || !planName.MatchString(got) {
			t.Errorf("NextPlanName(%q) = %q, want %q", in, got, want)
		}
	}
}

// The question's context lists the unplanned items nobody sorted: an
// undo leaves an item unsorted again.
func TestReleaseDraftUnsorted(t *testing.T) {
	items := []bus.UnplannedItem{
		{Key: "pr:1"},
		{Key: "pr:2", Sort: &bus.UnplannedSort{Action: bus.SortAttach}},
		{Key: "pr:3", Sort: &bus.UnplannedSort{Action: bus.SortUnignore}},
		{Key: "req:x", Sort: &bus.UnplannedSort{Action: bus.SortNext}},
		{Key: "req:y", Sort: &bus.UnplannedSort{Action: bus.SortUnnext}},
		{Key: "pr:4", Sort: &bus.UnplannedSort{Action: bus.SortIgnore}},
	}
	var got []string
	for _, it := range Unsorted(items) {
		got = append(got, it.Key)
	}
	if !slices.Equal(got, []string{"pr:1", "pr:3", "req:y"}) {
		t.Errorf("unsorted %v", got)
	}
}

// An item whose id is a task of the active plan, done or not, gets a
// suffix, and NextDraft names it as NextTaskIDs does: the question finds
// it by the same id (reviewer-codex on f1f449fa).
func TestReleaseDraftNextIDsCollide(t *testing.T) {
	f := File{Plan: "v1", Tasks: []Task{{ID: "pr-5", Title: "A", Owner: "coder"}, {ID: "roles", Title: "R", Owner: "coder"}}}
	rows := []Row{{Task: f.Tasks[0], State: Done}, {Task: f.Tasks[1], State: Upcoming}}
	next := []bus.PlanNextItem{{Item: "pr:5"}, {Item: "req:roles"}, {Item: "pr:6"}, {Item: "pr:6"}}
	want := []string{"pr-5-2", "roles-2", "pr-6", "pr-6-2"}
	if got := NextTaskIDs(f, next); !slices.Equal(got, want) {
		t.Fatalf("NextTaskIDs %v, want %v", got, want)
	}
	_, carry, err := NextDraft(f, rows, next, nil)
	if err != nil || !slices.Equal(carry.Next, want) {
		t.Errorf("NextDraft's next ids %v (%v), want %v", carry.Next, err, want)
	}
}
