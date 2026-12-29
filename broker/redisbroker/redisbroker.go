// Package redisbroker runs package broker's eight operations on Redis, over
// the keys, fields, entry ids and expiries agentbus has always used, so an
// older build works beside it on the same broker. It is the only code that
// needs to know Redis; it goes away with it.
package redisbroker

import (
	"context"
	"crypto/sha1"
	"errors"
	"fmt"
	"math"
	"slices"
	"sort"
	"strconv"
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

// ReadingEntries is about how many KeepReadings keeps.
const ReadingEntries = 2000

// retention is each policy's MAXLEN; 0 keeps everything.
var retention = map[broker.Retention]int{
	broker.KeepActivity: ActivityEntries,
	broker.KeepAll:      0,
	broker.KeepEvents:   EventEntries,
	broker.KeepReadings: ReadingEntries,
	broker.KeepFor:      0, // by age (MINID)
	broker.KeepLast:     0, // AppendOptions.Last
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
		if !r.Key.Valid() || (r.What == broker.ReadFields || r.What == broker.ReadEntries || r.What == broker.ReadReader) && len(r.Names) == 0 {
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
	waiting := map[int]*redis.XPendingExtCmd{}    // by read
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
		case broker.ReadMembers:
			cmds[i] = pipe.SMembersMap(ctx, k)
		case broker.ReadItems:
			cmds[i] = pipe.LRange(ctx, k, 0, -1)
		case broker.ReadSpan:
			cmds[i] = pipe.XRange(ctx, k, "-", "+")
		case broker.ReadReader:
			cmds[i] = pipe.XInfoGroups(ctx, k)
			waiting[i] = pipe.XPendingExt(ctx, &redis.XPendingExtArgs{Stream: k, Group: r.Names[0], Start: "-", End: "+", Count: math.MaxInt32})
		case broker.ReadReaders:
			cmds[i] = pipe.XInfoGroups(ctx, k)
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
		if (r.What == broker.ReadTail || r.What == broker.ReadReader || r.What == broker.ReadReaders) && err != nil && strings.Contains(err.Error(), "no such key") {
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
		case *redis.StringStructMapCmd:
			f.Members = make(map[string]bool, len(c.Val()))
			for m := range c.Val() {
				f.Members[m] = true
			}
		case *redis.StringSliceCmd:
			f.Items, f.Rev = c.Val(), listRev(c.Val())
		case *redis.XMessageSliceCmd:
			f.Span = entries(r.Key, c.Val())
		case *redis.XInfoGroupsCmd:
			if r.What == broker.ReadReaders {
				for _, g := range c.Val() { // by name, as Redis keeps them
					f.Readers = append(f.Readers, broker.ReaderAt{Name: g.Name, Cursor: g.LastDeliveredID, Pending: g.Pending, Ahead: g.Lag})
				}
				continue
			}
			g := slices.IndexFunc(c.Val(), func(g redis.XInfoGroup) bool { return g.Name == r.Names[0] })
			if g < 0 {
				continue
			}
			ids, err := waiting[i].Result()
			if err != nil {
				return broker.Snapshot{}, translate(err)
			}
			f.Cursor = c.Val()[g].LastDeliveredID
			for _, p := range ids {
				f.Pending = append(f.Pending, p.ID)
			}
			f.Rev = readerRev(f.Cursor, f.Pending)
		case *redis.XInfoStreamCmd:
			info := c.Val()
			// The same three numbers as the script's rev.
			f.Rev = broker.Rev(fmt.Sprintf("%s %d %d", info.LastGeneratedID, info.Length, info.EntriesAdded))
			f.LastID, f.Added, f.Length, f.Removed = info.LastGeneratedID, info.EntriesAdded, info.Length, info.MaxDeletedEntryID
			if info.Length > 0 {
				f.FirstID = info.FirstEntry.ID
				f.Last = &broker.Entry{Journal: r.Key, ID: info.LastEntry.ID, Fields: fields(info.LastEntry)}
			}
		}
	}
	if snap.Time, err = now.Result(); err != nil {
		return broker.Snapshot{}, translate(err)
	}
	return snap, nil
}

// readerRev is a reader's Rev, the same as the script's state: its cursor and which
// entries are pending. A cursor set back can hand out others in as great a number.
func readerRev(cursor string, pending []string) broker.Rev {
	return broker.Rev(fmt.Sprintf("%s %d %x", cursor, len(pending), sha1.Sum([]byte(strings.Join(pending, " ")))))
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
	case "set":
		return broker.TypeSet
	case "list":
		return broker.TypeList
	case "zset":
		return broker.TypeDated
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
		var msgs []redis.XMessage
		var err error
		if r.Limit > 0 {
			msgs, err = b.r.XRangeN(ctx, b.key(r.Range.Journal), first, last, int64(r.Limit)).Result()
		} else {
			msgs, err = b.r.XRange(ctx, b.key(r.Range.Journal), first, last).Result()
		}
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

// takePending claims the reader's oldest pending entry under the lease, and
// hands back its id, the times it was handed out and its fields; nothing when
// none is pending. All in one step: an entry acknowledged meanwhile is not
// handed out again. XCLAIM and XAUTOCLAIM drop a pending id whose entry was
// removed; its body is looked up first, so that id stays pending and its reader
// is told. KEYS journal, lease. ARGV reader, consumer, lease value, the ms it
// must have left (0 for any).
var takePending = redis.NewScript(`
local p = redis.call('XPENDING', KEYS[1], ARGV[1], '-', '+', 1)[1]
if not p then return {} end
local left = tonumber(ARGV[4])
if redis.call('GET', KEYS[2]) ~= ARGV[3] or left > 0 and redis.call('PTTL', KEYS[2]) < left then
  return redis.error_reply('BROKER_LEASE is not held long enough') -- a word alone would get ERR before it
end
local body = redis.call('XRANGE', KEYS[1], p[1], p[1])
if #body == 0 then return {p[1], p[4]} end
redis.call('XCLAIM', KEYS[1], ARGV[1], ARGV[2], 0, p[1])
return {p[1], p[4], body[1][2]}`)

// Take claims the reader's oldest pending entry, else reads its next one
// (XREADGROUP). The reader's group exists already.
func (b *Broker) Take(ctx context.Context, r broker.TakeRequest) (*broker.Taken, error) {
	if !r.Journal.Valid() || r.Reader == "" || r.Lease.Kind != broker.GuardValue || !r.Lease.Key.Valid() {
		return nil, invalid("take: want a journal, a reader and its lease (ValueIs)")
	}
	stream := b.key(r.Journal)
	got, err := takePending.Run(ctx, b.r, []string{stream, b.key(r.Lease.Key)}, r.Reader, r.Consumer, r.Lease.Value, r.Lease.Left.Milliseconds()).Slice()
	if err != nil {
		if code(err) == "BROKER_LEASE" {
			return nil, &broker.Conflict{}
		}
		return nil, translate(err)
	}
	if len(got) >= 2 {
		times, _ := got[1].(int64)
		t := &broker.Taken{Entry: broker.Entry{Journal: r.Journal, ID: fmt.Sprint(got[0])}, Attempt: times + 1, Again: true}
		if len(got) > 2 {
			t.Fields = map[string]string{}
			flat, _ := got[2].([]any)
			for i := 0; i+1 < len(flat); i += 2 {
				t.Fields[fmt.Sprint(flat[i])] = fmt.Sprint(flat[i+1])
			}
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

// Ack is Apply with one more write, XACK. An id not pending with the reader is
// ErrNotPending, after the guards and before any write.
func (b *Broker) Ack(ctx context.Context, r broker.AckRequest) error {
	if !r.Journal.Valid() || r.Reader == "" || !validID(r.ID) {
		return invalid("ack: want a journal, a reader and an entry id, not %q", r.ID)
	}
	_, err := b.apply(ctx, r.Change, &r)
	return err
}

// validID: s is a whole entry id, "<ms>-<n>". Redis takes less, half an id
// among them, and reads it as a span. (bus's validStreamID is the same rule; it
// is not exported, and bus imports this package.)
func validID(s string) bool {
	ms, n, ok := strings.Cut(s, "-")
	_, err1 := strconv.ParseUint(ms, 10, 64)
	_, err2 := strconv.ParseUint(n, 10, 64)
	return ok && err1 == nil && err2 == nil
}

// exportAll is every record of a project at one instant: the time, then each
// key's name, type, time to expiry and DUMP. The listing is in the script with
// the dumps: listed before, a change made in between would be half in the copy.
// ARGV the keys' prefix (a checked project name: no glob character). The keys
// are found, not declared, which one broker that is no Cluster allows; it only
// reads.
var exportAll = redis.NewScript(`
local t = redis.call('TIME')
local out, seen, cursor = {t[1], t[2]}, {}, '0'
repeat
  local page = redis.call('SCAN', cursor, 'MATCH', ARGV[1] .. '*', 'COUNT', 500)
  cursor = page[1]
  for _, key in ipairs(page[2]) do
    local data = not seen[key] and redis.call('DUMP', key)
    if data then
      seen[key] = true
      local n = #out
      out[n + 1], out[n + 2], out[n + 3], out[n + 4] = key, redis.call('TYPE', key).ok, redis.call('PTTL', key), data
    end
  end
until cursor == '0'
return out`)

// Export runs exportAll. Redis answers no one else meanwhile, as in the MULTI of
// a copy; the project's size sets how long.
func (b *Broker) Export(ctx context.Context) (broker.Copy, error) {
	got, err := exportAll.Run(ctx, b.r, nil, b.key("")).Slice()
	if err != nil {
		return broker.Copy{}, translate(err)
	}
	if len(got) < 2 || len(got)%4 != 2 {
		return broker.Copy{}, &broker.Error{Kind: broker.ErrFailed, Text: fmt.Sprintf("broker: unexpected export of %d parts", len(got))}
	}
	sec, err1 := strconv.ParseInt(fmt.Sprint(got[0]), 10, 64)
	micro, err2 := strconv.ParseInt(fmt.Sprint(got[1]), 10, 64)
	if err := errors.Join(err1, err2); err != nil {
		return broker.Copy{}, &broker.Error{Kind: broker.ErrFailed, Text: "broker: unexpected time: " + err.Error()}
	}
	out := broker.Copy{Time: time.Unix(sec, micro*1000)}
	for i := 2; i < len(got); i += 4 {
		ttl, _ := got[i+2].(int64)
		rec := broker.Record{Key: b.unkey(fmt.Sprint(got[i])), Type: recordType(fmt.Sprint(got[i+1]))}
		out.Records = append(out.Records, broker.Copied{Record: rec, Expires: ttl != -1, Data: []byte(fmt.Sprint(got[i+3]))})
	}
	sort.Slice(out.Records, func(i, j int) bool { return out.Records[i].Key < out.Records[j].Key })
	return out, nil
}

func invalid(format string, a ...any) error {
	return &broker.Error{Kind: broker.ErrInvalid, Text: "broker: " + fmt.Sprintf(format, a...)}
}

// code is the word a Redis error reply begins with, "" for any other error. The
// rest of a reply can hold a name a caller chose: never look for a code there.
func code(err error) string {
	var reply redis.Error
	if !errors.As(err, &reply) {
		return ""
	}
	first, _, _ := strings.Cut(reply.Error(), " ")
	return first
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
	kind := broker.ErrFailed
	switch code(err) {
	case "WRONGTYPE":
		kind = broker.ErrWrongType
	case "NOPERM", "NOAUTH", "WRONGPASS":
		kind = broker.ErrDenied
	case "BROKER_INVALID":
		kind = broker.ErrInvalid
	case "BROKER_NOTNUMBER":
		kind = broker.ErrNotNumber
	case "BROKER_NOTPENDING":
		kind = broker.ErrNotPending
	case "ERR": // a script's own refusal has no code
		if strings.Contains(reply.Error(), "No permissions") {
			kind = broker.ErrDenied
		}
	}
	return &broker.Error{Kind: kind, Text: err.Error()}
}
