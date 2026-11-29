package bus

import (
	"context"
	"errors"
	"testing"
	"time"
)

// cleaning-up-agents §8.3, §8.4 (step 4b): a gone owner's request closed on
// its delivery link, and a lost owner's request with no link blocked. Each
// script re-checks what the pass read: the state, the owner's registration
// (pid, pid_start, ts, or still absent) and the link recorded.

// delivered is coder's request task, accepted, with deliver's link.
func delivered(t *testing.T, b *Bus, task string, l DeliveredLink) {
	t.Helper()
	ctx := context.Background()
	if _, err := b.Request(ctx, task, "master", "coder", "", "build it", time.Hour); err != nil {
		t.Fatal(err)
	}
	if err := b.AcceptRequest(ctx, task, "coder"); err != nil {
		t.Fatal(err)
	}
	if _, _, err := b.RecordDelivered(ctx, task, "coder", l); err != nil {
		t.Fatal(err)
	}
}

func setCoder(t *testing.T, b *Bus, raw string) {
	t.Helper()
	if err := b.r.HSet(context.Background(), AgentsKey(b.Project()), "coder", raw).Err(); err != nil {
		t.Fatal(err)
	}
}

func TestRequestMergedDelivery(t *testing.T) {
	b := ciLease(t)
	ctx := context.Background()
	l := DeliveredLink{PR: 7, Head: mHead, Branch: "coder/t1", Base: "dev"}
	delivered(t, b, "t1", l)
	setCoder(t, b, `{"state":"idle","ts":1700000000000,"pid":42,"pid_start":1795903606097123,"ident_session":"s-old"}`)
	read := OwnerRead{PID: 42, PIDStart: 1795903606097123, TS: 1700000000000}
	// A lost lease writes nothing.
	if _, err := b.FencedRequestMergedDelivery(ctx, "other", "t1", "accepted", "coder", read, l); !errors.Is(err, ErrNotHolder) {
		t.Fatalf("lost lease: %v", err)
	}
	// Anything changed since the read: nothing written.
	for name, c := range map[string]struct {
		state string
		read  OwnerRead
		link  DeliveredLink
	}{
		"another state":  {"review", read, l},
		"another pid":    {"accepted", OwnerRead{PID: 43, PIDStart: read.PIDStart, TS: read.TS}, l},
		"another start":  {"accepted", OwnerRead{PID: 42, PIDStart: read.PIDStart + 1, TS: read.TS}, l},
		"another ts":     {"accepted", OwnerRead{PID: 42, PIDStart: read.PIDStart, TS: read.TS + 1}, l},
		"read as absent": {"accepted", OwnerRead{Absent: true}, l},
		"another head":   {"accepted", read, DeliveredLink{PR: 7, Head: mBase, Branch: l.Branch, Base: "dev"}},
		"another pr":     {"accepted", read, DeliveredLink{PR: 8, Head: mHead, Branch: l.Branch, Base: "dev"}},
		"another base":   {"accepted", read, DeliveredLink{PR: 7, Head: mHead, Branch: l.Branch, Base: "main"}},
	} {
		if ok, err := b.FencedRequestMergedDelivery(ctx, "tok", "t1", c.state, "coder", c.read, c.link); err != nil || ok {
			t.Errorf("%s: %v %v", name, ok, err)
		}
	}
	b.r.HSet(ctx, AgentsKey(b.Project()), "docs", `{"state":"idle","ts":1700000000000,"pid":42,"pid_start":1795903606097123}`) // read alike
	if ok, err := b.FencedRequestMergedDelivery(ctx, "tok", "t1", "accepted", "docs", read, l); err != nil || ok {
		t.Errorf("another owner: %v %v", ok, err)
	}
	if r := boardReq(t, b, "t1"); r.State != "accepted" {
		t.Fatalf("written: %+v", r)
	}
	ok, err := b.FencedRequestMergedDelivery(ctx, "tok", "t1", "accepted", "coder", read, l)
	if err != nil || !ok {
		t.Fatalf("close: %v %v", ok, err)
	}
	e := boardReq(t, b, "t1")
	if c := e.Request.ClosedOnMerge; e.State != "done" || c == nil || c.Via != "delivery" || c.PR != 7 || !c.OwnerGone || c.Head != mHead || c.Base != "dev" || e.Request.RespondedAt == 0 {
		t.Fatalf("closed %+v %+v", e, e.Request.ClosedOnMerge)
	}
	// An owner whose registration is gone: read as absent, still absent.
	delivered(t, b, "t2", l)
	b.r.HDel(ctx, AgentsKey(b.Project()), "coder")
	if ok, err := b.FencedRequestMergedDelivery(ctx, "tok", "t2", "accepted", "coder", read, l); err != nil || ok {
		t.Fatalf("read present, now absent: %v %v", ok, err)
	}
	if ok, err := b.FencedRequestMergedDelivery(ctx, "tok", "t2", "accepted", "coder", OwnerRead{Absent: true}, l); err != nil || !ok {
		t.Fatalf("absent: %v %v", ok, err)
	}
	// review_more is never closed.
	inReview(t, b, "t3", ReviewOpts{Branch: "coder/t3", Commit: mHead, ReviewBase: mBase, More: true})
	if _, _, err := b.RecordDelivered(ctx, "t3", "coder", l); err != nil {
		t.Fatal(err)
	}
	if ok, err := b.FencedRequestMergedDelivery(ctx, "tok", "t3", "review", "coder", OwnerRead{Absent: true}, l); err != nil || ok {
		t.Fatalf("review_more closed: %v %v", ok, err)
	}
}

func TestRequestOrphaned(t *testing.T) {
	b := ciLease(t)
	ctx := context.Background()
	l1 := DeliveredLink{PR: 7, Head: mHead, Branch: "coder/t1", Base: "dev"}
	delivered(t, b, "t1", l1)
	setCoder(t, b, `{"state":"working","ts":1700000000000,"pid":42,"pid_start":5}`)
	read := OwnerRead{PID: 42, PIDStart: 5, TS: 1700000000000}
	// The link changed since the read (reviewer-codex on 4b): read as none,
	// or as another PR, head or base. Nothing written: a link deliver just
	// recorded is judged at the next pass, never stranded in a block.
	for name, l := range map[string]*DeliveredLink{"none": nil, "another pr": {PR: 8, Head: mHead, Base: "dev"},
		"another head": {PR: 7, Head: mBase, Base: "dev"}, "another base": {PR: 7, Head: mHead, Base: "main"}} {
		if ok, err := b.FencedRequestOrphaned(ctx, "tok", "t1", "accepted", "coder", read, l, "no terminal"); err != nil || ok {
			t.Errorf("link %s: %v %v", name, ok, err)
		}
	}
	if _, err := b.FencedRequestOrphaned(ctx, "other", "t1", "accepted", "coder", read, &l1, "no terminal"); !errors.Is(err, ErrNotHolder) {
		t.Fatalf("lost lease: %v", err)
	}
	// A respawn between the read and the write: another registration, nothing written.
	setCoder(t, b, `{"state":"working","ts":1700000000999,"pid":43,"pid_start":6}`)
	if ok, err := b.FencedRequestOrphaned(ctx, "tok", "t1", "accepted", "coder", read, &l1, "no terminal"); err != nil || ok {
		t.Fatalf("respawned: %v %v", ok, err)
	}
	setCoder(t, b, `{"state":"working","ts":1700000000000,"pid":42,"pid_start":5}`)
	// Another state or owner than the one read: nothing written.
	if ok, err := b.FencedRequestOrphaned(ctx, "tok", "t1", "review", "coder", read, &l1, "no terminal"); err != nil || ok {
		t.Fatalf("another state: %v %v", ok, err)
	}
	b.r.HSet(ctx, AgentsKey(b.Project()), "docs", `{"state":"working","ts":1700000000000,"pid":42,"pid_start":5}`) // read alike: only the owner tells them apart
	if ok, err := b.FencedRequestOrphaned(ctx, "tok", "t1", "accepted", "docs", read, &l1, "no terminal"); err != nil || ok {
		t.Fatalf("another owner: %v %v", ok, err)
	}
	before, _ := b.r.XLen(ctx, StreamKey(b.Project(), "cmd")).Result()
	if ok, err := b.FencedRequestOrphaned(ctx, "tok", "t1", "accepted", "coder", read, &l1, "no terminal"); err != nil || !ok {
		t.Fatalf("orphaned: %v %v", ok, err)
	}
	e := boardReq(t, b, "t1")
	if e.State != "blocked" || e.Request.BlockedReason != "owner lost: no terminal" {
		t.Fatalf("blocked %+v %+v", e, e.Request)
	}
	if after, _ := b.r.XLen(ctx, StreamKey(b.Project(), "cmd")).Result(); after != before {
		t.Fatalf("a cmd entry was written (%d -> %d)", before, after)
	}
	// The owner's accept resumes it, as from any block.
	if err := b.AcceptRequest(ctx, "t1", "coder"); err != nil {
		t.Fatal(err)
	}
	if e := boardReq(t, b, "t1"); e.State != "accepted" {
		t.Fatalf("resumed %+v", e)
	}
}

// A request read with no link, which deliver links before the write: the
// block writes nothing.
func TestRequestOrphanedLinkedSinceTheRead(t *testing.T) {
	b := ciLease(t)
	ctx := context.Background()
	if _, err := b.Request(ctx, "t1", "master", "coder", "", "build it", time.Hour); err != nil {
		t.Fatal(err)
	}
	if err := b.AcceptRequest(ctx, "t1", "coder"); err != nil {
		t.Fatal(err)
	}
	setCoder(t, b, `{"state":"working","ts":1700000000000,"pid":42,"pid_start":5}`)
	read := OwnerRead{PID: 42, PIDStart: 5, TS: 1700000000000}
	if _, _, err := b.RecordDelivered(ctx, "t1", "coder", DeliveredLink{PR: 7, Head: mHead, Branch: "coder/t1", Base: "dev"}); err != nil {
		t.Fatal(err)
	}
	if ok, err := b.FencedRequestOrphaned(ctx, "tok", "t1", "accepted", "coder", read, nil, "no terminal"); err != nil || ok {
		t.Fatalf("linked since the read: %v %v", ok, err)
	}
	if e := boardReq(t, b, "t1"); e.State != "accepted" {
		t.Fatalf("written: %+v", e)
	}
}

// The branch close (board-drift) now says how it closed.
func TestRequestMergedSaysViaBranch(t *testing.T) {
	b := ciLease(t)
	ctx := context.Background()
	inReview(t, b, "t1", ReviewOpts{Branch: "coder/t1", Commit: mHead, ReviewBase: mBase})
	if out, err := b.FencedRequestMerged(ctx, "tok", "t1", "coder/t1", mHead, "dev", 1, 0); err != nil || out != MergedClosed {
		t.Fatalf("%q %v", out, err)
	}
	if c := boardReq(t, b, "t1").Request.ClosedOnMerge; c == nil || c.Via != "branch" || c.OwnerGone {
		t.Fatalf("%+v", c)
	}
}
