// Package redisbroker runs package broker's eight operations on Redis, over
// the keys, fields, entry ids and expiries agentbus has always used, so an
// older build works beside it on the same broker. It is the only code that
// needs to know Redis; it goes away with it.
package redisbroker

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/netbja/agent-bus-monitor/broker"
	"github.com/redis/go-redis/v9"
)

// ActivityEntries is about how many entries KeepActivity keeps (MAXLEN ~).
const ActivityEntries = 1000

// retention is each policy's MAXLEN; 0 keeps everything.
var retention = map[broker.Retention]int{
	broker.KeepActivity: ActivityEntries,
	broker.KeepAll:      0,
}

// Broker is one project's data on a Redis.
type Broker struct {
	r        *redis.Client
	project  string
	readOnly bool // its user may send no MULTI (NewReadOnly)
}

var _ broker.Broker = (*Broker)(nil)

// New is project's data on r. The caller has checked the project's name.
func New(r *redis.Client, project string) *Broker { return &Broker{r: r, project: project} }

// NewReadOnly is New for a user that may only read, the ACL's observer: it has
// no MULTI. Its Get takes one record, with a time that may be a moment later
// than it, never before; it applies nothing, so no guard rests on that.
func NewReadOnly(r *redis.Client, project string) *Broker {
	return &Broker{r: r, project: project, readOnly: true}
}

func (b *Broker) key(k broker.Key) string { return b.project + ":" + string(k) }

// Hello answers with the broker's time. Redis does not say who calls.
func (b *Broker) Hello(ctx context.Context) (broker.Hello, error) {
	t, err := b.r.Time(ctx).Result()
	if err != nil {
		return broker.Hello{}, translate(err)
	}
	return broker.Hello{Protocol: broker.Protocol, Project: b.project, Time: t}, nil
}

// Get sends its reads and TIME in one MULTI, one read included, so all are of
// one instant. A read-only user has none: its one record is read first, then
// TIME, so the time is never before the record.
func (b *Broker) Get(ctx context.Context, reads ...broker.Read) (broker.Snapshot, error) {
	for _, r := range reads {
		if !r.Key.Valid() || r.What == broker.ReadFields && len(r.Names) == 0 {
			return broker.Snapshot{}, invalid("get: a read of %q is not valid", r.Key)
		}
	}
	pipe := b.r.TxPipeline()
	if b.readOnly {
		if len(reads) > 1 {
			return broker.Snapshot{}, &broker.Error{Kind: broker.ErrDenied, Text: "broker: a read-only user reads one record at a time"}
		}
		pipe = b.r.Pipeline()
	}
	cmds, infos := make([]redis.Cmder, len(reads)), make([]*redis.XInfoStreamCmd, len(reads))
	for i, r := range reads {
		switch k := b.key(r.Key); r.What {
		case broker.ReadValue:
			cmds[i] = pipe.Get(ctx, k)
		case broker.ReadFields:
			cmds[i] = pipe.HMGet(ctx, k, r.Names...)
		case broker.ReadAll:
			cmds[i] = pipe.HGetAll(ctx, k)
		case broker.ReadTail:
			cmds[i], infos[i] = pipe.XRevRangeN(ctx, k, "+", "-", 1), pipe.XInfoStream(ctx, k)
		default:
			return broker.Snapshot{}, invalid("get: unknown read %d", r.What)
		}
	}
	now := pipe.Time(ctx)
	sent, err := pipe.Exec(ctx) // err is the first of theirs, or the connection's
	for _, c := range sent {
		switch e := c.Err(); {
		case e == nil:
		case errors.Is(e, redis.Nil), noJournal(c):
			err = nil // an absent record
		default:
			return broker.Snapshot{}, translate(e)
		}
	}
	if err != nil {
		return broker.Snapshot{}, translate(err)
	}
	snap := broker.Snapshot{Time: now.Val(), Found: make([]broker.Found, len(reads))}
	for i, r := range reads {
		f := &snap.Found[i]
		switch c := cmds[i].(type) {
		case *redis.StringCmd:
			f.Value, f.Exists = c.Val(), c.Err() == nil
		case *redis.SliceCmd:
			f.Fields = map[string]string{}
			for j, v := range c.Val() {
				if s, ok := v.(string); ok {
					f.Fields[r.Names[j]] = s
				}
			}
		case *redis.MapStringStringCmd:
			f.Fields, f.Rev = c.Val(), mapRev(c.Val())
		case *redis.XMessageSliceCmd:
			if m := c.Val(); len(m) > 0 {
				f.Last = &broker.Entry{Journal: r.Key, ID: m[0].ID, Fields: fields(m[0])}
			}
			if infos[i].Err() == nil {
				f.Rev = journalRev(infos[i].Val())
			}
		}
	}
	return snap, nil
}

// noJournal: c is an XINFO STREAM of a key that is not there, which Redis
// answers with an error.
func noJournal(c redis.Cmder) bool {
	_, info := c.(*redis.XInfoStreamCmd)
	return info && strings.Contains(c.Err().Error(), "no such key")
}

// List walks the project's keys (SCAN): a key made or dropped meanwhile may be
// listed or not.
func (b *Broker) List(ctx context.Context, prefix string) ([]broker.Record, error) {
	if prefix != "" && !broker.Key(prefix).Valid() {
		return nil, invalid("list: invalid prefix %q", prefix)
	}
	seen := map[string]bool{}
	var cursor uint64
	for {
		keys, next, err := b.r.Scan(ctx, cursor, b.key(broker.Key(prefix))+"*", 500).Result()
		if err != nil {
			return nil, translate(err)
		}
		for _, k := range keys {
			seen[k] = true
		}
		if cursor = next; cursor == 0 {
			break
		}
	}
	if len(seen) == 0 {
		return nil, nil
	}
	pipe := b.r.Pipeline()
	types := map[string]*redis.StatusCmd{}
	for k := range seen {
		types[k] = pipe.Type(ctx, k)
	}
	if _, err := pipe.Exec(ctx); err != nil {
		return nil, translate(err)
	}
	var out []broker.Record
	for k, t := range types {
		if t.Val() != "none" {
			out = append(out, broker.Record{Key: b.unkey(k), Type: recordType(t.Val())})
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Key < out[j].Key })
	return out, nil
}

func (b *Broker) unkey(k string) broker.Key {
	return broker.Key(strings.TrimPrefix(k, b.project+":"))
}

func recordType(t string) broker.Type {
	switch t {
	case "string":
		return broker.TypeValue
	case "hash":
		return broker.TypeMap
	case "stream":
		return broker.TypeJournal
	}
	return broker.TypeOther
}

// Read is XREAD after positions, XRANGE for a span, XREVRANGE for the newest.
func (b *Broker) Read(ctx context.Context, r broker.ReadRequest) ([]broker.Entry, error) {
	asked := 0
	for _, set := range []bool{len(r.After) > 0, r.Range != nil, r.Newest != ""} {
		if set {
			asked++
		}
	}
	if asked != 1 || r.Limit < 0 || r.Newest != "" && r.Limit == 0 || r.Wait != 0 && len(r.After) == 0 {
		return nil, invalid("read: want one of After, Range and Newest (with a Limit), and Wait only with After")
	}
	switch {
	case r.Range != nil:
		first, last := r.Range.First, r.Range.Last
		if first == "" {
			first = "-"
		}
		if last == "" {
			last = "+"
		}
		cmd := b.r.XRange(ctx, b.key(r.Range.Journal), first, last)
		if r.Limit > 0 {
			cmd = b.r.XRangeN(ctx, b.key(r.Range.Journal), first, last, int64(r.Limit))
		}
		msgs, err := cmd.Result()
		return entries(r.Range.Journal, msgs), translate(err)
	case r.Newest != "":
		msgs, err := b.r.XRevRangeN(ctx, b.key(r.Newest), "+", "-", int64(r.Limit)).Result()
		out := entries(r.Newest, msgs)
		for i, j := 0, len(out)-1; i < j; i, j = i+1, j-1 {
			out[i], out[j] = out[j], out[i]
		}
		return out, translate(err)
	}
	args := &redis.XReadArgs{Count: int64(r.Limit), Block: -1} // -1: go-redis sends no BLOCK
	if r.Wait > 0 {
		args.Block = max(r.Wait, time.Millisecond) // BLOCK 0 would wait forever
	}
	for _, f := range r.After {
		args.Streams = append(args.Streams, b.key(f.Journal))
	}
	for _, f := range r.After {
		id := f.ID
		if id == "" {
			id = "0"
		}
		args.Streams = append(args.Streams, id)
	}
	res, err := b.r.XRead(ctx, args).Result()
	if errors.Is(err, redis.Nil) {
		return nil, nil
	}
	var out []broker.Entry
	for _, s := range res {
		out = append(out, entries(b.unkey(s.Stream), s.Messages)...)
	}
	return out, translate(err)
}

func entries(journal broker.Key, msgs []redis.XMessage) []broker.Entry {
	var out []broker.Entry
	for _, m := range msgs {
		out = append(out, broker.Entry{Journal: journal, ID: m.ID, Fields: fields(m)})
	}
	return out
}

func fields(m redis.XMessage) map[string]string {
	out := make(map[string]string, len(m.Values))
	for k, v := range m.Values {
		out[k] = fmt.Sprint(v)
	}
	return out
}

// takePending claims a pending entry again under the lease, and hands back its
// fields. XCLAIM and XAUTOCLAIM drop a pending id whose entry was removed; its
// body is looked up first, so that id stays pending and its reader is told.
// KEYS journal, lease. ARGV reader, consumer, id, lease value.
var takePending = redis.NewScript(`
if redis.call('GET', KEYS[2]) ~= ARGV[4] then return redis.error_reply('BROKER_LEASE') end
local body = redis.call('XRANGE', KEYS[1], ARGV[3], ARGV[3])
if #body == 0 then return {} end
redis.call('XCLAIM', KEYS[1], ARGV[1], ARGV[2], 0, ARGV[3])
return body[1][2]`)

// Take looks at the reader's oldest pending entry, then reads its next one
// (XREADGROUP). The reader's group exists already.
func (b *Broker) Take(ctx context.Context, r broker.TakeRequest) (*broker.Taken, error) {
	if !r.Journal.Valid() || r.Reader == "" || r.Lease.Kind != broker.GuardValue || !r.Lease.Key.Valid() {
		return nil, invalid("take: want a journal, a reader and its lease (ValueIs)")
	}
	stream := b.key(r.Journal)
	pending, err := b.r.XPendingExt(ctx, &redis.XPendingExtArgs{Stream: stream, Group: r.Reader, Start: "-", End: "+", Count: 1}).Result()
	if err != nil {
		return nil, translate(err)
	}
	if len(pending) > 0 {
		p := pending[0]
		flat, err := takePending.Run(ctx, b.r, []string{stream, b.key(r.Lease.Key)}, r.Reader, r.Consumer, p.ID, r.Lease.Value).StringSlice()
		if err != nil {
			if strings.Contains(err.Error(), "BROKER_LEASE") {
				return nil, &broker.Conflict{}
			}
			return nil, translate(err)
		}
		t := &broker.Taken{Entry: broker.Entry{Journal: r.Journal, ID: p.ID}, Attempt: p.RetryCount + 1, Again: true}
		for i := 0; i+1 < len(flat); i += 2 {
			if t.Fields == nil {
				t.Fields = map[string]string{}
			}
			t.Fields[flat[i]] = flat[i+1]
		}
		return t, nil
	}
	block := time.Duration(-1)
	if r.Wait > 0 {
		block = max(r.Wait, time.Millisecond)
	}
	res, err := b.r.XReadGroup(ctx, &redis.XReadGroupArgs{Group: r.Reader, Consumer: r.Consumer, Streams: []string{stream, ">"}, Count: 1, Block: block}).Result()
	if errors.Is(err, redis.Nil) || err == nil && (len(res) == 0 || len(res[0].Messages) == 0) {
		return nil, nil
	}
	if err != nil {
		return nil, translate(err)
	}
	m := res[0].Messages[0]
	return &broker.Taken{Entry: broker.Entry{Journal: r.Journal, ID: m.ID, Fields: fields(m)}, Attempt: 1}, nil
}

// Ack is Apply with one more write, XACK.
func (b *Broker) Ack(ctx context.Context, r broker.AckRequest) error {
	if !r.Journal.Valid() || r.Reader == "" || r.ID == "" {
		return invalid("ack: want a journal, a reader and an entry id")
	}
	_, err := b.apply(ctx, r.Change, &r)
	return err
}

// Export dumps every key of the project in one MULTI (DUMP). A key made after
// the listing is not in it; one gone since is left out.
func (b *Broker) Export(ctx context.Context) (broker.Copy, error) {
	recs, err := b.List(ctx, "")
	if err != nil {
		return broker.Copy{}, err
	}
	pipe := b.r.TxPipeline()
	now := pipe.Time(ctx)
	ttls, dumps := make([]*redis.DurationCmd, len(recs)), make([]*redis.StringCmd, len(recs))
	for i, r := range recs {
		ttls[i], dumps[i] = pipe.PTTL(ctx, b.key(r.Key)), pipe.Dump(ctx, b.key(r.Key))
	}
	if _, err := pipe.Exec(ctx); err != nil && !errors.Is(err, redis.Nil) {
		return broker.Copy{}, translate(err)
	}
	out := broker.Copy{Time: now.Val()}
	for i, r := range recs {
		if dumps[i].Err() == nil {
			out.Records = append(out.Records, broker.Copied{Record: r, Expires: ttls[i].Val() != -1, Data: []byte(dumps[i].Val())})
		}
	}
	return out, nil
}

func invalid(format string, a ...any) error {
	return &broker.Error{Kind: broker.ErrInvalid, Text: "broker: " + fmt.Sprintf(format, a...)}
}

// translate turns a Redis reply into a broker error with the same text. A
// context's or a connection's error passes as it is: it is no Redis type.
func translate(err error) error {
	var reply redis.Error
	switch {
	case err == nil:
		return nil
	case errors.Is(err, redis.ErrClosed):
		return &broker.Error{Kind: broker.ErrFailed, Text: err.Error()}
	case !errors.As(err, &reply):
		return err
	}
	text, kind := err.Error(), broker.ErrFailed
	switch {
	case strings.Contains(text, "WRONGTYPE"):
		kind = broker.ErrWrongType
	case strings.Contains(text, "NOPERM"), strings.Contains(text, "NOAUTH"), strings.Contains(text, "WRONGPASS"), strings.Contains(text, "No permissions"):
		kind = broker.ErrDenied
	case strings.Contains(text, "BROKER_NOTNUMBER"):
		kind = broker.ErrNotNumber
	}
	return &broker.Error{Kind: kind, Text: text}
}
