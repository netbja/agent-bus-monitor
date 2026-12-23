package bus

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"regexp"

	"github.com/redis/go-redis/v9"
)

// A project's identity (project-lifecycle §2.1): {p}:project-id names the
// project on its broker, and what a disk keeps for it follows. It is drawn at
// random, claimed once by the dispatcher under its lease, or written with a
// backup's keys by a restore, never replaced, and deleted with the project's
// keys.

// ProjectIDKey is {p}:project-id.
func ProjectIDKey(project string) string { return project + ":project-id" }

// projectIDForm is a project's id: 16 random bytes in hex. It becomes a
// directory's name, so its form is checked at every read.
var projectIDForm = regexp.MustCompile(`^[0-9a-f]{32}$`)

// ErrMalformedProjectID: {p}:project-id holds a value no dispatcher claims.
// The value is never repeated.
var ErrMalformedProjectID = errors.New("the project's id on the broker is malformed")

// ErrOtherProject: the project under this name is not, or no longer, the one
// the caller names.
var ErrOtherProject = errors.New("the project's id on the broker is another one")

// ProjectID is the project's id: "" when the dispatcher has claimed none.
func (b *Bus) ProjectID(ctx context.Context) (string, error) {
	return projectIDOf(b.r.Get(ctx, ProjectIDKey(b.project)))
}

func projectIDOf(c *redis.StringCmd) (string, error) {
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

// ValidProjectID reports a project id's form: checked before it is a path.
func ValidProjectID(id string) bool { return projectIDForm.MatchString(id) }

// NewProjectID draws an id for a project that has none.
func NewProjectID() string {
	var raw [16]byte
	rand.Read(raw[:]) // never fails (crypto/rand)
	return hex.EncodeToString(raw[:])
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

// ClaimProjectID gives the project its id while token holds the dispatch
// lease: proposed when it has none, else the one it has, which is what the
// caller must use.
func (b *Bus) ClaimProjectID(ctx context.Context, token, proposed string) (string, error) {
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

// held reads the lease and the project's id at once with what more queues:
// ErrNotHolder when token does not hold the lease. more's commands carry
// their own errors.
func (b *Bus) held(ctx context.Context, token string, more func(redis.Pipeliner)) (string, error) {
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
	return projectIDOf(id)
}

// HeldProjectID is the project's id read at once with the lease: ErrNotHolder
// when token does not hold it.
func (b *Bus) HeldProjectID(ctx context.Context, token string) (string, error) {
	return b.held(ctx, token, nil)
}

// HeldStreamAfter is StreamAfter read at once with the lease and the id: it
// gives no entry unless token holds the lease of project id (§2.2 step 5).
func (b *Bus) HeldStreamAfter(ctx context.Context, token, id, kind, after string, count int64) ([]RawEntry, error) {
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

// HeldStream is what the broker holds of one stream: its live ids, oldest
// first, how many entries it removed (trimmed or deleted) since the stream
// was made, and the last id it gave ("" for a stream that does not exist). Of
// a project restored from a backup, Last is what it was then (RestoredKey).
type HeldStream struct {
	IDs     []string
	Removed int64
	Last    string
}

// heldStreams: KEYS = the lease, the id, the restored mark, then the streams;
// ARGV = the token,
// the id. Ids alone: the bodies would be megabytes. A server that gives no
// entries-added is -1.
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

// HeldStreams reads kinds' streams, the lease and the id in one script, so
// no trim, delete or new project falls between two of its reads (§2.3). A
// stream that does not exist holds nothing and lost nothing.
func (b *Bus) HeldStreams(ctx context.Context, token, id string, kinds []string) (map[string]HeldStream, error) {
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
