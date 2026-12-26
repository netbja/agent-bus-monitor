package bus

import "github.com/redis/go-redis/v9"

// The scripts of the pause, the suspend, the run and the reboot (family 4) as
// builds before the broker interface run them, word for word: an older build
// keeps running them on the same broker, so the tests set them beside the Go rules
// (pauserun_broker_test.go).

var setPause = redis.NewScript(`
local v = redis.call('GET', KEYS[1])
if v then
  local ok, p = pcall(cjson.decode, v)
  if ok and type(p) == 'table' and p['kind'] == 'suspend' then return 0 end
end
redis.call('SET', KEYS[1], ARGV[1])
return 1`)

var resumePause = redis.NewScript(`
local v = redis.call('GET', KEYS[1])
if not v then return {0} end
local ok, p = pcall(cjson.decode, v)
if ok and type(p) == 'table' and p['kind'] == 'suspend' then return {2} end
redis.call('DEL', KEYS[1])
return {1, v}`)

var fencedResume = redis.NewScript(`
if redis.call('GET', KEYS[1]) ~= ARGV[1] then return -1 end
local v = redis.call('GET', KEYS[2])
if not v or v ~= ARGV[2] then return 0 end
local t = redis.call('TIME')
local now = tonumber(t[1]) * 1000 + math.floor(tonumber(t[2]) / 1000)
if now < tonumber(ARGV[3]) then return 0 end
redis.call('DEL', KEYS[2])
return redis.call('XADD', KEYS[3], 'MAXLEN', '~', ARGV[4], '*', unpack(ARGV, 5))`)

var fencedQuotaPause = redis.NewScript(auditFencedLua + `
if redis.call('GET', KEYS[1]) ~= ARGV[1] then return -1 end
local v = redis.call('GET', KEYS[2])
if v then
  local ok, p = pcall(cjson.decode, v)
  if not ok or p['kind'] == 'suspend' or p['reason'] ~= ARGV[2] then return 0 end
end
local t = redis.call('TIME')
local now = tonumber(t[1]) * 1000 + math.floor(tonumber(t[2]) / 1000)
redis.call('SET', KEYS[2], cjson.encode({['until']=tonumber(ARGV[3]), reason=ARGV[2], by='dispatch', notify=ARGV[4], at=now}))
if not v then audit_fenced(KEYS[3], 5, '') end
return 1`)

var fencedQuotaUnpause = redis.NewScript(`
if redis.call('GET', KEYS[1]) ~= ARGV[1] then return -1 end
if redis.call('GET', KEYS[2]) ~= ARGV[5] then return 0 end
redis.call('DEL', KEYS[2])
if ARGV[3] ~= '' then
  redis.call('XADD', KEYS[3], 'MAXLEN', '~', ARGV[4], '*', unpack(ARGV, 6))
end
return 1`)

var fencedQuotaRepause = redis.NewScript(auditFencedLua + `
if redis.call('GET', KEYS[1]) ~= ARGV[1] then return -1 end
if redis.call('GET', KEYS[2]) ~= ARGV[2] then return 0 end
local t = redis.call('TIME')
local now = tonumber(t[1]) * 1000 + math.floor(tonumber(t[2]) / 1000)
local p = cjson.decode(ARGV[3])
redis.call('SET', KEYS[2], cjson.encode({['until']=p['until'], reason=p['reason'], by='dispatch', notify=p['notify'], at=now}))
audit_fenced(KEYS[3], 4, '')
return 1`)

var suspendScript = redis.NewScript(suspendBody)

const suspendBody = `
local v = redis.call('GET', KEYS[1])
local prev = nil
if v then
  local ok, p = pcall(cjson.decode, v)
  if ok and type(p) == 'table' then
    if p['kind'] == 'suspend' then return {0, v} end
    prev = p
  end
end
local r = cjson.decode(ARGV[1])
local t = redis.call('TIME')
local now = tonumber(t[1]) * 1000 + math.floor(tonumber(t[2]) / 1000)
r['at'] = now
r['until'] = now + tonumber(ARGV[2])
if prev then r['prev'] = prev end
local out = cjson.encode(r)
redis.call('SET', KEYS[1], out)
return {1, out}`

var unsuspendScript = redis.NewScript(`
local v = redis.call('GET', KEYS[1])
if v ~= ARGV[1] then return {-1} end
local p = cjson.decode(v)
if p['kind'] ~= 'suspend' then return {-2} end
local t = redis.call('TIME')
local now = tonumber(t[1]) * 1000 + math.floor(tonumber(t[2]) / 1000)
local prev = p['prev']
if type(prev) == 'table' and (tonumber(prev['until']) or 0) > now then
  redis.call('SET', KEYS[1], cjson.encode(prev))
  return {1}
end
redis.call('DEL', KEYS[1])
if ARGV[3] == '' then return {2, ''} end
return {2, redis.call('XADD', KEYS[2], 'MAXLEN', '~', ARGV[2], '*', unpack(ARGV, 3))}`)

var fencedRebootPut = redis.NewScript(`
if redis.call('GET', KEYS[1]) ~= ARGV[1] then return -1 end
local r = cjson.decode(ARGV[2])
local t = redis.call('TIME')
r['at'] = tonumber(t[1]) * 1000 + math.floor(tonumber(t[2]) / 1000)
redis.call('SET', KEYS[2], cjson.encode(r))
return 1`)

var fencedRebootDel = redis.NewScript(`
if redis.call('GET', KEYS[1]) ~= ARGV[1] then return -1 end
local v = redis.call('GET', KEYS[2])
if not v then return 0 end
local ok, r = pcall(cjson.decode, v)
if ok and type(r) == 'table' and r['boot'] ~= ARGV[2] then return 0 end
redis.call('DEL', KEYS[2])
return 1`)

var fencedSuspendScript = redis.NewScript(`
if redis.call('GET', KEYS[2]) ~= ARGV[3] then return {-1, ''} end
` + suspendBody)

var runPassScript = redis.NewScript(fenceCheck + `
local t = redis.call('TIME')
local now = tonumber(t[1]) * 1000 + math.floor(tonumber(t[2]) / 1000)
local known = ARGV[2] == '1'
if redis.call('EXISTS', KEYS[2]) == 0 then
  if not known then return 0 end
  redis.call('HSET', KEYS[2], 'started_at', now, 'paused_ms', 0, 'seen_at', now, 'deliveries', 0, 'state', 'running', 'since', now, 'drains', 0)
  for i = 4, #ARGV do redis.call('HSET', KEYS[2], 'd:' .. ARGV[i], now) end
  return 1
end
local seen = tonumber(redis.call('HGET', KEYS[2], 'seen_at')) or now
local gap = now - seen
if gap < 0 then gap = 0 end
local paused = false
local v = redis.call('GET', KEYS[3])
if v then
  local ok, p = pcall(cjson.decode, v)
  if ok and type(p) == 'table' and (p['kind'] == 'suspend' or (tonumber(p['until']) or 0) > seen) then paused = true end
end
if paused or gap > tonumber(ARGV[3]) then redis.call('HINCRBY', KEYS[2], 'paused_ms', gap) end
redis.call('HSET', KEYS[2], 'seen_at', now)
if known then
  for i = 4, #ARGV do
    if redis.call('HSETNX', KEYS[2], 'd:' .. ARGV[i], now) == 1 then redis.call('HINCRBY', KEYS[2], 'deliveries', 1) end
  end
end
return 2`)

var runDrainScript = redis.NewScript(fenceCheck + `
local t = redis.call('TIME')
local now = tonumber(t[1]) * 1000 + math.floor(tonumber(t[2]) / 1000)
local s = redis.call('HGET', KEYS[2], 'state')
if s == 'running' then
  local n = redis.call('HINCRBY', KEYS[2], 'drains', 1)
  redis.call('HSET', KEYS[2], 'state', 'draining', 'why', ARGV[2], 'since', now)
  return {1, (redis.call('HGET', KEYS[2], 'started_at') or '0') .. ':' .. n}
end
if s == 'draining' then
  local w = redis.call('HGET', KEYS[2], 'why') or ''
  if string.sub(w, 1, 6) == 'quota:' and string.sub(ARGV[2], 1, 6) ~= 'quota:' then
    redis.call('HSET', KEYS[2], 'why', ARGV[2])
  end
end
return {0, ''}`)

var runQuotaReleaseScript = redis.NewScript(fenceCheck + `
if redis.call('HGET', KEYS[2], 'state') ~= 'draining' or redis.call('HGET', KEYS[2], 'why') ~= ARGV[2] then return 0 end
local t = redis.call('TIME')
redis.call('HSET', KEYS[2], 'state', 'running', 'why', '', 'since', tonumber(t[1]) * 1000 + math.floor(tonumber(t[2]) / 1000))
return 1`)

var runStopScript = redis.NewScript(fenceCheck + `
if redis.call('HGET', KEYS[2], 'state') ~= 'draining' then return 0 end
local t = redis.call('TIME')
local now = tonumber(t[1]) * 1000 + math.floor(tonumber(t[2]) / 1000)
redis.call('HSET', KEYS[2], 'state', 'stopped', 'since', now)
local v = redis.call('GET', KEYS[3])
if v then
  local ok, p = pcall(cjson.decode, v)
  if ok and type(p) == 'table' and p['kind'] == 'suspend' then return 1 end
end
redis.call('SET', KEYS[3], cjson.encode({['until']=now + tonumber(ARGV[3]), reason='run budget', by='dispatch', notify=ARGV[2], at=now, kind='run'}))
return 1`)

var runResetScript = redis.NewScript(`
redis.call('DEL', KEYS[1])
local v = redis.call('GET', KEYS[2])
if v then
  local ok, p = pcall(cjson.decode, v)
  if ok and type(p) == 'table' and p['kind'] == 'run' then redis.call('DEL', KEYS[2]) end
end
return 1`)
