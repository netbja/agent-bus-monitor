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
	// An unverified resume clears it: the old process and session would read
	// as another process on another session, its owner gone while it works
	// (foureyes on 4a); with none, the owner is gone only when lost or stopped.
	if err := b.ReviewRequest(ctx, "c", "coder", "coder/c", ""); err != nil {
		t.Fatal(err)
	}
	b.r.HSet(ctx, AgentsKey(b.Project()), "coder", `{"state":"working","ts":1,"session":"s-new"}`)
	if err := b.AcceptRequest(ctx, "c", "coder"); err != nil {
		t.Fatal(err)
	}
	if got := by("c"); got != nil {
		t.Fatalf("an unverified resume kept %+v", got)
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

// A macOS pid_start (ProcStart in µs since the epoch, 16 digits) survives
// the accept and every later script's cjson round trip: cjson prints 14
// significant digits, so a number would come back 1.79e+15, which Go cannot
// read into a uint64, and Board would drop the request (foureyes on 4a).
func TestAcceptedByKeepsALargePIDStart(t *testing.T) {
	b := dialTest(t)
	ctx := context.Background()
	const start = uint64(1795903606097123)
	if _, err := b.Status(ctx, "coder", "working", "x", AgentIdent{Pane: "p1", PID: 4242, PIDStart: start, Session: "s-1"}); err != nil {
		t.Fatal(err)
	}
	if _, err := b.Request(ctx, "mac", "master", "coder", "", "do it", time.Hour); err != nil {
		t.Fatal(err)
	}
	if err := b.AcceptRequest(ctx, "mac", "coder"); err != nil {
		t.Fatal(err)
	}
	if err := b.ReviewRequest(ctx, "mac", "coder", "coder/mac", ""); err != nil {
		t.Fatal(err)
	}
	if _, _, err := b.RecordDelivered(ctx, "mac", "coder", DeliveredLink{PR: 1, Head: "abc", Branch: "coder/mac", Base: "dev"}); err != nil {
		t.Fatal(err)
	}
	if err := b.AcceptRequest(ctx, "mac", "coder"); err != nil { // the resume writes it again
		t.Fatal(err)
	}
	board, err := b.Board(ctx)
	if err != nil {
		t.Fatal(err)
	}
	e, ok := board["mac"]
	if !ok || e.Request == nil {
		t.Fatalf("the request dropped from the board: %v", board)
	}
	if got := e.Request.AcceptedBy; got == nil || got.PID != 4242 || got.PIDStart != start || got.Session != "s-1" {
		t.Fatalf("accepted_by %+v", got)
	}
	if e.Request.Delivered == nil || e.Request.Delivered.PR != 1 {
		t.Fatalf("delivered %+v", e.Request.Delivered)
	}
	// A snapshot whose start is not whole digits (a float some script printed)
	// proves no process: the record it would replace is cleared, none written.
	if err := b.ReviewRequest(ctx, "mac", "coder", "coder/mac", ""); err != nil {
		t.Fatal(err)
	}
	b.r.HSet(ctx, AgentsKey(b.Project()), "coder", `{"state":"working","ts":1,"pane":"p5","pid":8181,"pid_start":1.7959036060971e+15,"ident_session":"s-f"}`)
	if err := b.AcceptRequest(ctx, "mac", "coder"); err != nil {
		t.Fatal(err)
	}
	if board, _ := b.Board(ctx); board["mac"].Request == nil || board["mac"].Request.AcceptedBy != nil {
		t.Fatalf("a float start: %+v", board["mac"].Request)
	}
}
