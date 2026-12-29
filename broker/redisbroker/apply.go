package redisbroker

import (
	"context"
	"crypto/sha1"
	"encoding/binary"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/netbja/agent-bus-monitor/broker"
	"github.com/redis/go-redis/v9"
)

// applyScript is every guarded write. KEYS is each key the change names, once.
// ARGV is the change, read in order: the number of guards, each guard, the
// number of writes, each write; a key is its index in KEYS, a text its number
// of parts, then the parts. Redis asks the right to write every key in KEYS, so
// a ReadOnly guard gives its key's name instead: Redis then checks the script's
// own reads of it (one broker, no Cluster).
//
// Redis keeps what a script wrote before an error, so nothing is written until
// everything that can fail was tried: the guards, then each written key's type,
// each Add's number, as HINCRBY reads one, and that an entry acknowledged is
// pending (the plan); only then the writes. It returns
// {"ok", time, results...} or {"guard", index of the first that failed}.
var applyScript = redis.NewScript(`
local t = redis.call('TIME')
local now = tonumber(t[1]) * 1000 + math.floor(tonumber(t[2]) / 1000)
local at = 0
local function arg() at = at + 1; return ARGV[at] end
local function num() return tonumber(arg()) end
local function guarded() local k = arg(); return KEYS[tonumber(k)] or k end
local function rev(key)
  local t = redis.call('TYPE', key).ok
  if t == 'none' then return '' end
  if t == 'stream' then
    local info, is = redis.call('XINFO', 'STREAM', key), {}
    for i = 1, #info, 2 do is[info[i]] = info[i + 1] end
    return is['last-generated-id'] .. ' ' .. is['length'] .. ' ' .. is['entries-added']
  end
  if t == 'list' then
    local all = redis.call('LRANGE', key, 0, -1)
    for i, v in ipairs(all) do all[i] = #v .. ':' .. v end
    return #all .. ' ' .. redis.sha1hex(table.concat(all))
  end
  local all, x, y = redis.call('HGETALL', key), 0, 0
  for i = 1, #all, 2 do
    local h = redis.sha1hex(#all[i] .. ':' .. all[i] .. all[i + 1])
    x = (x + tonumber(string.sub(h, 1, 12), 16)) % 2^48
    y = (y + tonumber(string.sub(h, 13, 24), 16)) % 2^48
  end
  return string.format('%d-%.0f-%.0f', #all / 2, x, y)
end
local function has(key, m)
  if redis.call('TYPE', key).ok == 'zset' then return redis.call('ZSCORE', key, m) ~= false end
  return redis.call('SISMEMBER', key, m) == 1
end
-- reader is where the reader name of key is, '' for none; state, with the ids it has pending.
local function reader(key, name)
  if redis.call('EXISTS', key) == 0 then return '' end
  for _, g in ipairs(redis.call('XINFO', 'GROUPS', key)) do
    local is = {}
    for i = 1, #g, 2 do is[g[i]] = g[i + 1] end
    if is['name'] == name then return is['last-delivered-id'] end
  end
  return ''
end
local function state(key, name)
  local at, ids = reader(key, name), {}
  if at == '' then return '' end
  for i, p in ipairs(redis.call('XPENDING', key, name, '-', '+', 2147483647)) do ids[i] = p[1] end
  return at .. ' ' .. #ids .. ' ' .. redis.sha1hex(table.concat(ids, ' '))
end
-- names is whether the keys that start with prefix are those of want, one a line.
local function names(prefix, want)
  local left, n, cursor = {}, 0, '0'
  for k in string.gmatch(want, '[^\n]+') do left[k] = true; n = n + 1 end
  repeat
    local page = redis.call('SCAN', cursor, 'MATCH', prefix .. '*', 'COUNT', 500)
    cursor = page[1]
    for _, k in ipairs(page[2]) do
      if left[k] == nil then return false end
      if left[k] then left[k] = false; n = n - 1 end
    end
  until cursor == '0'
  return n == 0
end
for i = 0, num() - 1 do
  local kind, key, field, value, left = arg(), guarded(), arg(), arg(), num()
  local ok
  if kind == 'value' then ok = redis.call('GET', key) == value and (left == 0 or redis.call('PTTL', key) >= left)
  elseif kind == 'absent' then ok = redis.call('EXISTS', key) == 0
  elseif kind == 'present' then ok = redis.call('EXISTS', key) == 1
  elseif kind == 'noexpiry' then ok = redis.call('PTTL', key) < 0
  elseif kind == 'field' then ok = redis.call('HGET', key, field) == value
  elseif kind == 'nofield' then ok = redis.call('HEXISTS', key, field) == 0
  elseif kind == 'hasfield' then ok = redis.call('HEXISTS', key, field) == 1
  elseif kind == 'unchanged' then ok = rev(key) == value
  elseif kind == 'entry' then ok = #redis.call('XRANGE', key, value, value) == 1
  elseif kind == 'reader' then ok = state(key, field) == value
  elseif kind == 'names' then ok = names(key, value)
  elseif kind == 'member' then ok = has(key, value)
  elseif kind == 'nomember' then ok = not has(key, value)
  elseif kind == 'notafter' then ok = now <= tonumber(value)
  else return redis.error_reply('BROKER_INVALID guard ' .. tostring(kind)) end
  if not ok then return {'guard', i} end
end
local function text()
  local parts = {}
  for i = 1, num() do parts[i] = {arg(), arg()} end
  return parts
end
local writes, types = {}, {}
local holds = {put = 'hash', remove = 'hash', add = 'hash', set = 'string', append = 'stream', ack = 'stream', removeentry = 'stream', empty = 'stream',
  openreader = 'stream', movereader = 'stream', dropreader = 'stream', settle = 'stream',
  addmember = 'set', removemember = 'set', push = 'list', removeitem = 'list', adddated = 'zset', removeolder = 'zset'}
local makes = {put = true, add = true, set = true, append = true, openreader = true, addmember = true, push = true, adddated = true}
for i = 1, num() do
  local w = {kind = arg(), key = KEYS[num()]}
  if w.kind == 'put' then w.field = text(); w.value = text()
  elseif w.kind == 'remove' then w.field = text()
  elseif w.kind == 'add' then w.field = text(); w.n = arg()
  elseif w.kind == 'set' then w.value = text(); w.ms = num()
  elseif w.kind == 'expire' or w.kind == 'expireifnone' or w.kind == 'removeolder' then w.ms = num()
  elseif w.kind == 'append' then
    w.max = arg(); w.age = num(); w.chain = arg() == '1'; w.entry = {}
    for j = 1, num() do w.entry[j] = {arg(), text()} end
  elseif w.kind == 'addmember' or w.kind == 'removemember' or w.kind == 'push' or w.kind == 'removeitem' or w.kind == 'adddated' or w.kind == 'removeentry' then w.value = text()
  elseif w.kind == 'openreader' or w.kind == 'movereader' or w.kind == 'dropreader' or w.kind == 'settle' then
    w.reader = arg()
    if w.kind ~= 'dropreader' then w.id = arg() end
  elseif w.kind == 'ack' then w.reader = arg(); w.id = arg()
  elseif w.kind ~= 'drop' and w.kind ~= 'empty' then return redis.error_reply('BROKER_INVALID write ' .. tostring(w.kind)) end
  local have = types[w.key] or redis.call('TYPE', w.key).ok
  local want = holds[w.kind]
  if want and have ~= 'none' and have ~= want and not w.chain then
    return redis.error_reply('WRONGTYPE ' .. w.key .. ' is a ' .. have .. ', not a ' .. want)
  end
  if w.kind == 'add' and have == 'hash' then
    local v = redis.call('HGET', w.key, w.field[1][2])
    if v and not (v == '0' or string.match(v, '^-?[1-9]%d*$') and #v <= 15) then
      return redis.error_reply('BROKER_NOTNUMBER ' .. w.key .. ' ' .. w.field[1][2])
    end
  end
  if w.kind == 'ack' and #redis.call('XPENDING', w.key, w.reader, w.id, w.id, 1) == 0 then
    return redis.error_reply('BROKER_NOTPENDING ' .. w.id .. ' is not pending with ' .. w.reader)
  end
  if w.kind == 'drop' then types[w.key] = 'none' elseif makes[w.kind] and not w.chain then types[w.key] = want end
  writes[i] = w
end
local ms = now
now = string.format('%d', ms)
local out = {'ok', now}
local function str(parts)
  local s = {}
  for i, p in ipairs(parts) do
    if p[1] == 'now' then s[i] = string.format('%d', ms + tonumber(p[2]))
    elseif p[1] == 'sec' then s[i] = string.format('%d', math.floor(ms / 1000))
    elseif p[1] == 'ref' then s[i] = out[tonumber(p[2]) + 3] else s[i] = p[2] end
  end
  return table.concat(s)
end
local function append(w)
  local f, canon, prev = {}, {}, ''
  if w.chain then
    local last = redis.call('XREVRANGE', w.key, '+', '-', 'COUNT', 1)
    if #last > 0 then
      for i = 1, #last[1][2], 2 do if last[1][2][i] == 'hash' then prev = last[1][2][i + 1] end end
    end
    canon = {prev, now}; f = {'at', now}
  end
  for _, p in ipairs(w.entry) do
    local v = str(p[2])
    f[#f + 1] = p[1]; f[#f + 1] = v; canon[#canon + 1] = v
  end
  if w.chain then
    f[#f + 1] = 'prev'; f[#f + 1] = prev
    f[#f + 1] = 'hash'; f[#f + 1] = redis.sha1hex(table.concat(canon, '\n'))
  end
  if w.max ~= '0' then return redis.call('XADD', w.key, 'MAXLEN', '~', w.max, '*', unpack(f)) end
  if w.age > 0 then return redis.call('XADD', w.key, 'MINID', string.format('%d-0', ms - w.age), '*', unpack(f)) end
  return redis.call('XADD', w.key, '*', unpack(f))
end
for i, w in ipairs(writes) do
  local res = ''
  if w.kind == 'put' then redis.call('HSET', w.key, str(w.field), str(w.value))
  elseif w.kind == 'remove' then redis.call('HDEL', w.key, str(w.field))
  elseif w.kind == 'add' then res = string.format('%d', redis.call('HINCRBY', w.key, str(w.field), w.n))
  elseif w.kind == 'set' then
    if w.ms > 0 then redis.call('SET', w.key, str(w.value), 'PX', w.ms) else redis.call('SET', w.key, str(w.value)) end
  elseif w.kind == 'drop' then redis.call('DEL', w.key)
  elseif w.kind == 'expire' then redis.call('PEXPIRE', w.key, w.ms)
  elseif w.kind == 'expireifnone' then redis.call('PEXPIRE', w.key, w.ms, 'NX')
  elseif w.kind == 'addmember' then redis.call('SADD', w.key, str(w.value))
  elseif w.kind == 'removemember' then redis.call('SREM', w.key, str(w.value))
  elseif w.kind == 'push' then redis.call('RPUSH', w.key, str(w.value))
  elseif w.kind == 'removeitem' then redis.call('LREM', w.key, 0, str(w.value))
  elseif w.kind == 'adddated' then redis.call('ZADD', w.key, 'NX', now, str(w.value))
  elseif w.kind == 'removeolder' then redis.call('ZREMRANGEBYSCORE', w.key, '-inf', ms - w.ms)
  elseif w.kind == 'removeentry' then redis.call('XDEL', w.key, str(w.value))
  elseif w.kind == 'empty' then res = string.format('%d', redis.call('XTRIM', w.key, 'MAXLEN', 0))
  elseif w.kind == 'openreader' then
    if reader(w.key, w.reader) == '' then redis.call('XGROUP', 'CREATE', w.key, w.reader, w.id, 'MKSTREAM') end
  elseif w.kind == 'movereader' then
    if reader(w.key, w.reader) ~= '' then redis.call('XGROUP', 'SETID', w.key, w.reader, w.id) end
  elseif w.kind == 'dropreader' then
    if reader(w.key, w.reader) ~= '' then redis.call('XGROUP', 'DESTROY', w.key, w.reader) end
  elseif w.kind == 'settle' then redis.call('XACK', w.key, w.reader, w.id)
  elseif w.kind == 'ack' then redis.call('XACK', w.key, w.reader, w.id)
  elseif w.kind == 'append' then
    if w.chain then
      local ok, id = pcall(append, w)
      if ok then res = id end
    else res = append(w) end
  end
  out[i + 2] = res
end
return out`)

// maxPairs keeps an entry under what Lua's unpack takes.
const maxPairs = 1000

// Apply checks the change, then runs it as one script.
func (b *Broker) Apply(ctx context.Context, c broker.Change) (broker.Applied, error) {
	return b.apply(ctx, c, nil)
}

func (b *Broker) apply(ctx context.Context, c broker.Change, ack *broker.AckRequest) (broker.Applied, error) {
	keys, args, err := b.encode(c, ack)
	if err != nil {
		return broker.Applied{}, err
	}
	if ack == nil && lone(c) {
		return b.add(ctx, c.Writes[0])
	}
	res, err := applyScript.Run(ctx, b.r, keys, args...).Slice()
	if err != nil {
		return broker.Applied{}, translate(err)
	}
	if len(res) == 2 && res[0] == "guard" {
		i, _ := res[1].(int64)
		return broker.Applied{}, &broker.Conflict{Guard: int(i)}
	}
	if len(res) < 2+len(c.Writes) || res[0] != "ok" {
		return broker.Applied{}, &broker.Error{Kind: broker.ErrFailed, Text: fmt.Sprintf("broker: unexpected answer %v", res)}
	}
	ms, err := strconv.ParseInt(fmt.Sprint(res[1]), 10, 64)
	if err != nil {
		return broker.Applied{}, &broker.Error{Kind: broker.ErrFailed, Text: "broker: unexpected time: " + err.Error()}
	}
	out := broker.Applied{Time: time.UnixMilli(ms), Results: make([]string, len(c.Writes))}
	for i := range c.Writes {
		out.Results[i] = fmt.Sprint(res[i+2])
	}
	return out, nil
}

// lone is whether c is one entry added to a journal that keeps all, and nothing
// else: the plain XADD, which a reviewer's user may do on its outbox. No script
// is allowed to it.
func lone(c broker.Change) bool {
	if len(c.Guards) != 0 || len(c.Writes) != 1 || c.Writes[0].Kind != broker.WriteAppend {
		return false
	}
	w := c.Writes[0]
	for _, p := range w.Entry {
		for _, part := range p.Value {
			if part.Kind != broker.PartText {
				return false
			}
		}
	}
	return w.Append.Keep == broker.KeepAll && !w.Append.Chain
}

// add does the write of a lone change. Its time is the broker's, not the id's, which
// is ahead of it when the clock went back. It is asked just before, so an error leaves
// nothing written: a reviewer's user has no MULTI.
func (b *Broker) add(ctx context.Context, w broker.Write) (broker.Applied, error) {
	var values []any
	for _, p := range w.Entry {
		values = append(values, p.Name, plain(p.Value))
	}
	at, err := b.r.Time(ctx).Result()
	if err != nil {
		return broker.Applied{}, translate(err)
	}
	id, err := b.r.XAdd(ctx, &redis.XAddArgs{Stream: b.key(w.Key), Values: values}).Result()
	if err != nil {
		return broker.Applied{}, translate(err)
	}
	return broker.Applied{Time: at.Truncate(time.Millisecond), Results: []string{id}}, nil
}

func plain(t broker.Text) string {
	var s strings.Builder
	for _, p := range t {
		s.WriteString(p.Text)
	}
	return s.String()
}

// encode is c as applyScript reads it.
func (b *Broker) encode(c broker.Change, ack *broker.AckRequest) (keys []string, args []any, err error) {
	if err := c.Check(); err != nil {
		return nil, nil, err
	}
	index := map[broker.Key]int{}
	key := func(k broker.Key) int {
		if k == "" {
			return 0 // NotAfter names no key
		}
		if index[k] == 0 {
			keys = append(keys, b.key(k))
			index[k] = len(keys)
		}
		return index[k]
	}
	text := func(t broker.Text) {
		args = append(args, len(t))
		for _, p := range t {
			switch p.Kind {
			case broker.PartNow:
				args = append(args, "now", p.Add)
			case broker.PartSeconds:
				args = append(args, "sec", "")
			case broker.PartRef:
				args = append(args, "ref", p.Ref)
			default:
				args = append(args, "", p.Text)
			}
		}
	}
	args = append(args, len(c.Guards))
	for _, g := range c.Guards {
		value := g.Value
		if g.Kind == broker.GuardNotAfter {
			value = strconv.FormatInt(g.Time.UnixMilli(), 10)
		}
		if g.Kind == broker.GuardNames && value != "" {
			value = b.key("") + strings.ReplaceAll(value, "\n", "\n"+b.key(""))
		}
		var k any
		if g.ReadOnly {
			k = b.key(g.Key)
		} else {
			k = key(g.Key)
		}
		args = append(args, string(g.Kind), k, g.Field, value, g.Left.Milliseconds())
	}
	n := len(c.Writes)
	if ack != nil {
		n++
	}
	args = append(args, n)
	for i, w := range c.Writes {
		args = append(args, string(w.Kind), key(w.Key))
		switch w.Kind {
		case broker.WritePut:
			text(w.Field)
			text(w.Value)
		case broker.WriteRemove:
			text(w.Field)
		case broker.WriteAdd:
			text(w.Field)
			args = append(args, w.N)
		case broker.WriteSet:
			text(w.Value)
			args = append(args, w.Expiry.Milliseconds())
		case broker.WriteAddMember, broker.WriteRemoveMember, broker.WritePush, broker.WriteRemoveItem, broker.WriteAddDated, broker.WriteRemoveEntry:
			text(w.Value)
		case broker.WriteOpenReader, broker.WriteMoveReader, broker.WriteDropReader, broker.WriteSettle:
			args = append(args, w.Field[0].Text)
			if w.Kind != broker.WriteDropReader {
				args = append(args, w.Value[0].Text)
			}
		case broker.WriteExpire, broker.WriteExpireIfNone, broker.WriteRemoveOlder:
			args = append(args, w.Expiry.Milliseconds())
		case broker.WriteAppend:
			most, ok := retention[w.Append.Keep]
			if !ok || len(w.Entry) > maxPairs {
				return nil, nil, invalid("write %d: retention %q, %d fields", i, w.Append.Keep, len(w.Entry))
			}
			chain := 0
			if w.Append.Chain {
				chain = 1
			}
			args = append(args, int64(most)+w.Append.Last, w.Append.For.Milliseconds(), chain, len(w.Entry))
			for _, p := range w.Entry {
				args = append(args, p.Name)
				text(p.Value)
			}
		}
	}
	if ack != nil {
		args = append(args, "ack", key(ack.Journal), ack.Reader, ack.ID)
	}
	return keys, args, nil
}

// listRev is a list's Rev, the same as the script's rev: how many items, and the
// SHA-1 of them all, each after its length.
func listRev(items []string) broker.Rev {
	if len(items) == 0 {
		return ""
	}
	h := sha1.New()
	for _, v := range items {
		fmt.Fprintf(h, "%d:%s", len(v), v)
	}
	return broker.Rev(fmt.Sprintf("%d %x", len(items), h.Sum(nil)))
}

// mapRev is a map's Rev, the same as the script's rev: how many fields, and two
// sums over the fields of 48 bits of each one's SHA-1. A sum needs no order,
// and Redis gives a hash's fields in none; sorting them in Lua took most of the
// guard's time. It tells an accidental change, not a forged one: whoever could
// forge it can already write the record.
func mapRev(m map[string]string) broker.Rev {
	if len(m) == 0 {
		return "" // no record: a map has a field at least
	}
	const mask = 1<<48 - 1
	var x, y uint64
	for n, v := range m {
		h := sha1.Sum([]byte(strconv.Itoa(len(n)) + ":" + n + v))
		x = (x + binary.BigEndian.Uint64(h[0:8])>>16) & mask
		y = (y + binary.BigEndian.Uint64(h[6:14])>>16) & mask
	}
	return broker.Rev(fmt.Sprintf("%d-%d-%d", len(m), x, y))
}
