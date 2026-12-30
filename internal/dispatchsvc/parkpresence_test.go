package dispatchsvc

import (
	"context"
	"strconv"
	"testing"
	"time"

	"github.com/netbja/agent-bus-monitor/bus"
	"github.com/netbja/agent-bus-monitor/health"
	"github.com/netbja/agent-bus-monitor/internal/bustest"
	"github.com/netbja/agent-bus-monitor/internal/testredis"
)

// cleaning-up-agents §3 (reviewer-codex on cleaning-5a): an unreadable park
// record of a terminal-less agent makes it lost, "unknown: park record",
// never stopped, through the agents-lost reader.
func TestPresenceOfAnUnreadableParkRecordIsLostRedis(t *testing.T) {
	testredis.Configure(t)
	r, err := bustest.Connect("")
	if err != nil {
		t.Fatalf("explicit test Redis unavailable: %v", err)
	}
	p := "pk" + strconv.FormatInt(time.Now().UnixNano(), 36)
	b, err := bus.Open(bus.OnRedis(r), p)
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	t.Cleanup(func() { r.Del(ctx, bus.ParkKey(p)); r.Close() })
	if err := r.HSet(ctx, bus.ParkKey(p), "docs", "{not json").Err(); err != nil {
		t.Fatal(err)
	}
	snaps := map[string]bus.AgentSnapshot{"docs": {Pane: "k/t2", PID: 5, PIDStart: 1}}
	live := func(context.Context) map[string]bool { return map[string]bool{} }
	for _, a := range presenceOf(ctx, b, func(string) string { return "" }, live, snaps) {
		if a.Name == "docs" && (a.Presence != health.PresenceLost || a.Reason != "unknown: park record") {
			t.Fatalf("docs: %+v, want lost, unknown: park record", a)
		}
	}
}
