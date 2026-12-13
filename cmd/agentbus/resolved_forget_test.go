package main

import (
	"context"
	"testing"
	"time"

	"github.com/netbja/agent-bus-monitor/bus"
)

// stale-queue-drain §2: the dispatcher's pop end forgets an escalated agent
// and its forget writes exactly one resolved, to the escalation target, in
// the same script as the forget (so a ledger failure after it loses nothing).
func TestPopEndResolvesTheForgottenEscalation(t *testing.T) {
	w, d, _, _, ep := popEndWorld(t)
	ctx := context.Background()
	if err := w.b.PutWake(ctx, "security", "tok", bus.WakeRecord{State: "deferred", Escalated: "true", EscID: "1000-0"}); err != nil {
		t.Fatal(err)
	}
	if r := popEnd(ctx, w.b, d, "tok", "security", ep, "master"); !r.Ended {
		t.Fatalf("popEnd %+v", r)
	}
	msgs, err := w.r.XRange(ctx, bus.StreamKey(w.b.Project(), "cmd"), "-", "+").Result()
	if err != nil {
		t.Fatal(err)
	}
	var got []map[string]interface{}
	for _, m := range msgs {
		if m.Values["type"] == bus.CmdResolved {
			got = append(got, m.Values)
		}
	}
	if len(got) != 1 || got[0]["ref"] != "1000-0" || got[0]["target"] != "master" || got[0]["agent"] != "security" || got[0]["wake"] != "no" {
		t.Fatalf("resolved cmds %v, want one for 1000-0 to master", got)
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
