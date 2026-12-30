package bus

import (
	"context"
	"strings"
	"testing"
)

func cleanPlan(t *testing.T, b *Bus) {
	t.Cleanup(func() { b.r.Del(context.Background(), PlanKey(b.Project()), PlanFactsKey(b.Project()), PlanIgnoreKey(b.Project())) })
}

func TestPlanLoadIsRefusedForAnUnknownProject(t *testing.T) {
	b := dialTest(t)
	cleanPlan(t, b)
	ctx := context.Background()
	if err := b.LoadPlan(ctx, "docs/plans/v.json", "abc", []byte(`{}`), []string{"a"}); err == nil {
		t.Fatal("a plan was loaded for a project with no key")
	}
	if _, err := b.Status(ctx, "master", "idle", "x", AgentIdent{}); err != nil {
		t.Fatal(err)
	}
	if err := b.LoadPlan(ctx, "docs/plans/v.json", "abc", []byte(`{"plan":"v","tasks":[{"after":[]}]}`), []string{"a", "b"}); err != nil {
		t.Fatal(err)
	}
	rec, ok, err := b.Plan(ctx)
	if err != nil || !ok || rec.Commit != "abc" || rec.Path != "docs/plans/v.json" || rec.LoadedAt == 0 || rec.File != `{"plan":"v","tasks":[{"after":[]}]}` {
		t.Fatalf("plan %+v %v %v", rec, ok, err)
	}
}

func TestPlanKeysDoNotMakeAProjectAppear(t *testing.T) {
	b := dialTest(t)
	cleanPlan(t, b)
	ctx := context.Background()
	b.r.Set(ctx, PlanKey(b.Project()), `{}`, 0)
	b.r.HSet(ctx, PlanFactsKey(b.Project()), "a", `{}`)
	ps, err := Projects(ctx, OnRedis(b.r))
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range ps {
		if p.Project == b.Project() {
			t.Fatal("plan keys alone listed the project")
		}
	}
}

func TestPlanFacts(t *testing.T) {
	b := dialTest(t)
	cleanPlan(t, b)
	ctx := context.Background()
	if err := b.PlanLink(ctx, "a", 1); err == nil {
		t.Fatal("a fact was recorded with no plan loaded")
	}
	b.Status(ctx, "master", "idle", "x", AgentIdent{})
	if err := b.LoadPlan(ctx, "p.json", "c1", []byte(`{}`), []string{"a", "b"}); err != nil {
		t.Fatal(err)
	}
	if err := b.PlanLink(ctx, "a", 102); err != nil {
		t.Fatal(err)
	}
	if err := b.PlanNote(ctx, "a", "waits for the tag"); err != nil {
		t.Fatal(err)
	}
	if err := b.PlanDone(ctx, "b"); err != nil {
		t.Fatal(err)
	}
	for name, err := range map[string]error{
		"link":  b.PlanLink(ctx, "zz", 1),
		"done":  b.PlanDone(ctx, "zz"),
		"note":  b.PlanNote(ctx, "zz", "x"),
		"pr 0":  b.PlanLink(ctx, "a", 0),
		"long":  b.PlanNote(ctx, "a", string(make([]byte, 201))),
		"lines": b.PlanNote(ctx, "a", "x\ny"),
	} {
		if err == nil {
			t.Errorf("%s accepted", name)
		}
	}
	facts, err := b.PlanFacts(ctx)
	if err != nil {
		t.Fatal(err)
	}
	a, bb := facts["a"], facts["b"]
	if a.PR != 102 || a.Note != "waits for the tag" || a.Linked == 0 || a.At == 0 || a.Done != 0 {
		t.Fatalf("a: %+v", a)
	}
	if bb.Done == 0 || bb.At != bb.Done {
		t.Fatalf("b: %+v", bb)
	}

	// A reload keeps the facts of tasks still in the plan and drops the others.
	if err := b.LoadPlan(ctx, "p.json", "c2", []byte(`{}`), []string{"a"}); err != nil {
		t.Fatal(err)
	}
	facts, _ = b.PlanFacts(ctx)
	if _, ok := facts["b"]; ok || facts["a"].PR != 102 {
		t.Fatalf("after reload: %+v", facts)
	}

	if err := b.ClearPlan(ctx); err != nil {
		t.Fatal(err)
	}
	if _, ok, _ := b.Plan(ctx); ok {
		t.Fatal("plan still there after clear")
	}
	if facts, _ := b.PlanFacts(ctx); len(facts) != 0 {
		t.Fatalf("facts after clear: %+v", facts)
	}
}

func TestVerdictsAfterReadsIncrementally(t *testing.T) {
	b := dialTest(t)
	ctx := context.Background()
	var ids []string
	for i, s := range []string{"a", "b", "c"} {
		id, err := b.AppendVerdict(ctx, Verdict{Subject: s, Author: "coder", Reviewer: "foureyes", Decision: "approve", Message: string(rune('x' + i))})
		if err != nil {
			t.Fatal(err)
		}
		ids = append(ids, id)
	}
	first, err := b.VerdictsAfter(ctx, "", 2)
	if err != nil || len(first) != 2 || first[0].ID != ids[0] || first[1].Subject != "b" {
		t.Fatalf("first page %+v %v", first, err)
	}
	rest, err := b.VerdictsAfter(ctx, first[1].ID, 2)
	if err != nil || len(rest) != 1 || rest[0].ID != ids[2] {
		t.Fatalf("after %s: %+v %v", first[1].ID, rest, err)
	}
	none, err := b.VerdictsAfter(ctx, ids[2], 2)
	if err != nil || len(none) != 0 {
		t.Fatalf("nothing new: %+v %v", none, err)
	}
	// The providers are read too (single-approval step 3b: busmon's 7-day
	// provider warning reads the ledger with it).
	id, err := b.AppendVerdict(ctx, Verdict{Subject: "d", Author: "coder", Reviewer: "reviewer-codex", Decision: "approve",
		Message: "ok", AuthorProvider: "anthropic", ReviewerProvider: "openai"})
	if err != nil {
		t.Fatal(err)
	}
	prov, err := b.VerdictsAfter(ctx, ids[2], 2)
	if err != nil || len(prov) != 1 || prov[0].ID != id || prov[0].AuthorProvider != "anthropic" || prov[0].ReviewerProvider != "openai" {
		t.Fatalf("providers: %+v %v", prov, err)
	}
	// VerdictsSince reads by time: from the entry's own millisecond on. c may
	// share d's millisecond (foureyes: flaky when it did), so the read ends
	// with d and holds nothing older than ms.
	ms, _ := splitID(id)
	got, err := b.VerdictsSince(ctx, ms, 10)
	if err != nil || len(got) == 0 || got[len(got)-1].ID != id || got[len(got)-1].ReviewerProvider != "openai" {
		t.Fatalf("since %d: %+v %v", ms, got, err)
	}
	for _, v := range got {
		if v.TS < ms {
			t.Fatalf("since %d read %s, older", ms, v.ID)
		}
	}
	if got, err := b.VerdictsSince(ctx, ms+1, 10); err != nil || len(got) != 0 {
		t.Fatalf("since %d: %+v %v", ms+1, got, err)
	}
}

// plan link --ref (forge-delivery): a ref fact beside the PR, the newer link
// replacing the other; a malformed ref is refused.
func TestPlanLinkRef(t *testing.T) {
	b := dialTest(t)
	cleanPlan(t, b)
	ctx := context.Background()
	b.Status(ctx, "master", "idle", "x", AgentIdent{})
	if err := b.LoadPlan(ctx, "p.json", "c1", []byte(`{}`), []string{"a"}); err != nil {
		t.Fatal(err)
	}
	sha := strings.Repeat("c3", 20)
	if err := b.PlanLink(ctx, "a", 7); err != nil {
		t.Fatal(err)
	}
	if err := b.PlanLinkRef(ctx, "a", "coder/a@"+sha); err != nil {
		t.Fatal(err)
	}
	facts, _ := b.PlanFacts(ctx)
	if f := facts["a"]; f.Ref != "coder/a@"+sha || f.PR != 0 || f.Linked == 0 {
		t.Fatalf("after --ref: %+v", f)
	}
	if err := b.PlanLink(ctx, "a", 8); err != nil {
		t.Fatal(err)
	}
	facts, _ = b.PlanFacts(ctx)
	if f := facts["a"]; f.PR != 8 || f.Ref != "" {
		t.Fatalf("after --pr: %+v", f)
	}
	// A branch holding "@" is legal: the ref splits on its last one (reviewer-codex).
	if err := b.PlanLinkRef(ctx, "a", "coder/a@b@"+sha); err != nil {
		t.Fatalf("a branch with @: %v", err)
	}
	for _, bad := range []string{"coder/a", "@" + sha, "coder/a@abc", "co der@" + sha, "coder/a@" + sha + "\n",
		"feature/foo?bar@" + sha, "a..b@" + sha, "x.lock@" + sha, "HEAD@" + sha} {
		if err := b.PlanLinkRef(ctx, "a", bad); err == nil {
			t.Errorf("ref %q accepted", bad)
		}
	}
}

// plan ignore <pr> (plan-drift): a PR master says belongs to no task (notes,
// a release, a hotfix) warns no more. It needs a plan, and a new load or a
// clear drops it with the plan (its merges came before the new load).
func TestPlanIgnore(t *testing.T) {
	b := dialTest(t)
	cleanPlan(t, b)
	ctx := context.Background()
	if err := ignoreT(ctx, b, 458); err == nil || !strings.Contains(err.Error(), "no plan is loaded") {
		t.Fatalf("no plan: %v", err)
	}
	if _, err := b.Status(ctx, "master", "idle", "x", AgentIdent{}); err != nil {
		t.Fatal(err)
	}
	if err := b.LoadPlan(ctx, "p.json", "abc", []byte(`{}`), []string{"a"}); err != nil {
		t.Fatal(err)
	}
	for _, pr := range []int{458, 460, 458} {
		if err := ignoreT(ctx, b, pr); err != nil {
			t.Fatal(err)
		}
	}
	if err := ignoreT(ctx, b, 0); err == nil {
		t.Fatal("PR 0 ignored")
	}
	got, err := b.PlanIgnored(ctx)
	if err != nil || len(got) != 2 || !got[458] || !got[460] {
		t.Fatalf("ignored %v %v", got, err)
	}
	if err := b.LoadPlan(ctx, "p.json", "def", []byte(`{}`), []string{"a"}); err != nil {
		t.Fatal(err)
	}
	if got, _ := b.PlanIgnored(ctx); len(got) != 0 {
		t.Fatalf("a new load kept %v", got)
	}
	ignoreT(ctx, b, 461)
	if err := b.ClearPlan(ctx); err != nil {
		t.Fatal(err)
	}
	if got, _ := b.PlanIgnored(ctx); len(got) != 0 {
		t.Fatalf("a clear kept %v", got)
	}
	if c, k := ClassOf(b.Project(), PlanIgnoreKey(b.Project())); c != KeyRecord || k != "plan:ignore" {
		t.Fatalf("class %v %q", c, k)
	}
}
