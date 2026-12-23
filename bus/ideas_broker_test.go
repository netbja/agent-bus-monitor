package bus

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"math/rand/v2"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/netbja/agent-bus-monitor/broker"
	"github.com/redis/go-redis/v9"
)

// countingBroker counts what the ideas rules send, and the applies refused by
// a guard: each is one retry.
type countingBroker struct {
	broker.Broker
	applies, conflicts atomic.Int64
}

func (c *countingBroker) Apply(ctx context.Context, ch broker.Change) (broker.Applied, error) {
	c.applies.Add(1)
	done, err := c.Broker.Apply(ctx, ch)
	if errors.Is(err, broker.ErrConflict) {
		c.conflicts.Add(1)
	}
	return done, err
}

func counted(b *Bus) *countingBroker {
	c := &countingBroker{Broker: b.k}
	b.k = c
	return c
}

// together runs f n times at once and gives back each error.
func together(n int, f func(i int) error) []error {
	errs := make([]error, n)
	start := make(chan struct{})
	var wg sync.WaitGroup
	for i := range n {
		wg.Go(func() { <-start; errs[i] = f(i) })
	}
	close(start)
	wg.Wait()
	return errs
}

func count(errs []error, is func(error) bool) (n int) {
	for _, err := range errs {
		if is(err) {
			n++
		}
	}
	return n
}

// Many adds at once: every one gets its own number, none is lost, and the
// adds of one request make one idea.
func TestAddIdeaConcurrent(t *testing.T) {
	b := dialTest(t)
	cleanIdeas(t, b)
	ctx := context.Background()
	c := counted(b)
	const n = 100
	ids := make([]string, n)
	for i, err := range together(n, func(i int) (err error) {
		ids[i], err = b.AddIdea(ctx, IdeaDef{Title: "idea", By: "coder"})
		return err
	}) {
		if err != nil {
			t.Fatalf("add %d: %v", i, err)
		}
	}
	slices.Sort(ids)
	if got := len(slices.Compact(ids)); got != n {
		t.Fatalf("%d distinct ids for %d adds", got, n)
	}
	t.Logf("%d adds: %d applies, %d retries", n, c.applies.Load(), c.conflicts.Load())
	req := NewIntentNonce()
	same := make([]string, n)
	for i, err := range together(n, func(i int) (err error) {
		same[i], err = b.AddIdea(ctx, IdeaDef{Title: "once", By: "coder", Request: req})
		return err
	}) {
		if err != nil || same[i] != same[0] {
			t.Fatalf("add %d of one request: %q %v, want %q", i, same[i], err, same[0])
		}
	}
	if ideas, err := b.Ideas(ctx); err != nil || len(ideas) != n+1 {
		t.Fatalf("%d ideas %v, want %d", len(ideas), err, n+1)
	}
	t.Logf("in all: %d applies, %d retries", c.applies.Load(), c.conflicts.Load())
}

// Many people move one idea at once from the same state: one wins, and the
// others are told it changed. One log line, one message.
func TestSetIdeaStateConcurrent(t *testing.T) {
	b := dialTest(t)
	cleanIdeas(t, b)
	ctx := context.Background()
	c := counted(b)
	id, err := b.AddIdea(ctx, IdeaDef{Title: "t", By: "coder"})
	if err != nil {
		t.Fatal(err)
	}
	const n = 100
	errs := together(n, func(i int) error {
		return b.SetIdeaState(ctx, id, IdeaToDiscuss, IdeaDecided, "person"+strconv.Itoa(i))
	})
	won := count(errs, func(err error) bool { return err == nil })
	told := count(errs, func(err error) bool {
		return errors.Is(err, ErrIdeaRefused) && strings.Contains(err.Error(), `now "decided"`)
	})
	if won != 1 || told != n-1 {
		t.Fatalf("%d won, %d told it changed, of %d: %v", won, told, n, errs)
	}
	ideas, _ := b.Ideas(ctx)
	evs, _, _ := b.Recent(ctx, []string{"cmd"}, n)
	if len(ideas[0].Log) != 1 || len(evs) != 1 {
		t.Fatalf("%d log lines, %d messages, want 1 and 1", len(ideas[0].Log), len(evs))
	}
	t.Logf("%d sets: %d applies, %d retries", n, c.applies.Load(), c.conflicts.Load())
}

// A name registered as an agent between the read and the write is refused:
// the check is a guard of the write itself.
func TestSetIdeaStateAgentRegistersMeanwhile(t *testing.T) {
	b := dialTest(t)
	cleanIdeas(t, b)
	ctx := context.Background()
	id, _ := b.AddIdea(ctx, IdeaDef{Title: "t", By: "coder"})
	b.k = &beforeApply{Broker: b.k, do: func() {
		if _, err := b.Status(ctx, "late", "idle", "", AgentIdent{}); err != nil {
			t.Error(err)
		}
	}}
	if err := b.SetIdeaState(ctx, id, IdeaToDiscuss, IdeaDecided, "late"); !errors.Is(err, ErrIdeaRefused) || !strings.Contains(err.Error(), "agent") {
		t.Fatalf("set by an agent that had just registered: %v", err)
	}
	if ideas, _ := b.Ideas(ctx); ideas[0].State != IdeaToDiscuss || len(ideas[0].Log) != 0 {
		t.Fatalf("a refused set changed %+v", ideas[0])
	}
}

// beforeApply runs do once, just before the first Apply.
type beforeApply struct {
	broker.Broker
	once sync.Once
	do   func()
}

func (b *beforeApply) Apply(ctx context.Context, c broker.Change) (broker.Applied, error) {
	b.once.Do(b.do)
	return b.Broker.Apply(ctx, c)
}

// An idea whose log changed since the read is read again, even when its state
// came back to what it was: no change is lost from the log.
func TestSetIdeaStateKeepsAChangeMadeMeanwhile(t *testing.T) {
	b := dialTest(t)
	cleanIdeas(t, b)
	ctx := context.Background()
	id, _ := b.AddIdea(ctx, IdeaDef{Title: "t", By: "coder"})
	other, _ := Open(b.r, b.Project())
	b.k = &beforeApply{Broker: b.k, do: func() {
		for _, s := range [][2]string{{IdeaToDiscuss, IdeaLater}, {IdeaLater, IdeaToDiscuss}} {
			if err := other.SetIdeaState(ctx, id, s[0], s[1], "dana"); err != nil {
				t.Error(err)
			}
		}
	}}
	if err := b.SetIdeaState(ctx, id, IdeaToDiscuss, IdeaDecided, "charlie"); err != nil {
		t.Fatal(err)
	}
	if ideas, _ := b.Ideas(ctx); len(ideas[0].Log) != 3 || ideas[0].Log[2].By != "charlie" {
		t.Fatalf("log %+v", ideas[0].Log)
	}
}

// An add drops the requests past their day. One that an older build renews
// between our read and our write stays, and finds its idea: no second one
// (spec §8).
func TestAddIdeaKeepsARequestRenewedMeanwhile(t *testing.T) {
	b := dialTest(t)
	cleanIdeas(t, b)
	ctx := context.Background()
	key, renewed, gone := IdeasKey(b.project), NewIntentNonce(), NewIntentNonce()
	old := strconv.FormatInt(time.Now().Add(-ideaRequestLife-time.Hour).UnixMilli(), 10)
	if err := b.r.HSet(ctx, key, "seq", 7, "req|"+renewed, "i6|"+old, "req|"+gone, "i7|"+old).Err(); err != nil {
		t.Fatal(err)
	}
	var made string
	b.k = &beforeApply{Broker: b.k, do: func() {
		var err error
		if made, err = oldAddIdea(ctx, b, `{"title":"renewed","by":"coder","at":0}`, renewed); err != nil {
			t.Error(err)
		}
		// The old script swept the other one too: put it back, still past its day.
		b.r.HSet(ctx, key, "req|"+gone, "i7|"+old)
	}}
	id, err := b.AddIdea(ctx, IdeaDef{Title: "ours", By: "coder"})
	if err != nil || made != "i8" || id != "i9" {
		t.Fatalf("the old build made %q, we made %q %v, want i8 and i9", made, id, err)
	}
	fields := b.r.HGetAll(ctx, key).Val()
	if !strings.HasPrefix(fields["req|"+renewed], made+"|") || fields["req|"+gone] != "" {
		t.Fatalf("requests %q and %q, want the renewed one alone", fields["req|"+renewed], fields["req|"+gone])
	}
	again, err := b.AddIdea(ctx, IdeaDef{Title: "renewed", By: "coder", Request: renewed})
	if ideas, _ := b.Ideas(ctx); err != nil || again != made || len(ideas) != 2 {
		t.Fatalf("the request again: %q %v, %d ideas, want %q and 2", again, err, len(ideas), made)
	}
}

// An add whose own request is past its day makes another idea and renews the
// request, whoever makes it first.
func TestAddIdeaRenewsItsOwnRequest(t *testing.T) {
	b := dialTest(t)
	cleanIdeas(t, b)
	ctx := context.Background()
	req := NewIntentNonce()
	old := strconv.FormatInt(time.Now().Add(-ideaRequestLife-time.Hour).UnixMilli(), 10)
	if err := b.r.HSet(ctx, IdeasKey(b.project), "seq", 7, "req|"+req, "i7|"+old).Err(); err != nil {
		t.Fatal(err)
	}
	for i, err := range together(8, func(int) error {
		id, err := b.AddIdea(ctx, IdeaDef{Title: "t", By: "coder", Request: req})
		if err == nil && id != "i8" {
			err = errors.New("made " + id)
		}
		return err
	}) {
		if err != nil {
			t.Errorf("add %d: %v", i, err)
		}
	}
	if v := b.r.HGet(ctx, IdeasKey(b.project), "req|"+req).Val(); !strings.HasPrefix(v, "i8|") {
		t.Fatalf("the request is %q", v)
	}
}

// An idea or its state gone or moved between the read and the write is read
// again, and the set refused: nothing is written.
func TestSetIdeaStateChangedMeanwhile(t *testing.T) {
	ctx := context.Background()
	for name, c := range map[string]struct {
		change func(b *Bus, id string)
		want   string
	}{
		"the idea gone":   {func(b *Bus, id string) { b.r.HDel(ctx, IdeasKey(b.project), id) }, "no such idea"},
		"the state moved": {func(b *Bus, id string) { b.r.HSet(ctx, IdeasKey(b.project), id+"|s", IdeaLater) }, `now "later"`},
	} {
		b := dialTest(t)
		cleanIdeas(t, b)
		id, err := b.AddIdea(ctx, IdeaDef{Title: "t", By: "coder"})
		if err != nil {
			t.Fatal(err)
		}
		b.k = &beforeApply{Broker: b.k, do: func() { c.change(b, id) }}
		if err := b.SetIdeaState(ctx, id, IdeaToDiscuss, IdeaDecided, "charlie"); !errors.Is(err, ErrIdeaRefused) || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: %v", name, err)
		}
		if f := b.r.HGetAll(ctx, IdeasKey(b.project)).Val(); f[id+"|log"] != "" || f[id+"|s"] == IdeaDecided {
			t.Errorf("%s: written %v", name, f)
		}
		if evs, _, _ := b.Recent(ctx, []string{"cmd"}, 5); len(evs) != 0 {
			t.Errorf("%s: %d messages", name, len(evs))
		}
	}
}

// The scripts builds up to v0.36.0 run for these two rules, word for word: an
// older agent keeps running them on the same broker.
const ideaNowLua = `
local function nowms()
  local t = redis.call('TIME')
  return tonumber(t[1]) * 1000 + math.floor(tonumber(t[2]) / 1000)
end
`

// ideaAdd: KEYS ideas. ARGV def JSON (no at), request id ("" none), its
// lifetime in ms. Returns the id: the one this request made, if it did so
// within the lifetime. Only Redis 7.2 commands (the broker floor, herdr-exit
// 6.3; foureyes): no field TTL, so req|<id> holds "<idea>|<ms>" and each add
// drops the request fields older than the lifetime (ideas are few).
var ideaAdd = redis.NewScript(ideaNowLua + `
local now = nowms()
local life = tonumber(ARGV[3])
local all = redis.call('HGETALL', KEYS[1])
for i = 1, #all, 2 do
  if string.sub(all[i], 1, 4) == 'req|' then
    local at = tonumber(string.match(all[i + 1], '|(%d+)$'))
    if not at or at + life < now then redis.call('HDEL', KEYS[1], all[i]) end
  end
end
if ARGV[2] ~= '' then
  local had = redis.call('HGET', KEYS[1], 'req|' .. ARGV[2])
  if had then return string.match(had, '^([^|]+)') end
end
local n = redis.call('HINCRBY', KEYS[1], 'seq', 1)
local id = 'i' .. n
local d = cjson.decode(ARGV[1])
d['at'] = now
redis.call('HSET', KEYS[1], id, cjson.encode(d), id .. '|s', 'to discuss')
if ARGV[2] ~= '' then
  redis.call('HSET', KEYS[1], 'req|' .. ARGV[2], id .. '|' .. now)
end
return id`)

// ideaSet: KEYS ideas, agents, cmd. ARGV id, expected state, new state, by,
// reserved names (comma separated), log max, stream maxlen. A
// compare-and-set: refused unless the idea is in the expected state.
var ideaSet = redis.NewScript(ideaNowLua + `
local id, expect, to, by = ARGV[1], ARGV[2], ARGV[3], ARGV[4]
for r in string.gmatch(ARGV[5], '[^,]+') do
  if r == by then return redis.error_reply('IDEA_RESERVED') end
end
if redis.call('HEXISTS', KEYS[2], by) == 1 then return redis.error_reply('IDEA_AGENT') end
local def = redis.call('HGET', KEYS[1], id)
local s = redis.call('HGET', KEYS[1], id .. '|s')
if not def or not s then return redis.error_reply('IDEA_GONE') end
if s ~= expect then return redis.error_reply('IDEA_CHANGED ' .. s) end
if s == to then return redis.error_reply('IDEA_SAME') end
local now = nowms()
local log = {}
local raw = redis.call('HGET', KEYS[1], id .. '|log')
if raw then log = cjson.decode(raw) end
table.insert(log, {from = s, to = to, by = by, at = now})
while #log > tonumber(ARGV[6]) do table.remove(log, 1) end
redis.call('HSET', KEYS[1], id .. '|s', to, id .. '|log', cjson.encode(log))
local title = cjson.decode(def)['title'] or ''
redis.call('XADD', KEYS[3], 'MAXLEN', '~', ARGV[7], '*', 'from', by, 'target', 'people', 'type', 'reply',
  'command', 'Idea ' .. id .. ' ' .. title .. ': ' .. s .. ' → ' .. to, 'wake', 'no', 'human', 'yes', 'text_complete', 'yes')
return 1`)

func oldAddIdea(ctx context.Context, b *Bus, def, req string) (string, error) {
	return ideaAdd.Run(ctx, b.r, []string{IdeasKey(b.project)}, def, req, ideaRequestLife.Milliseconds()).Text()
}

func oldSetIdeaState(ctx context.Context, b *Bus, id, from, to, by string) error {
	return ideaSet.Run(ctx, b.r, []string{IdeasKey(b.project), AgentsKey(b.project), StreamKey(b.project, "cmd")},
		id, from, to, by, strings.Join(reservedPeople, ","), ideaLogMax, streamMaxLen).Err()
}

// An older build beside this one, at the same time on the same keys: no number
// given twice, one winner per move, and each reads what the other wrote.
func TestIdeasBesideTheOldScripts(t *testing.T) {
	b := dialTest(t)
	cleanIdeas(t, b)
	ctx := context.Background()
	const n = 60
	ids := make([]string, n)
	for i, err := range together(n, func(i int) (err error) {
		if i%2 == 0 {
			ids[i], err = oldAddIdea(ctx, b, `{"title":"old","by":"coder","at":0}`, "")
		} else {
			ids[i], err = b.AddIdea(ctx, IdeaDef{Title: "new", By: "coder"})
		}
		return err
	}) {
		if err != nil {
			t.Fatalf("add %d: %v", i, err)
		}
	}
	titles := map[string]int{}
	ideas, err := b.Ideas(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for _, it := range ideas {
		titles[it.Title]++
		if it.At == 0 || it.State != IdeaToDiscuss {
			t.Fatalf("idea %+v", it)
		}
	}
	slices.Sort(ids)
	if len(slices.Compact(ids)) != n || titles["old"] != n/2 || titles["new"] != n/2 {
		t.Fatalf("%d adds gave %v", n, titles)
	}

	// Rounds of moves on one idea, old and new callers against each other.
	id, moves := ids[0], 0
	for round, from := 0, IdeaToDiscuss; round < 60; round++ {
		to := IdeaDoing
		if from == IdeaDoing {
			to = IdeaToDiscuss
		}
		errs := together(8, func(i int) error {
			if i%2 == 0 { // one trip against two: a head start to the new side evens the race
				time.Sleep(time.Duration(rand.Int64N(int64(time.Millisecond))))
				return oldSetIdeaState(ctx, b, id, from, to, "olduser")
			}
			return b.SetIdeaState(ctx, id, from, to, "newuser")
		})
		if won := count(errs, func(err error) bool { return err == nil }); won != 1 {
			t.Fatalf("round %d: %d winners: %v", round, won, errs)
		}
		moves++
		from = to
	}
	ideas, _ = b.Ideas(ctx)
	it := ideas[slices.IndexFunc(ideas, func(i Idea) bool { return i.ID == id })]
	if len(it.Log) != ideaLogMax {
		t.Fatalf("%d log lines after %d moves, want the newest %d", len(it.Log), moves, ideaLogMax)
	}
	by := map[string]int{}
	for i, l := range it.Log {
		by[l.By]++
		if i > 0 && l.From != it.Log[i-1].To {
			t.Fatalf("the log misses a move before %+v", l)
		}
	}
	if evs, _, _ := b.Recent(ctx, []string{"cmd"}, 1000); len(evs) != moves {
		t.Fatalf("%d messages for %d moves", len(evs), moves)
	}
	t.Logf("winners among the last %d moves: %v", ideaLogMax, by)

	// A request made by one side is found by the other, both ways.
	for _, first := range []string{"old", "new"} {
		req := NewIntentNonce()
		add := map[string]func() (string, error){
			"old": func() (string, error) { return oldAddIdea(ctx, b, `{"title":"once","by":"coder","at":0}`, req) },
			"new": func() (string, error) { return b.AddIdea(ctx, IdeaDef{Title: "once", By: "coder", Request: req}) },
		}
		second := map[string]string{"old": "new", "new": "old"}[first]
		a, err1 := add[first]()
		z, err2 := add[second]()
		if err1 != nil || err2 != nil || a != z {
			t.Fatalf("%s first: %q %v, then %q %v", first, a, err1, z, err2)
		}
	}
}

// What the new rules store and send is what the old scripts did, field for
// field; the times apart.
func TestIdeasStoredLikeTheOldScripts(t *testing.T) {
	ctx := context.Background()
	type stored struct {
		fields map[string]string
		msg    map[string]string
	}
	read := func(b *Bus) stored {
		h, err := b.r.HGetAll(ctx, IdeasKey(b.project)).Result()
		if err != nil {
			t.Fatal(err)
		}
		m, err := b.r.XRevRangeN(ctx, StreamKey(b.project, "cmd"), "+", "-", 1).Result()
		if err != nil || len(m) != 1 {
			t.Fatalf("%v %v", m, err)
		}
		return stored{h, toStringMap(m[0].Values)}
	}
	d := IdeaDef{Title: `a "quoted" <title> & é/ü`, Text: "line\n\ttab \u2028", By: "coder", Source: "docs/x.md"}
	def := `{"title":"a \"quoted\" \u003ctitle\u003e \u0026 é/ü","text":"line\n\ttab \u2028","by":"coder","at":0,"source":"docs/x.md"}`
	req := NewIntentNonce()
	was, is := dialTest(t), dialTest(t)
	cleanIdeas(t, was)
	cleanIdeas(t, is)
	id, err := oldAddIdea(ctx, was, def, req)
	if err != nil {
		t.Fatal(err)
	}
	d.Request = req
	if got, err := is.AddIdea(ctx, d); err != nil || got != id {
		t.Fatalf("id %q %v, want %q", got, err, id)
	}
	for _, s := range [][2]string{{IdeaToDiscuss, IdeaDecided}, {IdeaDecided, IdeaDoing}} {
		if err := oldSetIdeaState(ctx, was, id, s[0], s[1], "charlie"); err != nil {
			t.Fatal(err)
		}
		if err := is.SetIdeaState(ctx, id, s[0], s[1], "charlie"); err != nil {
			t.Fatal(err)
		}
	}
	a, z := read(was), read(is)
	if !maps.Equal(a.msg, z.msg) {
		t.Fatalf("the message was %q, is %q", a.msg, z.msg)
	}
	if ka, kz := slices.Sorted(maps.Keys(a.fields)), slices.Sorted(maps.Keys(z.fields)); !slices.Equal(ka, kz) {
		t.Fatalf("the fields were %q, are %q", ka, kz)
	}
	for _, f := range []string{"seq", id + "|s"} {
		if a.fields[f] != z.fields[f] {
			t.Errorf("%s was %q, is %q", f, a.fields[f], z.fields[f])
		}
	}
	ia, _ := was.Ideas(ctx)
	iz, _ := is.Ideas(ctx)
	for _, l := range [][]Idea{ia, iz} {
		if l[0].At == 0 || l[0].Log[1].At == 0 {
			t.Fatalf("no time: %+v", l[0])
		}
		l[0].At, l[0].Log[0].At, l[0].Log[1].At = 0, 0, 0
	}
	if fmt.Sprintf("%+v", ia) != fmt.Sprintf("%+v", iz) {
		t.Fatalf("read back\n%+v\nwant\n%+v", iz, ia)
	}
}
