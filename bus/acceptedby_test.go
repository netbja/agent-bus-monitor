package bus

import (
	"context"
	"testing"
	"time"
)

// cleaning-up-agents §8.1 (step 4a, spec
// docs/superpowers/specs/2026-11-26-cleaning-up-agents-design.md): request
// accept records the accepting process, {pid, pid_start, session}, from the
// caller's verified snapshot; an unverified one records nothing; a resume
// from review or blocked records it again.
func TestAcceptRecordsAcceptedBy(t *testing.T) {
	b := dialTest(t)
	ctx := context.Background()
	by := func(task string) *AcceptedBy {
		t.Helper()
		board, err := b.Board(ctx)
		if err != nil {
			t.Fatal(err)
		}
		return board[task].Request.AcceptedBy
	}
	send := func(task string) {
		t.Helper()
		if _, err := b.Request(ctx, task, "master", "coder", "", "do "+task, time.Hour); err != nil {
			t.Fatal(err)
		}
	}
	// An unverified caller (no snapshot, then a status with no pid): nothing.
	send("a")
	if err := b.AcceptRequest(ctx, "a", "coder"); err != nil {
		t.Fatal(err)
	}
	if got := by("a"); got != nil {
		t.Fatalf("no snapshot: %+v", got)
	}
	if _, err := b.Status(ctx, "coder", "working", "x", AgentIdent{Session: "s-unverified"}); err != nil {
		t.Fatal(err)
	}
	send("b")
	if err := b.AcceptRequest(ctx, "b", "coder"); err != nil {
		t.Fatal(err)
	}
	if got := by("b"); got != nil {
		t.Fatalf("an unverified snapshot: %+v", got)
	}
	// A verified caller: its pid, start and proved session.
	if _, err := b.Status(ctx, "coder", "working", "x", AgentIdent{Pane: "p1", PID: 4242, PIDStart: 987654321, Session: "s-1"}); err != nil {
		t.Fatal(err)
	}
	send("c")
	if err := b.AcceptRequest(ctx, "c", "coder"); err != nil {
		t.Fatal(err)
	}
	if got := by("c"); got == nil || got.PID != 4242 || got.PIDStart != 987654321 || got.Session != "s-1" {
		t.Fatalf("verified: %+v", got)
	}
	// A resume from review, by another process on another session: recorded again.
	if err := b.ReviewRequest(ctx, "c", "coder", "coder/c", ""); err != nil {
		t.Fatal(err)
	}
	if _, err := b.Status(ctx, "coder", "working", "x", AgentIdent{Pane: "p2", PID: 5151, PIDStart: 1234, Session: "s-2"}); err != nil {
		t.Fatal(err)
	}
	if err := b.AcceptRequest(ctx, "c", "coder"); err != nil {
		t.Fatal(err)
	}
	if got := by("c"); got == nil || got.PID != 5151 || got.PIDStart != 1234 || got.Session != "s-2" {
		t.Fatalf("resumed from review: %+v", got)
	}
	// From blocked too.
	if err := b.BlockRequest(ctx, "c", "coder", "waiting"); err != nil {
		t.Fatal(err)
	}
	if _, err := b.Status(ctx, "coder", "working", "x", AgentIdent{Pane: "p3", PID: 6161, PIDStart: 99, Session: "s-3"}); err != nil {
		t.Fatal(err)
	}
	if err := b.AcceptRequest(ctx, "c", "coder"); err != nil {
		t.Fatal(err)
	}
	if got := by("c"); got == nil || got.PID != 6161 || got.Session != "s-3" {
		t.Fatalf("resumed from blocked: %+v", got)
	}
	// The session is the proved one (ident_session), not the last status's.
	if err := b.ReviewRequest(ctx, "c", "coder", "coder/c", ""); err != nil {
		t.Fatal(err)
	}
	b.r.HSet(ctx, AgentsKey(b.Project()), "coder", `{"state":"working","ts":1,"pane":"p4","pid":7171,"pid_start":5,"session":"s-said","ident_session":"s-proved"}`)
	if err := b.AcceptRequest(ctx, "c", "coder"); err != nil {
		t.Fatal(err)
	}
	if got := by("c"); got == nil || got.PID != 7171 || got.PIDStart != 5 || got.Session != "s-proved" {
		t.Fatalf("the proved session: %+v", got)
	}
	// An accept that is refused records nothing (the WIP limit).
	send("d")
	if err := b.AcceptRequestLimit(ctx, "d", "coder", 1); err == nil {
		t.Fatal("the wip limit did not refuse")
	}
	if got := by("d"); got != nil {
		t.Fatalf("a refused accept recorded %+v", got)
	}
}
