package main

import (
	"context"
	"testing"
	"time"

	"github.com/netbja/agent-bus-monitor/bus"
)

// stale-queue-drain §2: the dispatcher's pop end hands back the escalation id
// of the wake record its forget deleted, for the loop's resolved.
func TestPopEndReturnsTheForgottenEscalation(t *testing.T) {
	w, d, _, _, ep := popEndWorld(t)
	ctx := context.Background()
	if err := w.b.PutWake(ctx, "security", "tok", bus.WakeRecord{State: "deferred", Escalated: "true", EscID: "1000-0"}); err != nil {
		t.Fatal(err)
	}
	r := popEnd(ctx, w.b, d, "tok", "security", ep)
	if !r.Ended || r.EscID != "1000-0" {
		t.Fatalf("popEnd %+v, want ended with esc 1000-0", r)
	}
}

// Not covered (§2, master's ruling): master's own retire --forget deletes an
// escalated agent's wake record and sends no resolved; only the dispatcher
// writes one. busmon keeps that escalation shown.
func TestManualRetireForgetSendsNoResolved(t *testing.T) {
	w, d, _, _ := newPopWorld(t)
	ctx := context.Background()
	if ok, err := w.b.AcquireDispatch(ctx, "seed", 10*time.Second); err != nil || !ok {
		t.Fatalf("lease %v %v", ok, err)
	}
	if err := w.b.PutWake(ctx, "security", "seed", bus.WakeRecord{State: "deferred", Escalated: "true", EscID: "1000-0"}); err != nil {
		t.Fatal(err)
	}
	if err := w.b.ReleaseDispatch(ctx, "seed"); err != nil {
		t.Fatal(err)
	}
	if code, out := w.retireForget(d, w.episode(t)); code != 0 {
		t.Fatalf("retire --forget = %d: %s", code, out)
	}
	if w.registered(t, "security") {
		t.Fatal("not forgotten")
	}
	if _, ok, _ := w.b.Wake(ctx, "security"); ok {
		t.Fatal("the wake record was kept")
	}
	msgs, err := w.r.XRange(ctx, bus.StreamKey(w.b.Project(), "cmd"), "-", "+").Result()
	if err != nil {
		t.Fatal(err)
	}
	for _, m := range msgs {
		if m.Values["type"] == bus.CmdResolved {
			t.Fatalf("a manual retire wrote a resolved: %+v", m.Values)
		}
	}
}
