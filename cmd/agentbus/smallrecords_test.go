package main

import (
	"bytes"
	"context"
	"testing"
	"time"

	"github.com/netbja/agent-bus-monitor/bus"
)

// The commands that write a small record, on a real broker: the ACL inventory
// (bus/aclrecord.go) records what each production caller sends.
func TestSmallRecordWritersOnARealBroker(t *testing.T) {
	b, _ := dialMain(t)
	ctx := context.Background()
	var out, errw bytes.Buffer
	d := backgroundDeps{Self: "coder", Set: b.SetBackground, Clear: b.ClearBackground}
	if code := runBackground(ctx, d, []string{"coder", "a build", "--for", "5m"}, &out, &errw); code != 0 {
		t.Fatalf("background: %d %s", code, errw.String())
	}
	if got, err := b.Backgrounds(ctx, []string{"coder"}); err != nil || got["coder"].Text != "a build" {
		t.Fatalf("%+v %v", got, err)
	}
	if code := runBackground(ctx, d, []string{"coder", "--clear"}, &out, &errw); code != 0 {
		t.Fatalf("background --clear: %d %s", code, errw.String())
	}
	if got, err := b.Backgrounds(ctx, []string{"coder"}); err != nil || len(got) != 0 {
		t.Fatalf("%+v %v", got, err)
	}

	relay := realRelayDeps()
	if err := relay.Helper(ctx, b.Project(), "coder", bus.HelperRecord{State: bus.HelperOn}); err != nil {
		t.Fatal(err)
	}
	if got, err := b.Helpers(ctx); err != nil || got["coder"].State != bus.HelperOn {
		t.Fatalf("%+v %v", got, err)
	}
	count := newCICounter(5 * time.Second)
	defer count.Close()
	call := bus.CIUseCall{Agent: "coder", Tool: "symbols", Outcome: bus.CIUseAnswered}
	for range 2 { // the day's first count, then one more
		if err := count.Count(ctx, b.Project(), call); err != nil {
			t.Fatal(err)
		}
	}
}
