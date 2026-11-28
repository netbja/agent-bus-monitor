package plan

import (
	"slices"
	"strings"
	"testing"

	"github.com/netbja/agent-bus-monitor/bus"
)

// onboarding §8.1 step 4, §8.5, §8.6 (spec
// docs/superpowers/specs/2026-11-27-project-onboarding-design.md): what a
// draft over an active plan carries, stops, keeps and drops, and what is
// "in hand", decided once.

func TestInHand(t *testing.T) {
	in := ok()
	accepted := task("accepted")
	in.Board["accepted-impl"] = entry("accepted", &bus.RequestInfo{ID: "1-0", AcceptedAt: 1})
	asking := task("asking") // accepted, and an ask about it is open: Waiting, still in hand
	in.Board["asking-impl"] = entry("accepted", &bus.RequestInfo{ID: "2-0", AcceptedAt: 1})
	in.Asks = append(in.Asks, bus.Ask{ID: "9-0", Task: "asking", State: "open"})
	merging := task("merging") // approved, its PR waits for the person's merge
	in.Board["merging-impl"] = deliveredEntry()
	in.Facts["merging"] = Fact{PR: 12}
	in.Verdicts["merging-impl"] = []bus.Verdict{verdict("5-0", "merging-impl", "approve")}
	queued := task("queued") // approved, no PR, but queued for the person's merge
	in.Board["queued-impl"] = deliveredEntry()
	in.Verdicts["queued-impl"] = []bus.Verdict{verdict("6-0", "queued-impl", "approve")}
	in.Merge = map[string]bus.MergeItem{"queued-impl": {Subjects: []string{"queued-impl"}, Branch: "coder/queued"}}
	review := task("review")
	in.Board["review-impl"] = entry("review", nil)
	blocked := task("blocked")
	in.Board["blocked-impl"] = entry("blocked", nil)
	answered := task("answered", person) // the person answered, master to record it
	in.Asks = append(in.Asks, bus.Ask{ID: "7-0", Task: "answered", State: "answered"})
	personAsked := task("person-asked", person)
	in.Asks = append(in.Asks, bus.Ask{ID: "8-0", Task: "person-asked", State: "open"})
	personStep := task("person-step", person) // Waiting with no ask: not started
	upcoming := task("upcoming")
	done := task("done")
	in.Facts["done"] = Fact{Done: 5}
	f := File{Plan: "p", Tasks: []Task{accepted, asking, merging, queued, review, blocked, answered, personAsked, personStep, upcoming, done}}
	want := map[string]bool{"accepted": true, "asking": true, "merging": true, "queued": true, "review": true, "blocked": true,
		"answered": true, "person-asked": true, "person-step": false, "upcoming": false, "done": false}
	for _, r := range Derive(f, in) {
		if got := InHand(r); got != want[r.Task.ID] {
			t.Errorf("%s (%s, ask %q, %q): in hand %v", r.Task.ID, r.State, r.Ask, r.Reason, got)
		}
	}
	if InHand(Row{Task: task("x"), State: Unknown}) {
		t.Error("an Unknown row is in hand")
	}
}

func TestFileDiff(t *testing.T) {
	active := File{Plan: "v0", Tasks: []Task{task("a"), task("b"), task("c")}}
	draft := File{Plan: "v1", Tasks: []Task{task("b"), task("a"), task("d"), task("e")}}
	got := FileDiff(active, draft)
	if !slices.Equal(got.Both, []string{"a", "b"}) || !slices.Equal(got.Added, []string{"d", "e"}) || !slices.Equal(got.Removed, []string{"c"}) {
		t.Errorf("%+v", got)
	}
}

// Every active task lands in exactly one of done, carried, stops, kept and
// dropped; the draft's new ids are added; done is never dropped (§8.6).
func TestDraftDiffIsAPartition(t *testing.T) {
	in := ok()
	tasks := []Task{task("done-kept"), task("done-left"), task("carried"), task("stopped"), task("kept"), task("dropped")}
	in.Facts["done-kept"] = Fact{Done: 5}
	in.Facts["done-left"] = Fact{Done: 6}
	in.Board["carried-impl"] = entry("accepted", &bus.RequestInfo{ID: "1-0", AcceptedAt: 1})
	in.Board["stopped-impl"] = entry("working", &bus.RequestInfo{ID: "2-0", AcceptedAt: 1})
	active := File{Plan: "v0", Tasks: tasks}
	draft := File{Plan: "v1", Tasks: []Task{task("done-kept"), task("carried"), task("kept"), task("new")}}
	d, err := DraftDiff(active, Derive(active, in), draft)
	if err != nil {
		t.Fatal(err)
	}
	for name, c := range map[string][2][]string{
		"done": {d.Done, {"done-kept", "done-left"}}, "carried": {d.Carried, {"carried"}}, "stops": {d.Stops, {"stopped"}},
		"kept": {d.Kept, {"kept"}}, "dropped": {d.Dropped, {"dropped"}}, "added": {d.Added, {"new"}},
	} {
		if !slices.Equal(c[0], c[1]) {
			t.Errorf("%s %q, want %q", name, c[0], c[1])
		}
	}
	seen := map[string]int{}
	for _, l := range [][]string{d.Done, d.Carried, d.Stops, d.Kept, d.Dropped} {
		for _, id := range l {
			seen[id]++
		}
	}
	for _, tk := range tasks {
		if seen[tk.ID] != 1 {
			t.Errorf("%s counted %d times", tk.ID, seen[tk.ID])
		}
	}
	// A failed read is never "not in hand": refused.
	in.BoardOK = false
	if _, err := DraftDiff(active, Derive(active, in), draft); err == nil || !strings.Contains(err.Error(), "cannot tell whether carried is in hand: a read failed") {
		t.Errorf("an Unknown row: %v", err)
	}
}

// The inputs derive reads for a task, named for the load's re-check
// (§8.5): its board field, its facts field, its mission's field, and the
// project-wide verdict ledger, merge queue and asks, each once.
func TestDraftInputs(t *testing.T) {
	m := task("m", func(t *Task) { t.Mission = "chg/m1"; t.Board = "" })
	shared := task("a2", func(t *Task) { t.Board = "a-impl" })
	got := DraftInputs("demo", []Task{task("a"), task("b", person), m, shared})
	want := []bus.DraftInput{
		{Kind: bus.InputField, Key: "demo:board", Field: "a-impl"},
		{Kind: bus.InputField, Key: "demo:plan:facts", Field: "a"},
		{Kind: bus.InputField, Key: "demo:plan:facts", Field: "b"},
		{Kind: bus.InputField, Key: "demo:plan:facts", Field: "m"},
		{Kind: bus.InputField, Key: "demo:missions:chg", Field: "m1"},
		{Kind: bus.InputField, Key: "demo:plan:facts", Field: "a2"},
		{Kind: bus.InputLastEntry, Key: "demo:verdicts"},
		{Kind: bus.InputHashDigest, Key: "demo:mergequeue"},
		{Kind: bus.InputHashDigest, Key: "demo:asks"},
	}
	if !slices.Equal(got, want) {
		t.Errorf("inputs\n%+v\nwant\n%+v", got, want)
	}
	if got := DraftInputs("demo", nil); got != nil {
		t.Errorf("no task: %+v", got)
	}
}
