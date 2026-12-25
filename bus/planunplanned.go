package bus

import (
	"context"
	"encoding/json"
	"errors"
	"sort"

	"github.com/netbja/agent-bus-monitor/broker"
)

// Unplanned work (spec docs/superpowers/specs/2026-11-27-plan-lifecycle-design.md §A3):
// work merged into the base while the plan was active that belongs to no
// task. The dispatcher's merge-queue pass writes {p}:plan:unplanned, fenced,
// for the plan it judged; the person and master sort its items (step 2b).

// PlanUnplannedKey is {p}:plan:unplanned: one field per item, pr:<n> or
// req:<task>, its JSON; and the field meta, the load it was judged for and
// the pass's notice. Dispatcher-only (ACL).
func PlanUnplannedKey(project string) string { return project + ":plan:unplanned" }

const planUnplannedKey broker.Key = "plan:unplanned"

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
	Notice   string `json:"notice"`
}

// PlanUnplanned reads the items judged for the active plan: none with no
// plan, or when the hash was judged for another load (a new load drops it).
// A corrupt item is skipped.
func (b *Bus) PlanUnplanned(ctx context.Context) (Unplanned, error) {
	got, err := b.records(ctx, []broker.Read{broker.Value(planKey), broker.All(planUnplannedKey)})
	if err != nil {
		return Unplanned{}, err
	}
	rec, ok, err := planOf(got.Found[0])
	if err != nil || !ok {
		return Unplanned{}, err
	}
	h := got.Found[1].Fields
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

// ErrUnplannedKey: an item's key is not pr:<n> or req:<task>.
var ErrUnplannedKey = errors.New("an unplanned item's key is pr:<n> or req:<task>")

// FencedPutUnplanned writes one pass's items for the plan loaded at
// loadedAt; forgeRead says the forge's merged PRs were read (else the
// previous off-bus items stay). Only the lease holder writes, and nothing when
// no plan is loaded or another load is active. A record judged for another load
// is replaced whole. An item no longer listed is dropped unless it is sorted, or
// is off-bus and the forge was not read; a listed item keeps its sort.
func (b *Bus) FencedPutUnplanned(ctx context.Context, token string, loadedAt int64, items []UnplannedItem, forgeRead bool, notice string) error {
	for _, it := range items {
		if !validAttachment(it.Key) { // the key is what plan attach attaches
			return ErrUnplannedKey
		}
	}
	meta, err := json.Marshal(unplannedMetaRec{loadedAt, notice})
	if err != nil {
		return err
	}
	return broker.Retry(ctx, func() error {
		got, err := b.k.Get(ctx, broker.Value(planKey), broker.All(planUnplannedKey))
		if err != nil {
			return err
		}
		plan, was := got.Found[0], got.Found[1]
		c := broker.Change{Guards: []broker.Guard{broker.ValueWas(planKey, plan).Reading()}}
		if p, err := broker.ParseObject(plan.Value); err != nil || p.Int("loaded_at") != loadedAt {
			return b.fenced(ctx, token, c)
		}
		old := map[string]broker.Object{}
		if m, err := broker.ParseObject(was.Fields[unplannedMeta]); err != nil || m.Int("loaded_at") != loadedAt {
			c.Writes = append(c.Writes, broker.Drop(planUnplannedKey))
		} else {
			for k, v := range was.Fields {
				if k != unplannedMeta {
					old[k], _ = broker.ParseObject(v)
				}
			}
		}
		listed := map[string]bool{}
		for _, it := range items {
			k := it.Key
			listed[k], it.Key = true, ""
			o, err := broker.ObjectOf(it)
			if err != nil {
				return err
			}
			if old[k].Obj("sort") != nil {
				o["sort"] = old[k]["sort"]
			}
			c.Writes = append(c.Writes, broker.Put(planUnplannedKey, broker.T(k), o.JSON()))
		}
		for k, o := range old {
			if kept := o.Obj("sort") != nil || !forgeRead && o.Str("source") == UnplannedOffBus; !listed[k] && !kept {
				c.Writes = append(c.Writes, broker.Remove(planUnplannedKey, k))
			}
		}
		c.Guards = append(c.Guards, broker.Unchanged(planUnplannedKey, was.Rev))
		c.Writes = append(c.Writes, broker.Put(planUnplannedKey, broker.T(unplannedMeta), broker.T(string(meta))))
		return b.fenced(ctx, token, c)
	})
}
