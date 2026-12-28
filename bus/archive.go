package bus

import (
	"context"
	"fmt"
	"regexp"

	"github.com/netbja/agent-bus-monitor/broker"
)

// RawEntry is a stream entry as the broker holds it: its id and its string fields.
type RawEntry struct {
	ID     string
	Fields map[string]string
}

// streamKind is a project stream's suffix: "cmd", "health:log".
var streamKind = regexp.MustCompile(`^[a-z]+(:[a-z]+)?$`)

// StreamAfter returns at most count entries of the project's stream kind newer
// than after ("" = from the oldest), oldest first: the history archive's read.
func (b *Bus) StreamAfter(ctx context.Context, kind, after string, count int64) ([]RawEntry, error) {
	if !streamKind.MatchString(kind) {
		return nil, fmt.Errorf("invalid stream kind %q", kind)
	}
	got, err := b.k.Read(ctx, broker.ReadRequest{After: []broker.From{{Journal: broker.Key(kind), ID: after}}, Limit: int(count)})
	if err != nil {
		return nil, err
	}
	out := make([]RawEntry, 0, len(got))
	for _, e := range got {
		out = append(out, RawEntry{ID: e.ID, Fields: e.Fields})
	}
	return out, nil
}
