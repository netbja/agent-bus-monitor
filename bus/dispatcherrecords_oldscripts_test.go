package bus

import (
	"strconv"

	"github.com/redis/go-redis/v9"
)

// The scripts of the dispatcher's records (family 3) as builds before the broker
// interface run them, word for word: an older dispatcher keeps running them on
// the same broker, so the tests set them beside the Go rules
// (dispatcherrecords_broker_test.go).

var contextReplace = redis.NewScript(`
if redis.call('GET', KEYS[1]) ~= ARGV[1] then return 0 end
redis.call('DEL', KEYS[2])
if #ARGV > 2 then
  redis.call('HSET', KEYS[2], unpack(ARGV, 3))
  redis.call('PEXPIRE', KEYS[2], ARGV[2])
end
return 1`)

var losableReplace = redis.NewScript(`
if redis.call('GET', KEYS[1]) ~= ARGV[1] then return 0 end
redis.call('DEL', KEYS[2])
if #ARGV > 2 then
  local t = redis.call('TIME')
  local ms = tostring(tonumber(t[1]) * 1000 + math.floor(tonumber(t[2]) / 1000))
  for i = 3, #ARGV, 2 do
    redis.call('HSET', KEYS[2], ARGV[i], ARGV[i+1] .. ms .. '}')
  end
  redis.call('PEXPIRE', KEYS[2], ARGV[2])
end
return 1`)

var observedReplace = redis.NewScript(`
if redis.call('GET', KEYS[1]) ~= ARGV[1] then return 0 end
redis.call('DEL', KEYS[2])
if #ARGV > 2 then
  redis.call('HSET', KEYS[2], unpack(ARGV, 3))
  redis.call('PEXPIRE', KEYS[2], ARGV[2])
end
return 1`)

var notifiedSet = redis.NewScript(`
if redis.call('GET', KEYS[1]) ~= ARGV[1] then return 0 end
local v = ARGV[2]
if v == '' then
  local t = redis.call('TIME')
  v = tostring(tonumber(t[1]) * 1000 + math.floor(tonumber(t[2]) / 1000))
end
for i = 3, #ARGV do redis.call('HSET', KEYS[2], ARGV[i], v) end
return 1`)

var notifiedClear = redis.NewScript(`
if redis.call('GET', KEYS[1]) ~= ARGV[1] then return 0 end
redis.call('DEL', KEYS[2])
return 1`)

var notifiedBaseline = redis.NewScript(`
if redis.call('GET', KEYS[1]) ~= ARGV[1] then return 0 end
for i = 3, #ARGV do redis.call('HSET', KEYS[2], ARGV[i], 'baseline') end
local t = redis.call('TIME')
redis.call('HSET', KEYS[2], ARGV[2], tostring(tonumber(t[1]) * 1000 + math.floor(tonumber(t[2]) / 1000)))
return 1`)

var sessionsRecord = redis.NewScript(`
if redis.call('GET', KEYS[1]) ~= ARGV[1] then return 0 end
local t = redis.call('TIME')
local now = tonumber(t[1]) * 1000 + math.floor(tonumber(t[2]) / 1000)
for i = 4, #ARGV, 4 do
  local first = now
  local old = redis.call('HGET', KEYS[2], ARGV[i])
  if old then
    local ok, rec = pcall(cjson.decode, old)
    if ok and type(rec) == 'table' and tonumber(rec.first) then first = tonumber(rec.first) end
  end
  redis.call('HSET', KEYS[2], ARGV[i], cjson.encode({agent = ARGV[i+1], provider = ARGV[i+2], client = ARGV[i+3], first = first, last = now}))
end
local all = redis.call('HGETALL', KEYS[2])
local kept = {}
for i = 1, #all, 2 do
  local ok, rec = pcall(cjson.decode, all[i+1])
  local last = ok and type(rec) == 'table' and tonumber(rec.last) or 0
  if now - last > tonumber(ARGV[2]) then
    redis.call('HDEL', KEYS[2], all[i])
  else
    table.insert(kept, {all[i], last})
  end
end
local cap = tonumber(ARGV[3])
if #kept > cap then
  table.sort(kept, function(a, b) return a[2] < b[2] end)
  for i = 1, #kept - cap do redis.call('HDEL', KEYS[2], kept[i][1]) end
end
return 1`)

var tokensReplace = redis.NewScript(`
if redis.call('GET', KEYS[1]) ~= ARGV[1] then return 0 end
local t = redis.call('TIME')
local now = tonumber(t[1]) * 1000 + math.floor(tonumber(t[2]) / 1000)
redis.call('DEL', KEYS[2])
if #ARGV > 2 then redis.call('HSET', KEYS[2], unpack(ARGV, 3)) end
redis.call('HSET', KEYS[2], '` + TokensMetaField + `', cjson.encode({partial = ARGV[2] == '1', at = now}))
return 1`)

var tokenQuartersReplace = redis.NewScript(`
if redis.call('GET', KEYS[1]) ~= ARGV[1] then return 0 end
local t = redis.call('TIME')
local secs = tonumber(t[1])
local now = secs * 1000 + math.floor(tonumber(t[2]) / 1000)
local from = secs - secs % 900 - ` + strconv.Itoa((TokenQuarters-1)*900) + `
redis.call('DEL', KEYS[2])
for i = 3, #ARGV - 1, 2 do
  local start = tonumber(string.match(ARGV[i], '^(%d+)|'))
  if start and start >= from then redis.call('HSET', KEYS[2], ARGV[i], ARGV[i+1]) end
end
redis.call('HSET', KEYS[2], '` + TokensMetaField + `', cjson.encode({partial = ARGV[2] == '1', at = now, from = from}))
return 1`)

var quotaHistAdd = redis.NewScript(`
if redis.call('GET', KEYS[1]) ~= ARGV[1] then return 0 end
local t = redis.call('TIME')
local now = tonumber(t[1]) * 1000 + math.floor(tonumber(t[2]) / 1000)
for i = 2, #ARGV - 1, 3 do
  redis.call('XADD', KEYS[2], 'MAXLEN', '~', ARGV[#ARGV], '*', 'provider', ARGV[i], 'window', ARGV[i+1], 'pct', ARGV[i+2], 'at', now)
end
return 1`)

var quotaHSet = redis.NewScript(`
if redis.call('GET', KEYS[1]) ~= ARGV[1] then return 0 end
redis.call('HSET', KEYS[2], unpack(ARGV, 2))
return 1`)

var quotaHDel = redis.NewScript(`
if redis.call('GET', KEYS[1]) ~= ARGV[1] then return 0 end
redis.call('HDEL', KEYS[2], unpack(ARGV, 2))
return 1`)

var quotaReplace = redis.NewScript(`
if redis.call('GET', KEYS[1]) ~= ARGV[1] then return 0 end
redis.call('DEL', KEYS[2])
if #ARGV > 1 then redis.call('HSET', KEYS[2], unpack(ARGV, 2)) end
return 1`)

var fencedSetUsage = redis.NewScript(`
if redis.call('GET', KEYS[1]) ~= ARGV[1] then return 0 end
if redis.call('HEXISTS', KEYS[3], 'installed') == 0 then return -2 end
local t = redis.call('TYPE', KEYS[2]).ok
if t ~= 'none' and t ~= 'hash' then return -1 end
local row = cjson.decode(ARGV[3])
local now = redis.call('TIME')
row.ts = tonumber(now[1]) * 1000 + math.floor(tonumber(now[2]) / 1000)
redis.call('HSET', KEYS[2], ARGV[2], cjson.encode(row))
return 1
`)

var bgTasksWrite = redis.NewScript(`
local t = redis.call('TIME')
local now = tonumber(t[1]) * 1000 + math.floor(tonumber(t[2]) / 1000)
local rec = cjson.decode(ARGV[1])
local seen = {}
local old = redis.call('GET', KEYS[1])
if old then
  local ok, o = pcall(cjson.decode, old)
  if ok and type(o) == 'table' and o.pid == rec.pid and type(o.tasks) == 'table' then
    for _, x in ipairs(o.tasks) do seen[x.id_hash] = x.first_seen end
  end
end
for _, x in ipairs(rec.tasks) do x.first_seen = seen[x.id_hash] or now end
rec.at = now
local out = cjson.encode(rec)
out = string.gsub(out, '"tasks":{}', '"tasks":[]')
out = string.gsub(out, '"crons":{}', '"crons":[]')
redis.call('SET', KEYS[1], out)
return 1`)

var fencedDropBgTasks = redis.NewScript(`
if redis.call('GET', KEYS[1]) ~= ARGV[1] then return 'not-holder' end
if ARGV[2] == 'local' and redis.call('PTTL', KEYS[2]) > 0 then return 'kept' end
if redis.call('DEL', KEYS[2]) == 1 then return 'dropped' end
return 'gone'`)

var ciHistPut = redis.NewScript(`
local function keytype(key, expected)
  local t = redis.call('TYPE', key).ok
  return t == 'none' or t == expected
end
if not keytype(KEYS[1], 'string') or not keytype(KEYS[2], 'hash') then return -3 end
if redis.call('GET', KEYS[1]) ~= ARGV[1] then return -1 end
local cap = tonumber(ARGV[2])
local t = redis.call('TIME')
local now = tonumber(t[1]) * 1000 + math.floor(tonumber(t[2]) / 1000)
local written = 0
for i = 3, #ARGV, 2 do
  local head = ARGV[i]
  if redis.call('HEXISTS', KEYS[2], head) == 0 then
    local e = cjson.decode(ARGV[i + 1])
    e['at'] = now
    e['n'] = redis.call('HINCRBY', KEYS[2], 'seq', 1)
    redis.call('HSET', KEYS[2], head, cjson.encode(e))
    written = written + 1
  end
end
if redis.call('HLEN', KEYS[2]) - 1 > cap then
  local all = redis.call('HGETALL', KEYS[2])
  local rows = {}
  for i = 1, #all, 2 do
    if all[i] ~= 'seq' then
      local ok, e = pcall(cjson.decode, all[i + 1])
      local n = 0
      if ok and type(e) == 'table' and type(e['n']) == 'number' then n = e['n'] end
      rows[#rows + 1] = {all[i], n}
    end
  end
  table.sort(rows, function(a, b) return a[2] < b[2] end)
  local keep = cap - math.floor(cap / 10)
  for i = 1, #rows - keep do
    redis.call('HDEL', KEYS[2], rows[i][1])
  end
end
return written
`)
