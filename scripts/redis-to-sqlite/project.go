package main

import (
	"fmt"
	"maps"
	"reflect"
	"slices"
	"strings"
	"time"

	"github.com/netbja/agent-bus-monitor/broker"
)

// project is all its records, by key.
type project map[broker.Key]*record

// record is one, in the terms both brokers have. Times are ms since the epoch.
type record struct {
	kind    broker.Type
	expires int64 // 0: never
	value   string
	fields  map[string]string // a map's; a set's members, with no value; a dated set's, with their time
	items   []string          // a list's
	entries []entry           // a journal's, the oldest first
	last    id                // its last id, its entry removed or not
	added   int64             // how many entries it ever had
	gone    id                // the highest id deleted by name (XDEL)
	readers map[string]id     // the last entry handed to each
	pending []pending
}

type id struct{ ms, n int64 }

type entry struct {
	id     id
	fields map[string]string
}

// pending is an entry handed to a reader that did not confirm it.
type pending struct {
	reader, consumer string
	id               id
	attempt          int64
	since            int64 // Redis gives how long ago: two reads differ by a little
}

func (p project) count() string {
	entries, waiting := 0, 0
	for _, r := range p {
		entries += len(r.entries)
		waiting += len(r.pending)
	}
	return fmt.Sprintf("%d records, %d journal entries, %d not confirmed", len(p), entries, waiting)
}

// differences are the keys whose records are not the same, sorted, but for those
// whose time ran out between the two reads.
func differences(a, b project) []string {
	now := time.Now().UnixMilli()
	var out []string
	keys := maps.Clone(a)
	maps.Copy(keys, b)
	for k := range keys {
		x, y := a[k], b[k]
		if (x == nil || y == nil) && keys[k].expires != 0 && keys[k].expires <= now {
			continue
		}
		if x == nil || y == nil || !same(*x, *y) {
			out = append(out, string(k))
		}
	}
	slices.Sort(out)
	return out
}

func same(a, b record) bool {
	near := func(x, y pending) bool {
		d := x.since - y.since
		x.since, y.since = 0, 0
		return x == y && max(d, -d) < 1000
	}
	ok := slices.EqualFunc(a.pending, b.pending, near)
	a.pending, b.pending = nil, nil
	return ok && reflect.DeepEqual(a, b)
}

func list(keys []string) string {
	const most = 10
	if n := len(keys) - most; n > 0 {
		return fmt.Sprintf("%s and %d more", strings.Join(keys[:most], ", "), n)
	}
	return strings.Join(keys, ", ")
}
