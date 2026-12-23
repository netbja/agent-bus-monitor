package bus

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"

	"github.com/redis/go-redis/v9"
)

// RestoredKey is {p}:restored: a project restored from a backup, when (at, the
// broker's clock in seconds) and the last id each of its streams had given,
// by the stream's key. Another project may have had the name on this broker
// since the backup: an archive's entry past that end is not proved to be this
// one's (HeldStreams). It goes with the project's keys.
func RestoredKey(project string) string { return project + ":restored" }

// restoreProject: KEYS = dispatch lease, conductor lease, the project's id,
// its restored mark (RestoredKey), the nd keys --force deletes, then the keys
// to restore; ARGV = nd, the id
// proposed (empty = none), then one DUMP payload per key to restore. One
// script, so nothing interleaves: both leases absent; none of the archive's
// keys present unless --force deletes it (checked before any delete); each
// forced key DUMPed with its PTTL, then deleted; each archive key RESTOREd (no
// REPLACE) under pcall. On any error it deletes every key it wrote and puts
// back every key it deleted (REPLACE, its TTL kept; one a millisecond from
// expiring gets 1 ms, never none): the project is exactly as it was
// (foureyes). A put-back that fails is named in the error. A malformed id
// after the restore is such an error (project-lifecycle §2.5); a project
// restored with none gets the one proposed. The mark is written last: one the
// keys hold, of an earlier restore, stays.
var restoreProject = redis.NewScript(`
if redis.call('EXISTS', KEYS[1]) == 1 then return redis.error_reply('the dispatch lease is held: the project is live') end
if redis.call('EXISTS', KEYS[2]) == 1 then return redis.error_reply('the conductor lease is held: the project is live') end
local nd = tonumber(ARGV[1])
local forced = {}
for i = 1, nd do forced[KEYS[4 + i]] = true end
local first = 5 + nd
for i = first, #KEYS do
  if not forced[KEYS[i]] and redis.call('EXISTS', KEYS[i]) == 1 then
    return redis.error_reply('key exists: ' .. KEYS[i])
  end
end
local saved = {}
for i = 1, nd do
  local k = KEYS[4 + i]
  local payload = redis.call('DUMP', k)
  if payload then
    table.insert(saved, {k, payload, redis.call('PTTL', k)})
    redis.call('DEL', k)
  end
end
local written = {}
local function undo(msg)
  for _, k in ipairs(written) do redis.call('DEL', k) end
  local lost = {}
  for _, s in ipairs(saved) do
    local ttl = s[3]
    if ttl < 0 then ttl = 0 elseif ttl == 0 then ttl = 1 end
    local back = redis.pcall('RESTORE', s[1], ttl, s[2], 'REPLACE')
    if type(back) == 'table' and back.err then table.insert(lost, s[1]) end
  end
  if #lost > 0 then msg = msg .. '; NOT put back: ' .. table.concat(lost, ' ') end
  return redis.error_reply(msg)
end
for i = first, #KEYS do
  local r = redis.pcall('RESTORE', KEYS[i], 0, ARGV[3 + i - first])
  if type(r) == 'table' and r.err then return undo('restore ' .. KEYS[i] .. ': ' .. r.err) end
  table.insert(written, KEYS[i])
end
if #written == 0 then return {0, ''} end
local id = redis.pcall('GET', KEYS[3])
if not id then
  id = ARGV[2]
  if id ~= '' then redis.call('SET', KEYS[3], id) end
elseif type(id) == 'table' or #id ~= 32 or string.find(id, '[^0-9a-f]') then
  return undo("the archive's project id is malformed")
end
if redis.call('EXISTS', KEYS[4]) == 0 then
  redis.call('HSET', KEYS[4], 'at', redis.call('TIME')[1])
  for _, k in ipairs(written) do
    if redis.call('TYPE', k).ok == 'stream' then
      local info = redis.call('XINFO', 'STREAM', k)
      for j = 1, #info, 2 do
        if info[j] == 'last-generated-id' then redis.call('HSET', KEYS[4], k, info[j + 1]) end
      end
    end
  end
end
return {#written, id}`)

// RestoreProject writes keys (their DUMP payloads) into project in one
// script (backup spec, "All or nothing, per project"): refused while its
// dispatch or conductor lease is held, or when one of keys exists and is not
// in del; the keys in del (--force's, read by the caller) saved and deleted;
// then each RESTOREd. On any error every key it wrote is deleted and every
// key of del put back: the project is exactly as it was. Every key must be
// project's (the exact "project:" prefix), checked before the broker is
// touched. It returns how many of keys it wrote and the project's id: the one
// keys hold, a malformed one an error, else propose ("" = none), written with
// them. With no key written the project gets none. Where its streams end is
// kept with them (RestoredKey).
func RestoreProject(ctx context.Context, r *redis.Client, project string, keys []DumpedKey, del []string, propose string) (int, string, error) {
	if !ValidName(project) {
		return 0, "", fmt.Errorf("invalid project %q", project)
	}
	if propose != "" && !projectIDForm.MatchString(propose) {
		return 0, "", errors.New("invalid project id")
	}
	prefix := project + ":"
	for _, k := range del {
		if !strings.HasPrefix(k, prefix) {
			return 0, "", fmt.Errorf("refused: %s is not a key of %s", k, project)
		}
	}
	for _, k := range keys {
		if !strings.HasPrefix(k.Key, prefix) {
			return 0, "", fmt.Errorf("refused: %s is not a key of %s", k.Key, project)
		}
	}
	if len(keys) == 0 && len(del) == 0 {
		return 0, "", nil
	}
	ks := append([]string{DispatchKey(project), ConductorKey(project), ProjectIDKey(project), RestoredKey(project)}, del...)
	args := []any{strconv.Itoa(len(del)), propose}
	for _, k := range keys {
		ks = append(ks, k.Key)
		args = append(args, string(k.Dump))
	}
	res, err := restoreProject.Run(ctx, r, ks, args...).Slice()
	if err != nil {
		return 0, "", fmt.Errorf("restore %s: %w", project, err)
	}
	if len(res) != 2 {
		return 0, "", fmt.Errorf("restore %s: an answer of another form", project)
	}
	n, _ := res[0].(int64)
	id, _ := res[1].(string)
	return int(n), id, nil
}
