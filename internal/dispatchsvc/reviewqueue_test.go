package dispatchsvc

import (
	"context"
	"strings"
	"testing"

	"github.com/netbja/agent-bus-monitor/bus"
	"github.com/netbja/agent-bus-monitor/health"
)

const (
	rqHeadA = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	rqHeadB = "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"
)

func (w *stallWorld) verdict(subject, reviewer, head string) {
	w.t.Helper()
	if _, err := w.b.AppendVerdict(context.Background(), bus.Verdict{Subject: subject, Author: "coder", Reviewer: reviewer,
		Decision: "approve", Head: head}); err != nil {
		w.t.Fatal(err)
	}
}

// A subject approved by one reviewer on its new head, the other's approve on
// an older head: half-approved, master woken once; recorded done in the plan,
// it is history.
func TestReviewQueueReadsAHalfApproval(t *testing.T) {
	w := newStallWorld(t)
	ctx := context.Background()
	if out := w.run(w.s.reviewQueue); out.Status != health.OK || out.Detail != "no review owed" {
		t.Fatalf("nothing owed: %+v", out)
	}
	w.verdict("t1", "reviewer-codex", rqHeadA)
	w.verdict("t1", "foureyes", rqHeadB)
	out := w.run(w.s.reviewQueue)
	if out.Status != health.Warn || !strings.Contains(out.Detail, "t1 approved by foureyes, not by reviewer-codex") {
		t.Fatalf("half-approved: %+v", out)
	}
	for i := 0; i < 2; i++ {
		if err := w.s.stallWake(ctx, "stall-holder", "review-queue"); err != nil {
			t.Fatal(err)
		}
	}
	if got := w.DispatchDirectives("master"); len(got) != 1 || !strings.Contains(got[0], "t1 approved by foureyes, not by reviewer-codex") {
		t.Fatalf("master woken %q", got)
	}
	// A new owed review is a new episode: one more wake, then none. Master
	// reads the first wake (unread, it is open work that settles the check).
	if _, err := w.b.DrainCmd(ctx, "master", "test", bus.DefaultHorizon, func(bus.Event) error { return nil }); err != nil {
		t.Fatal(err)
	}
	w.verdict("t2", "reviewer-codex", rqHeadA)
	w.verdict("t2", "foureyes", rqHeadB)
	if out := w.run(w.s.reviewQueue); !strings.Contains(out.Detail, "t2 approved by foureyes") {
		t.Fatalf("t2 owed: %+v", out)
	}
	for i := 0; i < 2; i++ {
		if err := w.s.stallWake(ctx, "stall-holder", "review-queue"); err != nil {
			t.Fatal(err)
		}
	}
	if got := w.DispatchDirectives("master"); len(got) != 2 || !strings.Contains(got[1], "t2 approved by foureyes") {
		t.Fatalf("a new owed review: master woken %q", got)
	}
	if err := w.b.PlanDone(ctx, "t1"); err != nil {
		t.Fatal(err)
	}
	if out := w.run(w.s.reviewQueue); out.Status != health.OK {
		t.Fatalf("plan done: %+v", out)
	}
}

// no-silent-wait S2: a gate read and left open is gate-owed's now
// (gateowed_test.go holds the delivery rule and the trimmed challenge):
// review-queue neither warns nor wakes for it, so one wake, not two.
func TestReviewQueueLeavesAnOwedGateToGateOwed(t *testing.T) {
	w := newStallWorld(t)
	ctx := context.Background()
	if err := w.b.OpenChallenge(ctx, "coder", "r1", bus.FormatGateMeta("master", "focus-notice", "review it")); err != nil {
		t.Fatal(err)
	}
	if _, err := w.b.Cmd(ctx, "master", "coder", bus.CmdChallenge, "r1", "review it"); err != nil {
		t.Fatal(err)
	}
	w.drain("coder")
	if out := w.run(w.s.reviewQueue); out.Status != health.OK || out.Detail != "no review owed" {
		t.Fatalf("read and left open: %+v", out)
	}
	if err := w.s.stallWake(ctx, "stall-holder", "review-queue"); err != nil {
		t.Fatal(err)
	}
	if got := w.DispatchDirectives("master"); len(got) != 0 {
		t.Fatalf("review-queue woke master for a gate: %q", got)
	}
	if out := w.run(w.s.gateOwed); out.Status != health.Warn || !strings.Contains(out.Detail, "coder owes focus-notice") {
		t.Fatalf("gate-owed holds it: %+v", out)
	}
}

// A subject pr:<n> is history once the plan task linking PR n is done.
func TestReviewQueueSkipsADonePlanTasksPR(t *testing.T) {
	w := newStallWorld(t)
	ctx := context.Background()
	w.verdict("pr:7", "reviewer-codex", rqHeadA)
	w.verdict("pr:7", "foureyes", rqHeadB)
	if err := w.b.PlanLink(ctx, "t1", 7); err != nil {
		t.Fatal(err)
	}
	if out := w.run(w.s.reviewQueue); out.Status != health.Warn || !strings.Contains(out.Detail, "pr:7 approved by foureyes") {
		t.Fatalf("linked, not done: %+v", out)
	}
	if err := w.b.PlanDone(ctx, "t1"); err != nil {
		t.Fatal(err)
	}
	if out := w.run(w.s.reviewQueue); out.Status != health.OK {
		t.Fatalf("its task done: %+v", out)
	}
}
