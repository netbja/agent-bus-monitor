package bus

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"strconv"
	"strings"
	"time"

	"github.com/netbja/agent-bus-monitor/broker"
)

// A subscriber lease is transport mutual exclusion, not agent liveness. The
// random token fences cleanup and ACK from an interrupted/expired subscriber.
const receiverLease = 30 * time.Second

// ReceiverKey holds only the upgraded transport fence; legacy Arm cannot overwrite it.
func ReceiverKey(project, agent string) string { return project + ":receiver:" + agent }

func receiverKey(agent string) broker.Key { return broker.Key("receiver:" + agent) }

// errReceiverLost: another subscriber has the lease, or nobody.
var errReceiverLost = errors.New("subscriber lease lost")

// ErrReceiverBusy means another subscriber held the agent's receiver lease for
// the whole bounded wait of a drain. Nothing was read, output or acknowledged.
var ErrReceiverBusy = errors.New("receiver busy: another subscriber holds the receiver lease")

// drainLeaseWait bounds DrainCmd's wait for a contended receiver lease. A
// variable only so tests can shorten it.
var drainLeaseWait = 5 * time.Second

// receiver is a held receiver lease plus its renewal goroutine. ctx is
// cancelled when the lease is lost or the holder closes it.
type receiver struct {
	b       *Bus
	lease   broker.Key
	token   string
	ctx     context.Context
	cancel  context.CancelFunc
	renewal chan error
}

// holdReceiver acquires the receiver lease with a SETNX loop and starts its
// renewal. wait <= 0 waits as long as ctx allows (contention is not an error
// wake for the one-shot subscribe); wait > 0 gives up with ErrReceiverBusy.
func (b *Bus) holdReceiver(ctx context.Context, agent, consumer string, wait time.Duration) (*receiver, error) {
	tokenBytes := make([]byte, 16)
	if _, err := rand.Read(tokenBytes); err != nil {
		return nil, err
	}
	token := consumer + ":" + hex.EncodeToString(tokenBytes)
	lease := receiverKey(agent)
	var giveUp time.Time
	if wait > 0 {
		giveUp = time.Now().Add(wait)
	}
	for {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		_, err := b.k.Apply(ctx, broker.Change{Guards: []broker.Guard{broker.Absent(lease)}, Writes: []broker.Write{broker.Set(lease, broker.T(token), receiverLease)}})
		if err == nil {
			break
		}
		if !errors.Is(err, broker.ErrConflict) {
			return nil, err
		}
		if wait > 0 && !time.Now().Before(giveUp) {
			return nil, ErrReceiverBusy
		}
		timer := time.NewTimer(100 * time.Millisecond)
		select {
		case <-ctx.Done():
			timer.Stop()
			return nil, ctx.Err()
		case <-timer.C:
		}
	}
	rctx, cancel := context.WithCancel(ctx)
	rc := &receiver{b: b, lease: lease, token: token, ctx: rctx, cancel: cancel, renewal: make(chan error, 1)}
	go rc.renew()
	return rc, nil
}

func (rc *receiver) renew() {
	ticker := time.NewTicker(receiverLease / 3)
	defer ticker.Stop()
	for {
		select {
		case <-rc.ctx.Done():
			return
		case <-ticker.C:
			if e := rc.held(rc.ctx, broker.Expire(rc.lease, receiverLease)); e != nil {
				rc.renewal <- e
				rc.cancel()
				return
			}
		}
	}
}

// held does w while this holder owns the lease, errReceiverLost when it does not.
func (rc *receiver) held(ctx context.Context, w broker.Write) error {
	return received(rc.b.leased(ctx, rc.lease, rc.token, broker.Change{Writes: []broker.Write{w}}))
}

// received is a change under a receiver lease, as its subscriber is told.
func received(_ broker.Applied, err error) error {
	if errors.Is(err, ErrNotHolder) {
		return errReceiverLost
	}
	return err
}

// close stops renewal, then releases the lease only if this holder still owns it.
func (rc *receiver) close() {
	rc.cancel()
	c, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	_ = rc.held(c, broker.Drop(rc.lease))
}

func (rc *receiver) leaseError(err error) error {
	select {
	case e := <-rc.renewal:
		return e
	default:
		if rc.ctx.Err() != nil {
			return rc.ctx.Err()
		}
		// Socket deadlines may fire just before the context timer publishes Err.
		// Preserve the one-shot idle outcome instead of returning an error wake.
		var timeout net.Error
		if deadline, ok := rc.ctx.Deadline(); ok && !time.Now().Before(deadline) && errors.As(err, &timeout) && timeout.Timeout() {
			return context.DeadlineExceeded
		}
		return err
	}
}

// transportErr marks a deliverOne error that may stem from losing the lease
// or the context; the holder maps it through leaseError. Other errors pass as-is.
type transportErr struct{ err error }

func (t transportErr) Error() string { return t.err.Error() }

func (rc *receiver) mapErr(err error) error {
	if t, ok := err.(transportErr); ok {
		return rc.leaseError(t.err)
	}
	return err
}

// Receiver is a receiver lease held across calls (local-llm-peer): a
// long-lived receiver drains and then receives under the same lease, so the
// lease key never disappears between the two and the dispatcher never sees
// the agent unarmed (Decide's rule 2). The lease's contract is
// holdReceiver's: one token, renewed every third of its TTL, its loss
// cancelling Context. DrainCmd and WatchCmdDelivery keep their own lease.
type Receiver struct {
	rc              *receiver
	agent, consumer string
}

// TakeReceiver holds agent's receiver lease, waiting up to wait for a
// contended one (ErrReceiverBusy after; wait <= 0 waits as long as ctx
// allows). The group is created at the horizon floor when missing, as
// DrainCmd does.
func (b *Bus) TakeReceiver(ctx context.Context, agent, consumer string, horizon, wait time.Duration) (*Receiver, error) {
	if !ValidName(agent) {
		return nil, fmt.Errorf("invalid agent %q", agent)
	}
	if err := b.EnsureGroup(ctx, agent, horizon); err != nil {
		return nil, err
	}
	rc, err := b.holdReceiver(ctx, agent, consumer, wait)
	if err != nil {
		return nil, err
	}
	return &Receiver{rc: rc, agent: agent, consumer: consumer}, nil
}

// Context is cancelled when the lease is lost or closed.
func (r *Receiver) Context() context.Context { return r.rc.ctx }

// Drain is DrainCmd under the held lease: the PEL, then every unread entry,
// no floor, returning once both are empty.
func (r *Receiver) Drain(horizon time.Duration, deliver func(Event) error) (int, error) {
	return r.rc.drain(r.agent, r.consumer, horizon, deliver)
}

// Deliver is WatchCmdDelivery under the held lease, from floor ("0" after a
// drain: whatever the group still holds), until deliver says done or errs.
func (r *Receiver) Deliver(floor string, deliver func(Event) (bool, error)) error {
	if floor != "" && floor != "0" && !validStreamID(floor) {
		return fmt.Errorf("invalid cursor %q", floor)
	}
	return r.rc.deliver(r.agent, r.consumer, floor, false, deliver)
}

// Close releases the lease if this holder still owns it.
func (r *Receiver) Close() { r.rc.close() }

// WatchCmdDelivery recovers the PEL before new entries, one entry at a time.
// Returning an error from deliver leaves the message pending. A nil callback
// error permits XACK, which means complete output, NOT agent acceptance. A
// recovered delivery may have been output already: deduplicate by project/ID.
// Missing/expired entries carry no executable payload and Delivery explains why.
func (b *Bus) WatchCmdDelivery(ctx context.Context, agent, consumer, floor string, deliver func(Event) (bool, error)) error {
	return b.watchCmdDelivery(ctx, agent, consumer, floor, false, deliver)
}

// WatchCmdDeliveryFromNow is a plain subscribe: floor is the server's "now"
// (ServerFloor), so the backlog is acknowledged unseen — except what a person
// wrote to this agent within DefaultHorizon (human=yes, a waking entry: an
// answer to its question, a directive from busmon), which is delivered. An
// agent that re-arms without its cursor must never lose a person's answer
// because it arrived while it was busy.
func (b *Bus) WatchCmdDeliveryFromNow(ctx context.Context, agent, consumer, floor string, deliver func(Event) (bool, error)) error {
	return b.watchCmdDelivery(ctx, agent, consumer, floor, true, deliver)
}

func (b *Bus) watchCmdDelivery(ctx context.Context, agent, consumer, floor string, keepHuman bool, deliver func(Event) (bool, error)) error {
	if !ValidName(agent) {
		return fmt.Errorf("invalid agent %q", agent)
	}
	if floor != "" && floor != "0" && !validStreamID(floor) {
		return fmt.Errorf("invalid cursor %q", floor)
	}
	// Contention is not an error wake: stay inside the caller's idle window.
	rc, err := b.holdReceiver(ctx, agent, consumer, 0)
	if err != nil {
		return err
	}
	defer rc.close()
	return rc.deliver(agent, consumer, floor, keepHuman, deliver)
}

// deliver is watchCmdDelivery's loop under a lease already held.
func (rc *receiver) deliver(agent, consumer, floor string, keepHuman bool, deliver func(Event) (bool, error)) error {
	b, ctx := rc.b, rc.ctx
	err := b.openReader(ctx, "", cmdKey, agent, func(_ time.Time, last string) string {
		switch {
		case floor == "":
			return last
		case floor == "0":
			return "0-0"
		case keepHuman:
			// A new group starts a horizon back, so a person's entry written before
			// the agent's first subscribe is still seen; the rest is skipped below.
			fms, _ := splitID(floor)
			return horizonFloor(time.UnixMilli(fms), DefaultHorizon)
		}
		return floor
	})
	if err != nil {
		return err
	}
	for {
		if ctx.Err() != nil {
			return rc.leaseError(ctx.Err())
		}
		done := false
		handled, err := b.deliverOne(ctx, agent, consumer, rc.token, floor, keepHuman, time.Second, func(e Event) error {
			d, err := deliver(e)
			done = d
			return err
		})
		if err != nil {
			return rc.mapErr(err)
		}
		if handled && done {
			return nil
		}
	}
}

// DrainCmd empties the agent's queue — the PEL first, then every unread entry —
// and returns as soon as both are empty. It applies no floor: whatever the group
// still holds is processed. Entries addressed elsewhere are acknowledged in this
// agent's group without output. Entries older than horizon are delivered with
// Stale set, never skipped; AgeS is measured against Redis TIME. Delivery,
// ACK and error semantics are WatchCmdDelivery's. The group is created at the
// horizon floor when missing. A receiver lease contended for drainLeaseWait
// yields ErrReceiverBusy. The count is entries output and acknowledged.
func (b *Bus) DrainCmd(ctx context.Context, agent, consumer string, horizon time.Duration, deliver func(Event) error) (int, error) {
	if !ValidName(agent) {
		return 0, fmt.Errorf("invalid agent %q", agent)
	}
	if err := b.EnsureGroup(ctx, agent, horizon); err != nil {
		return 0, err
	}
	rc, err := b.holdReceiver(ctx, agent, consumer, drainLeaseWait)
	if err != nil {
		return 0, err
	}
	defer rc.close()
	return rc.drain(agent, consumer, horizon, deliver)
}

// drain is DrainCmd's loop under a lease already held.
func (rc *receiver) drain(agent, consumer string, horizon time.Duration, deliver func(Event) error) (int, error) {
	b, ctx := rc.b, rc.ctx
	now, err := b.ServerTime(ctx)
	if err != nil {
		return 0, rc.leaseError(err)
	}
	nowMs := now.UnixMilli()
	cutoff := nowMs - horizon.Milliseconds()
	n := 0
	for {
		if ctx.Err() != nil {
			return n, rc.leaseError(ctx.Err())
		}
		delivered := false
		handled, err := b.deliverOne(ctx, agent, consumer, rc.token, "", false, -1, func(e Event) error {
			ms, _ := splitID(e.ID)
			e.Stale = ms < cutoff
			if e.AgeS = (nowMs - ms) / 1000; e.AgeS < 0 {
				e.AgeS = 0
			}
			delivered = true
			return deliver(e)
		})
		if err != nil {
			return n, rc.mapErr(err)
		}
		if !handled {
			return n, nil
		}
		if delivered {
			n++
		}
	}
}

// deliverOne processes at most one entry of the agent's group: the oldest PEL
// entry if any, else the next unread one (waiting up to block; block < 0 never
// blocks). handled=false means nothing was available. A handled entry was
// either skipped and ACKed (other target, at/below floor) or passed to deliver
// and, on a nil callback error, finished (metadata + XACK behind the fence).
// Errors that may come from a lost lease are wrapped in transportErr.
func (b *Bus) deliverOne(ctx context.Context, agent, consumer, token, floor string, keepHuman bool, block time.Duration, deliver func(Event) error) (bool, error) {
	// One handed out already comes first, even when its body was trimmed: a failed
	// gap output stays pending.
	m, err := b.k.Take(ctx, broker.TakeRequest{Journal: cmdKey, Reader: agent, Consumer: consumer, Lease: broker.ValueIs(receiverKey(agent), token), Wait: max(block, 0)})
	switch {
	case errors.Is(err, broker.ErrConflict):
		return false, transportErr{errReceiverLost}
	case err != nil:
		return false, transportErr{err}
	case m == nil:
		return false, nil
	}
	e := ParseEntry(StreamKey(b.project, "cmd"), m.ID, m.Fields)
	e.Recovered = m.Again
	e.Attempt = m.Attempt
	e.Delivery = "uncertain"
	found := len(m.Fields) > 0
	if !found {
		// Trimmed while pending: the history archive may still hold it. A failed
		// read is a gap, as without an archive: it never blocks the queue.
		if a, ok, err := b.archivedEntry(ctx, m.ID); err == nil && ok {
			a.Recovered, a.Attempt, a.Delivery = e.Recovered, e.Attempt, e.Delivery
			e, found = a, true
		}
	}
	if !found {
		e.Delivery = "missing"
		// Target and task disappeared with the body. Recover only known board
		// metadata; otherwise leave target unknown, never invent a recipient.
		entries, err := b.fields(ctx, boardKey)
		if err != nil {
			return false, err
		}
		for task, raw := range entries {
			var entry BoardEntry
			if json.Unmarshal([]byte(raw), &entry) == nil && entry.Request != nil && entry.Request.ID == e.ID {
				r := entry.Request
				e.Task = task
				e.Target = r.Target
				e.From = r.From
				e.Ref = r.Thread
				e.ExpiresAt = r.ExpiresAt
				break
			}
		}
	}
	if e.Delivery != "missing" && e.ExpiresAt > 0 {
		now, err := b.ServerTime(ctx)
		if err != nil {
			return false, err
		}
		if now.UnixMilli() >= e.ExpiresAt {
			e.Delivery = "expired"
			e.Message = ""
		}
	}
	// The v1 floor is an explicit skip, not an acceptance signal. Other targets
	// are acknowledged only in THIS agent's group; their groups remain intact.
	below := !aboveFloor(floor, e.ID)
	if below && keepHuman {
		kept, err := b.keptBelowFloor(ctx, e, agent, floor)
		if err != nil {
			return false, err
		}
		below = !kept
	}
	if (e.Target != agent && !(e.Delivery == "missing" && e.Target == "")) || below {
		if err := b.finishDelivery(ctx, agent, token, e, false); err != nil {
			return false, err
		}
		return true, nil
	}
	if err := b.recordAttempt(ctx, agent, token, e); err != nil {
		return false, err
	}
	if err := deliver(e); err != nil {
		return false, err
	}
	if err := b.finishDelivery(ctx, agent, token, e, true); err != nil {
		return false, transportErr{err}
	}
	return true, nil
}

func validStreamID(s string) bool {
	parts := strings.Split(s, "-")
	if len(parts) != 2 {
		return false
	}
	for _, p := range parts {
		if p == "" {
			return false
		}
		for _, c := range p {
			if c < '0' || c > '9' {
				return false
			}
		}
		if _, err := strconv.ParseUint(p, 10, 63); err != nil {
			return false
		}
	}
	return true
}

func (b *Bus) recordAttempt(ctx context.Context, agent, token string, e Event) error {
	return b.deliveryUpdate(ctx, agent, token, e, "attempt", e.Delivery)
}
func (b *Bus) finishDelivery(ctx context.Context, agent, token string, e Event, output bool) error {
	mode, delivery := "skip", e.Delivery
	if output {
		mode = "finish"
		if delivery == "uncertain" {
			delivery = "output_written"
		}
	}
	return b.deliveryUpdate(ctx, agent, token, e, mode, delivery)
}

// deliveryUpdate marks the entry's request, and but for an attempt acknowledges the
// entry, in one change behind the receiver lease. An ordinary command has no
// request, nor has a legacy one whose body is missing: none is made.
func (b *Bus) deliveryUpdate(ctx context.Context, agent, token string, e Event, mode, delivery string) error {
	return broker.Retry(ctx, func() error {
		var c broker.Change
		if e.Task != "" && mode != "skip" {
			got, err := b.k.Get(ctx, broker.Fields(boardKey, e.Task))
			if err != nil {
				return err
			}
			rec, err := readRecord(got.Found[0].Fields, e.Task)
			if err != nil {
				return err
			}
			c.Guards = []broker.Guard{broker.FieldWas(boardKey, e.Task, got.Found[0].Fields)}
			if rec != nil && rec.isRequest(e.ID, agent) {
				rec.delivered(mode, delivery, e.Recovered)
				c.Writes = []broker.Write{rec.put()}
			}
		}
		if mode != "attempt" {
			c.Writes = append(c.Writes, broker.Settle(cmdKey, agent, e.ID))
		}
		return received(b.leased(ctx, receiverKey(agent), token, c))
	})
}

// isRequest is whether r's request is the cmd entry id, addressed to agent.
func (r *boardRecord) isRequest(id, agent string) bool {
	return r.req != nil && r.req.Str("id") == id && r.req.Str("target") == agent
}

// delivered marks r's request: one more attempt, or how its delivery ended.
func (r *boardRecord) delivered(mode, delivery string, recovered bool) {
	r.req["delivery"] = broker.String(delivery)
	switch {
	case mode == "attempt":
		r.req["attempts"] = broker.Int(r.req.Int("attempts") + 1)
		if recovered {
			r.req["duplicate_possible"] = broker.T("true")
		}
	case delivery == "output_written":
		r.req["output_written_at"] = broker.Now()
	}
}

// keptBelowFloor reports whether an entry below a plain subscribe's floor is
// still delivered. It is addressed to this agent, wakes (not wake=no, so not a
// busmon close), its body is retained and not expired, it is younger than
// DefaultHorizon at the floor, and it is one of:
//   - a person's (human=yes): an answer that arrived while the agent was busy;
//   - an obligation still open on the agent (first-request-lost): a challenge
//     whose gate is open, or a tracked request not yet accepted.
//     Sent before the agent first armed, it is no backlog: skipped, the drain
//     after is empty and the gate stays open.
func (b *Bus) keptBelowFloor(ctx context.Context, e Event, agent, floor string) (bool, error) {
	if e.NoWake || e.Target != agent || e.Delivery == "missing" || e.Delivery == "expired" {
		return false, nil
	}
	fms, _ := splitID(floor)
	ems, _ := splitID(e.ID)
	if fms-ems > DefaultHorizon.Milliseconds() {
		return false, nil
	}
	switch {
	case e.Human:
		return true, nil
	case e.Type == CmdChallenge && e.Ref != "":
		_, open, err := b.gate(ctx, agent, e.Ref)
		if err != nil {
			return false, transportErr{err}
		}
		return open, nil
	case e.Task != "":
		got, err := b.k.Get(ctx, broker.Fields(boardKey, e.Task))
		if err != nil {
			return false, transportErr{err}
		}
		var entry BoardEntry
		if json.Unmarshal([]byte(got.Found[0].Fields[e.Task]), &entry) != nil || entry.Request == nil {
			return false, nil
		}
		// The entry must be the request itself ({p}:cmd is agent-writable: an
		// entry may name any task). Every close (done, merged) needs an accept
		// first, or the entry expired or lost its body (excluded above).
		r := entry.Request
		return r.ID == e.ID && r.AcceptedAt == 0, nil
	}
	return false, nil
}
