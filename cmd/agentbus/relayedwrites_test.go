package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/redis/go-redis/v9"

	"github.com/netbja/agent-bus-monitor/bus"
	"github.com/netbja/agent-bus-monitor/internal/bustest"
	"github.com/netbja/agent-bus-monitor/internal/testredis"
)

// reviewer-acl-user §3, PR 3b: the reviewer's own writes go through its
// outbox inside the bus writers; the CLI says the relay's outcome as 3a's
// verbs do: refused exits 1 with the reason, no answer in time exits 75
// "queued, not applied yet", never a usage error and never success.

// reviewerOf is admin's project as the broker's real user rev:<p>:<role>.
func reviewerOf(t *testing.T, admin *bus.Bus, c *redis.Client, role string) *bus.Bus {
	t.Helper()
	ctx := context.Background()
	name := bus.ReviewerUser(admin.Project(), role)
	args := []any{"ACL", "SETUSER", name, "reset", "on", "nopass"}
	for _, r := range strings.Fields(strings.Join(bus.ReviewerACLRules(admin.Project(), role), " ")) {
		args = append(args, r)
	}
	if err := c.Do(ctx, args...).Err(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { c.Do(context.Background(), "ACL", "DELUSER", name) })
	opt := *c.Options()
	opt.Username, opt.Password = name, "x"
	rc := redis.NewClient(&opt)
	t.Cleanup(func() { rc.Close() })
	rb, err := bus.Open(bus.OnRedis(rc), admin.Project())
	if err != nil {
		t.Fatal(err)
	}
	return rb
}

// clientOf is an admin client of the test broker, b's.
func clientOf(t *testing.T, b *bus.Bus) *redis.Client {
	t.Helper()
	testredis.Configure(t)
	c, err := bustest.Connect("")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { c.Close() })
	return c
}

func TestRelayedWritesSayTheRelaysOutcome(t *testing.T) {
	defer func(w time.Duration) { bus.RelayWait = w }(bus.RelayWait)
	ctx := context.Background()
	checkback := func(rb *bus.Bus, args ...string) (int, string, string) {
		var out, errw bytes.Buffer
		code := runCheckback(ctx, rb, "reviewer-codex", args, &out, &errw)
		return code, out.String(), errw.String()
	}

	// No relay: queued, 75, the entry left; not a usage error.
	b, _ := relayedWorld(t, false)
	rb := reviewerOf(t, b, clientOf(t, b), "reviewer-codex")
	bus.RelayWait = 150 * time.Millisecond
	code, out, errw := checkback(rb, "30m", "review s1")
	if code != exitQueued || !strings.Contains(errw, "queued, not applied yet") || strings.Contains(errw, "usage:") || out != "" {
		t.Fatalf("queued checkback: %d %q %q", code, out, errw)
	}
	var bo, be bytes.Buffer
	if code := runBackground(ctx, backgroundDeps{Self: "reviewer-codex", Set: rb.SetBackground, Clear: rb.ClearBackground},
		[]string{"reviewer-codex", "go", "test"}, &bo, &be); code != exitQueued || !strings.Contains(be.String(), "queued") {
		t.Fatalf("queued background: %d %q", code, be.String())
	}

	if _, err := b.SetCheckback(ctx, "reviewer-codex", time.Hour, "set before"); err != nil {
		t.Fatal(err)
	}
	if code, _, errw := checkback(rb, "--clear"); code != exitQueued || !strings.Contains(errw, "queued") {
		t.Fatalf("queued clear: %d %q", code, errw)
	}
	be.Reset()
	if code := runBackground(ctx, backgroundDeps{Self: "reviewer-codex", Set: rb.SetBackground, Clear: rb.ClearBackground},
		[]string{"reviewer-codex", "--clear"}, &bo, &be); code != exitQueued || !strings.Contains(be.String(), "queued") {
		t.Fatalf("queued background clear: %d %q", code, be.String())
	}
	handoff := func(rb *bus.Bus) (int, string) {
		var ho, he bytes.Buffer
		code := runHandoff(ctx, handoffDeps{Self: "reviewer-codex", Declare: rb.DeclareHandoff, List: rb.Handoffs, Agents: rb.Agents, Now: time.Now,
			Ident: func(context.Context) bus.AgentIdent {
				return bus.AgentIdent{PID: 4242, PIDStart: 99, Session: "0199d2b4-1c2e-7a00-9a1b-0123456789ab"}
			}}, []string{"reviewer-codex", "--report", "1-1"}, &ho, &he)
		return code, he.String()
	}
	if code, errw := handoff(rb); code != exitQueued || !strings.Contains(errw, "queued") {
		t.Fatalf("queued handoff: %d %q", code, errw)
	}

	// A relay running: applied as before; the count is the stored record's.
	b, _ = relayedWorld(t, true)
	rb = reviewerOf(t, b, clientOf(t, b), "reviewer-codex")
	bus.RelayWait = 5 * time.Second
	if code, out, errw := checkback(rb, "30m", "review s1"); code != 0 || out != "reviewer-codex: check back in 30m: review s1\n" {
		t.Fatalf("checkback: %d %q %q", code, out, errw)
	}
	if code, out, _ := checkback(rb, "1h", "review s1"); code != 0 || !strings.Contains(out, "(set 2 times since") {
		t.Fatalf("checkback again: %d %q", code, out)
	}
	if code, out, _ := checkback(rb, "--clear"); code != 0 || !strings.Contains(out, "check-back cleared") {
		t.Fatalf("clear: %d %q", code, out)
	}
	if code, out, _ := checkback(rb, "--clear"); code != 0 || !strings.Contains(out, "no check-back to clear") {
		t.Fatalf("clear none: %d %q", code, out)
	}
	// Refused by the relay (no verified process stored): 1, the reason.
	if code, errw := handoff(rb); code != 1 || !strings.Contains(errw, "refused by the relay") {
		t.Fatalf("handoff: %d %q", code, errw)
	}
}

func TestRelayedExit(t *testing.T) {
	queued := fmt.Errorf("usage: %w: entry 1-1 waits", bus.ErrRelayQueued)
	refused := bus.RelayRefusedError{Verb: "status", Reason: "no"}
	for _, c := range []struct {
		err     error
		code    int
		relayed bool
	}{{queued, exitQueued, true}, {refused, 1, true}, {fmt.Errorf("x: %w", refused), 1, true}, {fmt.Errorf("x: %w", bus.ErrRelayedUnread), 1, true}, {fmt.Errorf("x: %w", bus.ErrRelayFailed), 1, true}, {errors.New("NOPERM"), 1, false}} {
		if got := relayedExit(c.err); got != c.code {
			t.Errorf("relayedExit(%v) = %d", c.err, got)
		}
		if got := relayedFailure(c.err); got != c.relayed {
			t.Errorf("relayedFailure(%v) = %v", c.err, got)
		}
	}
}

// reviewer-codex on 3b r1: a relay that cannot be written or read is a
// runtime failure: exit 1, the error, never usage text.
func TestRelayedWritesTransportFailure(t *testing.T) {
	defer func(w time.Duration) { bus.RelayWait = w }(bus.RelayWait)
	bus.RelayWait = 5 * time.Second
	b, _ := relayedWorld(t, false)
	c := clientOf(t, b)
	rb := reviewerOf(t, b, c, "reviewer-codex")
	run := func(ctx context.Context, args ...string) (int, string) {
		var out, errw bytes.Buffer
		code := runCheckback(ctx, rb, "reviewer-codex", args, &out, &errw)
		return code, errw.String()
	}
	// The outbox write fails (and, for --clear, the read before it).
	cctx, cancel := context.WithCancel(context.Background())
	cancel()
	for _, args := range [][]string{{"30m", "review s1"}, {"--clear"}} {
		if code, errw := run(cctx, args...); code != 1 || strings.Contains(errw, "usage:") || !strings.Contains(errw, "relay") {
			t.Errorf("%v with a failed write: %d %q", args, code, errw)
		}
	}
	// The answer cannot be read.
	ctx, stop := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		defer close(done)
		for ctx.Err() == nil {
			es, _, _ := b.OutboxAfter(ctx, "reviewer-codex", "0-0", 100)
			for _, e := range es {
				c.HSet(ctx, bus.OutboxResultKey(b.Project(), "reviewer-codex"), e.ID, "{not json")
			}
			time.Sleep(20 * time.Millisecond)
		}
	}()
	defer func() { stop(); <-done }()
	if code, errw := run(context.Background(), "30m", "review s1"); code != 1 || strings.Contains(errw, "usage:") || !strings.Contains(errw, "not known to be applied") {
		t.Errorf("unreadable answer: %d %q", code, errw)
	}
}
