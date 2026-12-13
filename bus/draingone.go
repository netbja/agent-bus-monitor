package bus

import (
	"context"
	"fmt"
	"strconv"
	"time"

	"github.com/redis/go-redis/v9"
)

// luaOwnTies is the ties forgetIfClear and drainGoneQueue share
// (stale-queue-drain §3.2, ties 2, 3 and 5 on the agent): an open ask, a
// board task the role owns that is not done, a gate on it. Each one found is
// appended to held. strict: a board record that does not decode is a tie (the
// drain); forget skips it, as it always has.
const luaOwnTies = `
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
	drainMaxEntries = 500
	drainMaxRange   = 5000
	drainScanCount  = 100
	drainScanRounds = 1000
)

// GoneQueue is one drain's judgement, as the pass made it (§3.1).
type GoneQueue struct {
	Agent  string
	HighID string // the newest entry the pass judged: nothing above it is acked
	// Was is the registration judged gone (case a: pane gone, process
	// ended); nil for case b (not registered, not retired).
	Was        *RetiredAs
	Why        string // "pane gone" | "not registered": the notice's word
	EscalateTo string // the notice's and the resolved's recipient
	After      time.Duration
}

// DrainResult is what DrainGoneQueue did: Drained, with every id it
// acknowledged or moved past, or the first Tie it found (nothing written).
// Scanned: the gate and mission keys its SCANs read (logged).
type DrainResult struct {
	Drained  bool
	Tie      string
	Acked    []string
	EscID    string
	Resolved bool
	Scanned  int
}

// drainGoneQueue: KEYS = dispatch lease, cmd, asks, board, the agent's gate,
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
var drainGoneQueue = redis.NewScript(luaOwnTies + `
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

// DrainGoneQueue acknowledges a gone agent's queue in one fenced script
// (stale-queue-drain §3.3) when nothing ties it: every entry of its group's
// pending list up to q.HighID (whatever its target), its cursor moved forward
// to q.HighID, its wake record cleared; no entry deleted. It also writes, in
// the same script, the escalation's resolved (once, as FencedResolvedOnce
// marks it) and the notice naming every id, so nothing is left for a later
// pass. A tie writes nothing and is returned; a lost lease is ErrNotHolder.
// The live terminal (tie 10) is the caller's to read before.
func (b *Bus) DrainGoneQueue(ctx context.Context, token string, q GoneQueue) (DrainResult, error) {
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
	out, err := drainGoneQueue.Run(ctx, b.r, keys, token, q.Agent, q.HighID, pid, start,
		strconv.FormatInt(q.After.Milliseconds(), 10), p, q.EscalateTo, q.Why, streamMaxLen,
		drainMaxEntries, drainMaxRange, drainScanCount, drainScanRounds).StringSlice()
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
