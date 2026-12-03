package dispatch

import (
	"context"
	"errors"
	"time"

	"github.com/netbja/agent-bus-monitor/bus"
)

// The relay's chore (reviewer-acl-user §3, 2a): with the lease, each entry
// of the reviewer roles' outboxes is planned and applied by one fenced
// script as its owner's (bus.Relay), answered once in the role's result
// hash. Between passes it blocks on the outboxes (XREAD, a read: no
// consumer group, whose reads would be writes outside the fence), bounded
// by Wait. A read or write that fails leaves the entry for the next pass:
// it is never answered as refused. A refusal is logged and audited, never a
// wake.

// RelayConfig is the chore: the reviewer roles of broker.reviewers; off
// with none.
type RelayConfig struct {
	Roles []string
	Wait  time.Duration // RelayWait when 0
	Keep  time.Duration // RelayKeep when 0: answered entries older are pruned
}

// RelayWait bounds a wait for a new outbox entry; RelayKeep is how long an
// answered entry stays (its CLI waits 10 s for the answer).
const (
	RelayWait  = 5 * time.Second
	RelayKeep  = 24 * time.Hour
	relayBatch = 100
	relayPrune = time.Hour
)

func (c RelayConfig) on() bool { return len(c.Roles) > 0 }

type relayState struct {
	cursor map[string]string
	pruned time.Time
}

// newRelayState reads every retained entry again: the answered ones are
// skipped by their answer.
func newRelayState() *relayState { return &relayState{cursor: map[string]string{}} }

// relayEntry is bus.Relay (a seam for the failure test).
var relayEntry = func(ctx context.Context, b *bus.Bus, token string, e bus.OutboxEntry) (bus.RelayResult, error) {
	return b.Relay(ctx, token, e)
}

func (l *loop) relayLoop(ctx context.Context) {
	st := newRelayState()
	wait := l.cfg.Relay.Wait
	if wait <= 0 {
		wait = RelayWait
	}
	for ctx.Err() == nil {
		l.relayPass(ctx, st)
		from := map[string]string{}
		for _, r := range l.cfg.Relay.Roles {
			from[r] = st.cursor[r]
		}
		if err := l.b.WaitOutboxes(ctx, from, wait); err != nil && ctx.Err() == nil {
			l.logOnce("relay", map[string]any{"action": "relay-failed", "error": err.Error()})
			select {
			case <-ctx.Done():
			case <-time.After(backoffMin):
			}
		}
	}
}

// relayPass answers what is new in each outbox, in order, while this
// dispatcher holds the lease.
func (l *loop) relayPass(ctx context.Context, st *relayState) {
	held, err := l.b.HoldsDispatch(ctx, l.token)
	if err != nil || !held {
		return
	}
	for _, role := range l.cfg.Relay.Roles {
		cur := st.cursor[role]
		if cur == "" {
			cur = "0-0"
		}
		es, _, err := l.b.OutboxAfter(ctx, role, cur, relayBatch)
		if err != nil {
			l.logOnce("relay", map[string]any{"action": "relay-failed", "agent": role, "error": err.Error()})
			continue
		}
		for _, e := range es {
			res, err := relayEntry(ctx, l.b, l.token, e)
			if errors.Is(err, bus.ErrNotHolder) {
				return
			}
			if err != nil { // left for the next pass, in order
				l.logOnce("relay", map[string]any{"action": "relay-failed", "agent": role, "id": e.ID, "error": err.Error()})
				break
			}
			if st.cursor[role] = e.ID; res.State != "" {
				l.log(map[string]any{"agent": role, "action": "relay-" + res.State, "verb": e.Verb, "id": e.ID, "text": res.Text})
			}
		}
	}
	if time.Since(st.pruned) < relayPrune {
		return
	}
	keep := l.cfg.Relay.Keep
	if keep <= 0 {
		keep = RelayKeep
	}
	for _, role := range l.cfg.Relay.Roles {
		if _, err := l.b.FencedPruneOutbox(ctx, l.token, role, keep); err != nil {
			l.logOnce("relay", map[string]any{"action": "relay-prune-failed", "agent": role, "error": err.Error()})
			return
		}
	}
	st.pruned = time.Now()
}
