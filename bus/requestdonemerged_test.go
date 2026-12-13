package bus

import (
	"context"
	"slices"
	"testing"
	"time"
)

// doneAt is a request to coder, accepted and done with commit.
func doneAt(t *testing.T, b *Bus, task, commit string) {
	t.Helper()
	ctx := context.Background()
	if _, err := b.Request(ctx, task, "master", "coder", "", "build it", time.Hour); err != nil {
		t.Fatal(err)
	}
	if err := b.AcceptRequest(ctx, task, "coder"); err != nil {
		t.Fatal(err)
	}
	if _, err := b.CompleteRequestAt(ctx, task, "coder", "done", commit, "coder/"+task); err != nil {
		t.Fatal(err)
	}
}

// plan-lifecycle §A2: a request already done, whose recorded commit the
// pass found delivered, gets Merged {head, base, pr, at}; fenced; once.
func TestRequestDoneMerged(t *testing.T) {
	b := ciLease(t)
	ctx := context.Background()
	doneAt(t, b, "t1", mHead)
	ok, err := b.FencedRequestDoneMerged(ctx, "tok", "t1", mHead, "dev", 897)
	if err != nil || !ok {
		t.Fatalf("%v %v", ok, err)
	}
	e := boardReq(t, b, "t1")
	m := e.Request.Merged
	if e.State != "done" || m == nil || m.Head != mHead || m.Base != "dev" || m.PR != 897 || m.At == 0 || e.Request.ClosedOnMerge != nil {
		t.Fatalf("merged %+v %+v", e, m)
	}
	evs, _ := b.RecentEvents(ctx, 10)
	if !slices.ContainsFunc(evs, func(v TermEvent) bool {
		return v.Kind == EventRequestMerged && v.Agent == "coder" && v.Detail == "t1 "+mHead+" done"
	}) {
		t.Fatalf("no request-merged event: %+v", evs)
	}
	// Once: a second call writes nothing.
	if ok, err := b.FencedRequestDoneMerged(ctx, "tok", "t1", mHead, "dev", 0); err != nil || ok {
		t.Fatalf("again: %v %v", ok, err)
	}
	// No PR seen: none recorded.
	doneAt(t, b, "t2", mHead)
	if ok, _ := b.FencedRequestDoneMerged(ctx, "tok", "t2", mHead, "dev", 0); !ok || boardReq(t, b, "t2").Request.Merged.PR != 0 {
		t.Fatalf("t2 %+v", boardReq(t, b, "t2").Request.Merged)
	}
}

// Nothing is written on a request not done, on another commit, on one closed
// on merge already, without the lease, or with an invalid argument.
func TestRequestDoneMergedRefusals(t *testing.T) {
	b := ciLease(t)
	ctx := context.Background()
	doneAt(t, b, "t1", mHead)
	if ok, err := b.FencedRequestDoneMerged(ctx, "tok", "t1", mBase, "dev", 0); err != nil || ok {
		t.Fatalf("another commit: %v %v", ok, err)
	}
	if _, err := b.FencedRequestDoneMerged(ctx, "other", "t1", mHead, "dev", 0); err != ErrNotHolder {
		t.Fatalf("no lease: %v", err)
	}
	if ok, err := b.FencedRequestDoneMerged(ctx, "tok", "nope", mHead, "dev", 0); err != nil || ok {
		t.Fatalf("no request: %v %v", ok, err)
	}
	inReview(t, b, "t3", ReviewOpts{Branch: "coder/t3", Commit: mHead, ReviewBase: mBase})
	if ok, err := b.FencedRequestDoneMerged(ctx, "tok", "t3", mHead, "dev", 0); err != nil || ok {
		t.Fatalf("in review: %v %v", ok, err)
	}
	if got, err := b.FencedRequestMerged(ctx, "tok", "t3", "coder/t3", mHead, "dev", 1, 0); err != nil || got != MergedClosed {
		t.Fatalf("close: %q %v", got, err)
	}
	if ok, err := b.FencedRequestDoneMerged(ctx, "tok", "t3", mHead, "dev", 0); err != nil || ok {
		t.Fatalf("closed on merge already: %v %v", ok, err)
	}
	for _, bad := range [][3]string{{"Bad Task", mHead, "dev"}, {"t1", "short", "dev"}, {"t1", mHead, "bad base"}} {
		if _, err := b.FencedRequestDoneMerged(ctx, "tok", bad[0], bad[1], bad[2], 0); err == nil {
			t.Errorf("%v accepted", bad)
		}
	}
	if _, err := b.FencedRequestDoneMerged(ctx, "tok", "t1", mHead, "dev", -1); err == nil {
		t.Error("a negative PR accepted")
	}
}

// The branch close records the PR the pass saw for the branch (§A1).
func TestRequestMergedRecordsThePR(t *testing.T) {
	b := ciLease(t)
	ctx := context.Background()
	inReview(t, b, "t1", ReviewOpts{Branch: "coder/t1", ReviewBase: mBase})
	if got, err := b.FencedRequestMerged(ctx, "tok", "t1", "coder/t1", mHead, "dev", 1, 896); err != nil || got != MergedClosed {
		t.Fatalf("%q %v", got, err)
	}
	if c := boardReq(t, b, "t1").Request.ClosedOnMerge; c == nil || c.PR != 896 || c.Via != "branch" {
		t.Fatalf("close %+v", c)
	}
	inReview(t, b, "t2", ReviewOpts{Branch: "coder/t2", ReviewBase: mBase})
	if _, err := b.FencedRequestMerged(ctx, "tok", "t2", "coder/t2", mHead, "dev", 1, 0); err != nil {
		t.Fatal(err)
	}
	if c := boardReq(t, b, "t2").Request.ClosedOnMerge; c == nil || c.PR != 0 {
		t.Fatalf("no PR seen: %+v", c)
	}
}

// G8: a request done with a short commit (request done --commit takes 7 to
// 40 hex digits) gets Merged with the full head the pass resolved it to,
// when the recorded commit starts that head; a recorded commit that is not
// the request's, or does not start the head, writes nothing or is refused.
func TestRequestDoneMergedShortCommit(t *testing.T) {
	b := ciLease(t)
	ctx := context.Background()
	short := mHead[:8]
	doneAt(t, b, "s1", short)
	if ok, err := b.FencedRequestDoneMergedAs(ctx, "tok", "s1", short, mHead, "dev", 0); err != nil || !ok {
		t.Fatalf("short: %v %v", ok, err)
	}
	if m := boardReq(t, b, "s1").Request.Merged; m == nil || m.Head != mHead || m.Base != "dev" {
		t.Fatalf("merged %+v, want the full head", m)
	}
	doneAt(t, b, "s2", short)
	if ok, err := b.FencedRequestDoneMergedAs(ctx, "tok", "s2", mHead[:9], mHead, "dev", 0); err != nil || ok {
		t.Fatalf("another recorded commit wrote: %v %v", ok, err)
	}
	if _, err := b.FencedRequestDoneMergedAs(ctx, "tok", "s2", short, mBase, "dev", 0); err == nil {
		t.Fatal("a recorded commit that does not start the head was accepted")
	}
	if _, err := b.FencedRequestDoneMergedAs(ctx, "tok", "s2", "abc", mHead, "dev", 0); err == nil {
		t.Fatal("a 3-digit recorded commit was accepted")
	}
	if boardReq(t, b, "s2").Request.Merged != nil {
		t.Fatal("s2 merged")
	}
}
