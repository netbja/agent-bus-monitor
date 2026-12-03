package bus

import (
	"context"
	"fmt"
	"testing"
)

// plan attach (plan-lifecycle §A1 rule 2): a request or a PR tied to a task
// by hand, in order, each once; an item that names neither, or a task not
// in the plan, is refused.
func TestPlanAttach(t *testing.T) {
	b := dialTest(t)
	ctx := context.Background()
	b.Status(ctx, "master", "idle", "x", AgentIdent{})
	if err := b.LoadPlan(ctx, "p.json", "c1", []byte(`{"tasks":[{"id":"parser"}]}`), []string{"parser"}); err != nil {
		t.Fatal(err)
	}
	for _, item := range []string{"req:wip-limit-step1", "pr:817", "req:wip-limit-step1"} {
		if err := attachT(ctx, b, "parser", item); err != nil {
			t.Fatalf("%s: %v", item, err)
		}
	}
	facts, err := b.PlanFacts(ctx)
	if err != nil {
		t.Fatal(err)
	}
	a := facts["parser"].Attached
	if len(a) != 2 || a[0].Item != "req:wip-limit-step1" || a[1].Item != "pr:817" || a[0].At == 0 || facts["parser"].At == 0 {
		t.Fatalf("attached %+v", a)
	}
	for _, bad := range []string{"", "pr:0", "pr:-3", "pr:x", "pr:017", "pr:+5", "req:Bad Name", "branch:feat/x", "req:"} {
		if err := attachT(ctx, b, "parser", bad); err == nil {
			t.Errorf("%q attached", bad)
		}
	}
	if err := attachT(ctx, b, "lexer", "pr:1"); err == nil {
		t.Error("a task not in the plan attached to")
	}
}

// attachT and ignoreT are master's sorts (plan-lifecycle §A3, SortUnplanned).
func attachT(ctx context.Context, b *Bus, task, item string) error {
	_, err := b.SortUnplanned(ctx, Sort{Action: SortAttach, Task: task, Item: item, By: "master", Reason: "test"})
	return err
}

func ignoreT(ctx context.Context, b *Bus, pr int) error {
	_, err := b.SortUnplanned(ctx, Sort{Action: SortIgnore, Item: fmt.Sprintf("pr:%d", pr), By: "master", Reason: "test"})
	return err
}
