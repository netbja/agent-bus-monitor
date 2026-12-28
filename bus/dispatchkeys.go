package bus

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"time"

	"github.com/netbja/agent-bus-monitor/broker"
)

// The dispatcher lease ({p}:dispatch) and its per-agent wake records
// ({p}:wake:{agent}). Every dispatcher write is one change whose first guard is
// that {p}:dispatch is its token (fenced), so a dispatcher that lost its lease —
// or whose project was deleted — writes nothing and recreates no key (spec §3.3,
// §3.4, §5.4).

// ErrNotHolder means the caller's token does not hold the project's dispatch
// lease; the write was refused and nothing was changed.
var ErrNotHolder = errors.New("dispatch lease not held")

// DispatchKey is the per-project dispatcher lease (a string holding the token).
func DispatchKey(project string) string { return project + ":dispatch" }

// WakeKey is one agent's wake record (a hash). Two colons, so the project
// scanner can never attribute it to a phantom project.
func WakeKey(project, agent string) string { return project + ":wake:" + agent }

func wakeKey(agent string) broker.Key { return broker.Key("wake:" + agent) }

// WakeRecord is the dispatcher's durable per-agent wake state.
type WakeRecord struct {
	State         string // prompting | prompted | unobserved | deferred
	At            int64  // server ms of last reservation; 0 = never prompted
	Tries         int
	HighID        string
	PID           int
	PIDStart      uint64
	Escalated     string // "" | "pending" | "true"
	EscCause      string // the pane state that caused the escalation (rules 7–8); "" otherwise
	EscID         string // the escalation cmd's id, "" when none was sent (stale-queue-drain §2: resolved's ref)
	LastDelivered string // progress marks at last reservation
	PendingTotal  int64
	Drained       bool // the agent made progress since At, kept when the marks above move (latency-1)
	GapNotified   bool
	Reason        string
}

// writes makes k this record, whole, with at in the place of its At: ReserveWake's is
// the broker's time.
func (w WakeRecord) writes(k broker.Key, at broker.Text) []broker.Write {
	puts := []broker.Write{broker.Put(k, broker.T("at"), at)}
	for _, p := range []broker.Pair{
		broker.F("state", w.State),
		broker.F("tries", strconv.Itoa(w.Tries)),
		broker.F("high_id", w.HighID),
		broker.F("pid", strconv.Itoa(w.PID)),
		broker.F("pid_start", strconv.FormatUint(w.PIDStart, 10)),
		broker.F("escalated", w.Escalated),
		broker.F("esc_cause", w.EscCause),
		broker.F("esc_id", w.EscID),
		broker.F("last_delivered", w.LastDelivered),
		broker.F("pending_total", strconv.FormatInt(w.PendingTotal, 10)),
		broker.F("drained", strconv.FormatBool(w.Drained)),
		broker.F("gap_notified", strconv.FormatBool(w.GapNotified)),
		broker.F("reason", w.Reason),
	} {
		puts = append(puts, broker.Put(k, broker.T(p.Name), p.Value))
	}
	return whole(k, puts, 0)
}

func wakeFromHash(h map[string]string) WakeRecord {
	at, _ := strconv.ParseInt(h["at"], 10, 64)
	tries, _ := strconv.Atoi(h["tries"])
	pid, _ := strconv.Atoi(h["pid"])
	pidStart, _ := strconv.ParseUint(h["pid_start"], 10, 64)
	pending, _ := strconv.ParseInt(h["pending_total"], 10, 64)
	gap, _ := strconv.ParseBool(h["gap_notified"])
	drained, _ := strconv.ParseBool(h["drained"]) // absent in an older record: false, the window holds
	return WakeRecord{
		State: h["state"], At: at, Tries: tries, HighID: h["high_id"], PID: pid, PIDStart: pidStart,
		Escalated: h["escalated"], EscCause: h["esc_cause"], EscID: h["esc_id"], LastDelivered: h["last_delivered"], PendingTotal: pending,

		Drained: drained, GapNotified: gap, Reason: h["reason"],
	}
}

// AcquireDispatch takes the project's dispatch lease (SET NX PX). false means
// another dispatcher holds it.
func (b *Bus) AcquireDispatch(ctx context.Context, token string, ttl time.Duration) (bool, error) {
	if token == "" {
		return false, fmt.Errorf("empty dispatch token")
	}
	return b.acquire(ctx, dispatchKey, token, ttl)
}

// RenewDispatch extends the lease only if token still holds it; false = lost.
func (b *Bus) RenewDispatch(ctx context.Context, token string, ttl time.Duration) (bool, error) {
	return b.renew(ctx, dispatchKey, token, ttl)
}

// ReleaseDispatch deletes the lease only if token holds it; otherwise a no-op.
func (b *Bus) ReleaseDispatch(ctx context.Context, token string) error {
	return b.release(ctx, dispatchKey, token)
}

// DispatchAlive reports whether any dispatcher holds the project's lease.
func (b *Bus) DispatchAlive(ctx context.Context) (bool, error) {
	lease, err := b.value(ctx, dispatchKey)
	return lease.Exists, err
}

// HoldsDispatch is a plain read: does token currently hold the lease?
func (b *Bus) HoldsDispatch(ctx context.Context, token string) (bool, error) {
	lease, err := b.value(ctx, dispatchKey)
	return leaseIs(lease, token), err
}

// Wake reads an agent's wake record; exists is false when there is none.
func (b *Bus) Wake(ctx context.Context, agent string) (WakeRecord, bool, error) {
	if !ValidName(agent) {
		return WakeRecord{}, false, fmt.Errorf("invalid agent %q", agent)
	}
	h, err := b.fields(ctx, wakeKey(agent))
	if err != nil || len(h) == 0 {
		return WakeRecord{}, false, err
	}
	return wakeFromHash(h), true, nil
}

// ReserveWake is the fenced reservation of spec §3.3 step 1. It writes next
// (with At stamped from the broker's time; next.At is ignored) only when token
// holds the lease with at least minPTTL left and the stored record is outside
// the retry window (now-At >= retry, or never prompted). It returns the stored record
// and whether it reserved. Not holding the lease is ErrNotHolder; a project
// paused (any pause, a suspend included) is ErrPaused, checked in the same
// change, so a pass that read the project before the pause was written reserves
// nothing after it; a low PTTL or a closed window is (current record, false, nil).
func (b *Bus) ReserveWake(ctx context.Context, agent, token string, next WakeRecord, retry, minPTTL time.Duration) (WakeRecord, bool, error) {
	if !ValidName(agent) {
		return WakeRecord{}, false, fmt.Errorf("invalid agent %q", agent)
	}
	wake := wakeKey(agent)
	var rec WakeRecord
	reserved, short := false, false // short: the lease had less than minPTTL left
	err := broker.Retry(ctx, func() error {
		got, err := b.k.Get(ctx, broker.Value(dispatchKey), broker.Value(pauseKey), broker.All(wake))
		if err != nil {
			return err
		}
		lease, pause, was := got.Found[0], got.Found[1], got.Found[2]
		switch {
		case !leaseIs(lease, token):
			return ErrNotHolder
		case pause.Exists:
			return ErrPaused
		}
		rec = wakeFromHash(was.Fields)
		if short || rec.At != 0 && got.Time.UnixMilli()-rec.At < retry.Milliseconds() {
			return nil
		}
		done, err := b.k.Apply(ctx, broker.Change{
			// Never 0, for which the guard asks no time: a lease with no end has none left, as in PTTL.
			Guards: []broker.Guard{broker.ValueIsFor(dispatchKey, token, max(minPTTL, time.Millisecond)), broker.Absent(pauseKey), broker.Unchanged(wake, was.Rev)},
			Writes: next.writes(wake, broker.Now()),
		})
		short = failed(err, 0) // or lost, which the next read tells
		if err == nil {
			rec, reserved = next, true
			rec.At = done.Time.UnixMilli()
		}
		return err
	})
	if err != nil {
		return WakeRecord{}, false, err
	}
	return rec, reserved, nil
}

// PutWake replaces an agent's wake record, fenced by the lease.
func (b *Bus) PutWake(ctx context.Context, agent, token string, rec WakeRecord) error {
	if !ValidName(agent) {
		return fmt.Errorf("invalid agent %q", agent)
	}
	return b.fencedWrite(ctx, token, rec.writes(wakeKey(agent), broker.T(strconv.FormatInt(rec.At, 10)))...)
}

// DeleteWake removes an agent's wake record, fenced by the lease.
func (b *Bus) DeleteWake(ctx context.Context, agent, token string) error {
	if !ValidName(agent) {
		return fmt.Errorf("invalid agent %q", agent)
	}
	return b.fencedWrite(ctx, token, broker.Drop(wakeKey(agent)))
}

// fencedAppend appends an entry only while token holds the lease, and gives its id.
func (b *Bus) fencedAppend(ctx context.Context, token string, entry broker.Write) (string, error) {
	return appended(b.fencedDone(ctx, token, broker.Change{Writes: []broker.Write{entry}}))
}

// FencedCmd is Bus.Cmd (empty ref, same fields and validation) written only
// while token holds the dispatch lease.
func (b *Bus) FencedCmd(ctx context.Context, token, from, target, typ, command string) (string, error) {
	if err := ValidateText(command, CmdMaxRunes); err != nil {
		return "", err
	}
	if !ValidName(target) {
		return "", fmt.Errorf("invalid target %q", target)
	}
	if !validCmdTypes[typ] {
		return "", fmt.Errorf("invalid cmd type %q", typ)
	}
	return b.fencedAppend(ctx, token, appendCmd(cmdOf(from, target, typ, command)...))
}

// FencedEscalation is FencedCmd's escalation with the additive field agent,
// the agent it is about (self-improving loop §3.1): friction reads that
// field, never the text.
func (b *Bus) FencedEscalation(ctx context.Context, token, from, target, agent, command string) (string, error) {
	if err := ValidateText(command, CmdMaxRunes); err != nil {
		return "", err
	}
	if !ValidName(target) || !ValidName(agent) {
		return "", fmt.Errorf("invalid target %q or agent %q", target, agent)
	}
	return b.fencedAppend(ctx, token, appendCmd(append(cmdOf(from, target, CmdEscalation, command), broker.F("agent", agent))...))
}

// ResolvedMark is the {p}:quota mark of the resolved cmd sent for agent's
// escalation; its value is the escalation's id (one field per agent).
func ResolvedMark(agent string) string { return "resolved:" + agent }

// FencedResolvedOnce writes the resolved cmd for agent's escalation escID
// (stale-queue-drain §2): wake=no, to target (the escalation's recipient),
// ref = escID, field agent; once per escalation (ResolvedMark), fenced by the
// lease. A swap of the target does not hold it: nothing in it is for a swap
// to replay. It reports whether it wrote.
func (b *Bus) FencedResolvedOnce(ctx context.Context, token, from, target, agent, escID, command string) (bool, error) {
	if err := ValidateText(command, CmdMaxRunes); err != nil {
		return false, err
	}
	if !ValidName(target) || !ValidName(agent) || escID == "" {
		return false, fmt.Errorf("invalid target %q, agent %q or escalation %q", target, agent, escID)
	}
	id, err := b.entryOnce(ctx, once{token: token, mark: ResolvedMark(agent), episode: escID}, cmdKey,
		broker.F("from", from), broker.F("target", target), broker.F("type", CmdResolved), broker.F("ref", escID),
		broker.F("command", command), broker.F("text_complete", "yes"), broker.F("agent", agent), broker.F("wake", "no"))
	return id != "", err
}

// FencedNotify is Bus.Notify written only while token holds the dispatch lease.
// Unlike Bus.Notify it bounds the message (UTF-8, CmdMaxRunes) before it is sent.
func (b *Bus) FencedNotify(ctx context.Context, token, from, message string) (string, error) {
	if err := ValidateText(message, CmdMaxRunes); err != nil {
		return "", err
	}
	return b.fencedAppend(ctx, token, appendNotify(broker.F("from", from), broker.F("message", message)))
}

// ForPerson is the notify field for's value on a dispatcher notice that only
// the person can act on: busmon marks it unread (busmon UX spec, item 8).
// Additive: a reader that does not know the field ignores it.
const ForPerson = "person"

// FencedNotifyForPerson is FencedNotify with for=person, as fenced.
func (b *Bus) FencedNotifyForPerson(ctx context.Context, token, from, message string) (string, error) {
	if err := ValidateText(message, CmdMaxRunes); err != nil {
		return "", err
	}
	return b.fencedAppend(ctx, token, appendNotify(broker.F("from", from), broker.F("message", message), broker.F("for", ForPerson)))
}

// FencedEnsureGroup is EnsureGroup written only while token holds the dispatch
// lease: making the reader would otherwise recreate the cmd stream of a
// project deleted under a running dispatcher. An existing group is untouched.
func (b *Bus) FencedEnsureGroup(ctx context.Context, token, agent string, horizon time.Duration) error {
	if token == "" {
		return ErrNotHolder
	}
	return b.ensureGroup(ctx, token, agent, horizon)
}
