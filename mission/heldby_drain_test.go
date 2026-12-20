package mission

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/netbja/agent-bus-monitor/bus"
	"github.com/redis/go-redis/v9"
)

// stale-queue-drain §3.2 tie 6: the drain's Lua rule for a mission and
// HeldBy agree on the same records (an undecodable field is a tie for the
// drain and an error for HeldBy: both "not proved free").
func TestDrainMissionTieAgreesWithHeldBy(t *testing.T) {
	cases := map[string]string{
		"held, requested": `{"id":"m1","state":"requested","current":{"agent":"sec"}}`,
		"held, accepted":  `{"id":"m1","state":"accepted","current":{"agent":"sec"}}`,
		"held, delivered": `{"id":"m1","state":"delivered","current":{"agent":"sec"}}`,
		"held, checking":  `{"id":"m1","state":"checking","current":{"agent":"sec"}}`,
		"another agent's": `{"id":"m1","state":"checking","current":{"agent":"coder"}}`,
		"closed":          `{"id":"m1","state":"done","current":{"agent":"sec"}}`,
		"failed":          `{"id":"m1","state":"failed","current":{"agent":"sec"}}`,
		"undecodable":     `{nope`,
	}
	for name, rec := range cases {
		t.Run(name, func(t *testing.T) {
			b, r := dialBus(t)
			ctx := context.Background()
			p := b.Project()
			if err := r.HSet(ctx, bus.ChangeKey(p, "chg"), "record", `{"change":"chg","state":"active"}`).Err(); err != nil {
				t.Fatal(err)
			}
			if err := r.HSet(ctx, bus.MissionsKey(p, "chg"), "m1", rec).Err(); err != nil {
				t.Fatal(err)
			}
			if ok, err := b.AcquireDispatch(ctx, "tok", time.Minute); err != nil || !ok {
				t.Fatalf("lease: %v %v", ok, err)
			}
			cmd := bus.StreamKey(p, "cmd")
			if err := r.XGroupCreateMkStream(ctx, cmd, "sec", "$").Err(); err != nil {
				t.Fatal(err)
			}
			high, err := b.Cmd(ctx, "master", "sec", "directive", "", "review")
			if err != nil {
				t.Fatal(err)
			}
			if err := r.XReadGroup(ctx, &redis.XReadGroupArgs{Group: "sec", Consumer: "sec", Streams: []string{cmd, ">"}}).Err(); err != nil {
				t.Fatal(err)
			}
			time.Sleep(60 * time.Millisecond)
			held, herr := HeldBy(ctx, b, "sec")
			res, err := b.DrainGoneQueue(ctx, "tok", bus.GoneQueue{Agent: "sec", HighID: high, Why: "not registered", EscalateTo: "master", After: 50 * time.Millisecond})
			if err != nil {
				t.Fatal(err)
			}
			heldByWants := len(held) > 0 || herr != nil
			drainTies := !res.Drained && strings.Contains(res.Tie, "mission")
			if heldByWants != drainTies || (!drainTies && !res.Drained) {
				t.Fatalf("HeldBy = %v, %v; drain = %+v: they disagree", held, herr, res)
			}
		})
	}
}
