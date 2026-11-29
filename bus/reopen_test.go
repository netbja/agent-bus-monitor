package bus

import (
	"context"
	"errors"
	"strings"
	"testing"
)

// cleaning-up-agents §8.5 (step 4c): request reopen puts a request closed on
// merge back in the state it was closed from, its close kept in reopened.

func TestCloseRecordsItsFromState(t *testing.T) {
	b := ciLease(t)
	ctx := context.Background()
	l := DeliveredLink{PR: 7, Head: mHead, Branch: "coder/t1", Base: "dev"}
	delivered(t, b, "t1", l)
	if ok, err := b.FencedRequestMergedDelivery(ctx, "tok", "t1", "accepted", "coder", OwnerRead{Absent: true}, l); err != nil || !ok {
		t.Fatalf("close: %v %v", ok, err)
	}
	if c := boardReq(t, b, "t1").Request.ClosedOnMerge; c == nil || c.From != "accepted" {
		t.Fatalf("delivery close from: %+v", c)
	}
	inReview(t, b, "t2", ReviewOpts{Branch: "coder/t2", Commit: mHead, ReviewBase: mBase})
	if v, err := b.FencedRequestMerged(ctx, "tok", "t2", "coder/t2", mHead, "dev", 1, 0); err != nil || v != MergedClosed {
		t.Fatalf("branch close: %q %v", v, err)
	}
	if c := boardReq(t, b, "t2").Request.ClosedOnMerge; c == nil || c.From != "review" {
		t.Fatalf("branch close from: %+v", c)
	}
}

func TestReopenRequest(t *testing.T) {
	b := ciLease(t)
	ctx := context.Background()
	l := DeliveredLink{PR: 7, Head: mHead, Branch: "coder/t1", Base: "dev"}
	delivered(t, b, "t1", l)
	if ok, err := b.FencedRequestMergedDelivery(ctx, "tok", "t1", "accepted", "coder", OwnerRead{Absent: true}, l); err != nil || !ok {
		t.Fatalf("close: %v %v", ok, err)
	}
	if _, err := b.ReopenRequest(ctx, "t1", "master", "", false); err == nil {
		t.Fatal("no reason: reopened")
	}
	state, err := b.ReopenRequest(ctx, "t1", "master", "step 2 still runs", false)
	if err != nil || state != "accepted" {
		t.Fatalf("reopen: %q %v", state, err)
	}
	e := boardReq(t, b, "t1")
	r := e.Request
	if e.State != "accepted" || r.ClosedOnMerge != nil || r.RespondedAt != 0 || r.Delivered != nil {
		t.Fatalf("reopened entry %+v %+v", e, r)
	}
	if o := r.Reopened; o == nil || o.By != "master" || o.Reason != "step 2 still runs" || o.At == 0 || o.Person ||
		o.ClosedOnMerge == nil || o.ClosedOnMerge.Via != "delivery" || o.ClosedOnMerge.PR != 7 {
		t.Fatalf("reopened %+v", r.Reopened)
	}
	// Reopened since: no longer done on a merge, refused.
	if _, err := b.ReopenRequest(ctx, "t1", "master", "again", false); err == nil {
		t.Fatal("reopened twice")
	}
	// A plain done is refused.
	if _, err := b.Request(ctx, "t3", "master", "coder", "", "x", 0); err != nil {
		t.Fatal(err)
	}
	if err := b.AcceptRequest(ctx, "t3", "coder"); err != nil {
		t.Fatal(err)
	}
	if _, err := b.CompleteRequest(ctx, "t3", "coder", "done"); err != nil {
		t.Fatal(err)
	}
	if _, err := b.ReopenRequest(ctx, "t3", "master", "why", false); err == nil || !strings.Contains(err.Error(), "closed on merge") {
		t.Fatalf("plain done: %v", err)
	}
	// Its body gone from the cmd stream (retention): refused, as an accept
	// would be (reviewer-codex on 4c-1).
	delivered(t, b, "t6", l)
	if ok, err := b.FencedRequestMergedDelivery(ctx, "tok", "t6", "accepted", "coder", OwnerRead{Absent: true}, l); err != nil || !ok {
		t.Fatalf("close t6: %v %v", ok, err)
	}
	if err := b.r.XDel(ctx, StreamKey(b.Project(), "cmd"), boardReq(t, b, "t6").Request.ID).Err(); err != nil {
		t.Fatal(err)
	}
	if _, err := b.ReopenRequest(ctx, "t6", "master", "why", false); err == nil || !strings.Contains(err.Error(), "request body missing") || !errors.Is(err, ErrRequestRefused) {
		t.Fatalf("body missing: %v", err)
	}
	if e := boardReq(t, b, "t6"); e.State != "done" {
		t.Fatalf("body missing, yet reopened: %+v", e)
	}
	if _, err := b.ReopenRequest(ctx, "nope", "master", "why", false); err == nil {
		t.Fatal("unknown reopened")
	}
	// A branch close goes back to review, with its base cleared so the
	// next pass does not close it again on the same head; the person may.
	inReview(t, b, "t2", ReviewOpts{Branch: "coder/t2", Commit: mHead, ReviewBase: mBase})
	if v, err := b.FencedRequestMerged(ctx, "tok", "t2", "coder/t2", mHead, "dev", 1, 0); err != nil || v != MergedClosed {
		t.Fatalf("branch close: %q %v", v, err)
	}
	if state, err := b.ReopenRequest(ctx, "t2", "ada", "wrong PR", true); err != nil || state != "review" {
		t.Fatalf("reopen to review: %q %v", state, err)
	}
	e = boardReq(t, b, "t2")
	if e.State != "review" || e.Request.ReviewBase != "" || e.Request.Branch != "coder/t2" || e.Request.Reopened == nil || !e.Request.Reopened.Person {
		t.Fatalf("reopened to review %+v %+v", e, e.Request)
	}
	// A close older than the from field: a branch close was always from review.
	inReview(t, b, "t4", ReviewOpts{Branch: "coder/t4", Commit: mHead, ReviewBase: mBase})
	raw := b.r.HGet(ctx, BoardKey(b.Project()), "t4").Val()
	raw = strings.Replace(raw, `"state":"review"`, `"state":"done"`, 1)
	raw = strings.Replace(raw, `"request":{`, `"request":{"closed_on_merge":{"head":"`+mHead+`","base":"dev"},`, 1)
	b.r.HSet(ctx, BoardKey(b.Project()), "t4", raw)
	if state, err := b.ReopenRequest(ctx, "t4", "master", "old close", false); err != nil || state != "review" {
		t.Fatalf("old close: %q %v", state, err)
	}
	// A close record on a request not done (a hand edit): refused.
	inReview(t, b, "t5", ReviewOpts{Branch: "coder/t5", Commit: mHead, ReviewBase: mBase})
	raw = b.r.HGet(ctx, BoardKey(b.Project()), "t5").Val()
	raw = strings.Replace(raw, `"request":{`, `"request":{"closed_on_merge":{"head":"`+mHead+`","base":"dev","from":"accepted"},`, 1)
	b.r.HSet(ctx, BoardKey(b.Project()), "t5", raw)
	if _, err := b.ReopenRequest(ctx, "t5", "master", "not done", false); err == nil {
		t.Fatal("an open request reopened")
	}
}
