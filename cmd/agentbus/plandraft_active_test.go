package main

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/redis/go-redis/v9"

	"github.com/netbja/agent-bus-monitor/bus"
	"github.com/netbja/agent-bus-monitor/plan"
)

// onboarding §8.1 step 4, §8.5, §8.6 (spec
// docs/superpowers/specs/2026-11-27-project-onboarding-design.md): a draft
// over an active plan, its question, and its load.

const activeV1 = `{"plan":"v1","goal":"g","tasks":[
 {"id":"roles","title":"Roles","owner":"coder","board":"roles-impl"},
 {"id":"api","title":"API","owner":"coder","board":"api-impl"},
 {"id":"docs","title":"Docs","owner":"coder","board":"docs-impl"},
 {"id":"old","title":"Old","owner":"coder","board":"old-impl"},
 {"id":"shipped","title":"Shipped","owner":"coder","board":"shipped-impl"}]}`

// The draft carries roles (in hand), stops api (in hand, left out), keeps
// docs, drops old, keeps the done shipped, and adds new.
const draftV2 = `{"plan":"v2","goal":"g2","tasks":[
 {"id":"roles","title":"Roles","owner":"coder","board":"roles-impl"},
 {"id":"docs","title":"Docs","owner":"coder","board":"docs-impl"},
 {"id":"shipped","title":"Shipped","owner":"coder","board":"shipped-impl"},
 {"id":"new","title":"New","owner":"coder","board":"new-impl"}]}`

type activeWorld struct {
	b    *bus.Bus
	r    *redis.Client
	repo *draftRepo
	sha  string
}

// newActiveWorld loads activeV1 with roles and api accepted, shipped done,
// facts on roles and old, and commits draftV2 beside it.
func newActiveWorld(t *testing.T) *activeWorld {
	t.Helper()
	b, r := dialMain(t)
	ctx := context.Background()
	p := b.Project()
	t.Cleanup(func() {
		r.Del(context.Background(), bus.PlanKey(p), bus.PlanFactsKey(p), bus.PlanIgnoreKey(p), bus.PlanDraftKey(p), bus.AsksKey(p),
			bus.BoardKey(p), bus.VerdictsKey(p))
	})
	t.Setenv("HERDR_ENV", "")
	if _, err := b.Status(ctx, "master", "idle", "x", bus.AgentIdent{}); err != nil {
		t.Fatal(err)
	}
	w := &activeWorld{b: b, r: r, repo: newDraftRepo(t)}
	w.sha = w.repo.commit(map[string]string{"docs/plans/v1.json": activeV1, "docs/plans/v2.json": draftV2, "BUILD.md": draftBuildMD})
	if code, _, errw := planAs(t, b, w.repo.dir, "master", "load", "docs/plans/v1.json@"+w.sha); code != 0 {
		t.Fatal(errw)
	}
	w.accept("roles-impl")
	w.accept("api-impl")
	r.HSet(ctx, bus.PlanFactsKey(p), "shipped", `{"done":5,"at":5}`, "roles", `{"note":"carry me","at":2}`, "old", `{"note":"drop me","at":3}`)
	if _, err := b.SortUnplanned(ctx, bus.Sort{Action: bus.SortIgnore, Item: "pr:99", By: "master", Reason: "test"}); err != nil {
		t.Fatal(err)
	}
	return w
}

func (w *activeWorld) accept(board string) {
	w.r.HSet(context.Background(), bus.BoardKey(w.b.Project()), board, `{"owner":"coder","state":"accepted","updated":1,"request":{"id":"1-0","accepted_at":1}}`)
}

func (w *activeWorld) ref() string { return "docs/plans/v2.json@" + w.sha }

func TestPlanDraftOverAnActivePlan(t *testing.T) {
	w := newActiveWorld(t)
	d := mustDraft(t, w.b, w.repo.dir, "architect", w.ref())
	rec := mustRecord(t, w.b)
	if rec.Replaces != "docs/plans/v1.json@"+w.sha || rec.Stops != "api" {
		t.Fatalf("record replaces %q, stops %q", rec.Replaces, rec.Stops)
	}
	if d.QID != bus.PlanDraftQID("docs/plans/v2.json", []byte(draftV2), []byte(draftBuildMD), rec.Replaces, []string{"api"}) {
		t.Fatal("the qid does not bind replaces and stops")
	}
	q := askState(t, w.b, d.Ask).Questions[0]
	want := "Adopt plan v2 (docs/plans/v2.json, 4 tasks), replacing v1 (docs/plans/v1.json@" + w.sha[:7] + ")? in both 3, added 1, removed 2; STOPS 1 in progress: api. id " + d.QID
	if q.Question != want {
		t.Errorf("question\n%q\nwant\n%q", q.Question, want)
	}
	for _, l := range []string{"as derived when drafted", "done 1: shipped", "carried 1: roles", "stops 1: api", "kept 1: docs", "dropped 1: old", "added 1: new", "A notes app.", "BUILD.md@" + w.sha[:7]} {
		if !strings.Contains(q.Context, l) {
			t.Errorf("context lacks %q:\n%s", l, q.Context)
		}
	}
	// docs moves into hand (kept → carried): the same files and stops give
	// the same qid and wording, so the replace passes SameQuestion.
	w.accept("docs-impl")
	d2 := mustDraft(t, w.b, w.repo.dir, "architect", w.ref())
	if d2.QID != d.QID || askState(t, w.b, d2.Ask).Questions[0].Question != want {
		t.Fatalf("a kept task moving into hand changed the question: %s", d2.QID)
	}
	if askState(t, w.b, d.Ask).State != "replaced" {
		t.Errorf("the old ask is %s", askState(t, w.b, d.Ask).State)
	}
	// old comes into hand: it now stops, so the qid changes and the
	// question names it.
	w.accept("old-impl")
	d3 := mustDraft(t, w.b, w.repo.dir, "architect", w.ref())
	if d3.QID == d.QID || !strings.Contains(askState(t, w.b, d3.Ask).Questions[0].Question, "STOPS 2 in progress: api, old") {
		t.Fatalf("a new stop: %s %q", d3.QID, askState(t, w.b, d3.Ask).Questions[0].Question)
	}
	if code, out, _ := planAs(t, w.b, w.repo.dir, "", "draft", "show"); code != 0 || !strings.Contains(out, "not approved") {
		t.Fatalf("show: %d %s", code, out)
	}
}

// The question names every stopped task, clipped to 300 characters only
// with "and N more".
func TestAdoptionQuestionNamesEveryStop(t *testing.T) {
	ov := &overActive{plan: "v1", path: "docs/plans/v1.json", commit: "0123456789abcdef", stops: []string{"a", "b"}}
	f := mustParse(t, draftV2)
	if q := adoptionQuestion(f, "docs/plans/v2.json", "plan-x", ov).Question; !strings.Contains(q, "STOPS 2 in progress: a, b. id plan-x") {
		t.Errorf("%q", q)
	}
	many := make([]string, 30)
	for i := range many {
		many[i] = "workstream-task-" + string(rune('a'+i%26)) + string(rune('a'+i/26))
	}
	ov.stops = many
	q := adoptionQuestion(f, "docs/plans/v2.json", "plan-x", ov).Question
	if len([]rune(q)) > 300 || !strings.Contains(q, "STOPS 30 in progress: workstream-task-aa") || !strings.Contains(q, " more. id plan-x") {
		t.Errorf("%d %q", len([]rune(q)), q)
	}
	ov.stops = nil
	if q := adoptionQuestion(f, "docs/plans/v2.json", "plan-x", ov).Question; !strings.Contains(q, "stops nothing in progress") {
		t.Errorf("%q", q)
	}
	// No name fits beside a long path: the count alone, then the path clipped.
	ov.stops = []string{"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaa", "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"}
	long := "docs/plans/" + strings.Repeat("p", 250) + ".json"
	if q := adoptionQuestion(f, long, "plan-x", ov).Question; len([]rune(q)) > 300 || !strings.Contains(q, "STOPS 2 in progress: and 2 more. id plan-x") {
		t.Errorf("%d %q", len([]rune(q)), q)
	}
}

// show says when the active plan is no longer the one the draft replaces.
func TestPlanDraftShowAfterTheActivePlanChanged(t *testing.T) {
	w := newActiveWorld(t)
	mustDraft(t, w.b, w.repo.dir, "architect", w.ref())
	if err := w.b.ClearPlan(context.Background()); err != nil {
		t.Fatal(err)
	}
	if code, out, _ := planAs(t, w.b, w.repo.dir, "", "draft", "show"); code != 0 || !strings.Contains(out, "the draft replaces \"docs/plans/v1.json@"+w.sha+"\": the architect re-drafts") {
		t.Fatalf("%d %s", code, out)
	}
}

// The load over an active plan (§8.5): refused while a dropped task came
// into hand; a stop that finished is reported; carried facts are kept,
// dropped facts and the ignore set go; the stops are printed.
func TestPlanLoadDraftOverAnActivePlan(t *testing.T) {
	w := newActiveWorld(t)
	ctx := context.Background()
	p := w.b.Project()
	d := mustDraft(t, w.b, w.repo.dir, "architect", w.ref())
	if _, _, err := w.b.Answer(ctx, d.Ask, d.QID, "charlie", "yes", ""); err != nil {
		t.Fatal(err)
	}
	if code, out, errw := planAs(t, w.b, w.repo.dir, "", "draft", "show"); code != 0 || !strings.Contains(out, "approved: the person's yes") {
		t.Fatalf("show after the yes: %d %s %s", code, out, errw)
	}
	// old, dropped while not in hand, starts: refused.
	w.accept("old-impl")
	if code, _, errw := planAs(t, w.b, w.repo.dir, "master", "load", w.ref()); code == 0 || !strings.Contains(errw, "old started since the draft: the architect re-drafts") {
		t.Fatalf("a dropped task in hand: %d %q", code, errw)
	}
	w.r.HDel(ctx, bus.BoardKey(p), "old-impl")
	// api, the stop, finished before the load: reported, not refused.
	w.r.HSet(ctx, bus.PlanFactsKey(p), "api", `{"done":9,"at":9}`)
	code, out, errw := planAs(t, w.b, w.repo.dir, "master", "load", w.ref())
	if code != 0 {
		t.Fatalf("load: %s", errw)
	}
	if !strings.Contains(out, "the draft the person approved") || !strings.Contains(out, "finished before the load: api (owner coder, board api-impl)") {
		t.Errorf("load output: %s", out)
	}
	facts, _ := w.r.HGetAll(ctx, bus.PlanFactsKey(p)).Result()
	if facts["roles"] != `{"note":"carry me","at":2}` || facts["shipped"] != `{"done":5,"at":5}` || facts["old"] != "" || facts["api"] != "" {
		t.Errorf("facts after the load: %v", facts)
	}
	if n, _ := w.r.Exists(ctx, bus.PlanIgnoreKey(p), bus.PlanDraftKey(p)).Result(); n != 0 {
		t.Errorf("the ignore set or the draft is left (%d)", n)
	}
	// shipped stays done under the new plan.
	code, out, _ = planAs(t, w.b, w.repo.dir, "", "show", "--json")
	var shown any
	if code != 0 || json.Unmarshal([]byte(out), &shown) != nil || taskState(shown, "shipped") != "done" {
		t.Fatalf("shipped after the load: %q\n%s", taskState(shown, "shipped"), out)
	}
}

func TestPlanLoadDraftPrintsItsStops(t *testing.T) {
	w := newActiveWorld(t)
	ctx := context.Background()
	d := mustDraft(t, w.b, w.repo.dir, "architect", w.ref())
	w.b.Answer(ctx, d.Ask, d.QID, "charlie", "yes", "")
	code, out, errw := planAs(t, w.b, w.repo.dir, "master", "load", w.ref())
	if code != 0 || !strings.Contains(out, "stops api (owner coder, board api-impl): tell its owner") {
		t.Fatalf("%d %s %s", code, out, errw)
	}
}

// The race (§8.5): between the load's derive and its script, a dropped
// task's input changes; the load writes nothing. Run again, part 1
// refuses when the task came into hand.
func TestPlanLoadDraftRaceOnADroppedTask(t *testing.T) {
	for _, c := range []struct {
		name   string
		change func(w *activeWorld)
		inHand bool // run again: part 1 refuses "started since the draft"
	}{
		{"its request accepted", func(w *activeWorld) { w.accept("old-impl") }, true},
		{"a new verdict", func(w *activeWorld) {
			w.r.XAdd(context.Background(), &redis.XAddArgs{Stream: bus.VerdictsKey(w.b.Project()), Values: map[string]any{"subject": "x", "decision": "approve"}})
		}, false},
		{"a new fact on it", func(w *activeWorld) {
			w.r.HSet(context.Background(), bus.PlanFactsKey(w.b.Project()), "old", `{"note":"moved","at":4}`)
		}, false},
		{"the merge queue", func(w *activeWorld) {
			w.r.HSet(context.Background(), bus.MergeQueueKey(w.b.Project()), "items_at", "7")
		}, false},
		{"an ask opened on it", func(w *activeWorld) {
			w.b.Ask(context.Background(), bus.AskDef{From: "coder", Title: "old?", Task: "old",
				Questions: []bus.AskQuestion{{ID: "q1", Header: "h", Question: "q?", Options: []bus.AskOption{{Label: "a"}, {Label: "b"}}}}}, "")
		}, true}, // an agent's task waiting on its ask is in hand
	} {
		t.Run(c.name, func(t *testing.T) {
			w := newActiveWorld(t)
			ctx := context.Background()
			p := w.b.Project()
			t.Cleanup(func() { w.r.Del(context.Background(), bus.MergeQueueKey(p)) })
			d := mustDraft(t, w.b, w.repo.dir, "architect", w.ref())
			w.b.Answer(ctx, d.Ask, d.QID, "charlie", "yes", "")
			before, _ := w.r.Get(ctx, bus.PlanKey(p)).Result()
			afterDraftDerive = func() { c.change(w) }
			code, _, errw := planAs(t, w.b, w.repo.dir, "master", "load", w.ref())
			afterDraftDerive = nil
			if code == 0 || !strings.Contains(errw, "a dropped task's state changed while loading") {
				t.Fatalf("load across the change: %d %q", code, errw)
			}
			if after, _ := w.r.Get(ctx, bus.PlanKey(p)).Result(); after != before {
				t.Fatal("the plan was written")
			}
			if _, ok, _ := w.b.PlanDraft(ctx); !ok {
				t.Fatal("the draft was deleted")
			}
			code, _, errw = planAs(t, w.b, w.repo.dir, "master", "load", w.ref())
			if c.inHand {
				if code == 0 || !strings.Contains(errw, "old started since the draft") {
					t.Fatalf("run again: %d %q", code, errw)
				}
			} else if code != 0 {
				t.Fatalf("run again: %s", errw)
			}
		})
	}
}

// draftV3 leaves out only api, a stop: the load compares no raw input.
const draftV3 = `{"plan":"v3","goal":"g3","tasks":[
 {"id":"roles","title":"Roles","owner":"coder","board":"roles-impl"},
 {"id":"docs","title":"Docs","owner":"coder","board":"docs-impl"},
 {"id":"old","title":"Old","owner":"coder","board":"old-impl"},
 {"id":"shipped","title":"Shipped","owner":"coder","board":"shipped-impl"}]}`

// A read that failed is never "not in hand": draft and load refuse.
func TestPlanDraftOverAnUnreadablePlan(t *testing.T) {
	w := newActiveWorld(t)
	ctx := context.Background()
	p := w.b.Project()
	sha := w.repo.commit(map[string]string{"docs/plans/v3.json": draftV3})
	ref := "docs/plans/v3.json@" + sha
	d := mustDraft(t, w.b, w.repo.dir, "architect", ref)
	if rec := mustRecord(t, w.b); rec.Stops != "api" {
		t.Fatalf("stops %q", rec.Stops)
	}
	w.b.Answer(ctx, d.Ask, d.QID, "charlie", "yes", "")
	w.r.Set(ctx, bus.VerdictsKey(p), "not a stream", 0) // the ledger cannot be read
	if code, _, errw := planAs(t, w.b, w.repo.dir, "architect", "draft", ref); code == 0 || !strings.Contains(errw, "cannot tell whether roles is in hand: a read failed") {
		t.Fatalf("draft over a failed read: %d %q", code, errw)
	}
	if code, _, errw := planAs(t, w.b, w.repo.dir, "master", "load", ref); code == 0 || !strings.Contains(errw, "cannot tell whether roles is in hand: a read failed") {
		t.Fatalf("load over a failed read: %d %q", code, errw)
	}
	if _, ok, _ := w.b.PlanDraft(ctx); !ok {
		t.Fatal("the draft is gone")
	}
}

func mustParse(t *testing.T, body string) plan.File {
	t.Helper()
	f, err := plan.Parse([]byte(body))
	if err != nil {
		t.Fatal(err)
	}
	return f
}

// taskState finds the task id in plan show's JSON and returns its state.
func taskState(v any, id string) string {
	switch x := v.(type) {
	case map[string]any:
		if x["id"] == id {
			s, _ := x["state"].(string)
			return s
		}
		for _, e := range x {
			if s := taskState(e, id); s != "" {
				return s
			}
		}
	case []any:
		for _, e := range x {
			if s := taskState(e, id); s != "" {
				return s
			}
		}
	}
	return ""
}

// --build none (foureyes on b1): an existing project whose BUILD.md is no
// build sheet drafts without one; a plan with checks required cannot.
func TestPlanDraftBuildNone(t *testing.T) {
	b := draftBus(t)
	ctx := context.Background()
	repo := newDraftRepo(t)
	plain := `{"plan":"v9","goal":"g","tasks":[{"id":"a","title":"A","owner":"coder"}]}`
	// A file named none at the root is never read as the build sheet.
	sha := repo.commit(map[string]string{"docs/plans/v9.json": plain, "docs/plans/v0.json": draftPlanV0, "BUILD.md": "# How we build\n", "none": "not a sheet\n"})
	if code, _, errw := planAs(t, b, repo.dir, "architect", "draft", "docs/plans/v9.json@"+sha); code == 0 || !strings.Contains(errw, "plan draft --build none") {
		t.Fatalf("a BUILD.md that is no build sheet: %d %q", code, errw)
	}
	if code, _, errw := planAs(t, b, repo.dir, "architect", "draft", "docs/plans/v0.json@"+sha, "--build", "none"); code == 0 || !strings.Contains(errw, "checks required needs its build sheet") {
		t.Fatalf("--build none, checks required: %d %q", code, errw)
	}
	d := mustDraft(t, b, repo.dir, "architect", "docs/plans/v9.json@"+sha, "--build", "none")
	rec := mustRecord(t, b)
	if rec.Build != "" || rec.BuildPath != "none" || d.QID != bus.PlanDraftQID("docs/plans/v9.json", []byte(plain), nil, "", nil) {
		t.Fatalf("record %+v", rec)
	}
	b.Answer(ctx, d.Ask, d.QID, "charlie", "yes", "")
	if code, out, errw := planAs(t, b, repo.dir, "master", "load", "docs/plans/v9.json@"+sha); code != 0 || !strings.Contains(out, "the draft the person approved") {
		t.Fatalf("load: %d %s %s", code, out, errw)
	}
}
