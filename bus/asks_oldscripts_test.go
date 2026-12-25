package bus

import "github.com/redis/go-redis/v9"

// The scripts of the asks and the person's proofs (family 6) as builds before the
// broker interface run them, word for word: an older build keeps running them on
// the same broker, so the tests set them beside the Go rules (asks_broker_test.go).

const sweepLua = `
local function sweep(key, now)
  local all = redis.call('HGETALL', key)
  local dead = {}
  for i = 1, #all, 2 do
    local f, v = all[i], all[i+1]
    if string.sub(f, -2) == '|e' and tonumber(v) and tonumber(v) < now then
      dead[string.sub(f, 1, -3)] = true
    end
  end
  for i = 1, #all, 2 do
    local f = all[i]
    local id = string.match(f, '^([^|]+)')
    if id and dead[id] then redis.call('HDEL', key, f) end
  end
end
local function nowms()
  local t = redis.call('TIME')
  return tonumber(t[1]) * 1000 + math.floor(tonumber(t[2]) / 1000)
end
local function csvhas(csv, x)
  if not csv then return false end
  for v in string.gmatch(csv, '[^,]+') do if v == x then return true end end
  return false
end
local function remaining(key, id)
  local n = 0
  local qs = redis.call('HGET', key, id .. '|q')
  if not qs then return 0 end
  for q in string.gmatch(qs, '[^,]+') do
    if redis.call('HEXISTS', key, id .. '|a|' .. q) == 0 then n = n + 1 end
  end
  return n
end
`

var askCreate = redis.NewScript(sweepLua + `
local now = nowms()
sweep(KEYS[1], now)
local from, replaces = ARGV[2], ARGV[6]
local open = redis.call('HGET', KEYS[1], 'open:' .. from)
if open and redis.call('HGET', KEYS[1], open .. '|s') ~= 'open' then open = nil end
if replaces == '' then
  if open then return redis.error_reply('ASK_OPEN ' .. open) end
else
  if open ~= replaces then return redis.error_reply('ASK_NOT_OPEN') end
end
local id = redis.call('XADD', KEYS[2], 'MAXLEN', '~', ARGV[1], '*', 'from', from, 'target', 'people',
  'type', 'ask', 'command', ARGV[3], 'wake', 'no', 'text_complete', 'yes')
redis.call('HSET', KEYS[1], id, ARGV[4], id .. '|q', ARGV[5], id .. '|s', 'open')
if replaces ~= '' then
  for q in string.gmatch(ARGV[7], '[^,]+') do
    local a = redis.call('HGET', KEYS[1], replaces .. '|a|' .. q)
    if a then redis.call('HSET', KEYS[1], id .. '|a|' .. q, a) end
  end
  redis.call('HSET', KEYS[1], replaces .. '|s', 'replaced', replaces .. '|r', id, replaces .. '|c', ARGV[7],
    replaces .. '|e', tostring(now + tonumber(ARGV[8])))
end
local state = 'open'
if remaining(KEYS[1], id) == 0 then
  state = 'answered'
  redis.call('HSET', KEYS[1], id .. '|s', 'answered', id .. '|e', tostring(now + tonumber(ARGV[8])))
  redis.call('HDEL', KEYS[1], 'open:' .. from)
else
  redis.call('HSET', KEYS[1], 'open:' .. from, id)
end
return {id, state}`)

var askAnswer = redis.NewScript(sweepLua + `
local now = nowms()
sweep(KEYS[1], now)
local id, qid = ARGV[2], ARGV[3]
local s = redis.call('HGET', KEYS[1], id .. '|s')
if s == 'replaced' then
  if not csvhas(redis.call('HGET', KEYS[1], id .. '|c'), qid) then return redis.error_reply('ASK_REPLACED') end
  id = redis.call('HGET', KEYS[1], id .. '|r')
  s = redis.call('HGET', KEYS[1], id .. '|s')
end
if not s then return redis.error_reply('ASK_GONE') end
if s ~= 'open' then return redis.error_reply('ASK_' .. string.upper(s)) end
if not csvhas(redis.call('HGET', KEYS[1], id .. '|q'), qid) then return redis.error_reply('ASK_NO_QUESTION') end
if redis.call('HEXISTS', KEYS[1], id .. '|a|' .. qid) == 1 then return redis.error_reply('ASK_ANSWERED') end
-- A proof is only for the ask named, never a replacement; refused before
-- any write (a script's error keeps what it wrote).
if #KEYS >= 3 and id ~= ARGV[2] then return redis.error_reply('ASK_REPLACED') end
-- A promotion's yes (busmon-future §6.2): master's open record must name
-- this ask and this sha, read in this same script.
if #KEYS >= 4 then
  local o = redis.call('HMGET', KEYS[4], 'ask', 'sha')
  if o[1] ~= ARGV[2] or o[2] ~= ARGV[15] or ARGV[15] == '' then return redis.error_reply('ASK_NOT_PROMOTION') end
end
local a = cjson.decode(ARGV[4])
a['at'] = now
redis.call('HSET', KEYS[1], id .. '|a|' .. qid, cjson.encode(a))
if #KEYS >= 3 then
  -- The person's proof (DrainYesKey: busmon's alone), with the answer in
  -- this one script: no answer lands between them (reviewer-codex on
  -- f1a98e73).
  redis.call('HSET', KEYS[3], 'qid', qid, 'choice', a['choice'], 'by', ARGV[13], 'at', tostring(now))
  if ARGV[14] ~= '' then redis.call('HSET', KEYS[3], 'digest', ARGV[14]) end -- the retro yes: the question shown (retro-peer §6.4)
  if #KEYS >= 4 then redis.call('HSET', KEYS[3], 'sha', ARGV[15]) end -- the promotion's yes: the sha it promotes
  redis.call('PEXPIRE', KEYS[3], ARGV[12])
end
local left = remaining(KEYS[1], id)
local text = ARGV[7]
if left > 0 then text = text .. ' (' .. left .. ' question(s) still open)' end
local fields = {'from', ARGV[5], 'target', ARGV[9], 'type', 'reply', 'ref', id, 'command', text, 'human', 'yes', 'typed', 'yes', 'said', ARGV[11], 'qid', qid, 'text_complete', 'yes'}
if ARGV[10] == 'no' then table.insert(fields, 'wake'); table.insert(fields, 'no') end
local reply = redis.call('XADD', KEYS[2], 'MAXLEN', '~', ARGV[1], '*', unpack(fields))
if left == 0 then
  redis.call('HSET', KEYS[1], id .. '|s', 'answered', id .. '|e', tostring(now + tonumber(ARGV[8])))
  if redis.call('HGET', KEYS[1], 'open:' .. ARGV[6]) == id then redis.call('HDEL', KEYS[1], 'open:' .. ARGV[6]) end
end
return {id, left, reply}`)

var askWithdraw = redis.NewScript(sweepLua + `
local now = nowms()
sweep(KEYS[1], now)
local s = redis.call('HGET', KEYS[1], ARGV[1] .. '|s')
if s ~= 'open' then return redis.error_reply('ASK_NOT_OPEN') end
if redis.call('HGET', KEYS[1], 'open:' .. ARGV[2]) ~= ARGV[1] then return redis.error_reply('ASK_NOT_YOURS') end
redis.call('HSET', KEYS[1], ARGV[1] .. '|s', 'withdrawn', ARGV[1] .. '|e', tostring(now + tonumber(ARGV[3])))
redis.call('HDEL', KEYS[1], 'open:' .. ARGV[2])
return 1`)

var askWithdrawQuestion = redis.NewScript(sweepLua + `
local now = nowms()
sweep(KEYS[1], now)
local id, qid = ARGV[1], ARGV[3]
local s = redis.call('HGET', KEYS[1], id .. '|s')
if s ~= 'open' then return redis.error_reply('ASK_NOT_OPEN') end
if redis.call('HGET', KEYS[1], 'open:' .. ARGV[2]) ~= id then return redis.error_reply('ASK_NOT_YOURS') end
if not csvhas(redis.call('HGET', KEYS[1], id .. '|q'), qid) then return redis.error_reply('ASK_NO_QUESTION') end
if redis.call('HEXISTS', KEYS[1], id .. '|a|' .. qid) == 1 then return redis.error_reply('ASK_ANSWERED') end
redis.call('HSET', KEYS[1], id .. '|a|' .. qid, cjson.encode({withdrawn = true, by = ARGV[2], text = ARGV[4], at = now}))
redis.call('XADD', KEYS[2], 'MAXLEN', '~', ARGV[6], '*', 'from', ARGV[2], 'target', 'people', 'type', 'reply',
  'ref', id, 'command', 'Question ' .. qid .. ' closed: ' .. ARGV[4], 'wake', 'no', 'text_complete', 'yes')
local left = remaining(KEYS[1], id)
if left == 0 then
  local state = 'withdrawn'
  for q in string.gmatch(redis.call('HGET', KEYS[1], id .. '|q'), '[^,]+') do
    local a = cjson.decode(redis.call('HGET', KEYS[1], id .. '|a|' .. q))
    if not a['withdrawn'] then state = 'answered' end
  end
  redis.call('HSET', KEYS[1], id .. '|s', state, id .. '|e', tostring(now + tonumber(ARGV[5])))
  redis.call('HDEL', KEYS[1], 'open:' .. ARGV[2])
end
return left`)

var keepAnswered = redis.NewScript(sweepLua + `
local now = nowms()
local st = redis.call('HGET', KEYS[1], ARGV[1] .. '|s')
if not st then return redis.error_reply('ASK_GONE') end
if st ~= 'answered' then return redis.error_reply('ASK_NOT_ANSWERED') end
redis.call('HSET', KEYS[1], ARGV[1] .. '|e', tostring(now + tonumber(ARGV[2])))
if redis.call('EXISTS', KEYS[2]) == 1 then redis.call('PEXPIRE', KEYS[2], ARGV[2]) end
return 1`)

var mergeYesWrite = redis.NewScript(`
if redis.call('EXISTS', KEYS[1]) == 1 then return redis.error_reply('a merge yes with this nonce exists') end
local t = redis.call('TIME')
local now = tonumber(t[1]) * 1000 + math.floor(tonumber(t[2]) / 1000)
redis.call('HSET', KEYS[1], 'head', ARGV[1], 'by', ARGV[2], 'at', tostring(now))
redis.call('PEXPIRE', KEYS[1], ARGV[3])
return 1`)

var mergeConsume = redis.NewScript(`
local t = redis.call('TIME')
local now = tonumber(t[1]) * 1000 + math.floor(tonumber(t[2]) / 1000)
if now - tonumber(ARGV[2]) > tonumber(ARGV[3]) then return -1 end
redis.call('ZREMRANGEBYSCORE', KEYS[1], '-inf', now - tonumber(ARGV[4]))
if redis.call('ZADD', KEYS[1], 'NX', now, ARGV[1]) == 0 then return 0 end
return 1`)

var promoteOpenWrite = redis.NewScript(`
local t = redis.call('TIME')
local now = tonumber(t[1]) * 1000 + math.floor(tonumber(t[2]) / 1000)
redis.call('DEL', KEYS[1])
redis.call('HSET', KEYS[1], 'ask', ARGV[1], 'sha', ARGV[2], 'count', ARGV[3], 'check', ARGV[4], 'at', tostring(now))
return 1`)

var promoteConsume = redis.NewScript(`
local o = redis.call('HMGET', KEYS[1], 'ask', 'sha', 'count', 'check', 'at')
if not o[1] then return redis.error_reply('PROMOTE_NONE no promotion is open') end
if o[1] ~= ARGV[2] then return redis.error_reply('PROMOTE_ASK the open promotion is another ask') end
if o[2] ~= ARGV[1] then return redis.error_reply('PROMOTE_SHA the open promotion is another sha') end
local p = redis.call('HMGET', ARGV[4], 'sha', 'choice')
if not p[1] then return redis.error_reply('PROMOTE_PROOF busmon wrote no proof (a reply alone is not the person yes)') end
if p[1] ~= ARGV[1] or p[2] ~= 'yes' then return redis.error_reply('PROMOTE_PROOF the proof is not a yes to this sha') end
local t = redis.call('TIME')
local now = tonumber(t[1]) * 1000 + math.floor(tonumber(t[2]) / 1000)
redis.call('ZREMRANGEBYSCORE', KEYS[2], '-inf', now - tonumber(ARGV[3]))
if redis.call('ZADD', KEYS[2], 'NX', now, ARGV[2]) == 0 then return redis.error_reply('PROMOTE_USED this yes was already used') end
redis.call('DEL', KEYS[1])
return {o[3] or '', o[4] or '', o[5] or ''}`)
