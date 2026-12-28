package bus

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/redis/go-redis/v9"
)

// The dispatch lease, the wakes and the merge queue as they were before the broker
// interface, their scripts and the Go around them, word for word but for their names,
// beside which dispatch_broker_test.go runs the rules of today.

const fenceCheck = `if redis.call('GET', KEYS[1]) ~= ARGV[1] then return redis.error_reply('NOTHOLDER') end
`

func notHolder(err error) error {
	if err != nil && strings.Contains(err.Error(), "NOTHOLDER") {
		return ErrNotHolder
	}
	return err
}

// oldFields flattens the record into hash field/value pairs. withAt is false for
// ReserveWake, whose script stamps "at" from the server clock.
func (w WakeRecord) oldFields(withAt bool) []interface{} {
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

func (b oldBus) AcquireDispatch(ctx context.Context, token string, ttl time.Duration) (bool, error) {
	if token == "" {
		return false, fmt.Errorf("empty dispatch token")
	}
	return b.r.SetNX(ctx, DispatchKey(b.project), token, ttl).Result()
}

func (b oldBus) RenewDispatch(ctx context.Context, token string, ttl time.Duration) (bool, error) {
	n, err := renewDispatch.Run(ctx, b.r, []string{DispatchKey(b.project)}, token, ttl.Milliseconds()).Int()
	return n == 1, err
}

func (b oldBus) ReleaseDispatch(ctx context.Context, token string) error {
	return releaseDispatch.Run(ctx, b.r, []string{DispatchKey(b.project)}, token).Err()
}

func (b oldBus) DispatchAlive(ctx context.Context) (bool, error) {
	n, err := b.r.Exists(ctx, DispatchKey(b.project)).Result()
	return n > 0, err
}

func (b oldBus) HoldsDispatch(ctx context.Context, token string) (bool, error) {
	v, err := b.r.Get(ctx, DispatchKey(b.project)).Result()
	if err == redis.Nil {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return v == token, nil
}

func (b oldBus) Wake(ctx context.Context, agent string) (WakeRecord, bool, error) {
	if !ValidName(agent) {
		return WakeRecord{}, false, fmt.Errorf("invalid agent %q", agent)
	}
	h, err := b.r.HGetAll(ctx, WakeKey(b.project, agent)).Result()
	if err != nil || len(h) == 0 {
		return WakeRecord{}, false, err
	}
	return wakeFromHash(h), true, nil
}

func (b oldBus) ReserveWake(ctx context.Context, agent, token string, next WakeRecord, retry, minPTTL time.Duration) (WakeRecord, bool, error) {
	if !ValidName(agent) {
		return WakeRecord{}, false, fmt.Errorf("invalid agent %q", agent)
	}
	args := append([]interface{}{token, minPTTL.Milliseconds(), retry.Milliseconds()}, next.oldFields(false)...)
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

func (b oldBus) PutWake(ctx context.Context, agent, token string, rec WakeRecord) error {
	if !ValidName(agent) {
		return fmt.Errorf("invalid agent %q", agent)
	}
	args := append([]interface{}{token}, rec.oldFields(true)...)
	n, err := putWake.Run(ctx, b.r, []string{DispatchKey(b.project), WakeKey(b.project, agent)}, args...).Int()
	if err != nil {
		return err
	}
	if n != 1 {
		return ErrNotHolder
	}
	return nil
}

func (b oldBus) DeleteWake(ctx context.Context, agent, token string) error {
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

func (b oldBus) fencedAdd(ctx context.Context, token, kind string, fields ...interface{}) (string, error) {
	args := append([]interface{}{token, streamMaxLen}, fields...)
	v, err := fencedAdd.Run(ctx, b.r, []string{DispatchKey(b.project), StreamKey(b.project, kind)}, args...).Result()
	if err != nil {
		return "", err
	}
	id, ok := v.(string)
	if !ok {
		return "", ErrNotHolder
	}
	return id, nil
}

func (b oldBus) FencedCmd(ctx context.Context, token, from, target, typ, command string) (string, error) {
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

func (b oldBus) FencedEscalation(ctx context.Context, token, from, target, agent, command string) (string, error) {
	if err := ValidateText(command, CmdMaxRunes); err != nil {
		return "", err
	}
	if !ValidName(target) || !ValidName(agent) {
		return "", fmt.Errorf("invalid target %q or agent %q", target, agent)
	}
	return b.fencedAdd(ctx, token, "cmd",
		"from", from, "target", target, "type", CmdEscalation, "ref", "", "command", command, "text_complete", "yes", "agent", agent)
}

func (b oldBus) FencedNotify(ctx context.Context, token, from, message string) (string, error) {
	if err := ValidateText(message, CmdMaxRunes); err != nil {
		return "", err
	}
	return b.fencedAdd(ctx, token, "notify", "from", from, "message", message)
}

func (b oldBus) FencedNotifyForPerson(ctx context.Context, token, from, message string) (string, error) {
	if err := ValidateText(message, CmdMaxRunes); err != nil {
		return "", err
	}
	return b.fencedAdd(ctx, token, "notify", "from", from, "message", message, "for", ForPerson)
}

func (b oldBus) AcquireConductor(ctx context.Context, token string, ttl time.Duration) (bool, error) {
	if token == "" {
		return false, fmt.Errorf("empty conductor token")
	}
	return b.r.SetNX(ctx, ConductorKey(b.project), token, ttl).Result()
}

func (b oldBus) RenewConductor(ctx context.Context, token string, ttl time.Duration) (bool, error) {
	n, err := renewDispatch.Run(ctx, b.r, []string{ConductorKey(b.project)}, token, ttl.Milliseconds()).Int()
	return n == 1, err
}

func (b oldBus) ReleaseConductor(ctx context.Context, token string) error {
	return releaseDispatch.Run(ctx, b.r, []string{ConductorKey(b.project)}, token).Err()
}

func (b oldBus) ConductorAlive(ctx context.Context) (bool, error) {
	n, err := b.r.Exists(ctx, ConductorKey(b.project)).Result()
	return n > 0, err
}

func (b oldBus) AppendEvent(ctx context.Context, e TermEvent) (string, error) {
	if err := e.check(); err != nil {
		return "", err
	}
	return b.r.XAdd(ctx, &redis.XAddArgs{Stream: EventsKey(b.project), MaxLen: eventsMaxLen, Approx: true,
		Values: map[string]any{"kind": e.Kind, "agent": e.Agent, "term": e.Term, "by": e.By, "detail": eventDetail(e.Detail)}}).Result()
}

func (b oldBus) FencedAppendEvent(ctx context.Context, token string, e TermEvent) (string, error) {
	if err := e.check(); err != nil {
		return "", err
	}
	v, err := fencedAdd.Run(ctx, b.r, []string{DispatchKey(b.project), EventsKey(b.project)}, token, eventsMaxLen,
		"kind", e.Kind, "agent", e.Agent, "term", e.Term, "by", e.By, "detail", eventDetail(e.Detail)).Result()
	if err != nil {
		return "", err
	}
	id, ok := v.(string)
	if !ok {
		return "", ErrNotHolder
	}
	return id, nil
}

func (b oldBus) MarkMergeQueueDue(ctx context.Context) error {
	now, err := b.r.Time(ctx).Result()
	if err != nil {
		return err
	}
	return b.r.Set(ctx, MergeQueueDueKey(b.project), now.UnixMilli(), mergeQueueDueTTL).Err()
}

func (b oldBus) MergeQueueDue(ctx context.Context) (int64, error) {
	v, err := b.r.Get(ctx, MergeQueueDueKey(b.project)).Int64()
	if errors.Is(err, redis.Nil) {
		return 0, nil
	}
	return v, err
}

// mergeQueuePut: KEYS[1] the dispatch lease, KEYS[2] the cache; ARGV[1]
// token, ARGV[2] "1" a success, ARGV[3] source, ARGV[4] reason, ARGV[5] items
// (JSON, kept opaque), ARGV[6] unapproved, ARGV[7] ttl ms, ARGV[8] forge,
// ARGV[9] base, ARGV[10] conflicting (JSON), ARGV[11] undelivered (JSON),
// ARGV[13] the CI loop's failure, ARGV[14] the conflict check's, ARGV[15]
// the blocked rows (JSON, merge-ready §4), ARGV[16] the PRs counted by base
// (JSON, delivery-base-ui §4), stamped pr_bases_at with items_at, ARGV[17]
// the base tip judged against (claude-bp §1.1).
// A failure writes the attempt, the source and the reason only. Either way
// KEYS[3], the dropped heads, loses each drop older than ARGV[12] ms (a
// corrupt one too).
var mergeQueuePut = redis.NewScript(fenceCheck + `
local t = redis.call('TIME')
local now = tostring(tonumber(t[1]) * 1000 + math.floor(tonumber(t[2]) / 1000))
redis.call('HSET', KEYS[2], 'attempted_at', now, 'source', ARGV[3], 'reason', ARGV[4], 'forge', ARGV[8], 'base', ARGV[9], 'ci', ARGV[13], 'conflict_check', ARGV[14])
if ARGV[2] == '1' then
  redis.call('HSET', KEYS[2], 'items_at', now, 'items', ARGV[5], 'unapproved', ARGV[6], 'conflicting', ARGV[10], 'undelivered', ARGV[11], 'blocked', ARGV[15], 'pr_bases', ARGV[16], 'pr_bases_at', now, 'base_tip', ARGV[17])
end
redis.call('PEXPIRE', KEYS[2], ARGV[7])
local drops = redis.call('HGETALL', KEYS[3])
for i = 1, #drops, 2 do
  local ok, d = pcall(cjson.decode, drops[i + 1])
  if not ok or type(d) ~= 'table' or type(d.at) ~= 'number' or d.at < tonumber(now) - tonumber(ARGV[12]) then
    redis.call('HDEL', KEYS[3], drops[i])
  end
end
return 1`)

func (b oldBus) FencedPutMergeQueue(ctx context.Context, token string, rec MergeQueueRecord) error {
	items := rec.Items
	if items == nil {
		items = []MergeItem{}
	}
	js, err := json.Marshal(items)
	if err != nil {
		return err
	}
	conflicting := rec.Conflicting
	if conflicting == nil {
		conflicting = []MergeConflict{}
	}
	cjs, err := json.Marshal(conflicting)
	if err != nil {
		return err
	}
	undelivered := rec.Undelivered
	if undelivered == nil {
		undelivered = []MergeUndelivered{}
	}
	ujs, err := json.Marshal(undelivered)
	if err != nil {
		return err
	}
	blocked := rec.Blocked
	if blocked == nil {
		blocked = []MergeItem{}
	}
	bjs, err := json.Marshal(blocked)
	if err != nil {
		return err
	}
	prBases := rec.PRBases
	if prBases == nil {
		prBases = map[string]int{}
	}
	pjs, err := json.Marshal(prBases)
	if err != nil {
		return err
	}
	ok := "0"
	if rec.Reason == "" {
		ok = "1"
	}
	return notHolder(mergeQueuePut.Run(ctx, b.r, []string{DispatchKey(b.project), MergeQueueKey(b.project), MergeQueueDroppedKey(b.project)},
		token, ok, rec.Source, rec.Reason, string(js), rec.Unapproved, MergeQueueTTL.Milliseconds(), rec.Forge, rec.Base, string(cjs), string(ujs), MergeDropKeep.Milliseconds(), rec.CI, rec.ConflictCheck, string(bjs), string(pjs), rec.BaseTip).Err())
}
