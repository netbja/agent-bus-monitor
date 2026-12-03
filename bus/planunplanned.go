package bus

import (
	"context"
	"encoding/json"
	"errors"
	"sort"

	"github.com/redis/go-redis/v9"
)

// Unplanned work (spec docs/superpowers/specs/2026-11-27-plan-lifecycle-design.md §A3):
// work merged into the base while the plan was active that belongs to no
// task. The dispatcher's merge-queue pass writes {p}:plan:unplanned, fenced,
// for the plan it judged; the person and master sort its items (step 2b).

// PlanUnplannedKey is {p}:plan:unplanned: one field per item, pr:<n> or
// req:<task>, its JSON; and the field meta, the load it was judged for and
// the pass's notice. Dispatcher-only (ACL).
func PlanUnplannedKey(project string) string { return project + ":plan:unplanned" }

// unplannedMeta is the hash's own field.
const unplannedMeta = "meta"

// Where an unplanned item comes from.
const (
	UnplannedOffBus  = "off-bus" // a PR merged into the base that no request references
	UnplannedRequest = "request" // a request closed on merge that no task links
)

// UnplannedItem is one item. Times are Unix ms.
type UnplannedItem struct {
	Key      string         `json:"key,omitempty"` // pr:<n> or req:<task>; the field, not stored in the value
	Source   string         `json:"source"`
	PR       int            `json:"pr,omitempty"`
	Task     string         `json:"task,omitempty"`
	Title    string         `json:"title,omitempty"`
	Head     string         `json:"head,omitempty"`
	URL      string         `json:"url,omitempty"`
	MergedAt int64          `json:"merged_at,omitempty"`
	Sort     *UnplannedSort `json:"sort,omitempty"` // step 2b: who sorted it, and how
}

// UnplannedSort is a sort's record (§A3, Q4): the action, who and whether it
// was the person, when (Redis TIME) and why.
type UnplannedSort struct {
	Action string `json:"action"`         // a Sort* constant
	Task   string `json:"task,omitempty"` // attach and unattach: the task
	By     string `json:"by"`
	Person bool   `json:"person,omitempty"`
	At     int64  `json:"at"`
	Reason string `json:"reason,omitempty"`
}

// Unplanned is the hash as read for the active plan.
type Unplanned struct {
	Items  []UnplannedItem // by key
	Notice string          // the last pass's notice ("off-bus PRs not read: …"), "" none
}

type unplannedMetaRec struct {
	LoadedAt int64  `json:"loaded_at"`
	Notice   string `json:"notice,omitempty"`
}

// PlanUnplanned reads the items judged for the active plan: none with no
// plan, or when the hash was judged for another load (a new load drops it).
// A corrupt item is skipped.
func (b *Bus) PlanUnplanned(ctx context.Context) (Unplanned, error) {
	rec, ok, err := b.Plan(ctx)
	if err != nil || !ok {
		return Unplanned{}, err
	}
	h, err := b.r.HGetAll(ctx, PlanUnplannedKey(b.project)).Result()
	if err != nil {
		return Unplanned{}, err
	}
	var meta unplannedMetaRec
	if json.Unmarshal([]byte(h[unplannedMeta]), &meta) != nil || meta.LoadedAt != rec.LoadedAt {
		return Unplanned{}, nil
	}
	out := Unplanned{Notice: meta.Notice}
	for k, v := range h {
		if k == unplannedMeta {
			continue
		}
		var it UnplannedItem
		if json.Unmarshal([]byte(v), &it) != nil {
			continue
		}
		it.Key = k
		out.Items = append(out.Items, it)
	}
	sort.Slice(out.Items, func(i, j int) bool { return out.Items[i].Key < out.Items[j].Key })
	return out, nil
}

// unplannedPut: KEYS[1] the dispatch lease, KEYS[2] the plan, KEYS[3] the
// hash. ARGV[1] token, ARGV[2] the load judged (loaded_at), ARGV[3] the
// items (a JSON list, each with its key), ARGV[4] "1" when the forge was
// read this pass, ARGV[5] the notice. Nothing is written when no plan is
// loaded or another load is active. A hash judged for another load is
// replaced whole. An item no longer listed is dropped unless it is sorted, or
// it is off-bus and the forge was not read; a listed item keeps its sort.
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

// ErrUnplannedKey: an item's key is not pr:<n> or req:<task>.
var ErrUnplannedKey = errors.New("an unplanned item's key is pr:<n> or req:<task>")

// FencedPutUnplanned writes one pass's items for the plan loaded at
// loadedAt; forgeRead says the forge's merged PRs were read (else the
// previous off-bus items stay). Only the lease holder writes.
func (b *Bus) FencedPutUnplanned(ctx context.Context, token string, loadedAt int64, items []UnplannedItem, forgeRead bool, notice string) error {
	if items == nil {
		items = []UnplannedItem{}
	}
	for _, it := range items {
		if !validAttachment(it.Key) { // the key is what plan attach attaches
			return ErrUnplannedKey
		}
	}
	js, err := json.Marshal(items)
	if err != nil {
		return err
	}
	read := "0"
	if forgeRead {
		read = "1"
	}
	return notHolder(unplannedPut.Run(ctx, b.r, []string{DispatchKey(b.project), PlanKey(b.project), PlanUnplannedKey(b.project)},
		token, loadedAt, string(js), read, notice).Err())
}
