package main

import (
	"context"
	"testing"
	"time"

	"github.com/netbja/agent-bus-monitor/bus"
	"github.com/netbja/agent-bus-monitor/internal/bustest"
)

// What busmon reads of the dispatcher's records and no other test reads on a
// real broker: the ACL inventory (bus/aclrecord.go) records what it sends.
func TestDispatcherRecordsReadOnARealBroker(t *testing.T) {
	b, ctx := bustest.Leased(t), context.Background()
	p := bus.ProcID{PID: 42, Start: 7}
	if _, err := b.Status(ctx, "coder", "working", "", bus.AgentIdent{PID: p.PID, PIDStart: p.Start}); err != nil {
		t.Fatal(err)
	}
	if err := b.WriteBgTasks(ctx, "coder", p, bus.BgTasks{Event: "Stop"}); err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	row := map[string]bus.TokenRow{bus.TokenQuarterKey(now.Unix(), "coder", "x"): {In: 5}}
	if err := b.FencedPutTokenQuarters(ctx, "tok", row, false); err != nil {
		t.Fatal(err)
	}
	if err := b.FencedPutTokens(ctx, "tok", map[string]bus.TokenRow{bus.TokenKey(now.Format("2006-01-02"), "coder", "x"): {In: 5}}, false); err != nil {
		t.Fatal(err)
	}
	st := newShared("dana", busmonSettings{})
	for tick := range 2 { // the first learns who is there
		pollOnce(ctx, b, st, tick*wakePoll+1)
	}
	if a := takeSnapshot(st, now).agents["coder"]; a == nil || a.bgTasks == nil {
		t.Fatalf("%+v", a)
	}
	tok := readTokens(ctx, b, b.Project(), now, tokState{})
	if tok.failed || len(tok.projects) != 1 || len(tok.projects[0].rows) != 1 || len(tok.projects[0].q15.rows) != 1 {
		t.Fatalf("%+v", tok)
	}
}
