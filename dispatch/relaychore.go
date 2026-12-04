package dispatch

import (
	"context"
	"errors"
	"time"

	"github.com/netbja/agent-bus-monitor/bus"
	"github.com/netbja/agent-bus-monitor/termhost"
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
	// Terms is the project's terminals on its holder: what proves a
	// relayed status's process the owner's own. nil: no proof, every
	// relayed identity is left out.
	Terms func(context.Context) ([]termhost.Term, error)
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
	cursor  map[string]string
	scanned map[string]string // the last {p}:cmd id the role's inbox fill examined
	pruned  time.Time
}

// newRelayState reads every retained entry again: the answered ones are
// skipped by their answer.
func newRelayState() *relayState {
	return &relayState{cursor: map[string]string{}, scanned: map[string]string{}}
}

// relayEntry is bus.Relay (a seam for the failure test).
var relayEntry = func(ctx context.Context, b *bus.Bus, token string, e bus.OutboxEntry, host bus.HostProc) (bus.RelayResult, error) {
	return b.Relay(ctx, token, e, host)
}

// fillInbox is bus.FillInbox (a seam for the failure test).
var fillInbox = func(ctx context.Context, b *bus.Bus, token, role, scanned string) (string, int, error) {
	return b.FillInbox(ctx, token, role, scanned)
}

// cmdFrom is where the wait watches {p}:cmd from: the least id the roles'
// fills examined, so an unexamined entry wakes it at once; "" (new entries
// only) while one has not started.
func (st *relayState) cmdFrom(roles []string) string {
	least := ""
	for _, r := range roles {
		s := st.scanned[r]
		if s == "" {
			return ""
		}
		if least == "" || bus.IDLess(s, least) {
			least = s
		}
	}
	return least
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
		if err := l.b.WaitOutboxes(ctx, from, st.cmdFrom(l.cfg.Relay.Roles), wait); err != nil && ctx.Err() == nil {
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
			res, err := relayEntry(ctx, l.b, l.token, e, l.relayHost())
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
	// The inboxes (2b): each role's addressed {p}:cmd entries copied, once.
	for _, role := range l.cfg.Relay.Roles {
		cur, n, err := fillInbox(ctx, l.b, l.token, role, st.scanned[role])
		if errors.Is(err, bus.ErrNotHolder) {
			return
		}
		if err != nil { // read again from the inbox's last copy next pass
			l.logOnce("relay", map[string]any{"action": "relay-inbox-failed", "agent": role, "error": err.Error()})
			continue
		}
		st.scanned[role] = cur
		if n > 0 {
			l.log(map[string]any{"agent": role, "action": "relay-inbox", "copied": n})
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

// procHost is this host as the relay checks a status's process on it: the
// boot, the holder's terminals of the project, the process table.
type procHost struct {
	project   string
	terms     func(context.Context) ([]termhost.Term, error) // nil: no holder
	ancestors func(pid int) []ProcID                         // Ancestors when nil
	procStart func(pid int) (uint64, error)                  // ProcStart when nil
}

// relayHost is the relay's procHost of the loop's project.
func (l *loop) relayHost() procHost {
	return procHost{project: l.b.Project(), terms: l.cfg.Relay.Terms}
}

func (procHost) BootID() string {
	id, _ := BootID()
	return id
}

// OwnerTerm is termHosts' proof (cmd/agentbus/panebind.go), security r1 on
// 2b: owner's live terminal of the project whose program is pid, or an
// ancestor of it, each start time as recorded; existing is not owning.
func (h procHost) OwnerTerm(ctx context.Context, owner string, pid int, start uint64) (string, string) {
	if h.terms == nil {
		return "", "no holder to read its terminals"
	}
	terms, err := h.terms(ctx)
	if err != nil {
		return "", "the holder's terminals could not be read"
	}
	procStart, ancestors := h.procStart, h.ancestors
	if procStart == nil {
		procStart = ProcStart
	}
	if ancestors == nil {
		ancestors = Ancestors
	}
	if s, err := procStart(pid); err != nil || s != start {
		return "", "no such process now"
	}
	var chain []ProcID // read once, at the first terminal that needs it
	for _, t := range terms {
		if !t.Alive || t.Project != h.project || t.Name != owner || t.PID <= 0 || t.PIDStart == 0 {
			continue
		}
		if t.PID == pid {
			if t.PIDStart == start {
				return string(t.ID), ""
			}
			continue
		}
		if chain == nil {
			chain = ancestors(pid)
		}
		for _, a := range chain {
			if a.PID == t.PID && a.Start == t.PIDStart {
				return string(t.ID), ""
			}
		}
	}
	return "", "not in " + owner + "'s own terminal on the holder"
}
