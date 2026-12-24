package bus

import (
	"context"

	"github.com/netbja/agent-bus-monitor/broker"
)

// What the rules on small records share.

// fields is the whole map k, empty when there is none.
func (b *Bus) fields(ctx context.Context, k broker.Key) (map[string]string, error) {
	got, err := b.k.Get(ctx, broker.All(k))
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
