package bus

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/netbja/agent-bus-monitor/broker"
)

// What the rules on small records share.

// record is the record of b's project that a key function (DrainYesKey…) names.
func (b *Bus) record(key string) broker.Key {
	return broker.Key(strings.TrimPrefix(key, b.project+":"))
}

// fields is the whole map k, empty when there is none.
func (b *Bus) fields(ctx context.Context, k broker.Key) (map[string]string, error) {
	return allOf(ctx, b.k, k)
}

func allOf(ctx context.Context, from broker.Broker, k broker.Key) (map[string]string, error) {
	got, err := from.Get(ctx, broker.All(k))
	if err != nil {
		return nil, err
	}
	return got.Found[0].Fields, nil
}

// drop deletes the record k.
func (b *Bus) drop(ctx context.Context, k broker.Key) error {
	_, err := b.k.Apply(ctx, broker.Change{Writes: []broker.Write{broker.Drop(k)}})
	return err
}

// removeField removes field f of the map k; false when it had none.
func (b *Bus) removeField(ctx context.Context, k broker.Key, f string) (had bool, err error) {
	err = broker.Retry(ctx, func() error {
		got, err := b.k.Get(ctx, broker.Fields(k, f))
		if err != nil {
			return err
		}
		var v string
		if v, had = got.Found[0].Fields[f]; !had {
			return nil
		}
		_, err = b.k.Apply(ctx, broker.Change{Guards: []broker.Guard{broker.FieldIs(k, f, v)}, Writes: []broker.Write{broker.Remove(k, f)}})
		return err
	})
	return had && err == nil, err
}

// stamped is v as JSON, its member at the broker's time when it writes.
func stamped(v any) (broker.Object, error) {
	o, err := broker.ObjectOf(v)
	if err != nil {
		return nil, err
	}
	o["at"] = broker.Now()
	return o, nil
}

// records is what a Get of reads finds, for a reader that needs no single
// instant: an observer, who may read one record at a time, gets them one by one.
func (b *Bus) records(ctx context.Context, reads []broker.Read) (broker.Snapshot, error) {
	got, err := b.k.Get(ctx, reads...)
	if !errors.Is(err, broker.ErrDenied) || len(reads) < 2 {
		return got, err
	}
	got = broker.Snapshot{}
	for _, r := range reads {
		one, err := b.k.Get(ctx, r)
		if err != nil {
			return broker.Snapshot{}, err
		}
		got.Time, got.Found = one.Time, append(got.Found, one.Found...)
	}
	return got, nil
}

// readRows is the map k, each field's JSON read as a V; a malformed one is left out.
func readRows[V any](ctx context.Context, b *Bus, k broker.Key) (map[string]V, error) {
	raw, err := b.fields(ctx, k)
	if err != nil {
		return nil, err
	}
	return parseRows[V](raw), nil
}

func parseRows[V any](raw map[string]string) map[string]V {
	out := make(map[string]V, len(raw))
	for f, s := range raw {
		var v V
		if json.Unmarshal([]byte(s), &v) == nil {
			out[f] = v
		}
	}
	return out
}

// putRows writes each of from as JSON in its field of the map k.
func putRows[V any](k broker.Key, from map[string]V) ([]broker.Write, error) {
	out := make([]broker.Write, 0, len(from)+1)
	for f, v := range from {
		raw, err := json.Marshal(v)
		if err != nil {
			return nil, err
		}
		out = append(out, broker.Put(k, broker.T(f), broker.T(string(raw))))
	}
	return out, nil
}

// decoded is raw's JSON object, its numbers as written (isNumber); nil, a map of
// nothing, when it is none.
func decoded(raw string) map[string]any {
	var m map[string]any
	d := json.NewDecoder(strings.NewReader(raw))
	d.UseNumber()
	if !json.Valid([]byte(raw)) || d.Decode(&m) != nil {
		return nil
	}
	return m
}

// isNumber is whether v, a member of decoded, is exactly n: a float64 takes two
// neighbours past 2^53 for one.
func isNumber[N int | int64 | uint64](v any, n N) bool { return v == json.Number(fmt.Sprint(n)) }

// setRow puts v as JSON in field f of the map k.
func setRow[V any](ctx context.Context, b *Bus, k broker.Key, f string, v V) error {
	w, err := putRows(k, map[string]V{f: v})
	if err != nil {
		return err
	}
	_, err = b.k.Apply(ctx, broker.Change{Writes: w})
	return err
}

// fenced applies c while token holds the dispatch lease, ErrNotHolder when it
// does not. The lease is the change's first guard: c's own are numbered from 1.
func (b *Bus) fenced(ctx context.Context, token string, c broker.Change) error {
	_, err := b.fencedDone(ctx, token, c)
	return err
}

// fencedDone is fenced, with what the change did.
func (b *Bus) fencedDone(ctx context.Context, token string, c broker.Change) (broker.Applied, error) {
	return b.leased(ctx, dispatchKey, token, c)
}

// leased applies c while token holds lease, as fenced does.
func (b *Bus) leased(ctx context.Context, lease broker.Key, token string, c broker.Change) (broker.Applied, error) {
	c.Guards = append([]broker.Guard{broker.ValueIs(lease, token)}, c.Guards...)
	done, err := b.k.Apply(ctx, c)
	if failed(err, 0) {
		return done, ErrNotHolder
	}
	return done, err
}

// leaseIs reports whether token holds the lease as read. No lease is nobody's, an
// empty token's neither: a rule that writes nothing has no guard to say so.
func leaseIs(lease broker.Found, token string) bool { return lease.Exists && lease.Value == token }

// value is the value record k.
func (b *Bus) value(ctx context.Context, k broker.Key) (broker.Found, error) {
	got, err := b.k.Get(ctx, broker.Value(k))
	if err != nil {
		return broker.Found{}, err
	}
	return got.Found[0], nil
}

// acquire takes lease as token for ttl; false when somebody has it.
func (b *Bus) acquire(ctx context.Context, lease broker.Key, token string, ttl time.Duration) (bool, error) {
	_, err := b.k.Apply(ctx, broker.Change{Guards: []broker.Guard{broker.Absent(lease)}, Writes: []broker.Write{broker.Set(lease, broker.T(token), ttl)}})
	if errors.Is(err, broker.ErrConflict) {
		return false, nil
	}
	return err == nil, err
}

// renew gives token's lease its whole ttl again; false when token lost it.
func (b *Bus) renew(ctx context.Context, lease broker.Key, token string, ttl time.Duration) (bool, error) {
	return b.ifHeld(ctx, lease, token, broker.Expire(lease, ttl))
}

// release ends token's lease, and nobody else's.
func (b *Bus) release(ctx context.Context, lease broker.Key, token string) error {
	_, err := b.ifHeld(ctx, lease, token, broker.Drop(lease))
	return err
}

// ifHeld does w while token holds lease; false when it does not.
func (b *Bus) ifHeld(ctx context.Context, lease broker.Key, token string, w broker.Write) (bool, error) {
	_, err := b.leased(ctx, lease, token, broker.Change{Writes: []broker.Write{w}})
	if errors.Is(err, ErrNotHolder) {
		return false, nil
	}
	return err == nil, err
}

// failed is whether err is the refusal of a change's guard i.
func failed(err error, i int) bool {
	var c *broker.Conflict
	return errors.As(err, &c) && c.Guard == i
}

// fencedWrite is fenced with no guard but the lease; no write asks nothing.
func (b *Bus) fencedWrite(ctx context.Context, token string, writes ...broker.Write) error {
	if len(writes) == 0 {
		return nil
	}
	return b.fenced(ctx, token, broker.Change{Writes: writes})
}

// whole makes the map k what puts write in it: nothing of the one before is left,
// and it expires after ttl ms when that is not 0. With no puts there is no map.
func whole(k broker.Key, puts []broker.Write, ttl int64) []broker.Write {
	writes := append([]broker.Write{broker.Drop(k)}, puts...)
	if ttl > 0 && len(puts) > 0 {
		writes = append(writes, broker.Expire(k, time.Duration(ttl)*time.Millisecond))
	}
	return writes
}

// fencedRemove removes fields of the map k.
func (b *Bus) fencedRemove(ctx context.Context, token string, k broker.Key, fields []string) error {
	var writes []broker.Write
	for _, f := range fields {
		writes = append(writes, broker.Remove(k, f))
	}
	return b.fencedWrite(ctx, token, writes...)
}

// named is rows without those whose field is no valid name.
func named[V any](rows map[string]V) map[string]V {
	out := make(map[string]V, len(rows))
	for n, v := range rows {
		if ValidName(n) {
			out[n] = v
		}
	}
	return out
}
