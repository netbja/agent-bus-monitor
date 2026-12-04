package dispatch

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/redis/go-redis/v9"

	"github.com/netbja/agent-bus-monitor/bus"
)

func relayLoopOf(b *bus.Bus, log *bytes.Buffer, roles ...string) *loop {
	return &loop{b: b, token: "relay-holder", last: map[string]string{}, cfg: Config{Log: log, EscalateTo: "master", Relay: RelayConfig{Roles: roles}}}
}

func outboxWrite(t *testing.T, r *redis.Client, b *bus.Bus, role, verb string, args map[string]string) string {
	t.Helper()
	raw, _ := json.Marshal(args)
	id, err := r.XAdd(context.Background(), xadd(bus.OutboxKey(b.Project(), role), map[string]interface{}{"verb": verb, "args": string(raw)})).Result()
	if err != nil {
		t.Fatal(err)
	}
	return id
}

// reviewer-acl-user §3 (2a): the relay pass answers each outbox entry of
// the reviewer roles, only with the lease; a refusal is logged, never a
// wake; an entry answered is not applied again by a later pass.
func TestRelayPass(t *testing.T) {
	b, r := dialRun(t)
	ctx := context.Background()
	var log bytes.Buffer
	l := relayLoopOf(b, &log, "reviewer-codex")
	st := newRelayState()
	refused := outboxWrite(t, r, b, "reviewer-codex", "request", map[string]string{"task": "x"})
	l.relayPass(ctx, st)
	if _, ok, _ := b.RelayResultOf(ctx, "reviewer-codex", refused); ok {
		t.Fatal("answered without the lease")
	}
	if ok, err := b.AcquireDispatch(ctx, "relay-holder", time.Minute); err != nil || !ok {
		t.Fatalf("AcquireDispatch = %v, %v", ok, err)
	}
	report := outboxWrite(t, r, b, "reviewer-codex", "report", map[string]string{"message": "review started"})
	l.relayPass(ctx, st)
	if r, ok, _ := b.RelayResultOf(ctx, "reviewer-codex", refused); !ok || r.State != bus.RelayRefused {
		t.Errorf("refused: %+v %v", r, ok)
	}
	if r, ok, _ := b.RelayResultOf(ctx, "reviewer-codex", report); !ok || r.State != bus.RelayApplied {
		t.Errorf("report: %+v %v", r, ok)
	}
	if st.cursor["reviewer-codex"] != report {
		t.Errorf("cursor %q", st.cursor["reviewer-codex"])
	}
	if !strings.Contains(log.String(), `"action":"relay-refused"`) || !strings.Contains(log.String(), `"action":"relay-applied"`) {
		t.Errorf("log %s", log.String())
	}
	// A new dispatcher starts from the beginning: the answered entries are not applied again.
	l.relayPass(ctx, newRelayState())
	reps, _ := b.Reports(ctx, 10)
	if len(reps) != 1 {
		t.Errorf("%d reports", len(reps))
	}
	cmds, _, _ := b.Recent(ctx, []string{"cmd"}, 50)
	for _, c := range cmds {
		if c.Target == "master" {
			t.Errorf("master woken: %+v", c)
		}
	}
}

// The loop is event-driven: an entry written while it waits is answered
// well before the wait's bound.
func TestRelayLoopWakesOnAnEntry(t *testing.T) {
	b, r := dialRun(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	if ok, err := b.AcquireDispatch(ctx, "relay-holder", time.Minute); err != nil || !ok {
		t.Fatalf("AcquireDispatch = %v, %v", ok, err)
	}
	var log bytes.Buffer
	l := relayLoopOf(b, &log, "reviewer-codex", "security")
	l.cfg.Relay.Wait = 4 * time.Second
	done := make(chan struct{})
	go func() { l.relayLoop(ctx); close(done) }()
	time.Sleep(200 * time.Millisecond)
	id := outboxWrite(t, r, b, "security", "report", map[string]string{"message": "x"})
	deadline := time.Now().Add(1500 * time.Millisecond)
	for time.Now().Before(deadline) {
		if _, ok, _ := b.RelayResultOf(context.Background(), "security", id); ok {
			cancel()
			<-done
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatal("not answered within 1.5s while the wait is 4s")
}

// An entry whose relay fails (a read or the write) stays: the cursor does
// not pass it, and the entries after it wait, in order, for the next pass.
func TestRelayPassFailureKeepsOrder(t *testing.T) {
	b, r := dialRun(t)
	ctx := context.Background()
	if ok, err := b.AcquireDispatch(ctx, "relay-holder", time.Minute); err != nil || !ok {
		t.Fatalf("AcquireDispatch = %v, %v", ok, err)
	}
	var log bytes.Buffer
	l := relayLoopOf(b, &log, "reviewer-codex")
	first := outboxWrite(t, r, b, "reviewer-codex", "report", map[string]string{"message": "1"})
	second := outboxWrite(t, r, b, "reviewer-codex", "report", map[string]string{"message": "2"})
	real := relayEntry
	defer func() { relayEntry = real }()
	relayEntry = func(ctx context.Context, b *bus.Bus, token string, e bus.OutboxEntry, host bus.HostProc) (bus.RelayResult, error) {
		if e.ID == first {
			return bus.RelayResult{}, errors.New("read failed")
		}
		return real(ctx, b, token, e, host)
	}
	st := newRelayState()
	l.relayPass(ctx, st)
	if st.cursor["reviewer-codex"] != "" {
		t.Errorf("cursor passed a failed entry: %q", st.cursor["reviewer-codex"])
	}
	if _, ok, _ := b.RelayResultOf(ctx, "reviewer-codex", second); ok {
		t.Error("an entry after the failed one applied out of order")
	}
	if !strings.Contains(log.String(), `"action":"relay-failed"`) {
		t.Errorf("log %s", log.String())
	}
	relayEntry = real
	l.relayPass(ctx, st)
	for _, id := range []string{first, second} {
		if r, ok, _ := b.RelayResultOf(ctx, "reviewer-codex", id); !ok || r.State != bus.RelayApplied {
			t.Errorf("%s: %+v %v", id, r, ok)
		}
	}
}

// reviewer-acl-user §2 (2b): the pass fills each reviewer role's inbox
// from {p}:cmd, only with the lease, each entry once.
func TestRelayPassFillsInboxes(t *testing.T) {
	b, r := dialRun(t)
	ctx := context.Background()
	var log bytes.Buffer
	l := relayLoopOf(b, &log, "reviewer-codex")
	st := newRelayState()
	l.relayPass(ctx, st) // no lease: nothing, not even the start
	if ok, err := b.AcquireDispatch(ctx, "relay-holder", time.Minute); err != nil || !ok {
		t.Fatalf("AcquireDispatch = %v, %v", ok, err)
	}
	l.relayPass(ctx, st) // the start: the stream's end
	id, _ := b.Cmd(ctx, "coder", "reviewer-codex", bus.CmdDirective, "", "review this")
	b.Cmd(ctx, "coder", "foureyes", bus.CmdDirective, "", "not yours")
	l.relayPass(ctx, st)
	l.relayPass(ctx, st)
	es, _ := r.XRange(ctx, bus.InboxKey(b.Project(), "reviewer-codex"), "-", "+").Result()
	if len(es) != 1 || es[0].Values["cmd_id"] != id {
		t.Fatalf("inbox %v", es)
	}
	if st.scanned["reviewer-codex"] == "" {
		t.Error("the scan cursor is not kept")
	}
}

// The loop wakes on a new {p}:cmd entry too: it reaches the inbox well
// before the wait's bound.
func TestRelayLoopWakesOnACmd(t *testing.T) {
	b, r := dialRun(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	if ok, err := b.AcquireDispatch(ctx, "relay-holder", time.Minute); err != nil || !ok {
		t.Fatalf("AcquireDispatch = %v, %v", ok, err)
	}
	var log bytes.Buffer
	l := relayLoopOf(b, &log, "reviewer-codex")
	l.cfg.Relay.Wait = 4 * time.Second
	done := make(chan struct{})
	go func() { l.relayLoop(ctx); close(done) }()
	time.Sleep(300 * time.Millisecond)
	b.Cmd(ctx, "coder", "reviewer-codex", bus.CmdDirective, "", "x")
	deadline := time.Now().Add(1500 * time.Millisecond)
	for time.Now().Before(deadline) {
		if n, _ := r.XLen(ctx, bus.InboxKey(b.Project(), "reviewer-codex")).Result(); n == 1 {
			cancel()
			<-done
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatal("not copied within 1.5s while the wait is 4s")
}
