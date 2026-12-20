package bus

import (
	"context"
	"reflect"
	"testing"
	"time"
)

// delivery-base-ui §4 (a): Fresh is merge approval's test of a current pass,
// one method: a success (no reason) whose items time is the attempt's, at most
// MergeQueueFresh before now. Any other record is not fresh.
func TestMergeQueueRecordFresh(t *testing.T) {
	now := time.UnixMilli(10_000_000)
	at := now.Add(-time.Minute).UnixMilli()
	for name, c := range map[string]struct {
		rec  MergeQueueRecord
		want bool
	}{
		"a fresh success":    {MergeQueueRecord{ItemsAt: at, AttemptedAt: at}, true},
		"at the bound":       {MergeQueueRecord{ItemsAt: now.Add(-MergeQueueFresh).UnixMilli(), AttemptedAt: now.Add(-MergeQueueFresh).UnixMilli()}, true},
		"past the bound":     {MergeQueueRecord{ItemsAt: now.Add(-MergeQueueFresh - time.Millisecond).UnixMilli(), AttemptedAt: now.Add(-MergeQueueFresh - time.Millisecond).UnixMilli()}, false},
		"a failed last pass": {MergeQueueRecord{ItemsAt: at - 1000, AttemptedAt: at, Reason: "gh timed out"}, false},
		"a reason alone":     {MergeQueueRecord{ItemsAt: at, AttemptedAt: at, Reason: "x"}, false},
		"an older items":     {MergeQueueRecord{ItemsAt: at - 1000, AttemptedAt: at}, false},
		"no pass":            {MergeQueueRecord{}, false},
	} {
		if got := c.rec.Fresh(now); got != c.want {
			t.Errorf("%s: %v, want %v", name, got, c.want)
		}
	}
}

// A success writes pr_bases (open non-draft PRs counted by base) with its
// items; a failed pass keeps them, as it keeps the items; a record whose
// pr_bases were not written by its last success (an older dispatcher's
// success after a newer one's) reads none.
func TestMergeQueuePRBases(t *testing.T) {
	b := dialTest(t)
	ctx := context.Background()
	if ok, err := b.AcquireDispatch(ctx, "mq", time.Minute); err != nil || !ok {
		t.Fatalf("AcquireDispatch %v %v", ok, err)
	}
	if err := b.FencedPutMergeQueue(ctx, "mq", MergeQueueRecord{Source: "gh", PRBases: map[string]int{"dev": 3}}); err != nil {
		t.Fatal(err)
	}
	rec, err := b.MergeQueue(ctx)
	if err != nil || !reflect.DeepEqual(rec.PRBases, map[string]int{"dev": 3}) {
		t.Fatalf("after a success: %+v %v", rec.PRBases, err)
	}
	if err := b.FencedPutMergeQueue(ctx, "mq", MergeQueueRecord{Source: "gh", Reason: "gh timed out", PRBases: map[string]int{"main": 9}}); err != nil {
		t.Fatal(err)
	}
	if rec, _ = b.MergeQueue(ctx); !reflect.DeepEqual(rec.PRBases, map[string]int{"dev": 3}) || rec.Fresh(time.Now()) {
		t.Fatalf("a failed pass keeps the last success's, and is not fresh: %+v", rec)
	}
	if err := b.FencedPutMergeQueue(ctx, "mq", MergeQueueRecord{Source: "gh"}); err != nil {
		t.Fatal(err)
	}
	if rec, _ = b.MergeQueue(ctx); rec.PRBases == nil || len(rec.PRBases) != 0 {
		t.Fatalf("no open PR is {}: %#v", rec.PRBases)
	}
	// An older dispatcher's success: items and items_at move, pr_bases do not.
	if err := b.FencedPutMergeQueue(ctx, "mq", MergeQueueRecord{Source: "gh", PRBases: map[string]int{"dev": 1}}); err != nil {
		t.Fatal(err)
	}
	time.Sleep(3 * time.Millisecond)
	if err := b.r.HSet(ctx, MergeQueueKey(b.project), "items_at", "1", "attempted_at", "1").Err(); err != nil {
		t.Fatal(err)
	}
	if rec, _ = b.MergeQueue(ctx); rec.PRBases != nil {
		t.Fatalf("pr_bases of another pass: %#v", rec.PRBases)
	}
	// A record with no pr_bases at all reads none.
	if err := b.r.HDel(ctx, MergeQueueKey(b.project), "pr_bases", "pr_bases_at").Err(); err != nil {
		t.Fatal(err)
	}
	if rec, _ = b.MergeQueue(ctx); rec.PRBases != nil {
		t.Fatalf("absent: %#v", rec.PRBases)
	}
}

// claude-bp §1.1: a success writes the base tip it judged against; a failed
// pass keeps the last success's, as it keeps the items.
func TestMergeQueueBaseTip(t *testing.T) {
	b := dialTest(t)
	ctx := context.Background()
	if ok, err := b.AcquireDispatch(ctx, "mq", time.Minute); err != nil || !ok {
		t.Fatalf("AcquireDispatch %v %v", ok, err)
	}
	if rec, _ := b.MergeQueue(ctx); rec.BaseTip != "" {
		t.Fatalf("no pass yet: base_tip %q", rec.BaseTip)
	}
	tip := "1111111111111111111111111111111111111111"
	if err := b.FencedPutMergeQueue(ctx, "mq", MergeQueueRecord{Source: "gh", BaseTip: tip}); err != nil {
		t.Fatal(err)
	}
	if rec, _ := b.MergeQueue(ctx); rec.BaseTip != tip {
		t.Fatalf("after a success: base_tip %q", rec.BaseTip)
	}
	if err := b.FencedPutMergeQueue(ctx, "mq", MergeQueueRecord{Source: "gh", Reason: "gh timed out", BaseTip: "2222222222222222222222222222222222222222"}); err != nil {
		t.Fatal(err)
	}
	if rec, _ := b.MergeQueue(ctx); rec.BaseTip != tip {
		t.Fatalf("a failed pass moved the base tip: %q", rec.BaseTip)
	}
}
