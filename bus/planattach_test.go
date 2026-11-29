package bus

import (
	"context"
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
		if err := b.PlanAttach(ctx, "parser", item); err != nil {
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
		if err := b.PlanAttach(ctx, "parser", bad); err == nil {
			t.Errorf("%q attached", bad)
		}
	}
	if err := b.PlanAttach(ctx, "lexer", "pr:1"); err == nil {
		t.Error("a task not in the plan attached to")
	}
}
