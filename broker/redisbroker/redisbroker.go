// Package redisbroker runs package broker's eight operations on Redis, over
// the keys, fields, entry ids and expiries agentbus has always used, so an
// older build works beside it on the same broker. It is the only code that
// needs to know Redis; it goes away with it.
package redisbroker

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/netbja/agent-bus-monitor/broker"
	"github.com/redis/go-redis/v9"
)

// ActivityEntries is about how many entries KeepActivity keeps (MAXLEN ~).
const ActivityEntries = 1000

// EventEntries is about how many KeepEvents keeps.
const EventEntries = 10000

// retention is each policy's MAXLEN; 0 keeps everything.
var retention = map[broker.Retention]int{
	broker.KeepActivity: ActivityEntries,
	broker.KeepAll:      0,
	broker.KeepEvents:   EventEntries,
	broker.KeepFor:      0, // by age (MINID)
}

// Broker is one project's data on a Redis.
type Broker struct {
	r       *redis.Client
	project string

	mu     sync.Mutex
	asked  bool  // multiDenied has its answer
	denied error // and this is it
}

var _ broker.Broker = (*Broker)(nil)

// New is project's data on r. The caller has checked the project's name.
func New(r *redis.Client, project string) *Broker { return &Broker{r: r, project: project} }

func (b *Broker) key(k broker.Key) string { return b.project + ":" + string(k) }

// Hello answers with the broker's time. Redis does not say who calls.
func (b *Broker) Hello(ctx context.Context) (broker.Hello, error) {
	t, err := b.r.Time(ctx).Result()
	if err != nil {
		return broker.Hello{}, translate(err)
	}
	return broker.Hello{Protocol: broker.Protocol, Project: b.project, Time: t}, nil
}

// Get sends its reads, then TIME, in one MULTI, so the records and the time are
// of the same instant.
//
// A user who may only read (the ACL's observer) has no MULTI. Its Get is weaker:
// one record alone, then TIME, which may be later than the record by the gap
// between the two commands and is never before it. It never applies, so no guard
// rests on such a snapshot. Several records at once are refused to it.
func (b *Broker) Get(ctx context.Context, reads ...broker.Read) (broker.Snapshot, error) {
	for _, r := range reads {
		if !r.Key.Valid() || (r.What == broker.ReadFields || r.What == broker.ReadEntries) && len(r.Names) == 0 {
			return broker.Snapshot{}, invalid("get: a read of %q is not valid", r.Key)
		}
	}
	denied, err := b.multiDenied(ctx)
	if err != nil {
		return broker.Snapshot{}, translate(err)
	}
	pipe := b.r.TxPipeline()
	if denied != nil {
		if len(reads) != 1 {
			return broker.Snapshot{}, translate(denied)
		}
		pipe = b.r.Pipeline()
	}
	cmds := make([]redis.Cmder, len(reads))
	bodies := map[int][]*redis.XMessageSliceCmd{} // by read, one per id
	for i, r := range reads {
		switch k := b.key(r.Key); r.What {
		case broker.ReadValue:
			cmds[i] = pipe.Get(ctx, k)
		case broker.ReadFields:
			cmds[i] = pipe.HMGet(ctx, k, r.Names...)
		case broker.ReadAll:
			cmds[i] = pipe.HGetAll(ctx, k)
		case broker.ReadTail:
			cmds[i] = pipe.XInfoStream(ctx, k)
		case broker.ReadEntries:
			for _, id := range r.Names {
				bodies[i] = append(bodies[i], pipe.XRangeN(ctx, k, id, id, 1))
			}
			continue
		default:
			return broker.Snapshot{}, invalid("get: unknown read %d", r.What)
		}
	}
	now := pipe.Time(ctx)
	all, err := pipe.Exec(ctx) // each command keeps its own error
	if aborted(err) {
		// One refused command aborts the others: the reason is its own.
		if i := slices.IndexFunc(all, func(c redis.Cmder) bool { return c.Err() != nil && !aborted(c.Err()) }); i >= 0 {
			return broker.Snapshot{}, translate(all[i].Err())
		}
	}
	snap := broker.Snapshot{Found: make([]broker.Found, len(reads))}
	for i, r := range reads {
		if r.What == broker.ReadEntries {
			if snap.Found[i].Entries, err = present(r.Key, bodies[i]); err != nil {
				return broker.Snapshot{}, translate(err)
			}
			continue
		}
		f, err := &snap.Found[i], cmds[i].Err()
		if r.What == broker.ReadTail && err != nil && strings.Contains(err.Error(), "no such key") {
			continue // XINFO alone answers an absent key with an error
		}
		if err != nil && !errors.Is(err, redis.Nil) {
			return broker.Snapshot{}, translate(err)
		}
		switch c := cmds[i].(type) {
		case *redis.StringCmd:
			f.Value, f.Exists = c.Val(), err == nil
		case *redis.SliceCmd:
			f.Fields = map[string]string{}
			for j, v := range c.Val() {
				if s, ok := v.(string); ok {
					f.Fields[r.Names[j]] = s
				}
			}
		case *redis.MapStringStringCmd:
			f.Fields, f.Rev = c.Val(), mapRev(c.Val())
		case *redis.XInfoStreamCmd:
			info := c.Val()
			// The same three numbers as the script's rev.
			f.Rev = broker.Rev(fmt.Sprintf("%s %d %d", info.LastGeneratedID, info.Length, info.EntriesAdded))
			if info.Length > 0 {
				f.Last = &broker.Entry{Journal: r.Key, ID: info.LastEntry.ID, Fields: fields(info.LastEntry)}
			}
		}
	}
	if snap.Time, err = now.Result(); err != nil {
		return broker.Snapshot{}, translate(err)
	}
	return snap, nil
}

// present are the entries cmds, one per id, found.
func present(journal broker.Key, cmds []*redis.XMessageSliceCmd) (map[string]broker.Entry, error) {
	out := map[string]broker.Entry{}
	for _, c := range cmds {
		if c.Err() != nil {
			return nil, c.Err()
		}
		for _, e := range entries(journal, c.Val()) {
			out[e.ID] = e
		}
	}
	return out, nil
}

// multiDenied is the ACL's refusal of MULTI to this user, nil when it may send
// it. It asks once, and only for a named user, in a plain pipeline: TxPipeline
// stops at a refused MULTI and leaves the other replies unread.
func (b *Broker) multiDenied(ctx context.Context) (denied, err error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if u := b.r.Options().Username; b.asked || u == "" || u == "default" {
		return b.denied, nil
	}
	pipe := b.r.Pipeline()
	multi := pipe.Do(ctx, "multi")
	pipe.Do(ctx, "discard")
	_, _ = pipe.Exec(ctx)
	if err := multi.Err(); err != nil && !strings.Contains(err.Error(), "NOPERM") {
		return nil, err
	}
	b.asked, b.denied = true, multi.Err()
	return b.denied, nil
}

// aborted is whether err is EXEC's own refusal, after a refused command.
func aborted(err error) bool { return err != nil && strings.HasPrefix(err.Error(), "EXECABORT") }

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
