package bus

import (
	"cmp"
	"context"

	"github.com/netbja/agent-bus-monitor/broker"
)

// StreamLostBefore is the id through which kind's stream may have lost
// entries: "" when it holds every entry it was given (as many were ever added
// as it has) or does not exist. Otherwise the later of its oldest kept entry
// (the last id it gave when it is empty: a trim lost what came before) and
// the highest one removed by its id. A trim removes none by its id, so the
// length is its evidence, as in gapPossible. A reader dating "nothing written since" by the stream must not
// trust it at or before this id (no-silent-wait S3). A failed read is the
// error, never "complete".
func (b *Bus) StreamLostBefore(ctx context.Context, kind string) (string, error) {
	got, err := b.k.Get(ctx, broker.Tail(broker.Key(kind)))
	if err != nil {
		return "", err
	}
	f := got.Found[0]
	if f.Added <= f.Length {
		return "", nil
	}
	lost := cmp.Or(f.FirstID, f.LastID)
	if idLess(lost, f.Removed) {
		lost = f.Removed
	}
	return lost, nil
}
