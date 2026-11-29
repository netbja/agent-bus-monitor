package bus

import (
	"context"
	"testing"
	"time"
)

// cleaning-up-agents §8.2 (step 4a): deliver records request.delivered on
// the request whose task is exactly the delivered subject (or, for
// pr-<task>, that task), whose target is the approve's author, and whose
// state is accepted or review; anything else records nothing and refuses
// nothing.
func TestRecordDelivered(t *testing.T) {
	b := dialTest(t)
	ctx := context.Background()
	mk := func(task, target string, accept, review bool) {
		t.Helper()
		if _, err := b.Request(ctx, task, "master", target, "", "do "+task, time.Hour); err != nil {
			t.Fatal(err)
		}
		if accept {
			if err := b.AcceptRequest(ctx, task, target); err != nil {
				t.Fatal(err)
			}
		}
		if review {
			if err := b.ReviewRequest(ctx, task, target, "coder/"+task, ""); err != nil {
				t.Fatal(err)
			}
		}
	}
	link := DeliveredLink{PR: 874, Head: "1486f472a484f1f93401792012f5a8a05be864b6", Branch: "coder/x", Base: "dev"}
	got := func(task string) *DeliveredLink {
		t.Helper()
		board, err := b.Board(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if board[task].Request == nil {
			return nil
		}
		return board[task].Request.Delivered
	}
	mk("retro-build", "coder", true, false)
	mk("onb", "coder", true, true)
	mk("asked", "coder", false, false)
	mk("other", "docs", true, false)
	mk("closed", "coder", true, false)
	if _, err := b.CompleteRequest(ctx, "closed", "coder", "done"); err != nil {
		t.Fatal(err)
	}

	// The exact subject, accepted: recorded, with the time from Redis.
	task, state, err := b.RecordDelivered(ctx, "retro-build", "coder", link)
	if err != nil || task != "retro-build" || state != "accepted" {
		t.Fatalf("exact: %q %q %v", task, state, err)
	}
	if d := got("retro-build"); d == nil || d.PR != 874 || d.Head != link.Head || d.Branch != "coder/x" || d.Base != "dev" || d.At == 0 {
		t.Fatalf("recorded %+v", d)
	}
	// pr-<task>, in review.
	if task, state, err := b.RecordDelivered(ctx, "pr-onb", "coder", link); err != nil || task != "onb" || state != "review" {
		t.Fatalf("pr-: %q %q %v", task, state, err)
	}
	// Nothing recorded: a step subject, another target, a requested or a done
	// request, an unknown subject.
	for _, c := range []struct{ subject, author, task string }{
		{"retro-build-1", "coder", "retro-build"},
		{"other", "coder", "other"},
		{"asked", "coder", "asked"},
		{"closed", "coder", "closed"},
		{"nowhere", "coder", "nowhere"},
	} {
		before := got(c.task)
		task, _, err := b.RecordDelivered(ctx, c.subject, c.author, DeliveredLink{PR: 9, Head: "abc", Branch: "b", Base: "dev"})
		if err != nil || task != "" {
			t.Errorf("%s by %s: recorded on %q (%v)", c.subject, c.author, task, err)
		}
		if after := got(c.task); (after == nil) != (before == nil) || after != nil && after.PR == 9 {
			t.Errorf("%s: the request changed: %+v", c.subject, after)
		}
	}
	// A pr- subject whose own task exists is the exact one first.
	mk("pr-own", "coder", true, false)
	mk("own", "coder", true, false)
	if task, _, _ := b.RecordDelivered(ctx, "pr-own", "coder", link); task != "pr-own" {
		t.Fatalf("pr-own: recorded on %q", task)
	}
	// Other fields of the entry survive the script's round trip.
	if err := b.SetWorkBranch(ctx, "own", "coder", "coder/own"); err != nil {
		t.Fatal(err)
	}
	if _, _, err := b.RecordDelivered(ctx, "own", "coder", link); err != nil {
		t.Fatal(err)
	}
	board, _ := b.Board(ctx)
	if r := board["own"].Request; r.WorkBranch != "coder/own" || r.AcceptedAt == 0 || r.Delivered == nil {
		t.Fatalf("round trip: %+v", r)
	}
}
