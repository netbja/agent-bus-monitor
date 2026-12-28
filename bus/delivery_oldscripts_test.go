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

// Delivery, forgetting and draining as they were before the broker interface, their
// scripts and the Go around them, word for word but for their names, beside which
// delivery_broker_test.go runs the rules of today.

var oldRenewReceiver = redis.NewScript(`
if redis.call('GET', KEYS[1]) ~= ARGV[1] then return 0 end
return redis.call('PEXPIRE', KEYS[1], ARGV[2])`)
var oldReleaseReceiver = redis.NewScript(`
if redis.call('GET', KEYS[1]) == ARGV[1] then return redis.call('DEL', KEYS[1]) end
return 0`)

// Keep missing bodies in the PEL until the caller successfully writes the gap.
var oldClaimRetained = redis.NewScript(`
if redis.call('GET',KEYS[2])~=ARGV[4] then return redis.error_reply('subscriber lease lost') end
local body=redis.call('XRANGE',KEYS[1],ARGV[3],ARGV[3])
if #body==0 then return {} end
return redis.call('XCLAIM',KEYS[1],ARGV[1],ARGV[2],0,ARGV[3])`)

// Metadata and XACK are committed together, behind the same receiver fence.
// No request fields are created for ordinary commands or missing legacy bodies.
var oldDeliveryRecord = redis.NewScript(`
if redis.call('GET', KEYS[1]) ~= ARGV[1] then return redis.error_reply('subscriber lease lost') end
local task = ARGV[4]
local raw = nil
if task ~= '' and ARGV[5] ~= 'skip' then raw = redis.call('HGET', KEYS[3], task) end
if raw then
 local e = cjson.decode(raw)
 local r = e.request
 if r and r.id == ARGV[3] and r.target == ARGV[2] then
  local t = redis.call('TIME'); local now = t[1]*1000 + math.floor(t[2]/1000)
  if ARGV[5] == 'attempt' then
   r.attempts = (r.attempts or 0)+1
   if ARGV[7] == '1' then r.duplicate_possible = true end
   r.delivery = ARGV[6]
  elseif ARGV[5] == 'finish' then
   r.delivery = ARGV[6]
   if ARGV[6] == 'output_written' then r.output_written_at = now end
  end
  redis.call('HSET', KEYS[3], task, cjson.encode(e))
 end
end
if ARGV[5] ~= 'attempt' then return redis.call('XACK', KEYS[2], ARGV[2], ARGV[3]) end
return 1`)

func (b oldBus) deliverOne(ctx context.Context, agent, consumer, token, floor string, keepHuman bool, block time.Duration, deliver func(Event) error) (bool, error) {
	stream := StreamKey(b.project, "cmd")
	lease := ReceiverKey(b.project, agent)
	// XPENDING includes IDs whose bodies have been trimmed. XAUTOCLAIM would
	// silently remove those IDs on some Redis versions, losing the gap evidence.
	pending, err := b.r.XPendingExt(ctx, &redis.XPendingExtArgs{Stream: stream, Group: agent, Start: "-", End: "+", Count: 1}).Result()
	if err != nil {
		return false, transportErr{err}
	}
	var m redis.XMessage
	recovered := len(pending) > 0
	attempt := int64(1)
	if recovered {
		p := pending[0]
		attempt = p.RetryCount + 1
		// Inspect and claim atomically so Redis cannot auto-remove a tombstone
		// between checking its body and reclaiming it. A failed gap output stays pending.
		raw, err := oldClaimRetained.Run(ctx, b.r, []string{stream, lease}, agent, consumer, p.ID, token).Slice()
		if err != nil {
			return false, transportErr{err}
		}
		m.ID = p.ID
		if len(raw) > 0 {
			fields, ok := raw[0].([]interface{})
			if !ok || len(fields) != 2 {
				return false, fmt.Errorf("invalid claim response")
			}
			vals, ok := fields[1].([]interface{})
			if !ok {
				return false, fmt.Errorf("invalid claim fields")
			}
			m.Values = make(map[string]interface{}, len(vals)/2)
			for i := 0; i+1 < len(vals); i += 2 {
				m.Values[fmt.Sprint(vals[i])] = vals[i+1]
			}
		}
	} else {
		// go-redis omits BLOCK for a negative duration: a non-blocking read.
		res, err := b.r.XReadGroup(ctx, &redis.XReadGroupArgs{Group: agent, Consumer: consumer, Streams: []string{stream, ">"}, Count: 1, Block: block}).Result()
		if errors.Is(err, redis.Nil) {
			return false, nil
		}
		if err != nil {
			return false, transportErr{err}
		}
		if len(res) == 0 || len(res[0].Messages) == 0 {
			return false, nil
		}
		m = res[0].Messages[0]
	}
	e := ParseEntry(stream, m.ID, toStringMap(m.Values))
	e.Recovered = recovered
	e.Attempt = attempt
	e.Delivery = "uncertain"
	found := len(m.Values) > 0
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
		entries, err := b.r.HGetAll(ctx, BoardKey(b.project)).Result()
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
		now, err := b.r.Time(ctx).Result()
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

func (b oldBus) keptBelowFloor(ctx context.Context, e Event, agent, floor string) (bool, error) {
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
		open, err := b.r.HExists(ctx, GateKey(b.project, agent), e.Ref).Result()
		if err != nil {
			return false, transportErr{err}
		}
		return open, nil
	case e.Task != "":
		raw, err := b.r.HGet(ctx, BoardKey(b.project), e.Task).Result()
		if errors.Is(err, redis.Nil) {
			return false, nil
		}
		if err != nil {
			return false, transportErr{err}
		}
		var entry BoardEntry
		if json.Unmarshal([]byte(raw), &entry) != nil || entry.Request == nil {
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

func (b oldBus) recordAttempt(ctx context.Context, agent, token string, e Event) error {
	return b.deliveryUpdate(ctx, agent, token, e, "attempt", e.Delivery)
}

func (b oldBus) finishDelivery(ctx context.Context, agent, token string, e Event, output bool) error {
	mode, delivery := "skip", e.Delivery
	if output {
		mode = "finish"
		if delivery == "uncertain" {
			delivery = "output_written"
		}
	}
	return b.deliveryUpdate(ctx, agent, token, e, mode, delivery)
}

func (b oldBus) deliveryUpdate(ctx context.Context, agent, token string, e Event, mode, delivery string) error {
	recovered := "0"
	if e.Recovered {
		recovered = "1"
	}
	return oldDeliveryRecord.Run(ctx, b.r, []string{ReceiverKey(b.project, agent), StreamKey(b.project, "cmd"), BoardKey(b.project)}, token, agent, e.ID, e.Task, mode, delivery, recovered).Err()
}

// oldLuaOwnTies is the ties oldForgetIfClear and oldDrainGoneQueue share
// (stale-queue-drain §3.2, ties 2, 3 and 5 on the agent): an open ask, a
// board task the role owns that is not done, a gate on it. Each one found is
// appended to held. strict: a board record that does not decode is a tie (the
// drain); forget skips it, as it always has.
const oldLuaOwnTies = `
local function ownTies(held, asks, board, gate, role, strict)
  if redis.call('HEXISTS', asks, 'open:' .. role) == 1 then
    table.insert(held, 'an open ask')
  end
  local entries = redis.call('HGETALL', board)
  for i = 1, #entries, 2 do
    local okj, e = pcall(cjson.decode, entries[i + 1])
    if okj and type(e) == 'table' then
      if e['owner'] == role and e['state'] ~= 'done' then
        table.insert(held, 'board task ' .. entries[i] .. ' (' .. tostring(e['state']) .. ')')
      end
    elseif strict then
      table.insert(held, 'unreadable board record ' .. entries[i])
    end
  end
  if redis.call('HLEN', gate) > 0 then
    table.insert(held, 'a review gate holds it')
  end
end
`

// The drain's bounds (reviewers' nits on step 1): the entries it judges, the
// stream span it reads, the SCAN rounds. Reaching one is a tie.
const (
	oldDrainMaxEntries = 500
	oldDrainMaxRange   = 5000
	oldDrainScanCount  = 100
	oldDrainScanRounds = 1000
)

// oldDrainGoneQueue: KEYS = dispatch lease, cmd, asks, board, the agent's gate,
// its wake record, its swap intent, agents, quota; ARGV = token, agent,
// high id, pid, pid_start ('-' for case b), T in ms, the project (the SCAN
// globs; ValidName-checked by the caller), escalation target, the notice's
// gone word, stream maxlen, the bounds (entries, range, scan count, scan
// rounds).
//
// The script reads keys it does not declare (the SCANs): standalone Redis
// allows it, Redis Cluster does not; this bus runs a single broker. Its
// writes replicate as effects (the Redis 7 default), so TIME and SCAN in it
// are allowed. Every tie but the live terminal (the caller's) is read here,
// so none can appear between its reading and the write (§3.2a).
var oldDrainGoneQueue = redis.NewScript(oldLuaOwnTies + `
if redis.call('GET', KEYS[1]) ~= ARGV[1] then
  return {'\0not the dispatch lease holder'}
end
local role, high, tms, project = ARGV[2], ARGV[3], tonumber(ARGV[6]), ARGV[7]
local maxEntries, maxRange, scanCount, scanRounds = tonumber(ARGV[11]), tonumber(ARGV[12]), tonumber(ARGV[13]), tonumber(ARGV[14])
local scanned = 0
local function tie(why) return {'\0tie', why, tostring(scanned)} end
local function idparts(id)
  local ms, seq = string.match(id, '^(%d+)-(%d+)$')
  return tonumber(ms), tonumber(seq)
end
local function after(a, b) -- a strictly after b
  local am, as = idparts(a)
  local bm, bs = idparts(b)
  if am ~= bm then return am > bm end
  return as > bs
end
if not idparts(high) then return tie('an unreadable high id') end

-- the registration judged must still hold
local raw = redis.call('HGET', KEYS[8], role)
if ARGV[4] == '-' then
  if raw then return tie('registered since the pass') end
else
  if not raw then return tie('its registration is gone since the pass') end
  local okj, snap = pcall(cjson.decode, raw)
  if not okj or type(snap) ~= 'table' then return tie('an unreadable registration') end
  -- cjson decodes a number into a double and tostring prints 14 digits: a
  -- 16-digit macOS start would never match. %.0f is exact below 2^53 (park.go).
  local function whole(v) if type(v) == 'number' then return string.format('%.0f', v) end return nil end
  if whole(snap['pid']) ~= ARGV[4] or whole(snap['pid_start']) ~= ARGV[5] then
    return tie('another process is registered')
  end
end
-- tie 8: a pop, swap or retire in progress
if redis.call('EXISTS', KEYS[7]) == 1 then return tie('a swap or retire intent for the role') end
-- ties 2, 3, 5 (on it)
local held = {}
ownTies(held, KEYS[3], KEYS[4], KEYS[5], role, true)
if #held > 0 then return tie(held[1]) end

-- the group: its cursor and its pending list up to the high id
local okg, groups = pcall(redis.call, 'XINFO', 'GROUPS', KEYS[2])
if not okg then return tie('the command stream has no groups') end
local last = nil
for _, g in ipairs(groups) do
  local info = {}
  for i = 1, #g, 2 do info[g[i]] = g[i + 1] end
  if info['name'] == role then last = info['last-delivered-id'] end
end
if not last then return tie('no consumer group') end

local t = redis.call('TIME')
local now = tonumber(t[1]) * 1000 + math.floor(tonumber(t[2]) / 1000)
local judged, refs, acked, named = 0, {}, {}, {}
-- judge one entry addressed to the agent (ties 1 and 11); remember its id
-- and ref for tie 4
local function judge(id, f)
  judged = judged + 1
  if f['human'] == 'yes' then return 'an entry from the person (' .. id .. ')' end
  local ms = idparts(id)
  if f['wake'] ~= 'no' and now - ms < tms then return 'an entry younger than T (' .. id .. ')' end
  refs[id] = true
  if f['ref'] and f['ref'] ~= '' then refs[f['ref']] = true end
  return nil
end
local function fields(e)
  local f = {}
  for i = 1, #e[2], 2 do f[e[2][i]] = e[2][i + 1] end
  return f
end

local pend = redis.call('XPENDING', KEYS[2], role, '-', high, maxEntries + 1)
if #pend > maxEntries then return tie('more than ' .. maxEntries .. ' pending entries') end
for _, p in ipairs(pend) do
  local id = p[1]
  local e = redis.call('XRANGE', KEYS[2], id, id)
  if #e == 0 then return tie('a pending entry whose body is gone (' .. id .. ')') end -- tie 9
  local f = fields(e[1])
  if f['target'] == role then
    local why = judge(id, f)
    if why then return tie(why) end
  end
  table.insert(acked, id)
  named[id] = true
end
-- the unread ones after the cursor, up to the high id
if after(high, last) then
  local span = redis.call('XRANGE', KEYS[2], '(' .. last, high, 'COUNT', maxRange + 1)
  if #span > maxRange then return tie('more than ' .. maxRange .. ' unread entries to read') end
  for _, e in ipairs(span) do
    local f = fields(e)
    if f['target'] == role and not named[e[1]] then
      local why = judge(e[1], f)
      if why then return tie(why) end
      table.insert(acked, e[1])
      named[e[1]] = true
    end
  end
end
if judged > maxEntries then return tie('more than ' .. maxEntries .. ' entries to judge') end
if #acked == 0 then return tie('nothing to drain') end
-- tie 7: an entry for the agent above the high id
local above = redis.call('XRANGE', KEYS[2], '(' .. high, '+', 'COUNT', maxRange + 1)
if #above > maxRange then return tie('more than ' .. maxRange .. ' entries above the high id') end
for _, e in ipairs(above) do
  if fields(e)['target'] == role then return tie('an entry newer than the high id (' .. e[1] .. ')') end
end
-- tie 4: an open request of the agent, or about one of its entries
local board = redis.call('HGETALL', KEYS[4])
for i = 1, #board, 2 do
  local okj, e = pcall(cjson.decode, board[i + 1])
  if okj and type(e) == 'table' and type(e['request']) == 'table' and e['state'] ~= 'done' then
    local r = e['request']
    if r['target'] == role or r['from'] == role or refs[tostring(r['thread'])] or refs[tostring(r['id'])] then
      return tie('request ' .. board[i] .. ' (' .. tostring(e['state']) .. ')')
    end
  end
end
-- scan: every key of pattern, bounded; fn(key) returns a tie or nil
local function scan(pattern, fn)
  local cursor, rounds = '0', 0
  repeat
    rounds = rounds + 1
    if rounds > scanRounds then return 'the scan of ' .. pattern .. ' reached its bound' end
    local r = redis.call('SCAN', cursor, 'MATCH', pattern, 'COUNT', scanCount)
    cursor = r[1]
    for _, k in ipairs(r[2]) do
      scanned = scanned + 1
      local why = fn(k)
      if why then return why end
    end
  until cursor == '0'
  return nil
end
-- tie 5 (by it): a gate whose challenger is the agent
local why = scan(project .. ':gate:*', function(k)
  local ok, h = pcall(redis.call, 'HVALS', k)
  if not ok then return 'an unreadable gate ' .. k end
  for _, v in ipairs(h) do
    local challenger = string.match(v, '^([^|]*)|') or v
    if challenger == role then return 'a gate it opened (' .. k .. ')' end
  end
  return nil
end)
if why then return tie(why) end
-- tie 6: a mission that names it, as mission.HeldBy judges it
local live = {requested = true, accepted = true, delivered = true, checking = true}
why = scan(project .. ':missions:*', function(k)
  local ok, h = pcall(redis.call, 'HGETALL', k)
  if not ok then return 'an unreadable mission hash ' .. k end
  for i = 1, #h, 2 do
    local okj, m = pcall(cjson.decode, h[i + 1])
    if not okj or type(m) ~= 'table' then return 'an undecodable mission ' .. k .. ' ' .. h[i] end
    local cur = m['current']
    if live[tostring(m['state'])] and type(cur) == 'table' and cur['agent'] == role then
      return 'mission ' .. k .. ' ' .. h[i] .. ' (' .. tostring(m['state']) .. ')'
    end
  end
  return nil
end)
if why then return tie(why) end

-- untied: acknowledge, move the cursor forward only, clear the wake record
local ackable = {}
for _, p in ipairs(pend) do table.insert(ackable, p[1]) end
if #ackable > 0 then redis.call('XACK', KEYS[2], role, unpack(ackable)) end
local cursor = last
if after(high, last) then
  redis.call('XGROUP', 'SETID', KEYS[2], role, high)
  cursor = high
end
local esc = redis.call('HGET', KEYS[6], 'esc_id') or ''
if redis.call('EXISTS', KEYS[6]) == 1 then
  local left = redis.call('XPENDING', KEYS[2], role)
  redis.call('HSET', KEYS[6], 'state', 'clear', 'tries', '0', 'escalated', '', 'esc_cause', '', 'reason', '',
    'high_id', '', 'esc_id', '', 'last_delivered', cursor, 'pending_total', tostring(left[1]))
end
local resolved = '0'
if esc ~= '' and redis.call('HGET', KEYS[9], 'resolved:' .. role) ~= esc then
  redis.call('XADD', KEYS[2], 'MAXLEN', '~', ARGV[10], '*', 'from', 'dispatch', 'target', ARGV[8],
    'type', 'resolved', 'ref', esc, 'command', role .. ': escalation ' .. esc .. ' is over (its queue drained)',
    'text_complete', 'yes', 'agent', role, 'wake', 'no')
  redis.call('HSET', KEYS[9], 'resolved:' .. role, esc)
  resolved = '1'
end
redis.call('XADD', KEYS[2], 'MAXLEN', '~', ARGV[10], '*', 'from', 'dispatch', 'target', ARGV[8], 'type', 'directive',
  'command', 'drained ' .. #acked .. ' message(s) for ' .. role .. ', gone (' .. ARGV[9] .. '), nothing tied: ' .. table.concat(acked, ' '),
  'text_complete', 'yes', 'agent', role, 'wake', 'no')
local out = {'\0drained', esc, resolved, tostring(scanned)}
for _, id in ipairs(acked) do table.insert(out, id) end
return out`)

func (b oldBus) DrainGoneQueue(ctx context.Context, token string, q GoneQueue) (DrainResult, error) {
	if token == "" {
		return DrainResult{}, fmt.Errorf("drain: token required")
	}
	if !ValidName(b.project) || !ValidName(q.Agent) || !ValidName(q.EscalateTo) {
		return DrainResult{}, fmt.Errorf("drain: invalid project %q, agent %q or target %q", b.project, q.Agent, q.EscalateTo)
	}
	if q.HighID == "" || q.After <= 0 || q.Why == "" {
		return DrainResult{}, fmt.Errorf("drain %s: high id, T and why required", q.Agent)
	}
	pid, start := "-", "-"
	if q.Was != nil {
		pid, start = strconv.Itoa(q.Was.PID), strconv.FormatUint(q.Was.PIDStart, 10)
	}
	p := b.project
	keys := []string{DispatchKey(p), StreamKey(p, "cmd"), AsksKey(p), BoardKey(p), GateKey(p, q.Agent),
		WakeKey(p, q.Agent), SwapKey(p, q.Agent), AgentsKey(p), QuotaKey(p)}
	out, err := oldDrainGoneQueue.Run(ctx, b.r, keys, token, q.Agent, q.HighID, pid, start,
		strconv.FormatInt(q.After.Milliseconds(), 10), p, q.EscalateTo, q.Why, streamMaxLen,
		oldDrainMaxEntries, oldDrainMaxRange, oldDrainScanCount, oldDrainScanRounds).StringSlice()
	if err != nil {
		return DrainResult{}, err
	}
	switch {
	case len(out) == 1 && out[0] == "\x00not the dispatch lease holder":
		return DrainResult{}, ErrNotHolder
	case len(out) == 3 && out[0] == "\x00tie":
		n, _ := strconv.Atoi(out[2])
		return DrainResult{Tie: out[1], Scanned: n}, nil
	case len(out) >= 4 && out[0] == "\x00drained":
		n, _ := strconv.Atoi(out[3])
		return DrainResult{Drained: true, EscID: out[1], Resolved: out[2] == "1", Scanned: n, Acked: out[4:]}, nil
	}
	return DrainResult{}, fmt.Errorf("drain %s: unexpected script reply %q", q.Agent, out)
}

// oldForgetIfClear: KEYS = swap, cmd, asks, board, gate, agents, usage, wake,
// armed, receiver, dispatch lease, check-backs (master-idle §4), the
// code-intel relays' records (code-intel-4b); ARGV = own intent, role, pid, pid_start, episode. Changes
// nothing unless the stored intent is byte-equal to ARGV[1], the stored
// registration is still that process in that episode, and nothing waits for
// the role; then deletes its registration and keeps its consumer group, and
// returns the sentinel forgot, the deleted wake record's esc_id (empty for
// none) and whether it wrote that escalation's resolved cmd: only the fenced
// forget with a recipient (ARGV[7]) does, in the same script (KEYS[14], the
// quota marks; stale-queue-drain §2).
var oldForgetIfClear = redis.NewScript(oldLuaOwnTies + `
local held = {}
if ARGV[6] ~= '' and redis.call('GET', KEYS[11]) ~= ARGV[6] then
  return {'\0not the dispatch lease holder'}
end
if redis.call('GET', KEYS[1]) ~= ARGV[1] then
  return {'its retire intent no longer holds'}
end
local role = ARGV[2]
local raw = redis.call('HGET', KEYS[6], role)
if not raw then return {'no registration'} end
local okj, snap = pcall(cjson.decode, raw)
if not okj or type(snap) ~= 'table' then return {'an unreadable registration'} end
-- pid_start as its digits, never cjson's float: a macOS start (16 digits) prints as 1.7e+15
if tostring(snap['pid']) ~= ARGV[3] or string.match(raw, '"pid_start":(%d+)[,}]') ~= ARGV[4] then
  return {'another process is registered (a respawn): kept'}
end
if tostring(snap['ts']) ~= ARGV[5] then
  return {'another episode (declared again since): kept'}
end
local ok, groups = pcall(redis.call, 'XINFO', 'GROUPS', KEYS[2])
local last = nil
if ok then
  for _, g in ipairs(groups) do
    local info = {}
    for i = 1, #g, 2 do info[g[i]] = g[i + 1] end
    if info['name'] == role then
      last = info['last-delivered-id']
      if tonumber(info['pending']) > 0 then
        table.insert(held, info['pending'] .. ' pending (delivered, not acknowledged)')
      end
    end
  end
end
if not last then
  table.insert(held, 'no consumer group')
else
  local unread = {}
  for _, e in ipairs(redis.call('XRANGE', KEYS[2], '(' .. last, '+')) do
    local f = {}
    for i = 1, #e[2], 2 do f[e[2][i]] = e[2][i + 1] end
    if f['target'] == role and f['wake'] ~= 'no' then table.insert(unread, e[1]) end
  end
  if #unread > 0 then table.insert(held, 'unread ' .. table.concat(unread, ' ')) end
end
ownTies(held, KEYS[3], KEYS[4], KEYS[5], role, false) -- an unreadable board record is skipped here
if #held > 0 then return held end
local esc = redis.call('HGET', KEYS[8], 'esc_id') or ''
local resolved = '0'
if ARGV[6] ~= '' and ARGV[7] ~= '' and esc ~= '' then
  -- the dispatcher's forget ends the escalation in the same script
  -- (stale-queue-drain §2): once, as FencedResolvedOnce marks it
  if redis.call('HGET', KEYS[14], 'resolved:' .. role) ~= esc then
    redis.call('XADD', KEYS[2], 'MAXLEN', '~', ARGV[8], '*', 'from', 'dispatch', 'target', ARGV[7],
      'type', 'resolved', 'ref', esc, 'command', role .. ': escalation ' .. esc .. ' is over (forgotten: its pop ended)',
      'text_complete', 'yes', 'agent', role, 'wake', 'no')
    redis.call('HSET', KEYS[14], 'resolved:' .. role, esc)
    resolved = '1'
  end
end
redis.call('HDEL', KEYS[6], role)
redis.call('HDEL', KEYS[7], role)
redis.call('HDEL', KEYS[12], role)
redis.call('HDEL', KEYS[13], role)
redis.call('DEL', KEYS[8], KEYS[9], KEYS[10])
return {'\0forgot', esc, resolved}`)

func (b oldBus) forgetIfClear(ctx context.Context, token, role, own string, was RetiredAs, resolveTo string) (ForgetResult, error) {
	if !ValidName(role) {
		return ForgetResult{}, fmt.Errorf("invalid agent %q", role)
	}
	p := b.project
	// The lease is declared only when a token checks it (the dispatcher's
	// fenced forget): master's unfenced retire never reads it, and must not
	// need the right to it (ACL answer c). A key that never exists stands in.
	// The quota marks likewise: only the fenced forget writes a resolved.
	lease, quota := p+":swap:", p+":swap:"
	if token != "" {
		lease, quota = DispatchKey(p), QuotaKey(p)
	}
	keys := []string{SwapKey(p, role), StreamKey(p, "cmd"), AsksKey(p), BoardKey(p), GateKey(p, role),
		AgentsKey(p), UsageKey(p), WakeKey(p, role), ArmedKey(p, role), ReceiverKey(p, role), lease, CheckbackKey(p), HelpersKey(p), quota}
	held, err := oldForgetIfClear.Run(ctx, b.r, keys, own, role,
		strconv.Itoa(was.PID), strconv.FormatUint(was.PIDStart, 10), strconv.FormatInt(was.Episode, 10), token, resolveTo, streamMaxLen).StringSlice()
	if err != nil {
		return ForgetResult{}, err
	}
	if len(held) == 1 && held[0] == "\x00not the dispatch lease holder" {
		return ForgetResult{}, ErrNotHolder
	}
	if len(held) == 3 && held[0] == "\x00forgot" {
		return ForgetResult{Forgot: true, EscID: held[1], Resolved: held[2] == "1"}, nil
	}
	if len(held) == 0 { // never written now; an empty held list is never a forget
		return ForgetResult{}, fmt.Errorf("forget %s: the script returned nothing", role)
	}
	return ForgetResult{Held: held}, nil
}

func (b oldBus) ForgetAgent(ctx context.Context, agent string) (bool, error) {
	if !ValidName(agent) {
		return false, fmt.Errorf("invalid agent %q", agent)
	}
	p := b.project
	pipe := b.r.TxPipeline()
	agents := pipe.HDel(ctx, AgentsKey(p), agent)
	usage := pipe.HDel(ctx, UsageKey(p), agent)
	resume := pipe.HDel(ctx, ResumeKey(p), agent)               // only forget clears it (spec 4.7)
	checkback := pipe.HDel(ctx, CheckbackKey(p), agent)         // master-idle §4
	held := pipe.HDel(ctx, HeldKey(p), agent)                   // what it had when held (run-budget §4)
	login := pipe.HDel(ctx, QuotaKey(p), LoginHoldField(agent)) // its login hold (login-updates r9 §3.6)
	helper := pipe.HDel(ctx, HelpersKey(p), agent)              // its code-intel relay's record (code-intel-4b)
	keys := pipe.Del(ctx, WakeKey(p, agent), ArmedKey(p, agent), GateKey(p, agent), ReceiverKey(p, agent))
	if _, err := pipe.Exec(ctx); err != nil {
		return false, err
	}
	found := agents.Val()+usage.Val()+resume.Val()+checkback.Val()+held.Val()+login.Val()+helper.Val()+keys.Val() > 0
	n, err := b.r.XGroupDestroy(ctx, StreamKey(p, "cmd"), agent).Result()
	if err != nil && !strings.Contains(err.Error(), "no such key") && !strings.Contains(err.Error(), "NOGROUP") {
		return found, err
	}
	return found || n > 0, nil
}

func (b oldBus) EnsureGroup(ctx context.Context, agent string, horizon time.Duration) error {
	if !ValidName(agent) {
		return fmt.Errorf("invalid agent %q", agent)
	}
	now, err := b.ServerTime(ctx)
	if err != nil {
		return err
	}
	floorMs := now.UnixMilli() - horizon.Milliseconds()
	if floorMs < 0 {
		floorMs = 0
	}
	err = b.r.XGroupCreateMkStream(ctx, StreamKey(b.project, "cmd"), agent, strconv.FormatInt(floorMs, 10)+"-0").Err()
	if err != nil && !strings.Contains(err.Error(), "BUSYGROUP") {
		return err
	}
	return nil
}

// oldFencedGroup: -1 not holder; 0 group already there; 1 created at the floor
// (server TIME minus ARGV[3] ms, never below 0), MKSTREAM.
var oldFencedGroup = redis.NewScript(`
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

func (b oldBus) FencedEnsureGroup(ctx context.Context, token, agent string, horizon time.Duration) error {
	if !ValidName(agent) {
		return fmt.Errorf("invalid agent %q", agent)
	}
	n, err := oldFencedGroup.Run(ctx, b.r, []string{DispatchKey(b.project), StreamKey(b.project, "cmd")},
		token, agent, horizon.Milliseconds()).Int()
	if err != nil {
		return err
	}
	if n < 0 {
		return ErrNotHolder
	}
	return nil
}

func (b oldBus) ReadMissionOps(ctx context.Context, group, consumer string, block time.Duration) ([]MissionOp, error) {
	key := MissionOpsKey(b.project)
	if err := b.r.XGroupCreateMkStream(ctx, key, group, "0").Err(); err != nil && !strings.Contains(err.Error(), "BUSYGROUP") {
		return nil, err
	}
	// Ops a crashed reader took but never acknowledged come first: only one
	// conductor runs per project, so whatever is pending is ours to redo.
	if msgs, _, err := b.r.XAutoClaim(ctx, &redis.XAutoClaimArgs{Stream: key, Group: group, Consumer: consumer, MinIdle: 0, Start: "0-0", Count: 32}).Result(); err != nil {
		return nil, err
	} else if len(msgs) > 0 {
		return missionOps(msgs), nil
	}
	if block <= 0 {
		block = -1 // go-redis omits BLOCK for a negative duration
	}
	res, err := b.r.XReadGroup(ctx, &redis.XReadGroupArgs{Group: group, Consumer: consumer, Streams: []string{key, ">"}, Count: 32, Block: block}).Result()
	if err == redis.Nil {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var out []MissionOp
	for _, s := range res {
		out = append(out, missionOps(s.Messages)...)
	}
	return out, nil
}
func missionOps(msgs []redis.XMessage) []MissionOp {
	out := make([]MissionOp, 0, len(msgs))
	for _, m := range msgs {
		op := MissionOp{ID: m.ID, From: fmt.Sprint(m.Values["from"]), Op: fmt.Sprint(m.Values["op"])}
		_ = json.Unmarshal([]byte(fmt.Sprint(m.Values["args"])), &op.Args)
		out = append(out, op)
	}
	return out
}
