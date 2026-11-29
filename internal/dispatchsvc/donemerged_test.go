package dispatchsvc

import (
	"context"
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/netbja/agent-bus-monitor/bus"
	"github.com/netbja/agent-bus-monitor/mergequeue"
)

const (
	dmShipped   = "6666666666666666666666666666666666666666"
	dmUnshipped = "7777777777777777777777777777777777777777"
)

// doneWith is task, to coder, accepted and done with commit on branch
// (commit "" none).
func doneWith(t *testing.T, b *bus.Bus, task, commit, branch string) {
	t.Helper()
	ctx := context.Background()
	if _, err := b.Request(ctx, task, "master", "coder", "", "x", time.Hour); err != nil {
		t.Fatal(err)
	}
	if err := b.AcceptRequest(ctx, task, "coder"); err != nil {
		t.Fatal(err)
	}
	if _, err := b.CompleteRequestAt(ctx, task, "coder", "done", commit, branch); err != nil {
		t.Fatal(err)
	}
}

// plan-lifecycle §A2: the merge queue's pass gives a request already done
// whose recorded commit is delivered into the base its Merged record, with
// the PR the forge listed for its branch; one not delivered, none, and is
// not judged again at the same base tip; one with no commit is never
// judged. The branch close records its branch's PR too.
func TestMergeQueueChoreMarksDoneMerged(t *testing.T) {
	ctx := context.Background()
	c, b := mqChore(t, "git@github.com:netbja/agent-bus-monitor.git")
	reviewed(t, b, "closing", bus.ReviewOpts{Branch: "feat/request-priority", ReviewBase: cmReviewBase})
	doneWith(t, b, "shipped", dmShipped, "feat/request-priority")
	doneWith(t, b, "unshipped", dmUnshipped, "coder/unshipped")
	doneWith(t, b, "no-commit", "", "")
	var judged []string
	c.delivered = func(_ context.Context, _ string, _ []string, _ string, heads []string) (map[string]bool, error) {
		judged = append(judged, heads...)
		return map[string]bool{mqHead: true, dmShipped: true}, nil
	}
	if err := c.pass(ctx, "mq"); err != nil {
		t.Fatal(err)
	}
	_, r := stateOf(t, b, "shipped")
	if m := r.Merged; m == nil || m.Head != dmShipped || m.Base != "main" || m.PR != 309 || m.At == 0 {
		t.Fatalf("shipped: %+v", r.Merged)
	}
	if _, r = stateOf(t, b, "unshipped"); r.Merged != nil {
		t.Fatalf("unshipped: %+v", r.Merged)
	}
	if _, r = stateOf(t, b, "closing"); r.ClosedOnMerge == nil || r.ClosedOnMerge.PR != 309 {
		t.Fatalf("the branch close's PR: %+v", r.ClosedOnMerge)
	}
	if !slices.Contains(judged, dmUnshipped) {
		t.Fatalf("unshipped not judged: %v", judged)
	}
	// The same base tip: the undelivered head is not judged again, the
	// merged one never.
	judged = nil
	if err := c.pass(ctx, "mq"); err != nil {
		t.Fatal(err)
	}
	if slices.Contains(judged, dmUnshipped) || slices.Contains(judged, dmShipped) {
		t.Fatalf("judged again at the same tip: %v", judged)
	}
}

// The candidates: done, a valid commit, neither merged nor closed on
// merge, done since the window's start; newest first, cut at the limit.
func TestDoneMergeCands(t *testing.T) {
	done := func(at int64, commit string) bus.BoardEntry {
		return bus.BoardEntry{State: "done", Request: &bus.RequestInfo{Commit: commit, RespondedAt: at}}
	}
	board := map[string]bus.BoardEntry{
		"new":     done(300, dmShipped),
		"mid":     done(200, dmShipped),
		"old":     done(100, dmShipped),
		"too-old": done(50, dmShipped),
		"no-sha":  done(250, ""),
		"short":   done(250, "abc"),
		"review":  {State: "review", Request: &bus.RequestInfo{Commit: dmShipped, RespondedAt: 260}},
		"merged":  {State: "done", Request: &bus.RequestInfo{Commit: dmShipped, RespondedAt: 270, Merged: &bus.Merged{Head: dmShipped}}},
		"closed":  {State: "done", Request: &bus.RequestInfo{Commit: dmShipped, RespondedAt: 280, ClosedOnMerge: &bus.MergeClose{Head: dmShipped}}},
		"no-req":  {State: "done"},
	}
	var names []string
	for _, c := range doneMergeCands(board, 100, 2) {
		names = append(names, c.task)
	}
	if !slices.Equal(names, []string{"new", "mid"}) {
		t.Fatalf("%v", names)
	}
	names = nil
	for _, c := range doneMergeCands(board, 100, 10) {
		names = append(names, c.task)
	}
	if !slices.Equal(names, []string{"new", "mid", "old"}) {
		t.Fatalf("%v", names)
	}
}

// The window: 30 days back, or the plan's load when the backfill has not
// run and the plan is older.
func TestDoneMergeSince(t *testing.T) {
	now := time.UnixMilli(100 * 86400000)
	month := now.Add(-doneMergeWindow).UnixMilli()
	if got := doneMergeSince(now, 0, false); got != month {
		t.Fatalf("no plan: %d, want %d", got, month)
	}
	older := now.Add(-60 * 24 * time.Hour).UnixMilli()
	if got := doneMergeSince(now, older, false); got != older {
		t.Fatalf("backfill over an older plan's life: %d", got)
	}
	if got := doneMergeSince(now, older, true); got != month {
		t.Fatalf("backfilled: %d", got)
	}
	if got := doneMergeSince(now, now.Add(-time.Hour).UnixMilli(), false); got != month {
		t.Fatalf("a newer plan narrows nothing: %d", got)
	}
}

// A PR merged since the last pass is no longer in the forge's list: its
// number comes from the last record's items; this pass's list wins.
func TestBranchPRsReadTheLastRecord(t *testing.T) {
	ctx := context.Background()
	c, b := mqChore(t, "git@github.com:netbja/agent-bus-monitor.git")
	rec := bus.MergeQueueRecord{Source: "gh", Items: []bus.MergeItem{{Number: 41, Branch: "feat/old", Head: dmShipped}, {Number: 42, Branch: "feat/both", Head: dmShipped}}}
	if err := b.FencedPutMergeQueue(ctx, "mq", rec); err != nil {
		t.Fatal(err)
	}
	got := c.branchPRs(ctx, []mergequeue.PR{{Number: 43, Branch: "feat/both"}, {Number: 0, Branch: "feat/none"}})
	if got["feat/old"] != 41 || got["feat/both"] != 43 || got["feat/none"] != 0 {
		t.Fatalf("%v", got)
	}
}

// A plan read that fails judges nothing and leaves the backfill to come:
// an older plan's requests are judged once the read works (reviewer-codex).
func TestDoneMergedPlanReadFails(t *testing.T) {
	ctx := context.Background()
	c, b := mqChore(t, "git@github.com:netbja/agent-bus-monitor.git")
	doneWith(t, b, "shipped", dmShipped, "coder/shipped")
	var judged []string
	c.delivered = func(_ context.Context, _ string, _ []string, _ string, heads []string) (map[string]bool, error) {
		judged = append(judged, heads...)
		return map[string]bool{dmShipped: true}, nil
	}
	c.planRead = func(context.Context) (int64, error) { return 0, errors.New("broker down") }
	if got := c.doneMerged(ctx, nil, cmReviewBase, time.Now(), nil); got != nil || c.doneBackfilled || len(judged) != 0 {
		t.Fatalf("a failed plan read: %+v, backfilled %v, judged %v", got, c.doneBackfilled, judged)
	}
	c.planRead = func(context.Context) (int64, error) { return 0, nil }
	if got := c.doneMerged(ctx, nil, cmReviewBase, time.Now(), nil); len(got) != 1 || !c.doneBackfilled {
		t.Fatalf("the read back: %+v, backfilled %v", got, c.doneBackfilled)
	}
}
