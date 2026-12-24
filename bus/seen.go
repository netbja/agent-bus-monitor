package bus

import (
	"context"
	"errors"
	"maps"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/netbja/agent-bus-monitor/broker"
)

// {p}:seen (report-one-row §5 B, the person's decision): when the person
// opened a report notice addressed to them. A hash, notice id → "<ms>|<person>",
// the time from Redis TIME; the first opening wins; at most SeenMax fields,
// the oldest ids pruned. busmon writes it beside its local cache and never
// reads it back as the person's read state; `agentbus reports` reads it.
// Runtime (bus/keykinds.go), not in projectKinds, ignored by
// HasKeysBesidesDispatch; written only while the project's cmd stream exists,
// so a write racing a delete never revives a project.

// SeenMax caps {p}:seen.
const SeenMax = 512

// SeenKey is {p}:seen.
func SeenKey(project string) string { return project + ":seen" }

const seenKey broker.Key = "seen"

// Seen is one read receipt.
type Seen struct {
	At time.Time
	By string
}

// MarkSeen records that person opened the report notices ids.
func (b *Bus) MarkSeen(ctx context.Context, person string, ids ...string) error {
	if person == "" || strings.ContainsAny(person, "|\n") {
		return errors.New("seen: invalid person")
	}
	if len(ids) == 0 {
		return nil
	}
	for _, id := range ids {
		if !validStreamID(id) {
			return errors.New("seen: not a stream id: " + id)
		}
	}
	return broker.Retry(ctx, func() error {
		got, err := b.k.Get(ctx, broker.All(seenKey))
		if err != nil {
			return err
		}
		had := got.Found[0].Fields
		all := slices.Collect(maps.Keys(had))
		for _, id := range ids {
			if !slices.Contains(all, id) {
				all = append(all, id)
			}
		}
		slices.SortFunc(all, func(a, z string) int {
			if idLess(a, z) {
				return -1
			}
			if idLess(z, a) {
				return 1
			}
			return 0
		})
		// The cap counts every field, so the whole record is guarded.
		c := broker.Change{Guards: []broker.Guard{broker.Present(cmdKey), broker.Unchanged(seenKey, got.Found[0].Rev)}}
		for i, id := range all {
			_, old := had[id]
			switch pruned := i < len(all)-SeenMax; {
			case pruned && old:
				c.Writes = append(c.Writes, broker.Remove(seenKey, id))
			case !pruned && !old:
				c.Writes = append(c.Writes, broker.Put(seenKey, broker.T(id), broker.Join(broker.Now(), broker.T("|"+person))))
			}
		}
		if len(c.Writes) == 0 {
			return nil
		}
		_, err = b.k.Apply(ctx, c)
		var no *broker.Conflict
		if errors.As(err, &no) && no.Guard == 0 {
			return nil // the project is gone: nothing to mark
		}
		return err
	})
}

// Seen reads {p}:seen; a field it cannot parse is skipped.
func (b *Bus) Seen(ctx context.Context) (map[string]Seen, error) {
	raw, err := b.fields(ctx, seenKey)
	if err != nil {
		return nil, err
	}
	out := make(map[string]Seen, len(raw))
	for id, v := range raw {
		ms, by, ok := strings.Cut(v, "|")
		n, err := strconv.ParseInt(ms, 10, 64)
		if !ok || err != nil {
			continue
		}
		out[id] = Seen{At: time.UnixMilli(n), By: by}
	}
	return out, nil
}

// IDLess orders two stream ids numerically (`agentbus reports` compares a
// notice with a group's last-delivered id).
func IDLess(a, b string) bool { return idLess(a, b) }
