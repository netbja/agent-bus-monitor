package bus

import (
	"context"
	"errors"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/redis/go-redis/v9"
)

// A plain subscribe (no --since) floors at the server's now and acknowledges
// the backlog unseen. A review challenge or a tracked request sent to an agent
// before it first armed is no backlog: it is an obligation still open on that
// agent. Skipping it left a freshly popped reviewer with an empty drain (exit
// 64) and its gate open (first-request-lost, pg-slow-demo 2026-12-04). So a
// plain subscribe keeps, below its floor, a challenge whose gate is still open
// and a request not yet accepted; a closed challenge, an accepted request, an
// entry that only names an open request's task, an expired one and an
// agent's plain directive are still skipped; an explicit --since keeps
// nothing below it, and a floor past the horizon keeps nothing.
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
	// {p}:cmd is agent-writable: an entry naming an open request's task is
	// not that request.
	if err := b.r.XAdd(ctx, &redis.XAddArgs{Stream: StreamKey(b.project, "cmd"), Values: map[string]any{
		"from": "master", "target": rev, "type": CmdDirective, "task": "owed", "command": "NAMES THE TASK", "text_complete": "yes"}}).Err(); err != nil {
		t.Fatal(err)
	}
	if _, err := b.Cmd(ctx, "master", "coder", CmdChallenge, "open1", "SOMEONE ELSE'S"); err != nil {
		t.Fatal(err)
	}
	// Expired obligations are skipped (foureyes M6): a request past its
	// deadline, and a challenge whose gate is open but whose entry expired.
	if _, err := b.Request(ctx, "lapsed", "master", rev, "", "EXPIRED REQUEST", time.Millisecond); err != nil {
		t.Fatal(err)
	}
	if err := b.OpenChallenge(ctx, rev, "exp1", FormatGateMeta("master", "s-exp1", "x")); err != nil {
		t.Fatal(err)
	}
	if err := b.r.XAdd(ctx, &redis.XAddArgs{Stream: StreamKey(b.project, "cmd"), Values: map[string]any{
		"from": "master", "target": rev, "type": CmdChallenge, "ref": "exp1", "command": "EXPIRED CHALLENGE",
		"expires_at": "1", "text_complete": "yes"}}).Err(); err != nil {
		t.Fatal(err)
	}
	time.Sleep(5 * time.Millisecond) // the floor is "<ms>-0": entries of its own millisecond count as new
	floor, err := b.ServerFloor(ctx)
	if err != nil {
		t.Fatal(err)
	}

	// An explicit cursor is the agent's own record: nothing below it is kept,
	// an open obligation included.
	if got := watchAll(t, b, rev, floor, b.WatchCmdDelivery); len(got) != 0 {
		t.Fatalf("subscribe --since %s delivered %q, want nothing below it", floor, got)
	}
	// Reset the group: the explicit cursor acknowledged everything.
	if err := b.r.XGroupSetID(ctx, StreamKey(b.project, "cmd"), rev, "0").Err(); err != nil {
		t.Fatal(err)
	}
	// A floor more than DefaultHorizon after them (foureyes M2): nothing is
	// kept, the open challenge and request included.
	ms, _ := splitID(floor)
	late := strconv.FormatInt(ms+DefaultHorizon.Milliseconds()+time.Hour.Milliseconds(), 10) + "-0"
	if got := watchAll(t, b, rev, late, b.WatchCmdDeliveryFromNow); len(got) != 0 {
		t.Fatalf("a plain subscribe a horizon later delivered %q, want nothing", got)
	}
	if err := b.r.XGroupSetID(ctx, StreamKey(b.project, "cmd"), rev, "0").Err(); err != nil {
		t.Fatal(err)
	}
	got := watchAll(t, b, rev, floor, b.WatchCmdDeliveryFromNow)
	want := []string{"OPEN CHALLENGE", "OPEN REQUEST"}
	if strings.Join(got, "|") != strings.Join(want, "|") {
		t.Fatalf("plain subscribe delivered %q, want %q", got, want)
	}
	n, err := b.DrainCmd(ctx, rev, "host-1", DefaultHorizon, func(Event) error { return nil })
	if err != nil || n != 0 {
		t.Fatalf("drain after: %d entries, %v; want 0 (all handled or skipped)", n, err)
	}
}

// watchAll runs watch from floor until it finds nothing for a second, and
// returns the bodies it delivered.
func watchAll(t *testing.T, b *Bus, agent, floor string, watch func(context.Context, string, string, string, func(Event) (bool, error)) error) []string {
	t.Helper()
	var got []string
	for range 8 {
		wctx, cancel := context.WithTimeout(context.Background(), time.Second)
		err := watch(wctx, agent, "host-1", floor, func(e Event) (bool, error) {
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
	return got
}
