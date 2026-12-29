package main

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/netbja/agent-bus-monitor/bus"
	"github.com/netbja/agent-bus-monitor/internal/bustest"
	"github.com/netbja/agent-bus-monitor/plan"
)

// plan-lifecycle §A4 (step 3b): plan next draft <path> writes the next
// plan's skeleton for the drafter: the active plan's tasks not done, the
// plan:next items, NEXT-DIRECTIONS.md's first items. It never writes over
// a file, and a read it cannot make refuses.
func TestReleaseDraftNextSkeleton(t *testing.T) {
	b, repo := planSortFixture(t)
	ctx := context.Background()
	if code, _, errw := runPlanAs(t, b, repo, "master", "", "next", "add", "pr:901", "--reason", "a follow-up"); code != 0 {
		t.Fatalf("next add: %s", errw)
	}
	os.WriteFile(filepath.Join(repo, "NEXT-DIRECTIONS.md"), []byte("# Next\n## v1\n- Export to CSV — acceptance: the export opens\n## v2\n- Later\n"), 0o644)

	if code, _, errw := runPlanAs(t, b, repo, "coder", "", "next", "draft", "docs/plans/v0.23.json"); code == 0 || !strings.Contains(errw, "master's or the architect's") {
		t.Errorf("a coder's skeleton: %d %q", code, errw)
	}
	code, out, errw := runPlanAs(t, b, repo, "architect", "", "next", "draft", "docs/plans/v0.23.json")
	if code != 0 {
		t.Fatalf("next draft: %d %q", code, errw)
	}
	for _, w := range []string{"docs/plans/v0.23.json written (plan v0.23)", "carried 2: roles, release", "next 1: pr-901", "directions 1: export-to-csv",
		"agentbus plan draft --from docs/plans/v0.23.json"} {
		if !strings.Contains(out, w) {
			t.Errorf("output lacks %q: %q", w, out)
		}
	}
	data, err := os.ReadFile(filepath.Join(repo, "docs/plans/v0.23.json"))
	if err != nil {
		t.Fatal(err)
	}
	var f plan.File
	if err := json.Unmarshal(data, &f); err != nil {
		t.Fatalf("%v: %s", err, data)
	}
	var ids []string
	for _, x := range f.Tasks {
		ids = append(ids, x.ID)
	}
	if f.Plan != "v0.23" || !slices.Equal(ids, []string{"roles", "release", "pr-901", "export-to-csv"}) || f.Tasks[2].Title != "a hotfix" ||
		f.Tasks[3].Check != "the export opens" || f.Tasks[1].Priority != "low" {
		t.Fatalf("skeleton: %s", data)
	}

	before, _ := os.ReadFile(filepath.Join(repo, "docs/plans/v0.23.json"))
	if code, _, errw := runPlanAs(t, b, repo, "architect", "", "next", "draft", "docs/plans/v0.23.json"); code == 0 || !strings.Contains(errw, "exists") {
		t.Errorf("over an existing file: %d %q", code, errw)
	}
	if after, _ := os.ReadFile(filepath.Join(repo, "docs/plans/v0.23.json")); string(after) != string(before) {
		t.Error("the existing file changed")
	}
	if code, _, errw := runPlanAs(t, b, repo, "architect", "", "next", "draft", "docs/nowhere/v0.23.json"); code == 0 {
		t.Errorf("a missing directory: %d %q", code, errw)
	}

	// Each failed read refuses, and writes nothing.
	fail := func(name, want string, setup, undo func()) {
		t.Helper()
		setup()
		defer undo()
		code, _, errw := runPlanAs(t, b, repo, "architect", "", "next", "draft", "docs/plans/v9.json")
		if code == 0 || !strings.Contains(errw, want) {
			t.Errorf("%s: %d %q", name, code, errw)
		}
		if _, err := os.Stat(filepath.Join(repo, "docs/plans/v9.json")); err == nil {
			t.Errorf("%s: a file was written", name)
			os.Remove(filepath.Join(repo, "docs/plans/v9.json"))
		}
	}
	dirs := filepath.Join(repo, "NEXT-DIRECTIONS.md")
	fail("NEXT-DIRECTIONS.md unreadable", "NEXT-DIRECTIONS.md", func() { os.Remove(dirs); os.Mkdir(dirs, 0o755) },
		func() { os.Remove(dirs) })
	client, err := bustest.Connect("")
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	key := bus.PlanNextKey(b.Project())
	fail("plan:next corrupt", "plan:next", func() { client.RPush(ctx, key, "{not json") }, func() { client.RPop(ctx, key) })

	// No NEXT-DIRECTIONS.md is no direction, never a refusal.
	if code, out, errw := runPlanAs(t, b, repo, "architect", "", "next", "draft", "docs/plans/v9.json"); code != 0 || !strings.Contains(out, "directions 0") {
		t.Errorf("no NEXT-DIRECTIONS.md: %d %q %q", code, out, errw)
	}
	os.Remove(filepath.Join(repo, "docs/plans/v9.json"))

	b.ClearPlan(ctx)
	if code, _, errw := runPlanAs(t, b, repo, "architect", "", "next", "draft", "docs/plans/v9.json"); code == 0 || !strings.Contains(errw, "no plan is loaded") {
		t.Errorf("no plan: %d %q", code, errw)
	}
}

// plan draft over an active plan: the question's context names the
// unplanned items nobody sorted and the plan:next items the draft does not
// carry, as context only; the question and its id are the same.
func TestReleaseDraftQuestionContext(t *testing.T) {
	b, repo := planSortFixture(t)
	ctx := context.Background()
	p := b.Project()
	client, err := bustest.Connect("")
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	t.Cleanup(func() { client.Del(context.Background(), bus.PlanDraftKey(p), bus.AsksKey(p)) })
	if code, _, errw := runPlanAs(t, b, repo, "master", "", "next", "add", "pr:901", "--reason", "a follow-up"); code != 0 {
		t.Fatalf("next add: %s", errw)
	}
	git := func(args ...string) {
		cmd := exec.Command("git", args...)
		cmd.Dir = repo
		cmd.Env = append(os.Environ(), "GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@t", "GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@t")
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v %s", args, err, out)
		}
	}
	os.WriteFile(filepath.Join(repo, "docs/plans/v0.23.json"), []byte(strings.Replace(testPlan, "v0.22", "v0.23", 1)), 0o644)
	git("add", ".")
	git("commit", "-qm", "v0.23")

	code, _, errw := runPlanAs(t, b, repo, "architect", "", "draft", "--from", "docs/plans/v0.23.json", "--build", "none")
	if code != 0 {
		t.Fatalf("plan draft: %d %q", code, errw)
	}
	d, ok, err := b.PlanDraft(ctx)
	if err != nil || !ok {
		t.Fatalf("draft %v %v", ok, err)
	}
	asks, err := b.Asks(ctx)
	if err != nil {
		t.Fatal(err)
	}
	var qc string
	for _, a := range asks {
		if a.ID == d.Ask {
			qc = a.Questions[0].Context
		}
	}
	for _, w := range []string{"next items not in the draft 1: pr:901 a hotfix", "unplanned not sorted 1 (sort them in busmon): req:other"} {
		if !strings.Contains(qc, w) {
			t.Errorf("context lacks %q:\n%s", w, qc)
		}
	}
	if strings.Contains(qc, "unplanned not sorted 2") {
		t.Errorf("a sorted item listed:\n%s", qc)
	}
	// A draft that carries the item (pr:901 is task pr-901) leaves none out.
	carried := plan.File{Tasks: []plan.Task{{ID: "roles"}, {ID: "pr-901"}}}
	if got := carryContext(ctx, b, carried); !strings.Contains(got, "next items not in the draft 0\n") {
		t.Errorf("a carried item listed: %q", got)
	}
	// req:roles collides with the active task roles: it is task roles-2, so
	// a draft that keeps roles but not roles-2 leaves it out (reviewer-codex
	// on f1f449fa).
	it, _ := json.Marshal(bus.PlanNextItem{Item: "req:roles", Title: "rework", By: "master", At: 1})
	client.RPush(ctx, bus.PlanNextKey(p), string(it))
	if got := carryContext(ctx, b, carried); !strings.Contains(got, "next items not in the draft 1: req:roles rework\n") {
		t.Errorf("a colliding item left out, unreported: %q", got)
	}
	carried.Tasks = append(carried.Tasks, plan.Task{ID: "roles-2"})
	if got := carryContext(ctx, b, carried); !strings.Contains(got, "next items not in the draft 0\n") {
		t.Errorf("a colliding item carried as roles-2, listed: %q", got)
	}
	b.ClearPlan(ctx)
	if got := carryContext(ctx, b, carried); !strings.Contains(got, "next items: not read (no plan is loaded)") {
		t.Errorf("no active plan: %q", got)
	}
}

// A read the context cannot make says so, never an empty list.
func TestReleaseDraftContextFailedRead(t *testing.T) {
	b, _ := planSortFixture(t)
	ctx := context.Background()
	client, err := bustest.Connect("")
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	client.RPush(ctx, bus.PlanNextKey(b.Project()), "{not json")
	got := carryContext(ctx, b, plan.File{})
	if !strings.Contains(got, "next items: not read (") || strings.Contains(got, "next items not in the draft") {
		t.Errorf("a corrupt plan:next: %q", got)
	}
	if !strings.Contains(got, "unplanned not sorted 2") {
		t.Errorf("the unplanned read still reported: %q", got)
	}
}

// Each context line is clipped alone: a long list of next items never
// hides the unplanned line from the person's question (foureyes on
// f1f449fa), and the question's context holds both.
func TestReleaseDraftContextLinesClippedAlone(t *testing.T) {
	b, _ := planSortFixture(t)
	ctx := context.Background()
	client, err := bustest.Connect("")
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	for i := 0; i < 8; i++ {
		it, _ := json.Marshal(bus.PlanNextItem{Item: "pr:" + strconv.Itoa(700+i), Title: strings.Repeat("a long title ", 10), By: "master", At: 1})
		client.RPush(ctx, bus.PlanNextKey(b.Project()), string(it))
	}
	got := carryContext(ctx, b, plan.File{})
	lines := strings.Split(got, "\n")
	if len(lines) != 2 || !strings.HasPrefix(lines[0], "next items not in the draft 8: pr:700") || !strings.HasPrefix(lines[1], "unplanned not sorted 2") {
		t.Fatalf("context %q", got)
	}
	for _, l := range lines {
		if n := len([]rune(l)); n > carryLine {
			t.Errorf("a line of %d runes: %q", n, l)
		}
	}
	def := draftAskDef("architect", plan.File{Plan: "v1"}, "docs/plans/v1.json", "q", "", strings.Repeat("a", 40), &overActive{}, plan.StateDiff{}, got)
	if qc := def.Questions[0].Context; !strings.Contains(qc, "unplanned not sorted 2") {
		t.Errorf("the question lost the unplanned line:\n%s", qc)
	}
}

// An unreadable plan:unplanned says "not read", never "0".
func TestReleaseDraftContextUnplannedNotRead(t *testing.T) {
	b, _ := planSortFixture(t)
	ctx := context.Background()
	client, err := bustest.Connect("")
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	key := bus.PlanUnplannedKey(b.Project())
	client.Del(ctx, key)
	client.Set(ctx, key, "not a hash", 0)
	got := carryContext(ctx, b, plan.File{})
	if !strings.Contains(got, "unplanned: not read (") || strings.Contains(got, "unplanned not sorted") {
		t.Errorf("an unreadable plan:unplanned: %q", got)
	}
	if !strings.Contains(got, "next items not in the draft 0") {
		t.Errorf("the next line still reported: %q", got)
	}
}
