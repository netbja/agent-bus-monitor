package bus

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"time"

	"github.com/netbja/agent-bus-monitor/broker"
	"github.com/redis/go-redis/v9"
)

// The dispatcher lease ({p}:dispatch) and its per-agent wake records
// ({p}:wake:{agent}). Every dispatcher write goes through a Lua script that
// first checks GET {p}:dispatch == token, so a dispatcher that lost its lease —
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

// fields flattens the record into hash field/value pairs. withAt is false for
// ReserveWake, whose script stamps "at" from the server clock.
func (w WakeRecord) fields(withAt bool) []interface{} {
	out := []interface{}{
		"state", w.State,
		"tries", strconv.Itoa(w.Tries),
		"high_id", w.HighID,
		"pid", strconv.Itoa(w.PID),
		"pid_start", strconv.FormatUint(w.PIDStart, 10),
		"escalated", w.Escalated,
		"esc_cause", w.EscCause,
		"esc_id", w.EscID,
		"last_delivered", w.LastDelivered,
		"pending_total", strconv.FormatInt(w.PendingTotal, 10),
		"drained", strconv.FormatBool(w.Drained),
		"gap_notified", strconv.FormatBool(w.GapNotified),
		"reason", w.Reason,
	}
	if withAt {
		out = append(out, "at", strconv.FormatInt(w.At, 10))
	}
	return out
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

// flatHash converts a Lua HGETALL reply (flat field/value array) to a map.
func flatHash(v interface{}) map[string]string {
	arr, _ := v.([]interface{})
	h := make(map[string]string, len(arr)/2)
	for i := 0; i+1 < len(arr); i += 2 {
		k, _ := arr[i].(string)
		val, _ := arr[i+1].(string)
		h[k] = val
	}
	return h
}

var renewDispatch = redis.NewScript(`
if redis.call('GET', KEYS[1]) ~= ARGV[1] then return 0 end
return redis.call('PEXPIRE', KEYS[1], ARGV[2])`)

var releaseDispatch = redis.NewScript(`
if redis.call('GET', KEYS[1]) == ARGV[1] then return redis.call('DEL', KEYS[1]) end
return 0`)

// reserveWake: {-1} not holder; {0, hash} not reserved (low PTTL or inside the
// retry window); {1, hash} reserved. "at" is stamped from TIME.
var reserveWake = redis.NewScript(`
if redis.call('GET', KEYS[1]) ~= ARGV[1] then return {-1} end
if redis.call('EXISTS', KEYS[3]) == 1 then return {2} end
if redis.call('PTTL', KEYS[1]) < tonumber(ARGV[2]) then return {0, redis.call('HGETALL', KEYS[2])} end
local t = redis.call('TIME')
local now = tonumber(t[1]) * 1000 + math.floor(tonumber(t[2]) / 1000)
local at = tonumber(redis.call('HGET', KEYS[2], 'at') or '0') or 0
if at ~= 0 and now - at < tonumber(ARGV[3]) then return {0, redis.call('HGETALL', KEYS[2])} end
redis.call('DEL', KEYS[2])
redis.call('HSET', KEYS[2], 'at', tostring(now), unpack(ARGV, 4))
return {1, redis.call('HGETALL', KEYS[2])}`)

var putWake = redis.NewScript(`
if redis.call('GET', KEYS[1]) ~= ARGV[1] then return 0 end
redis.call('DEL', KEYS[2])
redis.call('HSET', KEYS[2], unpack(ARGV, 2))
return 1`)

var deleteWake = redis.NewScript(`
if redis.call('GET', KEYS[1]) ~= ARGV[1] then return 0 end
redis.call('DEL', KEYS[2])
return 1`)

// fencedAdd: 0 when not holder, else the new entry id. ARGV[2] is the MAXLEN.
var fencedAdd = redis.NewScript(`
if redis.call('GET', KEYS[1]) ~= ARGV[1] then return 0 end
return redis.call('XADD', KEYS[2], 'MAXLEN', '~', ARGV[2], '*', unpack(ARGV, 3))`)

// AcquireDispatch takes the project's dispatch lease (SET NX PX). false means
// another dispatcher holds it.
func (b *Bus) AcquireDispatch(ctx context.Context, token string, ttl time.Duration) (bool, error) {
	if token == "" {
		return false, fmt.Errorf("empty dispatch token")
	}
	return b.r.SetNX(ctx, DispatchKey(b.project), token, ttl).Result()
}

// RenewDispatch extends the lease only if token still holds it; false = lost.
func (b *Bus) RenewDispatch(ctx context.Context, token string, ttl time.Duration) (bool, error) {
	n, err := renewDispatch.Run(ctx, b.r, []string{DispatchKey(b.project)}, token, ttl.Milliseconds()).Int()
	return n == 1, err
}

// ReleaseDispatch deletes the lease only if token holds it; otherwise a no-op.
func (b *Bus) ReleaseDispatch(ctx context.Context, token string) error {
	return releaseDispatch.Run(ctx, b.r, []string{DispatchKey(b.project)}, token).Err()
}

// DispatchAlive reports whether any dispatcher holds the project's lease.
func (b *Bus) DispatchAlive(ctx context.Context) (bool, error) {
	n, err := b.r.Exists(ctx, DispatchKey(b.project)).Result()
	return n > 0, err
}

// HoldsDispatch is a plain read: does token currently hold the lease?
func (b *Bus) HoldsDispatch(ctx context.Context, token string) (bool, error) {
	v, err := b.r.Get(ctx, DispatchKey(b.project)).Result()
	if err == redis.Nil {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return v == token, nil
}

// Wake reads an agent's wake record; exists is false when there is none.
func (b *Bus) Wake(ctx context.Context, agent string) (WakeRecord, bool, error) {
	if !ValidName(agent) {
		return WakeRecord{}, false, fmt.Errorf("invalid agent %q", agent)
	}
	h, err := b.r.HGetAll(ctx, WakeKey(b.project, agent)).Result()
	if err != nil || len(h) == 0 {
		return WakeRecord{}, false, err
	}
	return wakeFromHash(h), true, nil
}

// ReserveWake is the fenced reservation of spec §3.3 step 1. It writes next
// (with At stamped from the server's TIME; next.At is ignored) only when token
// holds the lease with at least minPTTL left and the stored record is outside
// the retry window (At == 0 or now-At >= retry). It returns the stored record
// and whether it reserved. Not holding the lease is ErrNotHolder; a project
// paused (any pause, a suspend included) is ErrPaused, checked in the same
// script, so a pass that read the project before the pause was written reserves
// nothing after it; a low PTTL or a closed window is (current record, false, nil).
func (b *Bus) ReserveWake(ctx context.Context, agent, token string, next WakeRecord, retry, minPTTL time.Duration) (WakeRecord, bool, error) {
	if !ValidName(agent) {
		return WakeRecord{}, false, fmt.Errorf("invalid agent %q", agent)
	}
	args := append([]interface{}{token, minPTTL.Milliseconds(), retry.Milliseconds()}, next.fields(false)...)
	res, err := reserveWake.Run(ctx, b.r, []string{DispatchKey(b.project), WakeKey(b.project, agent), PauseKey(b.project)}, args...).Slice()
	if err != nil {
		return WakeRecord{}, false, err
	}
	code, _ := res[0].(int64)
	if code < 0 {
		return WakeRecord{}, false, ErrNotHolder
	}
	if code == 2 {
		return WakeRecord{}, false, ErrPaused
	}
	var rec WakeRecord
	if len(res) > 1 {
		rec = wakeFromHash(flatHash(res[1]))
	}
	return rec, code == 1, nil
}

// PutWake replaces an agent's wake record, fenced by the lease.
func (b *Bus) PutWake(ctx context.Context, agent, token string, rec WakeRecord) error {
	if !ValidName(agent) {
		return fmt.Errorf("invalid agent %q", agent)
	}
	args := append([]interface{}{token}, rec.fields(true)...)
	n, err := putWake.Run(ctx, b.r, []string{DispatchKey(b.project), WakeKey(b.project, agent)}, args...).Int()
	if err != nil {
		return err
	}
	if n != 1 {
		return ErrNotHolder
	}
	return nil
}

// DeleteWake removes an agent's wake record, fenced by the lease.
func (b *Bus) DeleteWake(ctx context.Context, agent, token string) error {
	if !ValidName(agent) {
		return fmt.Errorf("invalid agent %q", agent)
	}
	n, err := deleteWake.Run(ctx, b.r, []string{DispatchKey(b.project), WakeKey(b.project, agent)}, token).Int()
	if err != nil {
		return err
	}
	if n != 1 {
		return ErrNotHolder
	}
	return nil
}

func (b *Bus) fencedAdd(ctx context.Context, token, kind string, fields ...interface{}) (string, error) {
	return b.fencedAddKey(ctx, DispatchKey(b.project), StreamKey(b.project, kind), token, fields...)
}

// fencedAddKey XADDs fields to stream only while token holds leaseKey.
func (b *Bus) fencedAddKey(ctx context.Context, leaseKey, stream, token string, fields ...interface{}) (string, error) {
	args := append([]interface{}{token, streamMaxLen}, fields...)
	v, err := fencedAdd.Run(ctx, b.r, []string{leaseKey, stream}, args...).Result()
	if err != nil {
		return "", err
	}
	id, ok := v.(string)
	if !ok {
		return "", ErrNotHolder
	}
	return id, nil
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
	return b.fencedAdd(ctx, token, "cmd",
		"from", from, "target", target, "type", typ, "ref", "", "command", command, "text_complete", "yes")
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
	return b.fencedAdd(ctx, token, "cmd",
		"from", from, "target", target, "type", CmdEscalation, "ref", "", "command", command, "text_complete", "yes", "agent", agent)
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
// Unlike Bus.Notify it bounds the message (UTF-8, CmdMaxRunes) before the script.
func (b *Bus) FencedNotify(ctx context.Context, token, from, message string) (string, error) {
	if err := ValidateText(message, CmdMaxRunes); err != nil {
		return "", err
	}
	return b.fencedAdd(ctx, token, "notify", "from", from, "message", message)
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
	return b.fencedAdd(ctx, token, "notify", "from", from, "message", message, "for", ForPerson)
}

// fencedGroup: -1 not holder; 0 group already there; 1 created at the floor
// (server TIME minus ARGV[3] ms, never below 0), MKSTREAM.
var fencedGroup = redis.NewScript(`
if redis.call('GET', KEYS[1]) ~= ARGV[1] then return -1 end
local t = redis.call('TIME')
local floor = tonumber(t[1]) * 1000 + math.floor(tonumber(t[2]) / 1000) - tonumber(ARGV[3])
if floor < 0 then floor = 0 end
local r = redis.pcall('XGROUP', 'CREATE', KEYS[2], ARGV[2], string.format('%d', floor) .. '-0', 'MKSTREAM')
if type(r) == 'table' and r.err then
  if string.find(r.err, 'BUSYGROUP') then return 0 end
  return redis.error_reply(r.err)
end
return 1`)

// FencedEnsureGroup is EnsureGroup written only while token holds the dispatch
// lease: XGROUP CREATE … MKSTREAM would otherwise recreate the cmd stream of a
// project deleted under a running dispatcher. An existing group is untouched.
func (b *Bus) FencedEnsureGroup(ctx context.Context, token, agent string, horizon time.Duration) error {
	if !ValidName(agent) {
		return fmt.Errorf("invalid agent %q", agent)
	}
	n, err := fencedGroup.Run(ctx, b.r, []string{DispatchKey(b.project), StreamKey(b.project, "cmd")},
		token, agent, horizon.Milliseconds()).Int()
	if err != nil {
		return err
	}
	if n < 0 {
		return ErrNotHolder
	}
	return nil
}
