package bus

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/redis/go-redis/v9"
)

// The scripts and the functions that ran them before the agents' rules were Go
// (spec §9, family 10), word for word: what an older build does beside this one,
// and what each rule is compared with.

// oldBus is a Bus as an older build has it, for the agents' rules.
type oldBus struct{ *Bus }

// oldFields are e's fields as XADD takes them.
func oldFields(e SwapEvent) (out []interface{}) {
	for _, p := range e.fields() {
		out = append(out, p.Name, p.Value[0].Text)
	}
	return out
}

// handoffDeclare: 'report' or 'ident' on a refusal, else the record written.
// The declaration is the agent's idle (chain-reliability): its idle status
// entry is added in the same script, and the record's time is that entry's,
// so the clear's "idle since its hand-off" never waits for another status.
// The record is built from validated ARGV (digits, a stream id, a session id),
// never cjson.encode, which would rewrite a large pid_start as a float.
var handoffDeclare = redis.NewScript(`
local e = redis.call('XRANGE', KEYS[1], ARGV[2], ARGV[2])
if #e == 0 then return 'report' end
local f, by = e[1][2], nil
for i = 1, #f, 2 do if f[i] == 'agent' then by = f[i+1] end end
if by ~= ARGV[1] then return 'report' end
local raw = redis.call('HGET', KEYS[2], ARGV[1])
if not raw then return 'ident' end
local ok, s = pcall(cjson.decode, raw)
if not ok or type(s) ~= 'table' then return 'ident' end
if s['pid'] ~= tonumber(ARGV[3]) or s['pid_start'] ~= tonumber(ARGV[4]) or s['ident_session'] ~= ARGV[5] then return 'ident' end
local id = redis.call('XADD', KEYS[4], 'MAXLEN', '~', ARGV[6], '*', 'agent', ARGV[1], 'state', 'idle', 'message', ARGV[7])
local at = tonumber(string.match(id, '^(%d+)-'))
local rec = '{"report":"' .. ARGV[2] .. '","session":"' .. ARGV[5] .. '","pid":' .. ARGV[3] .. ',"pid_start":' .. ARGV[4] .. ',"at":' .. at .. '}'
redis.call('HSET', KEYS[3], ARGV[1], rec)
return rec`)

// handoffDelete: 0 not the holder, else 1; the field is deleted only while it
// still holds the record judged (same report and time).
var handoffDelete = redis.NewScript(`
if redis.call('GET', KEYS[1]) ~= ARGV[1] then return 0 end
local raw = redis.call('HGET', KEYS[2], ARGV[2])
if raw then
  local ok, h = pcall(cjson.decode, raw)
  if ok and type(h) == 'table' and h['report'] == ARGV[3] and h['at'] == tonumber(ARGV[4]) then
    redis.call('HDEL', KEYS[2], ARGV[2])
  end
end
return 1`)

// clearReserve: -1 not the holder; 0 the record changed or this session was
// already cleared; -2 the record's report is not the agent's own (missing or
// trimmed, another agent's) or the record is dated after Redis TIME
// (handoff-clear D6: agent users write {p}:handoff directly, and only the
// declaration's script checked the report); else the Redis TIME (ms) of the
// reservation, with the mark set.
var clearReserve = redis.NewScript(`
if redis.call('GET', KEYS[1]) ~= ARGV[1] then return -1 end
local raw = redis.call('HGET', KEYS[2], ARGV[2])
if not raw then return 0 end
local ok, h = pcall(cjson.decode, raw)
if not ok or type(h) ~= 'table' or h['report'] ~= ARGV[3] or h['at'] ~= tonumber(ARGV[4]) then return 0 end
local t = redis.call('TIME')
local now = tonumber(t[1]) * 1000 + math.floor(tonumber(t[2]) / 1000)
local e = redis.call('XRANGE', KEYS[5], ARGV[3], ARGV[3])
if #e == 0 then return -2 end
local f, by = e[1][2], nil
for i = 1, #f, 2 do if f[i] == 'agent' then by = f[i+1] end end
if by ~= ARGV[2] then return -2 end
if tonumber(ARGV[4]) > now then return -2 end
local mark = redis.call('HGET', KEYS[3], 'clear:' .. ARGV[2])
if mark and string.sub(mark, 1, #ARGV[5] + 1) == ARGV[5] .. '|' then return 0 end
local last = redis.call('XREVRANGE', KEYS[4], '+', '-', 'COUNT', 1)
local sid = '0-0'
if #last > 0 then sid = last[1][1] end
local added = 0
local okinfo, info = pcall(redis.call, 'XINFO', 'STREAM', KEYS[4])
if okinfo then
  for i = 1, #info, 2 do if info[i] == 'entries-added' then added = info[i + 1] end end
end
redis.call('HSET', KEYS[3], 'clear:' .. ARGV[2], ARGV[5] .. '|' .. now .. '|' .. ARGV[3] .. '|' .. sid .. '|' .. added)
return now`)

// parkIntent: KEYS = report stream, agents, resume, board, cmd, park; ARGV =
// role, report, pid, pid_start, session, client, build, by, horizon ms; the
// profile is the resume record's, a name or "" (ValidName, as parseResume). {'report'}, {'ident'}, {'resume'} or {'held', ...} on a
// refusal, else {'ok', record}. The record is built from validated ARGV,
// never cjson.encode, which would rewrite a large pid_start as a float.
var parkIntent = redis.NewScript(parkHeld + `
local e = redis.call('XRANGE', KEYS[1], ARGV[2], ARGV[2])
if #e == 0 or fields(e[1][2])['agent'] ~= ARGV[1] then return {'report'} end
local raw = redis.call('HGET', KEYS[2], ARGV[1])
if not raw then return {'ident'} end
local ok, s = pcall(cjson.decode, raw)
if not ok or type(s) ~= 'table' then return {'ident'} end
if s['pid'] ~= tonumber(ARGV[3]) or s['pid_start'] ~= tonumber(ARGV[4]) or s['ident_session'] ~= ARGV[5] then return {'ident'} end
local rraw = redis.call('HGET', KEYS[3], ARGV[1])
if not rraw then return {'resume'} end
local okr, r = pcall(cjson.decode, rraw)
if not okr or type(r) ~= 'table' or r['session'] ~= ARGV[5] or type(r['profile']) ~= 'string' then return {'resume'} end
local profile = r['profile']
if profile ~= '' and (#profile > 32 or not string.match(profile, '^[a-z][a-z0-9_-]*$')) then return {'resume'} end
local h = held(ARGV[1], KEYS[4], KEYS[5], ARGV[9])
if #h > 0 then
  table.insert(h, 1, 'held')
  return h
end
local t = redis.call('TIME')
local now = tonumber(t[1]) * 1000 + math.floor(tonumber(t[2]) / 1000)
local rec = '{"session":"' .. ARGV[5] .. '","profile":"' .. profile .. '","client":"' .. ARGV[6] .. '","build":"' .. ARGV[7] ..
  '","report":"' .. ARGV[2] .. '","pid":' .. ARGV[3] .. ',"pid_start":' .. ARGV[4] .. ',"at":' .. now .. ',"by":"' .. ARGV[8] .. '"}'
redis.call('HSET', KEYS[6], ARGV[1], rec)
return {'ok', rec}`)

// parkStop: KEYS = dispatch lease, park, agents, board, cmd; ARGV = token,
// role, at, pid, pid_start, horizon ms. {'\0notholder'}; a list of what
// holds (the intent dropped, unless it is not the one judged); or {} with
// the intent marked stopping. A retry of a stopping intent (a failed close)
// re-checks all of it, the registration and checks 1 and 2: anything come in
// since drops it (reviewer-codex, twice).
var parkStop = redis.NewScript(parkHeld + parkSame + `
if redis.call('GET', KEYS[1]) ~= ARGV[1] then return {'\0notholder'} end
local raw = redis.call('HGET', KEYS[2], ARGV[2])
if not raw then return {'no park intent'} end
if not same(raw) then return {'another park intent'} end
local sraw = redis.call('HGET', KEYS[3], ARGV[2])
local oks, s = false, nil
if sraw then oks, s = pcall(cjson.decode, sraw) end
if not oks or type(s) ~= 'table' or string.format('%.0f', s['pid'] or 0) ~= ARGV[4] or string.format('%.0f', s['pid_start'] or 0) ~= ARGV[5] then
  redis.call('HDEL', KEYS[2], ARGV[2])
  return {'another process is registered'}
end
local h = held(ARGV[2], KEYS[4], KEYS[5], ARGV[6])
if #h > 0 then
  redis.call('HDEL', KEYS[2], ARGV[2])
  return h
end
if string.find(raw, '"stopping":true', 1, true) then return {} end -- a retry: re-checked, still stopping
redis.call('HSET', KEYS[2], ARGV[2], string.sub(raw, 1, -2) .. ',"stopping":true}')
return {}`)

// parkDone: KEYS = dispatch lease, park; ARGV = token, role, at, pid,
// pid_start. 0 not the holder, 2 no such stopping intent, else 1.
var parkDone = redis.NewScript(parkSame + `
if redis.call('GET', KEYS[1]) ~= ARGV[1] then return 0 end
local raw = redis.call('HGET', KEYS[2], ARGV[2])
if not raw or not same(raw) or not string.find(raw, '"stopping":true', 1, true) then return 2 end
if not string.find(raw, '"parked":true', 1, true) then
  redis.call('HSET', KEYS[2], ARGV[2], string.sub(raw, 1, -2) .. ',"parked":true}')
end
return 1`)

// parkHeld is §4.2's checks 1 and 2 inside a script, as Redis holds them
// now: held(role, board key, cmd key, horizon ms) lists a request targeted
// at role that is accepted, the actionable entries pending in its group and
// those unread (addressed to it, not wake=no, inside the horizon; a pending
// entry whose body was trimmed counts unless provably stale, as Obligation).
const parkHeld = `
local function fields(a)
  local f = {}
  for i = 1, #a, 2 do f[a[i]] = a[i + 1] end
  return f
end
local function held(role, boardKey, cmdKey, horizon)
  local out = {}
  local t = redis.call('TIME')
  local cutoff = tonumber(t[1]) * 1000 + math.floor(tonumber(t[2]) / 1000) - tonumber(horizon)
  local function fresh(id) return tonumber(string.match(id, '^(%d+)-')) >= cutoff end
  local board = redis.call('HGETALL', boardKey)
  for i = 1, #board, 2 do
    local ok, e = pcall(cjson.decode, board[i + 1])
    if ok and type(e) == 'table' and type(e['request']) == 'table' and e['request']['target'] == role and e['state'] == 'accepted' then
      table.insert(out, 'request ' .. board[i] .. ' is accepted')
    end
  end
  local last = nil
  local okg, groups = pcall(redis.call, 'XINFO', 'GROUPS', cmdKey)
  if okg then
    for _, g in ipairs(groups) do
      local info = fields(g)
      if info['name'] == role then last = info['last-delivered-id'] end
    end
  end
  local from = '-'
  if last then
    from = '(' .. last
    local n = 0
    for _, p in ipairs(redis.call('XPENDING', cmdKey, role, '-', '+', 1000)) do
      if fresh(p[1]) then
        local e = redis.call('XRANGE', cmdKey, p[1], p[1])
        if #e == 0 then
          n = n + 1
        else
          local f = fields(e[1][2])
          if f['target'] == role and f['wake'] ~= 'no' then n = n + 1 end
        end
      end
    end
    if n > 0 then table.insert(out, n .. ' pending (delivered, not acknowledged)') end
  end
  local unread = {}
  for _, e in ipairs(redis.call('XRANGE', cmdKey, from, '+')) do
    local f = fields(e[2])
    if f['target'] == role and f['wake'] ~= 'no' and fresh(e[1]) then table.insert(unread, e[1]) end
  end
  if #unread > 0 then table.insert(out, 'unread ' .. table.concat(unread, ' ')) end
  return out
end
`

// parkSame is a Lua test that the stored record raw is the one judged: its
// at, pid and pid_start (digits the script wrote) are ARGV[3..5].
const parkSame = `
local function same(raw)
  return string.match(raw, '"at":(%d+)') == ARGV[3] and string.match(raw, '"pid":(%d+)') == ARGV[4]
    and string.match(raw, '"pid_start":(%d+)') == ARGV[5]
end
`

// beginAutoRetire: -1 the lease is not ARGV[1]'s; -2 the role has no
// snapshot; 0 an intent exists; 1 the intent set and its begin logged.
// KEYS: dispatch lease, intent, ledger, agents. ARGV: token, role, intent,
// ttl ms, maxlen, ledger fields...
var beginAutoRetire = redis.NewScript(`
if redis.call('GET', KEYS[1]) ~= ARGV[1] then return -1 end
if redis.call('HEXISTS', KEYS[4], ARGV[2]) == 0 then return -2 end
if redis.call('SET', KEYS[2], ARGV[3], 'NX', 'PX', ARGV[4]) == false then return 0 end
redis.call('XADD', KEYS[3], 'MAXLEN', '~', ARGV[5], '*', unpack(ARGV, 6))
return 1`)

// ownAutoRetire: -1 the lease is not ARGV[1]'s; 0 no intent; 2 an intent
// that is not this retire's (another kind or nonce); 1 its own, deleted when
// ARGV[3] is "end". KEYS: dispatch lease, intent.
var ownAutoRetire = redis.NewScript(`
if redis.call('GET', KEYS[1]) ~= ARGV[1] then return -1 end
local v = redis.call('GET', KEYS[2])
if not v then return 0 end
local ok, d = pcall(cjson.decode, v)
if not ok or type(d) ~= 'table' or d['kind'] ~= 'retire' or d['nonce'] ~= ARGV[2] then return 2 end
if ARGV[3] == 'end' then redis.call('DEL', KEYS[2]) end
return 1`)

// fencedRetireSwap: RetireSwap's entry and the fallback record cleared, by
// the lease holder (-1 otherwise). KEYS: dispatch lease, ledger, fallback.
// ARGV: token, role, maxlen, fields...
var fencedRetireSwap = redis.NewScript(`
if redis.call('GET', KEYS[1]) ~= ARGV[1] then return -1 end
redis.call('HDEL', KEYS[3], ARGV[2])
redis.call('XADD', KEYS[2], 'MAXLEN', '~', ARGV[3], '*', unpack(ARGV, 4))
return 1`)

// beginAutoPop: {-1} the lease is not ARGV[1]'s (nothing written); {0,
// reason} declined (the record written); {1} started, its audit line
// appended in the same step. KEYS: lease, pophold, intent, swaps, autopop,
// audit. ARGV: token, role, intent, ttl ms, maxlen, auto_pop, live, live
// max, spacing ms, day ms, day max, fail max, trigger, waiting, registered
// ("1"), audit retention ms, audit detail, nonce, ledger fields... The
// nonce is kept in run:<role>: the end's ownership is read there, since
// the intent is agent-writable (swap:*).
var beginAutoPop = redis.NewScript(auditLua + apRecord + `
if redis.call('GET', KEYS[1]) ~= ARGV[1] then return {-1} end
local role = ARGV[2]
local function no(reason)
  rec(KEYS[5], role, 'declined', reason, ARGV[13], ARGV[14])
  return {0, reason}
end
if ARGV[15] == '1' then redis.call('HDEL', KEYS[5], 'fails:' .. role) end
if ARGV[6] ~= 'any' then return no('auto_pop is off: master starts it') end
if redis.call('HEXISTS', KEYS[2], role) == 1 then return no('held by the person') end
local t = redis.call('TIME')
local nowms = tonumber(t[1]) * 1000 + math.floor(tonumber(t[2]) / 1000)
local seen, n = {}, 0
for r in string.gmatch(ARGV[7], '[^,]+') do
  if not seen[r] then seen[r] = true; n = n + 1 end
end
local all = redis.call('HGETALL', KEYS[5])
for i = 1, #all, 2 do
  local r = string.match(all[i], '^pend:(.+)$')
  local at = tonumber(all[i + 1])
  if r and r ~= role and not seen[r] and at and nowms - at < tonumber(ARGV[4]) then seen[r] = true; n = n + 1 end
end
if n >= tonumber(ARGV[8]) then return no(n .. ' pops live, the limit is ' .. ARGV[8]) end
local fails = tonumber(redis.call('HGET', KEYS[5], 'fails:' .. role) or '0')
if not fails then return no('a corrupt failure count: master resets it') end
if fails >= tonumber(ARGV[12]) then return no('did not start twice in a row: a start by hand resets it') end
local keep, last = {}, 0
local old = redis.call('HGET', KEYS[5], 'starts:' .. role)
if old then
  for v in string.gmatch(old, '[^,]+') do
    local n = tonumber(v)
    if n and nowms - n < tonumber(ARGV[10]) then
      table.insert(keep, v)
      if n > last then last = n end
    end
  end
end
if #keep >= tonumber(ARGV[11]) then return no(#keep .. ' starts in 24 h, the most a day allows') end
if last > 0 and nowms - last < tonumber(ARGV[9]) then return no('started within 10 minutes') end
if redis.call('SET', KEYS[3], ARGV[3], 'NX', 'PX', ARGV[4]) == false then return no('an intent holds the role (a swap, reload or repair)') end
redis.call('XADD', KEYS[4], 'MAXLEN', '~', ARGV[5], '*', unpack(ARGV, 19))
table.insert(keep, string.format('%d', nowms))
redis.call('HSET', KEYS[5], 'starts:' .. role, table.concat(keep, ','), 'run:' .. role, ARGV[18], 'pend:' .. role, string.format('%d', nowms))
rec(KEYS[5], role, 'started', '', ARGV[13], ARGV[14])
audit_try(KEYS[6], ARGV[16], {'auto-pop', 'dispatch', '', '', role, ARGV[13], 'started', ARGV[17]})
return {1}`)

// endAutoPop: -1 the lease is not ARGV[1]'s; 2 the run is not ARGV[3]'s
// (run:<role> in {p}:autopop, the dispatcher's: an agent that deletes or
// replaces the agent-writable intent changes nothing here, foureyes r1);
// 1 ended: run:<role> cleared, the intent deleted when it is still this
// auto-pop's, the ledger's outcome added, the streak reset (ARGV[4] "ok")
// or counted ("failed"), or neither and its start given back ("refused",
// nothing was started), the record written, the audit line appended.
// KEYS: lease, intent, swaps, autopop, audit. ARGV: token, role, nonce,
// outcome, reason, maxlen, audit retention ms, ledger fields...
var endAutoPop = redis.NewScript(auditLua + apRecord + `
if redis.call('GET', KEYS[1]) ~= ARGV[1] then return -1 end
if redis.call('HGET', KEYS[4], 'run:' .. ARGV[2]) ~= ARGV[3] then return 2 end
local began = redis.call('HGET', KEYS[4], 'pend:' .. ARGV[2])
redis.call('HDEL', KEYS[4], 'run:' .. ARGV[2], 'pend:' .. ARGV[2])
local v = redis.call('GET', KEYS[2])
if v then
  local ok, d = pcall(cjson.decode, v)
  if ok and type(d) == 'table' and d['kind'] == 'auto-pop' and d['nonce'] == ARGV[3] then redis.call('DEL', KEYS[2]) end
end
redis.call('XADD', KEYS[3], 'MAXLEN', '~', ARGV[6], '*', unpack(ARGV, 8))
if ARGV[4] == 'ok' then
  redis.call('HDEL', KEYS[4], 'fails:' .. ARGV[2])
  rec(KEYS[4], ARGV[2], 'started', '', '', 0)
  audit_try(KEYS[5], ARGV[7], {'auto-pop', 'dispatch', '', '', ARGV[2], '', 'relaunched', ''})
elseif ARGV[4] == 'refused' then
  local f, keep = 'starts:' .. ARGV[2], {}
  for n in string.gmatch(redis.call('HGET', KEYS[4], f) or '', '[^,]+') do
    if n ~= began then table.insert(keep, n) end
  end
  if #keep > 0 then redis.call('HSET', KEYS[4], f, table.concat(keep, ',')) else redis.call('HDEL', KEYS[4], f) end
  rec(KEYS[4], ARGV[2], 'declined', ARGV[5], '', 0)
  audit_try(KEYS[5], ARGV[7], {'auto-pop', 'dispatch', '', '', ARGV[2], '', 'refused', ARGV[5]})
else
  redis.call('HINCRBY', KEYS[4], 'fails:' .. ARGV[2], 1)
  rec(KEYS[4], ARGV[2], 'failed', ARGV[5], '', 0)
  audit_try(KEYS[5], ARGV[7], {'auto-pop', 'dispatch', '', '', ARGV[2], '', 'failed', ARGV[5]})
end
return 1`)

// autoPopEnded: KEYS lease, autopop; ARGV token, role, entry id.
var autoPopEnded = redis.NewScript(`
if redis.call('GET', KEYS[1]) ~= ARGV[1] then return -1 end
redis.call('HSET', KEYS[2], 'end:' .. ARGV[2], ARGV[3])
return 1`)

// autoPopDecline: KEYS lease, autopop; ARGV token, role, reason, trigger,
// waiting.
var autoPopDecline = redis.NewScript(apRecord + `
if redis.call('GET', KEYS[1]) ~= ARGV[1] then return -1 end
rec(KEYS[2], ARGV[2], 'declined', ARGV[3], ARGV[4], ARGV[5])
return 1`)

// autoPopRegistered: KEYS lease, autopop; ARGV token, role.
var autoPopRegistered = redis.NewScript(`
if redis.call('GET', KEYS[1]) ~= ARGV[1] then return -1 end
redis.call('HDEL', KEYS[2], 'fails:' .. ARGV[2])
return 1`)

// apRecord is the Lua that writes rec:<role>: state, reason, Redis TIME,
// the trigger and the waiting count.
const apRecord = `
local function rec(key, role, state, reason, trigger, waiting)
  local t = redis.call('TIME')
  local now = string.format('%d', tonumber(t[1]) * 1000 + math.floor(tonumber(t[2]) / 1000))
  redis.call('HSET', key, 'rec:' .. role, cjson.encode({state = state, reason = reason, at = now, trigger = trigger, waiting = tonumber(waiting)}))
  return now
end
`

// beginSelfRepair: -1 the lease is not ARGV[1]'s; -2 the role has no
// snapshot (a deleted project is never revived); 0 an intent exists; 1 the
// intent set, its begin logged and the attempt counted (Redis TIME, ms, in
// "attempts:<role>" of the self-repair hash; attempts older than ARGV[7] ms
// dropped, at most ARGV[6] kept). KEYS: dispatch lease, intent, ledger,
// agents, self-repair hash. ARGV: token, role, intent, ttl ms, maxlen, hard
// max, window ms, the attempt's prefix ("" the role's own, "r" a reboot
// relaunch: reboot-resume §3.1), ledger fields...
var beginSelfRepair = redis.NewScript(`
if redis.call('GET', KEYS[1]) ~= ARGV[1] then return -1 end
if redis.call('HEXISTS', KEYS[4], ARGV[2]) == 0 then return -2 end
if redis.call('SET', KEYS[2], ARGV[3], 'NX', 'PX', ARGV[4]) == false then return 0 end
redis.call('XADD', KEYS[3], 'MAXLEN', '~', ARGV[5], '*', unpack(ARGV, 9))
local t = redis.call('TIME')
local nowms = tonumber(t[1]) * 1000 + math.floor(tonumber(t[2]) / 1000)
local now = ARGV[8] .. string.format('%d', nowms)
local f = 'attempts:' .. ARGV[2]
local keep = {}
local old = redis.call('HGET', KEYS[5], f)
if old then
  for v in string.gmatch(old, '[^,]+') do
    local n = tonumber((string.gsub(v, '^r', '')))
    if n and nowms - n < tonumber(ARGV[7]) then table.insert(keep, v) end
  end
end
table.insert(keep, now)
while #keep > tonumber(ARGV[6]) do table.remove(keep, 1) end
redis.call('HSET', KEYS[5], f, table.concat(keep, ','))
return 1`)

// ownSelfRepair (shared by the check and the end): -1 the lease is not
// ARGV[1]'s; 0 no intent; 2 an intent that is not this self-repair's; 1 its
// own, deleted when ARGV[3] is "end". KEYS: dispatch lease, intent. ARGV:
// token, nonce, "end" or "check".
var ownSelfRepair = redis.NewScript(`
if redis.call('GET', KEYS[1]) ~= ARGV[1] then return -1 end
local v = redis.call('GET', KEYS[2])
if not v then return 0 end
local ok, d = pcall(cjson.decode, v)
if not ok or type(d) ~= 'table' or d['kind'] ~= 'self-repair' or d['nonce'] ~= ARGV[2] then return 2 end
if ARGV[3] == 'end' then redis.call('DEL', KEYS[2]) end
return 1`)

// fencedLogSwap: -1 the lease is not ARGV[1]'s; 1 the entry appended. KEYS:
// dispatch lease, ledger. ARGV: token, maxlen, fields...
var fencedLogSwap = redis.NewScript(`
if redis.call('GET', KEYS[1]) ~= ARGV[1] then return -1 end
redis.call('XADD', KEYS[2], 'MAXLEN', '~', ARGV[2], '*', unpack(ARGV, 3))
return 1`)

// finishSelfRepair: -1 the lease is not ARGV[1]'s; 2 the intent is another's
// (nothing written); 1 the entry appended and the intent (its own) deleted,
// or the entry appended with the intent already gone; a failed one's episode
// (ARGV[5], when not empty) kept in "failed:<role>", the newest ARGV[6].
// KEYS: dispatch lease, intent, ledger, self-repair hash. ARGV: token,
// nonce, maxlen, role, failed episode, list max, fields...
var finishSelfRepair = redis.NewScript(`
if redis.call('GET', KEYS[1]) ~= ARGV[1] then return -1 end
local v = redis.call('GET', KEYS[2])
if v then
  local ok, d = pcall(cjson.decode, v)
  if not ok or type(d) ~= 'table' or d['kind'] ~= 'self-repair' or d['nonce'] ~= ARGV[2] then return 2 end
  redis.call('DEL', KEYS[2])
end
local id = redis.call('XADD', KEYS[3], 'MAXLEN', '~', ARGV[3], '*', unpack(ARGV, 8))
if ARGV[5] ~= '' then
  local f = 'failed:' .. ARGV[4]
  local keep = {}
  local old = redis.call('HGET', KEYS[4], f)
  if old then for e in string.gmatch(old, '[^,]+') do table.insert(keep, e) end end
  table.insert(keep, ARGV[5])
  while #keep > tonumber(ARGV[6]) do table.remove(keep, 1) end
  redis.call('HSET', KEYS[4], f, table.concat(keep, ','))
end
if ARGV[7] ~= '' then redis.call('HSET', KEYS[4], 'owed:' .. ARGV[4] .. ':' .. id, ARGV[7]) end
return 1`)

// markCrashLoop: -1 the lease is not ARGV[1]'s; 0 already marked; 1 marked
// now (Redis TIME). KEYS: dispatch lease, self-repair hash. ARGV: token, field.
var markCrashLoop = redis.NewScript(`
if redis.call('GET', KEYS[1]) ~= ARGV[1] then return -1 end
local t = redis.call('TIME')
return redis.call('HSETNX', KEYS[2], ARGV[2], tonumber(t[1]) * 1000 + math.floor(tonumber(t[2]) / 1000))`)

// resetSelfRepair: the role's crash loop, attempts and failed episodes
// removed. Returns 1 when a crash loop was marked. KEYS: self-repair hash.
// ARGV: role.
var resetSelfRepair = redis.NewScript(`
redis.call('HDEL', KEYS[1], 'attempts:' .. ARGV[1], 'failed:' .. ARGV[1])
return redis.call('HDEL', KEYS[1], 'crashloop:' .. ARGV[1])`)

// ackOwed: -1 the lease is not ARGV[1]'s; else the owed field removed only
// when it still holds ARGV[2]. KEYS: dispatch lease, self-repair hash.
// ARGV: token, value, field.
var ackOwed = redis.NewScript(`
if redis.call('GET', KEYS[1]) ~= ARGV[1] then return -1 end
if redis.call('HGET', KEYS[2], ARGV[3]) == ARGV[2] then redis.call('HDEL', KEYS[2], ARGV[3]) end
return 1`)

// ownSwap: 0 no intent; 2 the intent is not ARGV[1], byte for byte; else 1,
// with its expiry set to ARGV[2] ms, or deleted when that is 0. One script:
// between a read and a write of it the role could change hands.
var ownSwap = redis.NewScript(`
local v = redis.call('GET', KEYS[1])
if not v then return 0 end
if v ~= ARGV[1] then return 2 end
if ARGV[2] == '0' then redis.call('DEL', KEYS[1]) else redis.call('PEXPIRE', KEYS[1], ARGV[2]) end
return 1`)

// openGate: SWAPPING when either side is being swapped, else the gate field.
var openGate = redis.NewScript(`
if redis.call('EXISTS',KEYS[2])==1 or redis.call('EXISTS',KEYS[3])==1 then return redis.error_reply('SWAPPING') end
return redis.call('HSET',KEYS[1],ARGV[1],ARGV[2])`)

// beginSwap: 0 an intent exists (nothing written); 1 intent set and begin
// logged, in one script; -1 (a reload, given the agents hash and the role as
// KEYS[3] and ARGV[4]) the role has no snapshot: the project was deleted.
var beginSwap = redis.NewScript(`
local first = 4
if #KEYS > 2 then
  if redis.call('HEXISTS', KEYS[3], ARGV[4]) == 0 then return -1 end
  first = 5
end
if redis.call('SET', KEYS[1], ARGV[1], 'NX', 'PX', ARGV[2]) == false then return 0 end
redis.call('XADD', KEYS[2], 'MAXLEN', '~', ARGV[3], '*', unpack(ARGV, first))
return 1`)

// swapDone: the done (or back) entry and the fallback set (ARGV[2] != ”)
// or cleared, in one script. KEYS: ledger, fallback. ARGV: role, record
// JSON or ”, maxlen, fields... The record's since is Redis TIME.
var swapDone = redis.NewScript(`
local t = redis.call('TIME')
local now = tonumber(t[1]) * 1000 + math.floor(tonumber(t[2]) / 1000)
if ARGV[2] ~= '' then
  local r = cjson.decode(ARGV[2])
  r['since'] = now
  redis.call('HSET', KEYS[2], ARGV[1], cjson.encode(r))
else
  redis.call('HDEL', KEYS[2], ARGV[1])
end
return redis.call('XADD', KEYS[1], 'MAXLEN', '~', ARGV[3], '*', unpack(ARGV, 4))`)

// closeGateIf: 0 when the gate no longer holds ARGV[2] (closed or changed);
// else HDEL, and when ARGV[3] is set XADD that trace on the cmd stream.
var closeGateIf = redis.NewScript(`
if redis.call('HGET',KEYS[1],ARGV[1]) ~= ARGV[2] then return 0 end
redis.call('HDEL',KEYS[1],ARGV[1])
if ARGV[3] == '1' then
  local f = {'from',ARGV[5],'target',ARGV[6],'type','reply','ref',ARGV[1],'command',ARGV[7],'text_complete','yes','wake','no'}
  if ARGV[8] == '1' then table.insert(f,'human') table.insert(f,'yes') end
  redis.call('XADD',KEYS[2],'MAXLEN','~',ARGV[4],'*',unpack(f))
end
return 1`)

// swapping turns a script's SWAPPING refusal (v0.15 §6.1.3: work keyed by an
// agent's name is not opened while `agentbus swap` replaces it, checked in
// the same script as the write) into a readable error.
func swapping(err error, who string) error {
	if err != nil && strings.Contains(err.Error(), "SWAPPING") {
		return beingSwapped(who)
	}
	return err
}

func (b oldBus) DeclareHandoff(ctx context.Context, agent, reportID string, who AgentIdent) (Handoff, error) {
	if !ValidName(agent) {
		return Handoff{}, fmt.Errorf("invalid agent %q", agent)
	}
	if !streamIDPattern.MatchString(reportID) {
		return Handoff{}, fmt.Errorf("handoff: %q is not a report id", reportID)
	}
	if who.PID <= 0 || who.PIDStart == 0 || !ValidSessionID(who.Session) {
		return Handoff{}, ErrHandoffNotVerified
	}
	if relayed, err := b.relayedFor(agent); relayed || err != nil {
		if err != nil {
			return Handoff{}, err
		}
		return relayHandoff(ctx, b.Bus, agent, reportID, who)
	}
	res, err := handoffDeclare.Run(ctx, b.r,
		[]string{StreamKey(b.project, "report"), AgentsKey(b.project), HandoffKey(b.project), StreamKey(b.project, "status")},
		agent, reportID, strconv.Itoa(who.PID), strconv.FormatUint(who.PIDStart, 10), who.Session,
		streamMaxLen, handoffIdleMessage(reportID)).Text()
	if err != nil {
		return Handoff{}, err
	}
	switch res {
	case "report":
		return Handoff{}, ErrHandoffNotOwnReport
	case "ident":
		return Handoff{}, ErrHandoffNotVerified
	}
	var h Handoff
	if err := json.Unmarshal([]byte(res), &h); err != nil {
		return Handoff{}, err
	}
	// The snapshot follows the status entry, as Status's does, but here a
	// failure is said: without it the clear waits for an idle status.
	snap := AgentSnapshot{State: "idle", Message: handoffIdleMessage(reportID), TS: h.At, Pane: who.Pane, Session: who.Session,
		PID: who.PID, PIDStart: who.PIDStart, BootID: who.BootID, Terminal: who.Terminal, Client: who.Client, Provider: who.Provider, Model: who.Model, ClientFP: who.ClientFP, ClaudeConfigDir: who.ClaudeConfigDir, Tier: who.Tier}
	if err := b.putSnapshot(ctx, agent, snap, false); err != nil {
		return h, fmt.Errorf("handoff: recorded, but the idle snapshot failed (%w): run agentbus status %s idle", err, agent)
	}
	return h, nil
}

func (b oldBus) FencedDeleteHandoff(ctx context.Context, token, agent string, h Handoff) error {
	if !ValidName(agent) {
		return fmt.Errorf("invalid agent %q", agent)
	}
	n, err := handoffDelete.Run(ctx, b.r, []string{DispatchKey(b.project), HandoffKey(b.project)},
		token, agent, h.Report, h.At).Int()
	if err != nil {
		return err
	}
	if n == 0 {
		return ErrNotHolder
	}
	return nil
}

func (b oldBus) FencedReserveClear(ctx context.Context, token, agent string, h Handoff) (int64, bool, error) {
	if !ValidName(agent) || !ValidSessionID(h.Session) {
		return 0, false, fmt.Errorf("reserve clear: invalid agent %q or session", agent)
	}
	if !validStreamID(h.Report) { // XRANGE would refuse it: a report that cannot be the agent's
		return 0, false, ErrHandoffNotOwnReport
	}
	n, err := clearReserve.Run(ctx, b.r, []string{DispatchKey(b.project), HandoffKey(b.project), QuotaKey(b.project), StreamKey(b.project, "status"), StreamKey(b.project, "report")},
		token, agent, h.Report, h.At, h.Session).Int64()
	switch {
	case err != nil:
		return 0, false, err
	case n == -1:
		return 0, false, ErrNotHolder
	case n == -2:
		return 0, false, ErrHandoffNotOwnReport
	case n == 0:
		return 0, false, nil
	}
	return n, true, nil
}

func (b oldBus) ParkIntent(ctx context.Context, role, reportID string, who AgentIdent, by, build string) (Park, error) {
	switch {
	case !ValidName(role):
		return Park{}, fmt.Errorf("invalid agent %q", role)
	case role == ACLMaster:
		return Park{}, ErrParkMaster
	case !streamIDPattern.MatchString(reportID):
		return Park{}, fmt.Errorf("park: %q is not a report id", reportID)
	case by != ParkBySelf && by != ParkByIdle && by != ParkByHolder:
		return Park{}, fmt.Errorf("park: by %q is not self, idle or holder", by)
	case !buildPattern.MatchString(build):
		return Park{}, fmt.Errorf("park: %q is not a build name", build)
	case who.Client != "" && !ValidName(who.Client):
		return Park{}, fmt.Errorf("park: %q is not a client name", who.Client)
	case who.PID <= 0 || who.PIDStart == 0 || !ValidSessionID(who.Session):
		return Park{}, ErrParkNotVerified
	}
	out, err := parkIntent.Run(ctx, b.r,
		[]string{StreamKey(b.project, "report"), AgentsKey(b.project), ResumeKey(b.project), BoardKey(b.project), StreamKey(b.project, "cmd"), ParkKey(b.project)},
		role, reportID, strconv.Itoa(who.PID), strconv.FormatUint(who.PIDStart, 10), who.Session, who.Client, build, by,
		DefaultHorizon.Milliseconds()).StringSlice()
	if err != nil {
		return Park{}, err
	}
	switch {
	case len(out) == 0:
		return Park{}, fmt.Errorf("park: empty reply")
	case out[0] == "report":
		return Park{}, ErrParkNotOwnReport
	case out[0] == "ident":
		return Park{}, ErrParkNotVerified
	case out[0] == "resume":
		return Park{}, ErrParkNoResume
	case out[0] == "held":
		return Park{}, fmt.Errorf("%w: %s", ErrParkRefused, strings.Join(out[1:], "; "))
	case out[0] != "ok" || len(out) != 2:
		return Park{}, fmt.Errorf("park: unexpected reply %q", out)
	}
	var p Park
	if err := json.Unmarshal([]byte(out[1]), &p); err != nil {
		return Park{}, err
	}
	return p, nil
}

func (b oldBus) FencedParkStop(ctx context.Context, token, role string, p Park) ([]string, error) {
	if !ValidName(role) {
		return nil, fmt.Errorf("invalid agent %q", role)
	}
	held, err := parkStop.Run(ctx, b.r,
		[]string{DispatchKey(b.project), ParkKey(b.project), AgentsKey(b.project), BoardKey(b.project), StreamKey(b.project, "cmd")},
		token, role, p.At, p.PID, strconv.FormatUint(p.PIDStart, 10), DefaultHorizon.Milliseconds()).StringSlice()
	if err != nil {
		return nil, err
	}
	if len(held) == 1 && held[0] == "\x00notholder" {
		return nil, ErrNotHolder
	}
	return held, nil
}

func (b oldBus) FencedParkDone(ctx context.Context, token, role string, p Park) error {
	if !ValidName(role) {
		return fmt.Errorf("invalid agent %q", role)
	}
	n, err := parkDone.Run(ctx, b.r, []string{DispatchKey(b.project), ParkKey(b.project)},
		token, role, p.At, p.PID, strconv.FormatUint(p.PIDStart, 10)).Int()
	switch {
	case err != nil:
		return err
	case n == 0:
		return ErrNotHolder
	case n == 2:
		return ErrParkNotStopping
	}
	return nil
}

func (b oldBus) BeginAutoRetire(ctx context.Context, token, role, nonce string, oldStart uint64, ev SwapEvent) (string, error) {
	if !ValidName(role) {
		return "", fmt.Errorf("invalid role %q", role)
	}
	if token == "" || nonce == "" {
		return "", fmt.Errorf("retire intent: token and nonce required")
	}
	v, err := json.Marshal(SwapIntent{By: ev.By, OldPID: ev.OldPID, OldStart: oldStart, Kind: SwapKindRetire, Nonce: nonce})
	if err != nil {
		return "", err
	}
	ev.Role, ev.Event, ev.Kind = role, SwapBegin, SwapKindRetire
	if err := ev.valid(); err != nil {
		return "", err
	}
	args := append([]interface{}{token, role, string(v), SwapTTL.Milliseconds(), streamMaxLen}, oldFields(ev)...)
	n, err := beginAutoRetire.Run(ctx, b.r,
		[]string{DispatchKey(b.project), SwapKey(b.project, role), SwapsKey(b.project), AgentsKey(b.project)}, args...).Int()
	if err != nil {
		return "", err
	}
	switch n {
	case -1:
		return "", ErrNotHolder
	case -2:
		return "", ErrNoSnapshot
	case 0:
		return "", ErrSwapInProgress
	}
	return string(v), nil
}

func (b oldBus) AutoRetireHeld(ctx context.Context, token, role, nonce string) (bool, error) {
	n, err := b.ownAutoRetire(ctx, token, role, nonce, "check")
	return n == 1, err
}

func (b oldBus) EndAutoRetire(ctx context.Context, token, role, nonce string) error {
	n, err := b.ownAutoRetire(ctx, token, role, nonce, "end")
	switch {
	case err != nil:
		return err
	case n == -1:
		return ErrNotHolder
	case n == 2:
		return ErrNotOwnIntent
	}
	return nil
}

func (b oldBus) ownAutoRetire(ctx context.Context, token, role, nonce, op string) (int, error) {
	if !ValidName(role) {
		return 0, fmt.Errorf("invalid role %q", role)
	}
	if token == "" || nonce == "" {
		return 0, fmt.Errorf("retire intent: token and nonce required")
	}
	return ownAutoRetire.Run(ctx, b.r, []string{DispatchKey(b.project), SwapKey(b.project, role)}, token, nonce, op).Int()
}

func (b oldBus) FencedLogSwap(ctx context.Context, token string, e SwapEvent) error {
	if err := e.valid(); err != nil {
		return err
	}
	args := append([]interface{}{token, streamMaxLen}, oldFields(e)...)
	n, err := fencedLogSwap.Run(ctx, b.r, []string{DispatchKey(b.project), SwapsKey(b.project)}, args...).Int()
	if err == nil && n == -1 {
		return ErrNotHolder
	}
	return err
}

func (b oldBus) FencedRetireSwap(ctx context.Context, token string, e SwapEvent) error {
	e.Event = SwapRetire
	if err := e.valid(); err != nil {
		return err
	}
	args := append([]interface{}{token, e.Role, streamMaxLen}, oldFields(e)...)
	n, err := fencedRetireSwap.Run(ctx, b.r, []string{DispatchKey(b.project), SwapsKey(b.project), FallbackKey(b.project)}, args...).Int()
	if err == nil && n == -1 {
		return ErrNotHolder
	}
	return err
}

func (b oldBus) BeginAutoPop(ctx context.Context, token, nonce string, a AutoPopBegin) error {
	if !ValidName(a.Role) {
		return fmt.Errorf("invalid role %q", a.Role)
	}
	if token == "" || nonce == "" {
		return errors.New("auto-pop: token and nonce required")
	}
	// The audit line is written by the script, past auditArgs: each field
	// it takes is checked here, and the entry's text is never one.
	if !ValidName(a.Profile) || !validStreamID(a.TriggerID) || !ValidName(a.TriggerType) || a.Waiting < 0 || a.LiveMax < 1 {
		return fmt.Errorf("auto-pop: invalid begin for %s (profile %q, trigger %q %q)", a.Role, a.Profile, a.TriggerID, a.TriggerType)
	}
	for _, r := range a.Live {
		if !ValidName(r) {
			return fmt.Errorf("auto-pop: invalid live role %q", r)
		}
	}
	v, err := json.Marshal(SwapIntent{By: "dispatch", Kind: SwapKindAutoPop, ToProfile: a.Profile, Nonce: nonce})
	if err != nil {
		return err
	}
	sender := a.Sender
	if !ValidName(sender) {
		sender = "unknown"
	}
	ev := SwapEvent{Role: a.Role, Event: SwapBegin, Kind: SwapKindAutoPop, By: "dispatch", ToProfile: a.Profile,
		Reason: "for " + a.TriggerID + " (" + a.TriggerType + ", from " + sender + ", unverified)"}
	if err := ev.valid(); err != nil {
		return err
	}
	reg := ""
	if a.Registered {
		reg = "1"
	}
	detail := "profile " + a.Profile + ", " + a.TriggerType + " from " + sender + " (unverified)"
	args := append([]interface{}{token, a.Role, string(v), SwapTTL.Milliseconds(), streamMaxLen, a.AutoPop, strings.Join(a.Live, ","), a.LiveMax,
		AutoPopSpacing.Milliseconds(), autoPopDay.Milliseconds(), AutoPopDayMax, AutoPopFailMax, a.TriggerID, a.Waiting, reg,
		AuditRetention(os.Getenv).Milliseconds(), clip(detail, SwapReasonMax), nonce}, oldFields(ev)...)
	out, err := beginAutoPop.Run(ctx, b.r, []string{DispatchKey(b.project), PopHoldKey(b.project), SwapKey(b.project, a.Role),
		SwapsKey(b.project), AutoPopKey(b.project), AuditKey(b.project)}, args...).Slice()
	if err != nil {
		return err
	}
	switch code, _ := out[0].(int64); code {
	case -1:
		return ErrNotHolder
	case 0:
		reason, _ := out[1].(string)
		return fmt.Errorf("%w: %s", ErrAutoPopDeclined, reason)
	}
	return nil
}

func (b oldBus) EndAutoPop(ctx context.Context, token, role, nonce string, started bool, reason string) error {
	if started {
		return b.endAutoPop(ctx, token, role, nonce, "ok", "")
	}
	return b.endAutoPop(ctx, token, role, nonce, "failed", reason)
}

func (b oldBus) RefuseAutoPop(ctx context.Context, token, role, nonce, reason string) error {
	return b.endAutoPop(ctx, token, role, nonce, "refused", reason)
}

func (b oldBus) endAutoPop(ctx context.Context, token, role, nonce, outcome, reason string) error {
	if !ValidName(role) {
		return fmt.Errorf("invalid role %q", role)
	}
	ev := SwapEvent{Role: role, Event: SwapFailed, Kind: SwapKindAutoPop, By: "dispatch", Error: reason}
	if outcome == "ok" {
		ev.Event = SwapRelaunched
	}
	args := append([]interface{}{token, role, nonce, outcome, clip(reason, SwapReasonMax), streamMaxLen, AuditRetention(os.Getenv).Milliseconds()}, oldFields(ev)...)
	n, err := endAutoPop.Run(ctx, b.r, []string{DispatchKey(b.project), SwapKey(b.project, role), SwapsKey(b.project), AutoPopKey(b.project),
		AuditKey(b.project)}, args...).Int()
	if err != nil {
		return err
	}
	switch n {
	case -1:
		return ErrNotHolder
	case 2:
		return ErrNotOwnIntent
	}
	return nil
}

func (b oldBus) AutoPopEnded(ctx context.Context, token, role, id string) error {
	if !ValidName(role) {
		return fmt.Errorf("invalid role %q", role)
	}
	if !validStreamID(id) {
		return fmt.Errorf("invalid entry id %q", id)
	}
	n, err := autoPopEnded.Run(ctx, b.r, []string{DispatchKey(b.project), AutoPopKey(b.project)}, token, role, id).Int()
	if err != nil {
		return err
	}
	if n == -1 {
		return ErrNotHolder
	}
	return nil
}

func (b oldBus) AutoPopDecline(ctx context.Context, token, role, reason, trigger string, waiting int) error {
	if !ValidName(role) {
		return fmt.Errorf("invalid role %q", role)
	}
	if !validStreamID(trigger) || waiting < 0 {
		return fmt.Errorf("auto-pop: invalid decline for %s (trigger %q)", role, trigger)
	}
	n, err := autoPopDecline.Run(ctx, b.r, []string{DispatchKey(b.project), AutoPopKey(b.project)}, token, role,
		clip(reason, SwapReasonMax), trigger, waiting).Int()
	if err != nil {
		return err
	}
	if n == -1 {
		return ErrNotHolder
	}
	return nil
}

func (b oldBus) AutoPopRegistered(ctx context.Context, token, role string) error {
	if !ValidName(role) {
		return fmt.Errorf("invalid role %q", role)
	}
	n, err := autoPopRegistered.Run(ctx, b.r, []string{DispatchKey(b.project), AutoPopKey(b.project)}, token, role).Int()
	if err != nil {
		return err
	}
	if n == -1 {
		return ErrNotHolder
	}
	return nil
}

func (b oldBus) BeginSelfRepair(ctx context.Context, token, role, nonce string, ev SwapEvent) error {
	return b.beginSelfRepair(ctx, token, role, nonce, "", ev)
}

func (b oldBus) BeginRebootRelaunch(ctx context.Context, token, role, nonce string, ev SwapEvent) error {
	return b.beginSelfRepair(ctx, token, role, nonce, "r", ev)
}

func (b oldBus) BeginParkWake(ctx context.Context, token, role, nonce string, ev SwapEvent) error {
	return b.beginSelfRepair(ctx, token, role, nonce, "r", ev)
}

func (b oldBus) beginSelfRepair(ctx context.Context, token, role, nonce, prefix string, ev SwapEvent) error {
	if !ValidName(role) {
		return fmt.Errorf("invalid role %q", role)
	}
	if token == "" || nonce == "" {
		return fmt.Errorf("self-repair intent: token and nonce required")
	}
	v, err := json.Marshal(SwapIntent{By: ev.By, OldPID: ev.OldPID, Kind: SwapKindSelfRepair, Nonce: nonce})
	if err != nil {
		return err
	}
	ev.Role, ev.Event, ev.Kind = role, SwapBegin, SwapKindSelfRepair
	if err := ev.valid(); err != nil {
		return err
	}
	args := append([]interface{}{token, role, string(v), SwapTTL.Milliseconds(), streamMaxLen, attemptsHardMax, selfRepairDayMs, prefix}, oldFields(ev)...)
	n, err := beginSelfRepair.Run(ctx, b.r,
		[]string{DispatchKey(b.project), SwapKey(b.project, role), SwapsKey(b.project), AgentsKey(b.project), SelfRepairKey(b.project)}, args...).Int()
	if err != nil {
		return err
	}
	switch n {
	case -1:
		return ErrNotHolder
	case -2:
		return ErrNoSnapshot
	case 0:
		return ErrSwapInProgress
	}
	return nil
}

func (b oldBus) SelfRepairHeld(ctx context.Context, token, role, nonce string) (bool, error) {
	n, err := b.ownSelfRepair(ctx, token, role, nonce, "check")
	return n == 1, err
}

func (b oldBus) EndSelfRepair(ctx context.Context, token, role, nonce string) error {
	n, err := b.ownSelfRepair(ctx, token, role, nonce, "end")
	switch {
	case err != nil:
		return err
	case n == -1:
		return ErrNotHolder
	case n == 2:
		return ErrNotOwnIntent
	}
	return nil
}

func (b oldBus) ownSelfRepair(ctx context.Context, token, role, nonce, op string) (int, error) {
	if !ValidName(role) {
		return 0, fmt.Errorf("invalid role %q", role)
	}
	if token == "" || nonce == "" {
		return 0, fmt.Errorf("self-repair intent: token and nonce required")
	}
	return ownSelfRepair.Run(ctx, b.r, []string{DispatchKey(b.project), SwapKey(b.project, role)}, token, nonce, op).Int()
}

func (b oldBus) LogWouldRelaunch(ctx context.Context, token string, ev SwapEvent) error {
	ev.Event, ev.Kind = SwapWouldRelaunch, SwapKindSelfRepair
	if err := ev.valid(); err != nil {
		return err
	}
	if ev.Episode == "" {
		return errors.New("would-relaunch: no death episode")
	}
	args := append([]interface{}{token, streamMaxLen}, oldFields(ev)...)
	n, err := fencedLogSwap.Run(ctx, b.r, []string{DispatchKey(b.project), SwapsKey(b.project)}, args...).Int()
	if err != nil {
		return err
	}
	if n == -1 {
		return ErrNotHolder
	}
	return nil
}

func (b oldBus) FinishSelfRepairOwing(ctx context.Context, token, nonce string, ev SwapEvent, owed string) error {
	if ev.Event != SwapRelaunched && ev.Event != SwapFailed && ev.Event != SwapWarning {
		return fmt.Errorf("a self-repair ends relaunched, failed or warning, not %q", ev.Event)
	}
	ev.Kind = SwapKindSelfRepair
	if err := ev.valid(); err != nil {
		return err
	}
	if token == "" || nonce == "" {
		return fmt.Errorf("self-repair finish: token and nonce required")
	}
	failed := ""
	if ev.Event == SwapFailed {
		if strings.Contains(ev.Episode, ",") {
			return fmt.Errorf("self-repair finish: episode %q", ev.Episode)
		}
		failed = ev.Episode
	}
	args := append([]interface{}{token, nonce, streamMaxLen, ev.Role, failed, selfRepairListMax, owed}, oldFields(ev)...)
	n, err := finishSelfRepair.Run(ctx, b.r,
		[]string{DispatchKey(b.project), SwapKey(b.project, ev.Role), SwapsKey(b.project), SelfRepairKey(b.project)}, args...).Int()
	switch {
	case err != nil:
		return err
	case n == -1:
		return ErrNotHolder
	case n == 2:
		return ErrNotOwnIntent
	}
	return nil
}

func (b oldBus) MarkCrashLoop(ctx context.Context, token, role string) (fresh bool, err error) {
	if !ValidName(role) {
		return false, fmt.Errorf("invalid role %q", role)
	}
	n, err := markCrashLoop.Run(ctx, b.r, []string{DispatchKey(b.project), SelfRepairKey(b.project)}, token, "crashloop:"+role).Int()
	if err != nil {
		return false, err
	}
	if n == -1 {
		return false, ErrNotHolder
	}
	return n == 1, nil
}

func (b oldBus) ResetSelfRepair(ctx context.Context, role string) (wasLoop bool, err error) {
	if !ValidName(role) {
		return false, fmt.Errorf("invalid role %q", role)
	}
	n, err := resetSelfRepair.Run(ctx, b.r, []string{SelfRepairKey(b.project)}, role).Int()
	return n == 1, err
}

func (b oldBus) AckSelfRepairOwed(ctx context.Context, token string, o Owed) error {
	if !strings.HasPrefix(o.Field, "owed:") {
		return fmt.Errorf("invalid owed field %q", o.Field)
	}
	n, err := ackOwed.Run(ctx, b.r, []string{DispatchKey(b.project), SelfRepairKey(b.project)}, token, o.Value, o.Field).Int()
	if err != nil {
		return err
	}
	if n == -1 {
		return ErrNotHolder
	}
	return nil
}

func (b oldBus) RenewSwap(ctx context.Context, role string, in SwapIntent) error {
	n, err := b.ownSwap(ctx, role, in, SwapTTL)
	if err == nil && n != 1 {
		return ErrNotOwnIntent
	}
	return err
}

func (b oldBus) EndOwnSwap(ctx context.Context, role string, in SwapIntent) error {
	n, err := b.ownSwap(ctx, role, in, 0)
	if err == nil && n == 2 {
		return ErrNotOwnIntent
	}
	return err
}

func (b oldBus) ownSwap(ctx context.Context, role string, in SwapIntent, ttl time.Duration) (int, error) {
	if !ValidName(role) {
		return 0, fmt.Errorf("invalid role %q", role)
	}
	if in.Nonce == "" {
		return 0, fmt.Errorf("an intent with no nonce is nobody's own")
	}
	return ownSwap.Run(ctx, b.r, []string{SwapKey(b.project, role)}, in.Encode(), ttl.Milliseconds()).Int()
}

func (b oldBus) BeginSwap(ctx context.Context, role string, in SwapIntent, ev ...SwapEvent) error {
	if !ValidName(role) {
		return fmt.Errorf("invalid role %q", role)
	}
	v, err := json.Marshal(in)
	if err != nil {
		return err
	}
	e := SwapEvent{ToProfile: in.ToProfile, By: in.By, OldPID: in.OldPID}
	if len(ev) > 0 {
		e = ev[0]
	}
	e.Role, e.Event = role, SwapBegin
	keys := []string{SwapKey(b.project, role), SwapsKey(b.project)}
	args := []interface{}{string(v), SwapTTL.Milliseconds(), streamMaxLen}
	if in.Kind == SwapKindReload {
		// Tab mode (up --tabs) writes no services marker, so a reload is fenced
		// by the role's own snapshot: what it reloads, and what a deleted
		// project no longer has (reviewer-codex's review of lifecycle-3a).
		e.Kind = SwapKindReload
		keys = append(keys, AgentsKey(b.project))
		args = append(args, role)
	}
	args = append(args, oldFields(e)...)
	n, err := beginSwap.Run(ctx, b.r, keys, args...).Int()
	if err != nil {
		return err
	}
	switch n {
	case 0:
		return ErrSwapInProgress
	case -1:
		return ErrNoSnapshot
	}
	return nil
}

func (b oldBus) LogSwap(ctx context.Context, e SwapEvent) error {
	if err := e.valid(); err != nil {
		return err
	}
	args := append([]interface{}{SwapsKey(b.project), "MAXLEN", "~", streamMaxLen, "*"}, oldFields(e)...)
	return b.r.Do(ctx, append([]interface{}{"XADD"}, args...)...).Err()
}

func (b oldBus) FinishSwap(ctx context.Context, e SwapEvent, fb *FallbackRecord) error {
	e.Event = SwapDone
	rec := ""
	if fb == nil {
		e.Event = SwapBack
	} else {
		v, err := json.Marshal(fb)
		if err != nil {
			return err
		}
		rec = string(v)
	}
	if err := e.valid(); err != nil {
		return err
	}
	args := append([]interface{}{e.Role, rec, streamMaxLen}, oldFields(e)...)
	return swapDone.Run(ctx, b.r, []string{SwapsKey(b.project), FallbackKey(b.project)}, args...).Err()
}

func (b oldBus) FinishReload(ctx context.Context, e SwapEvent) error {
	e.Event, e.Kind = SwapReloaded, SwapKindReload
	return b.LogSwap(ctx, e)
}

func (b oldBus) RetireSwap(ctx context.Context, e SwapEvent) error {
	e.Event = SwapRetire
	if err := e.valid(); err != nil {
		return err
	}
	args := append([]interface{}{e.Role, "", streamMaxLen}, oldFields(e)...)
	return swapDone.Run(ctx, b.r, []string{SwapsKey(b.project), FallbackKey(b.project)}, args...).Err()
}

func (b oldBus) CloseReviewGates(ctx context.Context, reviewer, author, subject, ref string) ([]string, error) {
	if reviewer == author {
		return nil, nil
	}
	toClose, err := b.reviewGatesToClose(ctx, reviewer, author, subject, ref)
	if err != nil {
		return nil, err
	}
	var closed []string
	for r, meta := range toClose {
		n, err := closeGateIf.Run(ctx, b.r, []string{GateKey(b.project, reviewer), StreamKey(b.project, "cmd")},
			r, meta, "0").Int()
		if err != nil {
			return closed, err
		}
		if n == 1 {
			closed = append(closed, r)
		}
	}
	sort.Strings(closed)
	return closed, nil
}

func (b oldBus) CloseGate(ctx context.Context, agent, ref, meta, by, note string, person bool) (bool, error) {
	if !ValidName(agent) || !ValidName(by) {
		return false, fmt.Errorf("invalid agent %q or closer %q", agent, by)
	}
	if ref == "" {
		return false, fmt.Errorf("gate ref required")
	}
	text := fmt.Sprintf("gate %s closed without a verdict by %s", ref, by)
	if note = strings.TrimSpace(note); note != "" {
		text += ": " + note
	}
	if err := ValidateText(text, CmdMaxRunes); err != nil {
		return false, err
	}
	human := "0"
	if person {
		human = "1"
	}
	n, err := closeGateIf.Run(ctx, b.r, []string{GateKey(b.project, agent), StreamKey(b.project, "cmd")},
		ref, meta, "1", streamMaxLen, by, agent, text, human).Int()
	return n == 1, err
}

func (b oldBus) OpenChallenge(ctx context.Context, agent, ref, meta string) error {
	if ref == "" {
		return fmt.Errorf("challenge ref required")
	}
	if meta == "" {
		return fmt.Errorf("challenge meta required (audit trail)")
	}
	// The gate opens in one script with the check that neither side is being
	// swapped (v0.15 §6.1.3): an intent written a moment before is honoured.
	challenger, _, _ := strings.Cut(meta, "|")
	keys := []string{GateKey(b.project, agent), SwapKey(b.project, agent), SwapKey(b.project, challenger)}
	return swapping(openGate.Run(ctx, b.r, keys, ref, meta).Err(), agent+" or "+challenger)
}
