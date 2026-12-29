package bus

import (
	"context"
	"errors"
	"fmt"
	"slices"

	"github.com/redis/go-redis/v9"
)

// The project's id, its archive's reads and its delete as they were before the
// broker interface, their scripts and the Go around them, word for word but for their
// names, beside which project_broker_test.go runs the rules of today.

func oldProjectIDOf(c *redis.StringCmd) (string, error) {
	id, err := c.Result()
	switch {
	case errors.Is(err, redis.Nil):
		return "", nil
	case err != nil:
		return "", err
	case !projectIDForm.MatchString(id):
		return "", ErrMalformedProjectID
	}
	return id, nil
}

func (b oldBus) ProjectID(ctx context.Context) (string, error) {
	return oldProjectIDOf(b.r.Get(ctx, ProjectIDKey(b.project)))
}

var claimProjectID = redis.NewScript(`
if redis.call('GET', KEYS[1]) ~= ARGV[1] then return {0, ''} end
local id = redis.call('GET', KEYS[2])
if not id then
  id = ARGV[2]
  redis.call('SET', KEYS[2], id)
end
return {1, id}
`)

func (b oldBus) ClaimProjectID(ctx context.Context, token, proposed string) (string, error) {
	if !projectIDForm.MatchString(proposed) {
		return "", errors.New("invalid project id")
	}
	res, err := claimProjectID.Run(ctx, b.r, []string{DispatchKey(b.project), ProjectIDKey(b.project)}, token, proposed).Slice()
	if err != nil {
		return "", err
	}
	if len(res) != 2 || res[0] != int64(1) {
		return "", ErrNotHolder
	}
	id, _ := res[1].(string)
	if !projectIDForm.MatchString(id) {
		return "", ErrMalformedProjectID
	}
	return id, nil
}

func (b oldBus) held(ctx context.Context, token string, more func(redis.Pipeliner)) (string, error) {
	var lease, id *redis.StringCmd
	// A transaction that failed sets its error on every command.
	_, _ = b.r.TxPipelined(ctx, func(p redis.Pipeliner) error {
		lease, id = p.Get(ctx, DispatchKey(b.project)), p.Get(ctx, ProjectIDKey(b.project))
		if more != nil {
			more(p)
		}
		return nil
	})
	switch holder, err := lease.Result(); {
	case errors.Is(err, redis.Nil), err == nil && holder != token:
		return "", ErrNotHolder
	case err != nil:
		return "", err
	}
	return oldProjectIDOf(id)
}

func (b oldBus) HeldProjectID(ctx context.Context, token string) (string, error) {
	return b.held(ctx, token, nil)
}

func (b oldBus) HeldStreamAfter(ctx context.Context, token, id, kind, after string, count int64) ([]RawEntry, error) {
	if !streamKind.MatchString(kind) {
		return nil, fmt.Errorf("invalid stream kind %q", kind)
	}
	var msgs *redis.XMessageSliceCmd
	have, err := b.held(ctx, token, func(p redis.Pipeliner) {
		msgs = p.XRangeN(ctx, StreamKey(b.project, kind), rangeAfter(after), "+", count)
	})
	if err != nil {
		return nil, err
	}
	if have != id || id == "" {
		return nil, ErrOtherProject
	}
	return rawEntries(msgs)
}

var heldStreams = redis.NewScript(`
if redis.call('GET', KEYS[1]) ~= ARGV[1] then return {'lease'} end
if redis.call('GET', KEYS[2]) ~= ARGV[2] then return {'project'} end
local out, restored = {'ok'}, redis.call('EXISTS', KEYS[3]) == 1
for i = 4, #KEYS do
  local removed, ids, last = 0, {}, ''
  if redis.call('EXISTS', KEYS[i]) == 1 then
    local info, f = redis.call('XINFO', 'STREAM', KEYS[i]), {}
    for j = 1, #info, 2 do f[info[j]] = info[j + 1] end
    last = f['last-generated-id']
    removed = f['entries-added'] and f['entries-added'] - f['length'] or -1
    for _, e in ipairs(redis.call('XRANGE', KEYS[i], '-', '+')) do ids[#ids + 1] = e[1] end
  end
  if restored then last = redis.call('HGET', KEYS[3], KEYS[i]) or '' end
  out[#out + 1] = {removed, ids, last}
end
return out
`)

func (b oldBus) HeldStreams(ctx context.Context, token, id string, kinds []string) (map[string]HeldStream, error) {
	keys := []string{DispatchKey(b.project), ProjectIDKey(b.project), RestoredKey(b.project)}
	for _, k := range kinds {
		if !streamKind.MatchString(k) {
			return nil, fmt.Errorf("invalid stream kind %q", k)
		}
		keys = append(keys, StreamKey(b.project, k))
	}
	// Read-only: EVALSHA would ask for the right to write every key named.
	res, err := heldStreams.RunRO(ctx, b.r, keys, token, id).Slice()
	if err != nil {
		return nil, err
	}
	return parseHeldStreams(kinds, res)
}

func parseHeldStreams(kinds []string, res []any) (map[string]HeldStream, error) {
	if len(res) == 1 && res[0] == "lease" {
		return nil, ErrNotHolder
	}
	if len(res) == 1 && res[0] == "project" {
		return nil, ErrOtherProject
	}
	if len(res) != len(kinds)+1 {
		return nil, fmt.Errorf("%d streams asked, %d answers", len(kinds), len(res)-1)
	}
	out := make(map[string]HeldStream, len(kinds))
	for i, k := range kinds {
		row, _ := res[i+1].([]any)
		if len(row) != 3 {
			return nil, fmt.Errorf("stream %s: an answer of another form", k)
		}
		removed, ok := row[0].(int64)
		if !ok || removed < 0 {
			return nil, fmt.Errorf("stream %s: the broker gives no entries-added (Redis 7.2 or later)", k)
		}
		ids, _ := row[1].([]any)
		h := HeldStream{Removed: removed}
		h.Last, _ = row[2].(string)
		for _, v := range ids {
			s, _ := v.(string)
			h.IDs = append(h.IDs, s)
		}
		out[k] = h
	}
	return out, nil
}

func (b oldBus) StreamAfter(ctx context.Context, kind, after string, count int64) ([]RawEntry, error) {
	if !streamKind.MatchString(kind) {
		return nil, fmt.Errorf("invalid stream kind %q", kind)
	}
	return rawEntries(b.r.XRangeN(ctx, StreamKey(b.project, kind), rangeAfter(after), "+", count))
}

func rangeAfter(after string) string {
	if after == "" {
		return "-"
	}
	return "(" + after
}

func rawEntries(c *redis.XMessageSliceCmd) ([]RawEntry, error) {
	msgs, err := c.Result()
	if err != nil {
		return nil, err
	}
	out := make([]RawEntry, 0, len(msgs))
	for _, m := range msgs {
		out = append(out, RawEntry{ID: m.ID, Fields: toStringMap(m.Values)})
	}
	return out, nil
}

const quietCheck = `
local function busy(dispatch, conductor, services, fresh)
  if redis.call('EXISTS', dispatch) == 1 then return {'dispatch', ''} end
  if redis.call('EXISTS', conductor) == 1 then return {'conductor', ''} end
  if redis.call('TYPE', services).ok ~= 'hash' then return nil end
  local t = redis.call('TIME')
  local now = tonumber(t[1]) * 1000 + math.floor(tonumber(t[2]) / 1000)
  local all = redis.call('HGETALL', services)
  for i = 1, #all, 2 do
    if all[i] ~= 'installed' then
      local ok, rec = pcall(cjson.decode, all[i + 1])
      if ok and type(rec) == 'table' then
        local st, at = rec.state, tonumber(rec.at)
        if at and now - at < fresh and st ~= 'stopped' and st ~= 'failed' and st ~= 'gave-up' then
          local host = rec.host
          if type(host) ~= 'string' then host = '' end
          return {all[i], host}
        end
      end
    end
  end
  return nil
end
`

var projectQuiet = redis.NewScript(quietCheck + `
local b = busy(KEYS[1], KEYS[2], KEYS[3], tonumber(ARGV[1]))
if b then return b end
return {}
`)

var deleteIfQuiet = redis.NewScript(quietCheck + `
local b = busy(KEYS[1], KEYS[2], KEYS[3], tonumber(ARGV[1]))
if b then return {0, b[1], b[2]} end
local n = 0
for i = 1, #KEYS do n = n + redis.call('DEL', KEYS[i]) end
return {1, n}
`)

func quietKeys(project string) []string {
	return []string{DispatchKey(project), ConductorKey(project), ServicesKey(project)}
}

func (b oldBus) quietOnly(ctx context.Context) error {
	r, project := b.r, b.project
	if !ValidName(project) {
		return fmt.Errorf("invalid project %q (want %s)", project, nameRE)
	}
	res, err := projectQuiet.Run(ctx, r, quietKeys(project), ServiceFreshFor.Milliseconds()).StringSlice()
	if err != nil {
		return err
	}
	if len(res) == 2 {
		return &DeleteRefusal{What: res[0], Host: res[1]}
	}
	return nil
}

func (b oldBus) deleteIfQuiet(ctx context.Context) (int64, []string, error) {
	r, project := b.r, b.project
	keys, err := ProjectKeys(ctx, OnRedis(r), project)
	if err != nil {
		return 0, nil, err
	}
	// The id and the copy too, whatever the scan saw: one written after it would
	// pass to the next project of this name (project-lifecycle §2.6).
	all := append(quietKeys(project), ProjectIDKey(project), ProjectCopyKey(project))
	named := len(all)
	for _, k := range keys {
		if !slices.Contains(all[:named], k) {
			all = append(all, k)
		}
	}
	if beforeQuietScript != nil {
		beforeQuietScript()
	}
	res, err := deleteIfQuiet.Run(ctx, r, all, ServiceFreshFor.Milliseconds()).Slice()
	if err != nil {
		return 0, nil, fmt.Errorf("%w: %v", ErrOutcomeUnknown, err)
	}
	if len(res) == 3 {
		what, _ := res[1].(string)
		host, _ := res[2].(string)
		return 0, nil, &DeleteRefusal{What: what, Host: host}
	}
	n, _ := res[1].(int64)
	if afterQuietScript != nil {
		afterQuietScript()
	}
	left, err := ProjectKeys(ctx, OnRedis(r), project)
	if err != nil {
		return n, nil, &RescanError{Deleted: n, Err: err}
	}
	return n, left, nil
}
