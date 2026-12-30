package dispatchsvc

import (
	"context"
	"slices"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/netbja/agent-bus-monitor/bus"
	"github.com/netbja/agent-bus-monitor/internal/bustest"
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
	rdb, err := bustest.Connect("") // the test broker bustest configured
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

// §8.4's flag inside the pass (step 4c): a running owner's request whose
// delivery PR merged, and one with only a name match (an approve under its
// task's subject since the request, its head in the base), each tell master
// once per head; an approve older than the request is another task's. A
// request no longer open has its mark dropped.
func TestMergeQueuePassFlagsAMergedOpenRequest(t *testing.T) {
	ctx := context.Background()
	c, b := mqChore(t, "git@github.com:netbja/agent-bus-monitor.git")
	head, named := "6666666666666666666666666666666666666666", "7777777777777777777777777777777777777777"
	unmerged := "8888888888888888888888888888888888888888"
	approveAt := func(subject, h string) {
		t.Helper()
		if _, err := b.AppendVerdict(ctx, bus.Verdict{Subject: subject, Author: "docs", Reviewer: "foureyes", Decision: "approve", Head: h}); err != nil {
			t.Fatal(err)
		}
	}
	approve := func(subject string) { t.Helper(); approveAt(subject, named) }
	approve("old-name") // before its request: not its approve
	time.Sleep(5 * time.Millisecond)
	for _, task := range []string{"live-pr", "named", "old-name", "docs-task", "pr-newer", "name-newer"} {
		if _, err := b.Request(ctx, task, "master", "docs", "", "x", time.Hour); err != nil {
			t.Fatal(err)
		}
		if err := b.AcceptRequest(ctx, task, "docs"); err != nil {
			t.Fatal(err)
		}
	}
	if _, _, err := b.RecordDelivered(ctx, "live-pr", "docs", bus.DeliveredLink{PR: 9, Head: head, Branch: "docs/live-pr", Base: "main"}); err != nil {
		t.Fatal(err)
	}
	time.Sleep(5 * time.Millisecond)
	approve("named")
	approve("pr-docs-task") // docs' subject for its PR
	// Both subjects approved: the newer approve's head is the one judged
	// (foureyes on 4c-1), whichever subject it is under.
	approveAt("pr-newer", unmerged)
	time.Sleep(5 * time.Millisecond)
	approveAt("pr-pr-newer", named)
	approveAt("pr-name-newer", unmerged)
	time.Sleep(5 * time.Millisecond)
	approveAt("name-newer", named)
	if err := b.ReviewRequest(ctx, "docs-task", "docs", "", "in review"); err != nil {
		t.Fatal(err)
	}
	rdb, err := bustest.Connect("")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { rdb.Close() })
	if err := rdb.HSet(ctx, bus.AgentsKey(b.Project()), "docs", `{"state":"working","ts":1700000000000,"pane":"t-docs","pid":42,"pid_start":5}`).Err(); err != nil {
		t.Fatal(err)
	}
	c.liveTerms = func(context.Context) map[string]bool { return map[string]bool{"docs": true} }
	c.prMerged = func(context.Context, string, []string, int, string, string) (bool, error) { return true, nil }
	judged := 0
	c.delivered = func(_ context.Context, _ string, _ []string, _ string, heads []string) (map[string]bool, error) {
		out := map[string]bool{}
		for _, h := range heads {
			if h == named {
				judged++
			}
			out[h] = h == named
		}
		return out, nil
	}
	flags := func() []string {
		t.Helper()
		ms, err := rdb.XRange(ctx, bus.StreamKey(b.Project(), "cmd"), "-", "+").Result()
		if err != nil {
			t.Fatal(err)
		}
		var out []string
		for _, m := range ms {
			if s, _ := m.Values["command"].(string); m.Values["target"] == "master" && m.Values["from"] == "dispatch" && strings.Contains(s, "stays open") {
				out = append(out, s)
			}
		}
		return out
	}
	for range 2 {
		if err := c.pass(ctx, "mq"); err != nil {
			t.Fatal(err)
		}
	}
	// Per pass, the queue's own judgements read the approved head twice
	// (its run's deliveries, close on merge's) and the name match once,
	// though two requests share it.
	if judged != 6 {
		t.Fatalf("the approved head judged %d times in 2 passes, want 3 per pass", judged)
	}
	got := flags()
	want := []string{
		"live-pr (accepted, docs running): its PR #9 merged into main; close it (agentbus request done live-pr …) or say why it stays open.",
		"named (accepted, docs running): head 77777777, approved under its name, merged into main (deliver recorded no link); close it (agentbus request done named …) or say why it stays open.",
		"docs-task (review, docs running): head 77777777, approved under its name, merged into main (deliver recorded no link); close it (agentbus request done docs-task …) or say why it stays open.",
		"pr-newer (accepted, docs running): head 77777777, approved under its name, merged into main (deliver recorded no link); close it (agentbus request done pr-newer …) or say why it stays open.",
		"name-newer (accepted, docs running): head 77777777, approved under its name, merged into main (deliver recorded no link); close it (agentbus request done name-newer …) or say why it stays open.",
	}
	sort.Strings(got)
	sort.Strings(want)
	if !slices.Equal(got, want) {
		t.Fatalf("flags:\n%s", strings.Join(got, "\n"))
	}
	for task, s := range map[string]string{"live-pr": "accepted", "named": "accepted", "old-name": "accepted", "docs-task": "review"} {
		if st, _ := stateOf(t, b, task); st != s {
			t.Fatalf("%s: %s", task, st)
		}
	}
	marks, _ := b.QuotaMarks(ctx)
	if marks[bus.MergedOpenMark("named")] != named || marks[bus.MergedOpenMark("live-pr")] != head {
		t.Fatalf("marks %v", marks)
	}
	if _, err := b.CompleteRequest(ctx, "named", "docs", "merged"); err != nil {
		t.Fatal(err)
	}
	if err := rdb.HDel(ctx, bus.BoardKey(b.Project()), "live-pr").Err(); err != nil { // forgotten
		t.Fatal(err)
	}
	if err := c.pass(ctx, "mq"); err != nil {
		t.Fatal(err)
	}
	marks, _ = b.QuotaMarks(ctx)
	_, namedOn := marks[bus.MergedOpenMark("named")]
	_, liveOn := marks[bus.MergedOpenMark("live-pr")]
	if namedOn || liveOn || marks[bus.MergedOpenMark("docs-task")] != named {
		t.Fatalf("a closed or forgotten request's mark kept, or one in review dropped: %v", marks)
	}
}
