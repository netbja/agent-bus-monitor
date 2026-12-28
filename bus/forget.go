package bus

import (
	"context"
	"fmt"

	"github.com/netbja/agent-bus-monitor/broker"
)

// ForgetAgent removes what the bus holds about one agent: its snapshot,
// usage and resume record, its check-back, its held record and login hold, its wake record, armed, gate and receiver keys, and its cmd consumer
// group. Liveness is passive, so a departed agent otherwise keeps showing its
// last declared state forever; forgetting is the explicit way to retire it.
// The streams are history and stay. A dispatcher may recreate an empty group
// later if a retained cmd entry still names the agent; that group starts at
// the horizon floor, so old entries never wake anyone. It reports whether
// anything was there.
func (b *Bus) ForgetAgent(ctx context.Context, agent string) (bool, error) {
	if !ValidName(agent) {
		return false, fmt.Errorf("invalid agent %q", agent)
	}
	maps := []broker.Read{
		broker.Fields(agentsKey, agent), broker.Fields(usageKey, agent),
		broker.Fields(resumeKey, agent),                // only forget clears it (spec 4.7)
		broker.Fields(checkbackKey, agent),             // master-idle §4
		broker.Fields(heldKey, agent),                  // what it had when held (run-budget §4)
		broker.Fields(quotaKey, LoginHoldField(agent)), // its login hold (login-updates r9 §3.6)
		broker.Fields(helpersKey, agent),               // its code-intel relay's record (code-intel-4b)
	}
	own := []broker.Read{broker.All(wakeKey(agent)), broker.All(gateKey(agent)), broker.Value(armedKey(agent)), broker.Value(receiverKey(agent)), broker.Reader(cmdKey, agent)}
	c := broker.Change{Writes: []broker.Write{broker.DropReader(cmdKey, agent)}}
	for _, r := range maps {
		c.Writes = append(c.Writes, broker.Remove(r.Key, r.Names[0]))
	}
	for _, r := range own[:4] {
		c.Writes = append(c.Writes, broker.Drop(r.Key))
	}
	var found bool
	err := broker.Retry(ctx, func() error {
		got, err := b.k.Get(ctx, append(maps, own...)...)
		if err != nil {
			return err
		}
		found = false
		for _, f := range got.Found {
			found = found || f.Exists || len(f.Fields) > 0 || f.Cursor != ""
		}
		// What it found is what it removes: a concurrent forget, or a registration.
		c.Guards = nil
		for i, r := range maps {
			c.Guards = append(c.Guards, broker.FieldWas(r.Key, r.Names[0], got.Found[i].Fields))
		}
		f := got.Found[len(maps):]
		c.Guards = append(c.Guards, broker.Unchanged(own[0].Key, f[0].Rev), broker.Unchanged(own[1].Key, f[1].Rev),
			broker.ValueWas(own[2].Key, f[2]), broker.ValueWas(own[3].Key, f[3]), broker.ReaderIs(cmdKey, agent, f[4].Rev))
		_, err = b.k.Apply(ctx, c)
		return err
	})
	return found && err == nil, err
}
