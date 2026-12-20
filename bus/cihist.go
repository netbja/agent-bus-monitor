package bus

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"
	"unicode"

	"github.com/redis/go-redis/v9"
)

// The CI history (claude-bp §6): {p}:cihist, one field per head whose
// checks finished, {pr, author, red|green, failing checks, at}. The
// merge-queue pass's CI loop writes it under the dispatch lease; agentbus
// mine reads it, and model-follow step 7 reads the same record (the two
// specs build one). A head keeps its first finished result: a re-run that
// turns green does not erase the red the mining counts.

// CIHistKey is the history: a hash, field = head, plus ciHistSeqField.
func CIHistKey(project string) string { return project + ":cihist" }

// ciHistMax caps the entries; past it the oldest tenth goes in one sweep
// (a variable so a test can lower it).
var ciHistMax = 2000

// ciHistSeqField orders the entries; never a head (heads are lower hex).
const ciHistSeqField = "seq"

// ciHistMaxFailing and ciHistNameRunes bound what forge text an entry keeps.
const (
	ciHistMaxFailing = 20
	ciHistNameRunes  = 200
)

// CIHistEntry is one head's finished checks. At is Redis TIME in ms, N the
// write order; both are set by the script.
type CIHistEntry struct {
	Head    string   `json:"-"`
	PR      int      `json:"pr"`
	Author  string   `json:"author"`
	Red     bool     `json:"-"`
	Result  string   `json:"result"` // red | green, as stored
	Failing []string `json:"failing,omitempty"`
	At      int64    `json:"at"`
	N       int64    `json:"n"`
}

func (e CIHistEntry) check() error {
	if !ValidHead(e.Head) || e.PR <= 0 || !ValidName(e.Author) {
		return fmt.Errorf("ci history: invalid head, PR or author")
	}
	if e.Red != (len(e.Failing) > 0) {
		return errors.New("ci history: a red head names its failing checks, a green one none")
	}
	if len(e.Failing) > ciHistMaxFailing {
		return fmt.Errorf("ci history: more than %d failing checks", ciHistMaxFailing)
	}
	for _, name := range e.Failing {
		if name == "" || strings.IndexFunc(name, unicode.IsControl) >= 0 {
			return errors.New("ci history: an empty check name, or one with a control character")
		}
		if err := ValidateText(name, ciHistNameRunes); err != nil {
			return fmt.Errorf("ci history: a check name: %w", err)
		}
	}
	return nil
}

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

// FencedCIHistPut records each entry whose head has none yet, under the
// dispatch lease, and sweeps the oldest past the cap. A malformed entry
// refuses the whole batch before any write. It returns how many it wrote.
func (b *Bus) FencedCIHistPut(ctx context.Context, token string, es []CIHistEntry) (int, error) {
	args := []any{token, ciHistMax}
	for _, e := range es {
		if err := e.check(); err != nil {
			return 0, err
		}
		e.Result = "green"
		if e.Red {
			e.Result = "red"
		}
		e.At, e.N = 0, 0
		raw, err := json.Marshal(e)
		if err != nil {
			return 0, err
		}
		args = append(args, e.Head, string(raw))
	}
	if len(es) == 0 {
		return 0, nil
	}
	n, err := ciHistPut.Run(ctx, b.r, []string{DispatchKey(b.project), CIHistKey(b.project)}, args...).Int()
	if err != nil {
		return 0, err
	}
	switch {
	case n == -1:
		return 0, ErrNotHolder
	case n < 0:
		return 0, errors.New("ci history keys have unexpected Redis types")
	}
	return n, nil
}

// CIHist is every well-formed entry, oldest first; a malformed field is
// skipped (an older or foreign writer), never an error.
func (b *Bus) CIHist(ctx context.Context) ([]CIHistEntry, error) {
	raw, err := b.r.HGetAll(ctx, CIHistKey(b.project)).Result()
	if err != nil {
		return nil, err
	}
	out := make([]CIHistEntry, 0, len(raw))
	for head, v := range raw {
		if !ValidHead(head) {
			continue
		}
		var e CIHistEntry
		if json.Unmarshal([]byte(v), &e) != nil || (e.Result != "red" && e.Result != "green") {
			continue
		}
		e.Head, e.Red = head, e.Result == "red"
		if e.check() != nil {
			continue
		}
		out = append(out, e)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].N < out[j].N })
	return out, nil
}
