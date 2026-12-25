package bus

import "github.com/redis/go-redis/v9"

// The scripts of the plan (family 5) as builds before the broker interface run
// them, word for word: an older build keeps running them on the same broker, so
// the tests set them beside the Go rules (plan_broker_test.go).

var planLoad = redis.NewScript(`
if redis.call('EXISTS', KEYS[4]) == 1 then return redis.error_reply('PLAN_DRAFT_RECORDED') end
local t = redis.call('TIME')
local rec = cjson.decode(ARGV[1])
rec.loaded_at = tonumber(t[1]) * 1000 + math.floor(tonumber(t[2]) / 1000)
local keep = {}
for _, id in ipairs(rec.tasks) do keep[id] = true end
for _, f in ipairs(redis.call('HKEYS', KEYS[2])) do
  if not keep[f] then redis.call('HDEL', KEYS[2], f) end
end
redis.call('SET', KEYS[1], cjson.encode(rec))
redis.call('DEL', KEYS[3], KEYS[5])
return 1`)

var planFactSet = redis.NewScript(`
local raw = redis.call('GET', KEYS[1])
if not raw then return redis.error_reply('PLAN_NONE') end
local rec = cjson.decode(raw)
local known = false
for _, id in ipairs(rec.tasks) do if id == ARGV[1] then known = true end end
if not known then return redis.error_reply('PLAN_TASK') end
local t = redis.call('TIME')
local now = tonumber(t[1]) * 1000 + math.floor(tonumber(t[2]) / 1000)
local f = {}
local old = redis.call('HGET', KEYS[2], ARGV[1])
if old then f = cjson.decode(old) end
if ARGV[2] == 'prio' then
  if f.priority == ARGV[3] then return 0 end
  f.priority = ARGV[3]; f.priority_by = ARGV[4]; f.priority_at = now
  redis.call('HSET', KEYS[2], ARGV[1], cjson.encode(f))
  return 1
end
if ARGV[2] == 'link' then f.pr = tonumber(ARGV[3]); f.ref = nil; f.linked = now
elseif ARGV[2] == 'ref' then f.ref = ARGV[3]; f.pr = nil; f.linked = now
elseif ARGV[2] == 'done' then
  f.done = now
  if ARGV[3] ~= '' then f.head = ARGV[3] else f.head = nil end
  f.approved = nil; f.approved_qid = nil
elseif ARGV[2] == 'pdone' then
  f.done = now; f.approved = ARGV[3]; f.approved_qid = ARGV[4]; f.head = nil
elseif ARGV[2] == 'note' then f.note = ARGV[3]
end
f.at = now
redis.call('HSET', KEYS[2], ARGV[1], cjson.encode(f))
return 1`)

var planDraftSet = redis.NewScript(`
local cur = redis.call('GET', KEYS[1]) or ''
if cur ~= ARGV[1] then return redis.error_reply('PLAN_DRAFT_CHANGED') end
if ARGV[2] == '' then
  redis.call('DEL', KEYS[1])
  return 1
end
local t = redis.call('TIME')
local rec = cjson.decode(ARGV[2])
rec.at = tonumber(t[1]) * 1000 + math.floor(tonumber(t[2]) / 1000)
redis.call('SET', KEYS[1], cjson.encode(rec))
return 1`)

const luaHashDigest = `
local function bless(a, b)
  for k = 1, math.min(#a, #b) do
    local x, y = string.byte(a, k), string.byte(b, k)
    if x ~= y then return x < y end
  end
  return #a < #b
end
local function hashdigest(key)
  local kv = redis.call('HGETALL', key)
  local fields, vals = {}, {}
  for i = 1, #kv, 2 do table.insert(fields, kv[i]); vals[kv[i]] = kv[i + 1] end
  table.sort(fields, bless)
  local parts = {}
  for _, f in ipairs(fields) do table.insert(parts, f .. '\0' .. vals[f] .. '\0') end
  return redis.sha1hex(table.concat(parts))
end
`

var planLoadDraft = redis.NewScript(luaHashDigest + `
local raw = redis.call('GET', KEYS[4])
if not raw then return redis.error_reply('PLAN_DRAFT_CHANGED') end
local d = cjson.decode(raw)
if d.qid ~= ARGV[1] or d.ask ~= ARGV[2] or d.path ~= ARGV[3] or d.file ~= ARGV[4] or d.build ~= ARGV[5] then
  return redis.error_reply('PLAN_DRAFT_CHANGED')
end
local active = ''
local cur = redis.call('GET', KEYS[1])
if cur then
  local c = cjson.decode(cur)
  active = c.path .. '@' .. c.commit
end
if active ~= (d.replaces or '') then return redis.error_reply('PLAN_ACTIVE_CHANGED') end
local drafter = false
for x in string.gmatch(ARGV[11], '[^,]+') do if x == d.by then drafter = true end end
if not drafter then return redis.error_reply('PLAN_NOT_APPROVED') end
local def = redis.call('HGET', KEYS[5], ARGV[2])
if not def then return redis.error_reply('PLAN_NOT_APPROVED') end
def = cjson.decode(def)
if def.from ~= d.by then return redis.error_reply('PLAN_NOT_APPROVED') end
local asked = false
for _, q in ipairs(def.questions or {}) do
  if q.id == ARGV[1] then
    local labels = {}
    for _, o in ipairs(q.options or {}) do table.insert(labels, o.label) end
    asked = q.header == ARGV[8] and q.question == ARGV[9] and table.concat(labels, '\n') == ARGV[10]
  end
end
if not asked then return redis.error_reply('PLAN_NOT_APPROVED') end
local a = redis.call('HGET', KEYS[5], ARGV[2] .. '|a|' .. ARGV[1])
if not a then return redis.error_reply('PLAN_NOT_APPROVED') end
a = cjson.decode(a)
if a.choice ~= 'yes' or a.withdrawn == true or a.by == d.by then return redis.error_reply('PLAN_NOT_APPROVED') end
local es = redis.call('XRANGE', KEYS[6], ARGV[6], ARGV[6])
if #es > 0 then
  local f = {}
  local kv = es[1][2]
  for i = 1, #kv, 2 do f[kv[i]] = kv[i + 1] end
  if f.type ~= 'reply' or f.ref ~= ARGV[2] or f.qid ~= ARGV[1] or f.typed ~= 'yes' or f.said ~= 'yes' then
    return redis.error_reply('PLAN_NOT_APPROVED')
  end
end
for i = 8, #KEYS do
  local j = 12 + (i - 8) * 4
  local kind, field, present, want = ARGV[j], ARGV[j + 1], ARGV[j + 2], ARGV[j + 3]
  local got, has = '', '1'
  if kind == 'field' then
    local v = redis.call('HGET', KEYS[i], field)
    if v then got = v else has = '0' end
  elseif kind == 'digest' then
    got = hashdigest(KEYS[i])
  elseif kind == 'last' then
    local e = redis.call('XREVRANGE', KEYS[i], '+', '-', 'COUNT', 1)
    if #e > 0 then got = e[1][1] end
  else
    return redis.error_reply('PLAN_INPUT_KIND ' .. tostring(kind))
  end
  if has ~= present or got ~= want then return redis.error_reply('PLAN_INPUT_CHANGED') end
end
local t = redis.call('TIME')
local rec = cjson.decode(ARGV[7])
rec.loaded_at = tonumber(t[1]) * 1000 + math.floor(tonumber(t[2]) / 1000)
local keep = {}
for _, id in ipairs(rec.tasks) do keep[id] = true end
for _, f in ipairs(redis.call('HKEYS', KEYS[2])) do
  if not keep[f] then redis.call('HDEL', KEYS[2], f) end
end
redis.call('SET', KEYS[1], cjson.encode(rec))
redis.call('DEL', KEYS[3], KEYS[4], KEYS[7])
return 1`)

var unplannedSort = redis.NewScript(`
local raw = redis.call('GET', KEYS[1])
if not raw then return redis.error_reply('PLAN_NONE') end
local plan = cjson.decode(raw)
local act, item, task = ARGV[1], ARGV[2], ARGV[3]
local person = ARGV[5] == '1'
if act == 'attach' or act == 'unattach' then
  local known = false
  for _, id in ipairs(plan.tasks) do if id == task then known = true end end
  if not known then return redis.error_reply('PLAN_TASK') end
end
local entry = nil
local m = redis.call('HGET', KEYS[5], 'meta')
if m then
  local mok, meta = pcall(cjson.decode, m)
  if not mok or type(meta) ~= 'table' then return redis.error_reply('PLAN_UNPLANNED_CORRUPT meta') end
  if meta.loaded_at == plan.loaded_at then
    local v = redis.call('HGET', KEYS[5], item)
    if v then
      local vok, e = pcall(cjson.decode, v)
      if not vok or type(e) ~= 'table' or (e.sort ~= nil and type(e.sort) ~= 'table') then
        return redis.error_reply('PLAN_UNPLANNED_CORRUPT ' .. item)
      end
      entry = e
    end
  end
end
if entry and not person and type(entry.sort) == 'table' and entry.sort.person == true then
  return redis.error_reply('PLAN_PERSON_SORTED')
end
local t = redis.call('TIME')
local now = tonumber(t[1]) * 1000 + math.floor(tonumber(t[2]) / 1000)
local changed = 1
if act == 'attach' or act == 'unattach' then
  local f = {}
  local old = redis.call('HGET', KEYS[2], task)
  if old then f = cjson.decode(old) end
  if type(f.attached) ~= 'table' then f.attached = {} end
  local idx = nil
  for i, a in ipairs(f.attached) do if a.item == item then idx = i end end
  if idx and not person and f.attached[idx].person == true then return redis.error_reply('PLAN_PERSON_SORTED') end
  if act == 'attach' then
    if idx then changed = 0 else
      local a = {item = item, at = now, by = ARGV[4]}
      if person then a.person = true end
      f.attached[#f.attached + 1] = a
    end
  else
    if not idx then return redis.error_reply('PLAN_NOT_DONE') end
    table.remove(f.attached, idx)
  end
  if #f.attached == 0 then f.attached = nil end
  if changed == 1 then
    f.at = now
    redis.call('HSET', KEYS[2], task, cjson.encode(f))
  end
elseif act == 'next' or act == 'unnext' then
  local found = nil
  for _, e in ipairs(redis.call('LRANGE', KEYS[4], 0, -1)) do
    local ok, d = pcall(cjson.decode, e)
    if ok and type(d) == 'table' and d.item == item then
      found = e
      if not person and d.person == true then return redis.error_reply('PLAN_PERSON_SORTED') end
    end
  end
  if act == 'next' then
    if found then changed = 0 else
      local rec = {item = item, by = ARGV[4], at = now}
      if person then rec.person = true end
      if ARGV[6] ~= '' then rec.reason = ARGV[6] end
      local pr = tonumber(ARGV[7])
      if entry then
        rec.title = entry.title
        if type(entry.pr) == 'number' and entry.pr > 0 then pr = entry.pr end
      end
      if pr > 0 then rec.pr = pr end
      redis.call('RPUSH', KEYS[4], cjson.encode(rec))
    end
  else
    if not found then return redis.error_reply('PLAN_NOT_DONE') end
    redis.call('LREM', KEYS[4], 0, found)
  end
else
  local pr = tonumber(ARGV[7])
  if pr == 0 and entry and type(entry.pr) == 'number' then pr = entry.pr end
  if pr <= 0 then return redis.error_reply('PLAN_NO_PR') end
  pr = string.format('%d', pr)
  -- The person's mark beside the PR, in the same set: it holds with no
  -- entry to carry it and goes with the set at a load (codex on 5263c3a1).
  local mark = pr .. ':person'
  if not person and redis.call('SISMEMBER', KEYS[3], mark) == 1 then
    return redis.error_reply('PLAN_PERSON_SORTED')
  end
  if act == 'ignore' then
    changed = redis.call('SADD', KEYS[3], pr)
    if person and redis.call('SADD', KEYS[3], mark) == 1 then changed = 1 end
  else
    if redis.call('SREM', KEYS[3], pr) == 0 then return redis.error_reply('PLAN_NOT_DONE') end
    redis.call('SREM', KEYS[3], mark)
  end
end
if entry and changed == 1 then
  local s = {action = act, by = ARGV[4], at = now}
  if person then s.person = true end
  if ARGV[6] ~= '' then s.reason = ARGV[6] end
  if task ~= '' then s.task = task end
  entry.sort = s
  redis.call('HSET', KEYS[5], item, cjson.encode(entry))
end
return changed`)

var unplannedPut = redis.NewScript(fenceCheck + `
local raw = redis.call('GET', KEYS[2])
if not raw then return 0 end
local ok, plan = pcall(cjson.decode, raw)
if not ok or type(plan) ~= 'table' or plan.loaded_at ~= tonumber(ARGV[2]) then return 0 end
local m = redis.call('HGET', KEYS[3], 'meta')
local same = false
if m then
  local mok, meta = pcall(cjson.decode, m)
  same = mok and type(meta) == 'table' and meta.loaded_at == tonumber(ARGV[2])
end
if not same then redis.call('DEL', KEYS[3]) end
local items = cjson.decode(ARGV[3])
local listed = {}
for _, it in ipairs(items) do listed[it.key] = true end
for _, f in ipairs(redis.call('HKEYS', KEYS[3])) do
  if f ~= 'meta' and not listed[f] then
    local vok, v = pcall(cjson.decode, redis.call('HGET', KEYS[3], f))
    local keep = vok and type(v) == 'table' and (type(v.sort) == 'table' or (ARGV[4] ~= '1' and v.source == 'off-bus'))
    if not keep then redis.call('HDEL', KEYS[3], f) end
  end
end
for _, it in ipairs(items) do
  local k = it.key
  it.key = nil
  local old = redis.call('HGET', KEYS[3], k)
  if old then
    local ook, o = pcall(cjson.decode, old)
    if ook and type(o) == 'table' and type(o.sort) == 'table' then it.sort = o.sort end
  end
  redis.call('HSET', KEYS[3], k, cjson.encode(it))
end
redis.call('HSET', KEYS[3], 'meta', cjson.encode({loaded_at = tonumber(ARGV[2]), notice = ARGV[5]}))
return 1`)
