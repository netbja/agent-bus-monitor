package bothbrokers

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/redis/go-redis/v9"

	"github.com/netbja/agent-bus-monitor/broker"
	"github.com/netbja/agent-bus-monitor/broker/redisbroker"
)

func mirrorOf(t *testing.T, r *redis.Client) (broker.Broker, *Mirror, *[]string) {
	var told []string
	m := NewMirror(r, t.TempDir(), func(s string) { told = append(told, s) })
	t.Cleanup(func() { m.Close() })
	return m.Broker(r, demo), m, &told
}

// each does every kind of operation once.
func each(t *testing.T, b broker.Broker) {
	t.Helper()
	s, err := b.Get(ctx, broker.All("board"), broker.Tail("cmd"), broker.Members("set"), broker.Items("list"))
	must(t, err)
	_, err = b.List(ctx, "")
	must(t, err)
	got, err := b.Apply(ctx, broker.Change{Guards: []broker.Guard{broker.Unchanged("board", s.Found[0].Rev)}, Writes: []broker.Write{
		broker.Append("cmd", broker.AppendOptions{Keep: broker.KeepAll}, broker.F("a", "n")), broker.OpenReader("cmd", "coder", "0-0"),
		broker.Set("lease", broker.T("tok"), 0), broker.Set("soon", broker.T("x"), 90_000_000_000), broker.RemoveItem("list", "a")}})
	must(t, err)
	if len(got.Results) != 5 {
		t.Errorf("%+v", got)
	}
	_, err = b.Apply(ctx, broker.Change{Guards: []broker.Guard{broker.Unchanged("board", "another")}, Writes: []broker.Write{broker.Put("board", broker.T("t9"), broker.T("x"))}})
	if !errors.Is(err, broker.ErrConflict) {
		t.Errorf("a board that changed: %v", err)
	}
	taken, err := b.Take(ctx, broker.TakeRequest{Journal: "cmd", Reader: "coder", Consumer: "c", Lease: broker.ValueIs("lease", "tok")})
	must(t, err)
	must(t, b.Ack(ctx, broker.AckRequest{Journal: "cmd", Reader: "coder", ID: taken.ID}))
	_, err = b.Read(ctx, broker.ReadRequest{Newest: "cmd", Limit: 3})
	must(t, err)
}

// The two brokers do the same, and the mirror says so of each operation.
func TestMirrorAgrees(t *testing.T) {
	r, _ := world(t)
	b, m, told := mirrorOf(t, r)
	each(t, b)
	must(t, r.HSet(ctx, demo+":board", "t1", "past the broker").Err()) // the copy follows
	must(t, r.Del(ctx, demo+":set").Err())
	each(t, b)
	if len(*told) > 0 || m.Done != 14 || len(m.Skipped) > 0 {
		t.Errorf("%d done, skipped %v, told %q", m.Done, m.Skipped, *told)
	}
}

// off is a broker that does not do as the native one, for one operation.
type off struct {
	broker.Broker
	get   func(broker.Snapshot) broker.Snapshot
	apply func(broker.Change) broker.Change
	read  func([]broker.Entry) []broker.Entry
}

func (o off) Get(ctx context.Context, rs ...broker.Read) (broker.Snapshot, error) {
	s, err := o.Broker.Get(ctx, rs...)
	if o.get != nil {
		s = o.get(s)
	}
	return s, err
}

func (o off) Apply(ctx context.Context, c broker.Change) (broker.Applied, error) {
	if o.apply != nil {
		c = o.apply(c)
	}
	return o.Broker.Apply(ctx, c)
}

func (o off) Read(ctx context.Context, r broker.ReadRequest) ([]broker.Entry, error) {
	es, err := o.Broker.Read(ctx, r)
	if o.read != nil {
		es = o.read(es)
	}
	return es, err
}

// A broker that differs is told of, in an answer, an error or what it stored.
func TestMirrorTellsADifference(t *testing.T) {
	for name, c := range map[string]struct {
		off  off
		want string
	}{
		"an answer": {off{get: func(s broker.Snapshot) broker.Snapshot {
			if s.Found[0].Fields != nil {
				s.Found[0].Fields["t2"] = "z"
			}
			return s
		}}, "Get [{Key:board"},
		"the entries read": {off{read: func(es []broker.Entry) []broker.Entry { return es[1:] }}, "the answer"},
		"a guard not checked": {off{apply: func(c broker.Change) broker.Change {
			if len(c.Writes) == 1 {
				c.Guards = nil
			}
			return c
		}}, "native: broker: a guard did not hold (guard 0)"},
		"a write less": {off{apply: func(c broker.Change) broker.Change {
			c.Writes = slices.Clone(c.Writes)
			if len(c.Writes) == 5 {
				c.Writes[4] = broker.RemoveItem("list", "none")
			}
			return c
		}}, "list is stored as"},
		"another text": {off{apply: func(c broker.Change) broker.Change {
			c.Writes = slices.Clone(c.Writes)
			if len(c.Writes) == 5 {
				c.Writes[0] = broker.Append("cmd", broker.AppendOptions{Keep: broker.KeepAll}, broker.F("a", "m"))
			}
			return c
		}}, "cmd is stored as"},
		"another time to live": {off{apply: func(c broker.Change) broker.Change {
			c.Writes = slices.Clone(c.Writes)
			if len(c.Writes) == 5 {
				c.Writes[3] = broker.Set("soon", broker.T("x"), 91_000_000_000)
			}
			return c
		}}, "soon is stored as"},
	} {
		t.Run(name, func(t *testing.T) {
			r, _ := world(t)
			b, _, told := mirrorOf(t, r)
			c.off.Broker = redisbroker.New(r, demo)
			b.(*mirrored).Broker = c.off
			_, _ = b.Get(ctx, broker.All("board"))
			s, _ := b.Get(ctx, broker.All("board"))
			_, _ = b.Apply(ctx, broker.Change{Guards: []broker.Guard{broker.Unchanged("board", s.Found[0].Rev)}, Writes: []broker.Write{
				broker.Append("cmd", broker.AppendOptions{Keep: broker.KeepAll}, broker.F("a", "n")), broker.OpenReader("cmd", "coder", "0-0"),
				broker.Set("lease", broker.T("tok"), 0), broker.Set("soon", broker.T("x"), 90_000_000_000), broker.RemoveItem("list", "a")}})
			_, _ = b.Apply(ctx, broker.Change{Guards: []broker.Guard{broker.Unchanged("board", "another")}, Writes: []broker.Write{broker.Put("board", broker.T("t9"), broker.T("x"))}})
			_, _ = b.Read(ctx, broker.ReadRequest{Newest: "cmd", Limit: 3})
			if len(*told) == 0 || !strings.Contains(strings.Join(*told, "\n"), c.want) {
				t.Errorf("told %q, want %q", *told, c.want)
			}
		})
	}
}
