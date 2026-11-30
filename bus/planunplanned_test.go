package bus

import (
	"context"
	"errors"
	"reflect"
	"testing"
	"time"
)

// plan-lifecycle §A3: {p}:plan:unplanned is the dispatcher's, fenced, for
// the plan it judged (its load time); a new load or no plan reads empty; a
// pass that could not read the forge keeps the previous off-bus items; a
// sorted item (2b) is never dropped by a pass.
func TestPlanUnplanned(t *testing.T) {
	b := dialTest(t)
	ctx := context.Background()
	if ok, err := b.AcquireDispatch(ctx, "mq", time.Minute); err != nil || !ok {
		t.Fatalf("AcquireDispatch %v %v", ok, err)
	}
	if err := b.LoadPlan(ctx, "p.json", "abc1234", []byte(`{"plan":"v","tasks":[{"id":"a","title":"A","owner":"coder"}]}`), []string{"a"}); err != nil {
		t.Fatal(err)
	}
	rec, _, _ := b.Plan(ctx)
	load := rec.LoadedAt
	off := UnplannedItem{Key: "pr:901", Source: UnplannedOffBus, PR: 901, Title: "a hotfix", Head: "abc", MergedAt: 5, URL: "u"}
	req := UnplannedItem{Key: "req:other-task", Source: UnplannedRequest, Task: "other-task", PR: 902, Head: "def", MergedAt: 6}
	if err := b.FencedPutUnplanned(ctx, "mq", load, []UnplannedItem{off, req}, true, ""); err != nil {
		t.Fatal(err)
	}
	got, err := b.PlanUnplanned(ctx)
	if err != nil || !reflect.DeepEqual(got.Items, []UnplannedItem{off, req}) || got.Notice != "" {
		t.Fatalf("read back: %+v %v", got, err)
	}
	// The forge not read this pass: the off-bus items stay, the request ones
	// are this pass's; the notice is kept.
	if err := b.FencedPutUnplanned(ctx, "mq", load, nil, false, "off-bus PRs not read: no forge reader for gitlab"); err != nil {
		t.Fatal(err)
	}
	if got, _ = b.PlanUnplanned(ctx); !reflect.DeepEqual(got.Items, []UnplannedItem{off}) || got.Notice != "off-bus PRs not read: no forge reader for gitlab" {
		t.Fatalf("forge unread: %+v", got)
	}
	// Read again: the old off-bus item no longer listed is gone.
	if err := b.FencedPutUnplanned(ctx, "mq", load, []UnplannedItem{req}, true, ""); err != nil {
		t.Fatal(err)
	}
	if got, _ = b.PlanUnplanned(ctx); !reflect.DeepEqual(got.Items, []UnplannedItem{req}) {
		t.Fatalf("forge read again: %+v", got)
	}
	// A sorted item is kept by every pass, its sort with it.
	sorted := `{"source":"off-bus","pr":903,"title":"t","merged_at":7,"sort":{"action":"ignore","by":"master","at":9,"reason":"a release"}}`
	b.r.HSet(ctx, PlanUnplannedKey(b.project), "pr:903", sorted)
	if err := b.FencedPutUnplanned(ctx, "mq", load, []UnplannedItem{req}, true, ""); err != nil {
		t.Fatal(err)
	}
	got, _ = b.PlanUnplanned(ctx)
	if len(got.Items) != 2 || got.Items[0].Key != "pr:903" || got.Items[0].Sort == nil || got.Items[0].Sort.Reason != "a release" {
		t.Fatalf("a sorted item dropped: %+v", got)
	}
	// Written again by a pass, a sorted item keeps its sort.
	again := UnplannedItem{Key: "pr:903", Source: UnplannedOffBus, PR: 903, Title: "t2", MergedAt: 7}
	if err := b.FencedPutUnplanned(ctx, "mq", load, []UnplannedItem{again, req}, true, ""); err != nil {
		t.Fatal(err)
	}
	if got, _ = b.PlanUnplanned(ctx); got.Items[0].Title != "t2" || got.Items[0].Sort == nil || got.Items[0].Sort.By != "master" {
		t.Fatalf("a rewritten sorted item: %+v", got)
	}

	// An item's key is what plan attach attaches: anything else is refused.
	for _, k := range []string{"", "pr:0", "pr:x", "req:", "issue:4"} {
		if err := b.FencedPutUnplanned(ctx, "mq", load, []UnplannedItem{{Key: k, Source: UnplannedOffBus}}, true, ""); !errors.Is(err, ErrUnplannedKey) {
			t.Errorf("key %q: %v", k, err)
		}
	}
	// Another lease holder: refused, nothing written.
	if err := b.FencedPutUnplanned(ctx, "other", load, nil, true, ""); !errors.Is(err, ErrNotHolder) {
		t.Fatalf("not the holder: %v", err)
	}
	// A pass judged for another load writes nothing (the plan moved since).
	if err := b.FencedPutUnplanned(ctx, "mq", load-1, nil, true, ""); err != nil {
		t.Fatal(err)
	}
	if got, _ = b.PlanUnplanned(ctx); len(got.Items) != 2 {
		t.Fatalf("a pass for an old load wrote: %+v", got)
	}
	// A new load: the hash reads empty, and the next pass replaces it whole.
	time.Sleep(2 * time.Millisecond)
	if err := b.LoadPlan(ctx, "p.json", "abc1235", []byte(`{"plan":"v","tasks":[{"id":"a","title":"A","owner":"coder"}]}`), []string{"a"}); err != nil {
		t.Fatal(err)
	}
	if got, _ = b.PlanUnplanned(ctx); len(got.Items) != 0 {
		t.Fatalf("after a new load: %+v", got)
	}
	rec, _, _ = b.Plan(ctx)
	if err := b.FencedPutUnplanned(ctx, "mq", rec.LoadedAt, []UnplannedItem{off}, true, ""); err != nil {
		t.Fatal(err)
	}
	if got, _ = b.PlanUnplanned(ctx); !reflect.DeepEqual(got.Items, []UnplannedItem{off}) {
		t.Fatalf("the first pass of a new load (the old sorted item gone too): %+v", got)
	}
	// No plan: nothing read, nothing written.
	if err := b.ClearPlan(ctx); err != nil {
		t.Fatal(err)
	}
	if got, _ = b.PlanUnplanned(ctx); len(got.Items) != 0 {
		t.Fatalf("no plan: %+v", got)
	}
	if err := b.FencedPutUnplanned(ctx, "mq", rec.LoadedAt, []UnplannedItem{off}, true, ""); err != nil {
		t.Fatal(err)
	}
	if n, _ := b.r.Exists(ctx, PlanUnplannedKey(b.project)).Result(); n != 0 {
		if got, _ = b.PlanUnplanned(ctx); len(got.Items) != 0 {
			t.Fatalf("no plan, yet a pass wrote: %+v", got)
		}
	}
	// A corrupt item is skipped, never a failed read.
	if err := b.LoadPlan(ctx, "p.json", "abc1236", []byte(`{"plan":"v","tasks":[{"id":"a","title":"A","owner":"coder"}]}`), []string{"a"}); err != nil {
		t.Fatal(err)
	}
	rec, _, _ = b.Plan(ctx)
	if err := b.FencedPutUnplanned(ctx, "mq", rec.LoadedAt, []UnplannedItem{off}, true, ""); err != nil {
		t.Fatal(err)
	}
	b.r.HSet(ctx, PlanUnplannedKey(b.project), "pr:999", "{not json")
	if got, err = b.PlanUnplanned(ctx); err != nil || len(got.Items) != 1 {
		t.Fatalf("a corrupt item: %+v %v", got, err)
	}
}

// The agent user may not write it; the dispatcher may (ACL, §A3).
func TestPlanUnplannedACL(t *testing.T) {
	b := dialTest(t)
	k := PlanUnplannedKey(b.project)
	if c, kind := ClassOf(b.project, k); c != KeyRecord || kind != "plan:unplanned" {
		t.Fatalf("class %v %q", c, kind)
	}
	if got := aclDryRun(t, b.r, ACLAgent, "hset", k, "pr:1", "x"); got == "OK" {
		t.Fatal("the agent may write plan:unplanned")
	}
	if got := aclDryRun(t, b.r, ACLDispatcher, "hset", k, "pr:1", "x"); got != "OK" {
		t.Fatalf("the dispatcher may not write plan:unplanned: %s", got)
	}
}
