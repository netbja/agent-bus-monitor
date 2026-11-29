package dispatchsvc

import (
	"context"
	"testing"
	"time"

	"github.com/netbja/agent-bus-monitor/bus"
)

// The orphan pass inside the merge queue's pass (cleaning-up-agents §8.3):
// a lost owner's request whose delivery PR merged is closed (via delivery),
// a squash merge included, since the PR is judged and not the head's
// ancestry; the same request of a live owner is left; a PR not read
// (no gh) closes nothing.
func TestMergeQueuePassClosesAGoneOwnersRequest(t *testing.T) {
	ctx := context.Background()
	c, b := mqChore(t, "git@github.com:netbja/agent-bus-monitor.git")
	head := "6666666666666666666666666666666666666666"
	for _, task := range []string{"lost-pr", "lost-pr2", "live-pr", "other-base"} {
		owner := map[string]string{"lost-pr": "coder", "lost-pr2": "coder", "live-pr": "docs", "other-base": "coder"}[task]
		base := "main"
		if task == "other-base" {
			base = "dev" // not the base this pass read: not judged
		}
		if _, err := b.Request(ctx, task, "master", owner, "", "x", time.Hour); err != nil {
			t.Fatal(err)
		}
		if err := b.AcceptRequest(ctx, task, owner); err != nil {
			t.Fatal(err)
		}
		if _, _, err := b.RecordDelivered(ctx, task, owner, bus.DeliveredLink{PR: 9, Head: head, Branch: "coder/" + task, Base: base}); err != nil {
			t.Fatal(err)
		}
	}
	rdb, err := bus.Connect("") // the test broker bustest configured
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { rdb.Close() })
	for _, a := range []string{"coder", "docs"} {
		if err := rdb.HSet(ctx, bus.AgentsKey(b.Project()), a, `{"state":"idle","ts":1700000000000,"pane":"t-`+a+`","pid":42,"pid_start":5}`).Err(); err != nil {
			t.Fatal(err)
		}
	}
	c.liveTerms = func(context.Context) map[string]bool { return map[string]bool{"docs": true} } // coder's terminal is gone
	var asked []int
	c.prMerged = func(_ context.Context, _ string, _ []string, pr int, h, base string) (bool, error) {
		asked = append(asked, pr)
		return pr == 9 && h == head, nil // merged as a squash: its head is in no base
	}
	if err := c.pass(ctx, "mq"); err != nil {
		t.Fatal(err)
	}
	s, r := stateOf(t, b, "lost-pr")
	if s != "done" || r.ClosedOnMerge == nil || r.ClosedOnMerge.Via != "delivery" || r.ClosedOnMerge.PR != 9 || !r.ClosedOnMerge.OwnerGone {
		t.Fatalf("lost-pr: %s %+v", s, r.ClosedOnMerge)
	}
	if s, _ := stateOf(t, b, "lost-pr2"); s != "done" {
		t.Fatalf("lost-pr2: %s", s)
	}
	for _, task := range []string{"live-pr", "other-base"} {
		if s, _ := stateOf(t, b, task); s != "accepted" {
			t.Fatalf("%s: %s", task, s)
		}
	}
	if len(asked) != 1 {
		t.Fatalf("the PR read %d times (%v), want once per link per pass", len(asked), asked)
	}
	// No gh: no PR judged, nothing closed.
	if _, err := b.Request(ctx, "no-gh", "master", "coder", "", "x", time.Hour); err != nil {
		t.Fatal(err)
	}
	if err := b.AcceptRequest(ctx, "no-gh", "coder"); err != nil {
		t.Fatal(err)
	}
	if _, _, err := b.RecordDelivered(ctx, "no-gh", "coder", bus.DeliveredLink{PR: 10, Head: head, Branch: "coder/x", Base: "main"}); err != nil {
		t.Fatal(err)
	}
	c.hasGH = func([]string) bool { return false }
	c.github = nil
	_ = c.pass(ctx, "mq")
	if s, _ := stateOf(t, b, "no-gh"); s != "accepted" {
		t.Fatalf("no gh: %s", s)
	}
}
