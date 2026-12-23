package main

import (
	"context"
	"strconv"
	"testing"
	"time"

	"github.com/netbja/agent-bus-monitor/bus"
	"github.com/netbja/agent-bus-monitor/internal/testredis"
)

// The person's "already merged" and read receipts, on a real broker: the ACL
// inventory (bus/aclrecord.go) records what each production caller sends.
func TestSmallRecordWritersOnARealBroker(t *testing.T) {
	testredis.Configure(t)
	c, err := bus.Connect("")
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	ctx := context.Background()
	p := "sr" + strconv.FormatInt(time.Now().UnixNano(), 36)
	t.Cleanup(func() {
		keys, _ := bus.ProjectKeys(ctx, c, p)
		c.Del(ctx, keys...)
	})
	b, err := bus.Open(c, p)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := b.Cmd(ctx, "master", "coder", bus.CmdDirective, "", "x"); err != nil {
		t.Fatal(err)
	}
	m, _ := saidShell(t)
	m.cfg.w = b
	if msg, ok := m.sayMerged(bus.MergeItem{Number: 309, Head: mrGreen})().(mergeSaidMsg); !ok || msg.err != nil {
		t.Fatalf("%+v", msg)
	}
	if said, err := b.MergeSaid(ctx); err != nil || !said[bus.MergeSaidField(309, mrGreen)] {
		t.Fatalf("%v %v", said, err)
	}
	m.sig.seenPending = []string{"1-0"}
	if msg, ok := m.writeSeen()().(cacheSavedMsg); !ok || msg.err != nil {
		t.Fatalf("%+v", msg)
	}
	if seen, err := b.Seen(ctx); err != nil || seen["1-0"].By != m.cfg.self {
		t.Fatalf("%+v %v", seen, err)
	}
}
