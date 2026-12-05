package bus

import (
	"context"
	"errors"
	"testing"
	"time"
)

// A plain subscribe (no --since) floors at the server's now and acknowledges
// the backlog unseen. A review challenge or a tracked request sent to an agent
// before it first armed is no backlog: it is an obligation still open on that
// agent. Skipping it left a freshly popped reviewer with an empty drain (exit
// 64) and its gate open (first-request-lost, pg-slow-demo 2026-12-04). So a
// plain subscribe keeps, below its floor, a challenge whose gate is still open
// and a request neither accepted nor answered; a closed challenge, an accepted
// request and an agent's plain directive are still skipped.
func TestPlainSubscribeKeepsOpenObligations(t *testing.T) {
	b := dialTest(t)
	ctx := context.Background()
	const rev = "reviewer-codex"
	t.Cleanup(func() { b.r.Del(ctx, GateKey(b.project, rev), ReceiverKey(b.project, rev)) })
	if err := b.EnsureGroup(ctx, rev, DefaultHorizon); err != nil { // its status at boot
		t.Fatal(err)
	}
	challenge := func(ref, msg string) {
		t.Helper()
		if err := b.OpenChallenge(ctx, rev, ref, FormatGateMeta("master", "s-"+ref, msg)); err != nil {
			t.Fatal(err)
		}
		if _, err := b.Cmd(ctx, "master", rev, CmdChallenge, ref, msg); err != nil {
			t.Fatal(err)
		}
	}
	challenge("closed1", "CLOSED CHALLENGE")
	if err := b.ResolveChallenge(ctx, rev, "closed1"); err != nil {
		t.Fatal(err)
	}
	challenge("open1", "OPEN CHALLENGE")
	if _, err := b.Cmd(ctx, "master", rev, CmdDirective, "", "AGENT BACKLOG"); err != nil {
		t.Fatal(err)
	}
	if _, err := b.Request(ctx, "taken", "master", rev, "", "ACCEPTED REQUEST", 0); err != nil {
		t.Fatal(err)
	}
	if err := b.AcceptRequest(ctx, "taken", rev); err != nil {
		t.Fatal(err)
	}
	if _, err := b.Request(ctx, "owed", "master", rev, "", "OPEN REQUEST", 0); err != nil {
		t.Fatal(err)
	}
	if _, err := b.Cmd(ctx, "master", "coder", CmdChallenge, "open1", "SOMEONE ELSE'S"); err != nil {
		t.Fatal(err)
	}
	time.Sleep(5 * time.Millisecond) // the floor is "<ms>-0": entries of its own millisecond count as new
	floor, err := b.ServerFloor(ctx)
	if err != nil {
		t.Fatal(err)
	}

	var got []string
	for range 4 {
		wctx, cancel := context.WithTimeout(ctx, time.Second)
		err := b.WatchCmdDeliveryFromNow(wctx, rev, "host-1", floor, func(e Event) (bool, error) {
			got = append(got, e.Message)
			return true, nil
		})
		cancel()
		if errors.Is(err, context.DeadlineExceeded) {
			break
		}
		if err != nil {
			t.Fatal(err)
		}
	}
	if len(got) != 2 || got[0] != "OPEN CHALLENGE" || got[1] != "OPEN REQUEST" {
		t.Fatalf("plain subscribe delivered %q, want the open challenge then the open request", got)
	}
	n, err := b.DrainCmd(ctx, rev, "host-1", DefaultHorizon, func(Event) error { return nil })
	if err != nil || n != 0 {
		t.Fatalf("drain after: %d entries, %v; want 0 (all handled or skipped)", n, err)
	}
}
