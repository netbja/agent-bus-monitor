package bus

import "github.com/redis/go-redis/v9"

// The scripts of the small records (family 2) as builds before the broker
// interface run them, word for word: an older agent keeps running them on the same
// broker, so the tests set them beside the Go rules (smallrecords_broker_test.go).

var setBackground = redis.NewScript(`
local t = redis.call('TIME')
local ms = string.format('%d', tonumber(t[1]) * 1000 + math.floor(tonumber(t[2]) / 1000))
redis.call('DEL', KEYS[1])
redis.call('HSET', KEYS[1], 'text', ARGV[1], 'since', ms, 'by', ARGV[2])
redis.call('PEXPIRE', KEYS[1], ARGV[3])
return ms
`)

var checkbackSet = redis.NewScript(`
local t = redis.call('TIME')
local now = tonumber(t[1]) * 1000 + math.floor(tonumber(t[2]) / 1000)
local count, first = 1, now
local raw = redis.call('HGET', KEYS[1], ARGV[1])
if raw then
  local ok, old = pcall(cjson.decode, raw)
  if ok and type(old) == 'table' and old.norm == ARGV[4] and type(old.count) == 'number' and type(old.first_set_id) == 'number' then
    count, first = old.count + 1, old.first_set_id
  end
end
local v = cjson.encode({due_ms = now + tonumber(ARGV[2]), what = ARGV[3], set_id = now, count = count, first_set_id = first, norm = ARGV[4]})
redis.call('HSET', KEYS[1], ARGV[1], v)
return v`)

var checkPut = redis.NewScript(`
local cur = redis.call('HGET', KEYS[1], ARGV[1])
local want = tonumber(ARGV[2])
if cur then
  local ok, d = pcall(cjson.decode, cur)
  if want < 0 or not ok or type(d) ~= 'table' or tonumber(d.tries) ~= want then
    return 0
  end
elseif want >= 0 then
  return 0
end
local t = redis.call('TIME')
local now = tostring(tonumber(t[1]) * 1000 + math.floor(tonumber(t[2]) / 1000))
local v = string.gsub(ARGV[3], '"at":0([,}])', '"at":' .. now .. '%1', 1)
v = string.gsub(v, '"episode_at":0([,}])', '"episode_at":' .. now .. '%1', 1)
redis.call('HSET', KEYS[1], ARGV[1], v)
return 1`)

var ciuseCount = redis.NewScript(`
local new = 0
for i = 4, #ARGV, 2 do
  if redis.call('HEXISTS', KEYS[1], ARGV[i]) == 0 then new = new + 1 end
end
if new > 0 and redis.call('HLEN', KEYS[1]) + new > tonumber(ARGV[1]) then
  redis.call('HINCRBY', KEYS[1], ARGV[3], 1)
else
  for i = 4, #ARGV, 2 do redis.call('HINCRBY', KEYS[1], ARGV[i], ARGV[i+1]) end
end
redis.call('EXPIRE', KEYS[1], ARGV[2], 'NX')
return 1`)

var doctorReplace = redis.NewScript(`
local t = redis.call('TIME')
local now = tonumber(t[1]) * 1000 + math.floor(tonumber(t[2]) / 1000)
redis.call('DEL', KEYS[1])
for i = 1, #ARGV, 2 do
  local v = cjson.decode(ARGV[i + 1])
  v['at'] = now
  redis.call('HSET', KEYS[1], ARGV[i], cjson.encode(v))
end
return 1`)

var helperWrite = redis.NewScript(`
local t = redis.call('TIME')
local now = tonumber(t[1]) * 1000 + math.floor(tonumber(t[2]) / 1000)
local rec, n = string.gsub(ARGV[2], '"at":0}$', '"at":' .. string.format('%d', now) .. '}')
if n ~= 1 then return redis.error_reply('helpers: record without its at') end
redis.call('HSET', KEYS[1], ARGV[1], rec)
return 1`)

var seenMark = redis.NewScript(`
if redis.call('EXISTS', KEYS[1]) == 0 then return 0 end
local t = redis.call('TIME')
local v = tostring(tonumber(t[1]) * 1000 + math.floor(tonumber(t[2]) / 1000)) .. '|' .. ARGV[2]
for i = 3, #ARGV do redis.call('HSETNX', KEYS[2], ARGV[i], v) end
local max = tonumber(ARGV[1])
if redis.call('HLEN', KEYS[2]) > max then
  local ids = redis.call('HKEYS', KEYS[2])
  local function parts(s)
    local ms, seq = string.match(s, '^(%d+)-(%d+)$')
    return tonumber(ms) or 0, tonumber(seq) or 0
  end
  table.sort(ids, function(a, b)
    local am, as = parts(a)
    local bm, bs = parts(b)
    if am ~= bm then return am < bm end
    return as < bs
  end)
  for i = 1, #ids - max do redis.call('HDEL', KEYS[2], ids[i]) end
end
return 1`)

var stampedHSet = redis.NewScript(`
if ARGV[3] == '1' and redis.call('EXISTS', KEYS[1]) == 0 then return 0 end
local rec = cjson.decode(ARGV[2])
local t = redis.call('TIME')
rec['at'] = t[1]*1000 + math.floor(t[2]/1000)
redis.call('HSET', KEYS[1], ARGV[1], cjson.encode(rec))
return 1`)

var sayMerged = redis.NewScript(`
local t = redis.call('TIME')
local now = tonumber(t[1]) * 1000 + math.floor(tonumber(t[2]) / 1000)
local keep = tonumber(ARGV[3])
local h = redis.call('HGETALL', KEYS[1])
for i = 1, #h, 2 do
  local at = tonumber(string.match(h[i + 1], '|(%d+)$') or '')
  if not at or now - at >= keep then redis.call('HDEL', KEYS[1], h[i]) end
end
redis.call('HSET', KEYS[1], ARGV[1], ARGV[2] .. '|' .. string.format('%d', now))
redis.call('PEXPIRE', KEYS[1], keep)
return 1`)

var mergeDrop = redis.NewScript(`
local t = redis.call('TIME')
local now = tonumber(t[1]) * 1000 + math.floor(tonumber(t[2]) / 1000)
redis.call('HSET', KEYS[1], ARGV[1], cjson.encode({reason = ARGV[2], by = ARGV[3], at = now}))
return 1`)

var putHealthNote = redis.NewScript(`
local t = redis.call('TYPE', KEYS[1]).ok
if t ~= 'none' and t ~= 'hash' then return -3 end
if redis.call('HEXISTS', KEYS[2], 'installed') == 0 then return -2 end
local now = redis.call('TIME')
local ms = tonumber(now[1]) * 1000 + math.floor(tonumber(now[2]) / 1000)
local note = cjson.decode(ARGV[2])
note.at = ms
redis.call('HSET', KEYS[1], ARGV[1], cjson.encode(note))
return 1
`)
