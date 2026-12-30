package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/redis/go-redis/v9"

	"github.com/netbja/agent-bus-monitor/broker"
	"github.com/netbja/agent-bus-monitor/broker/redisbroker"
	"github.com/netbja/agent-bus-monitor/broker/sqlitebroker"
	"github.com/netbja/agent-bus-monitor/bus"
	"github.com/netbja/agent-bus-monitor/internal/testredis"
)

const demo = "migdemo"

var ctx = context.Background()

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

// world is a project on Redis with a record of each type, written as agentbus does.
func world(t *testing.T) (*redis.Client, *redisbroker.Broker) {
	t.Helper()
	testredis.Configure(t)
	c, err := bus.Connect("")
	must(t, err)
	r := c.Redis()
	clean := func() { bus.DeleteProject(ctx, c, demo) }
	clean()
	t.Cleanup(func() { clean(); c.Close() })
	b := redisbroker.New(r, demo)
	keep := broker.AppendOptions{Keep: broker.KeepAll}
	ws := []broker.Write{
		broker.Set("project-id", broker.T(strings.Repeat("a", 32)), 0), broker.Set("pause", broker.T(""), time.Hour),
		broker.Put("board", broker.T("t1"), broker.T("é\n\"x\"\x00")), broker.Put("board", broker.T("t2"), broker.T("")),
		broker.AddMember("set", "one"), broker.AddMember("set", "two"), broker.AddDated("dated", "m"),
		broker.Push("list", broker.T("b")), broker.Push("list", broker.T("a")), broker.Push("list", broker.T("b")),
	}
	for range page + 5 { // more than one page
		ws = append(ws, broker.Append("cmd", keep, broker.F("a", "1")))
	}
	_, err = b.Apply(ctx, broker.Change{Writes: ws})
	must(t, err)
	return r, b
}

func copied(t *testing.T, r *redis.Client) *sqlitebroker.Store {
	t.Helper()
	p, err := readRedis(ctx, r, demo)
	must(t, err)
	path := filepath.Join(t.TempDir(), demo+".db")
	must(t, writeFile(ctx, path, demo, p))
	k, err := sqlitebroker.Open(path, demo)
	must(t, err)
	t.Cleanup(func() { k.Close() })
	return k
}

// The native broker gives what Redis gave, for every kind of read.
func TestTheBrokersAgree(t *testing.T) {
	r, from := world(t)
	to := copied(t, r)
	a, err := from.List(ctx, "")
	must(t, err)
	b, err := to.List(ctx, "")
	must(t, err)
	if !slices.Equal(a, b) || len(a) != 7 {
		t.Errorf("%v\n%v", a, b)
	}
	reads := []broker.Read{broker.Value("project-id"), broker.Value("pause"), broker.All("board"), broker.Members("set"),
		broker.Items("list"), broker.Tail("cmd")}
	x, err := from.Get(ctx, reads...)
	must(t, err)
	y, err := to.Get(ctx, reads...)
	must(t, err)
	for i := range reads {
		x.Found[i].Rev, y.Found[i].Rev = "", ""
		if !reflect.DeepEqual(x.Found[i], y.Found[i]) {
			t.Errorf("%s: %+v, then %+v", reads[i].Key, x.Found[i], y.Found[i])
		}
	}
	all := broker.ReadRequest{Range: &broker.Range{Journal: "cmd"}}
	ex, err := from.Read(ctx, all)
	must(t, err)
	ey, err := to.Read(ctx, all)
	must(t, err)
	if !reflect.DeepEqual(ex, ey) || len(ex) != page+5 {
		t.Errorf("%d entries, then %d", len(ex), len(ey))
	}
	if _, err := to.Apply(ctx, broker.Change{Guards: []broker.Guard{broker.NoExpiry("pause")}}); err == nil {
		t.Error("the expiry is lost")
	}
	score := r.ZScore(ctx, demo+":dated", "m").Val()
	if p, err := readRedis(ctx, r, demo); err != nil || p["dated"].fields["m"] != fmt.Sprintf("%.0f", score) || score < 1e12 {
		t.Errorf("a date: %v %v", score, err)
	}
	if _, err := to.Apply(ctx, broker.Change{Guards: []broker.Guard{broker.HasMember("dated", "m")}, Writes: []broker.Write{broker.RemoveOlder("dated", time.Hour)}}); err != nil {
		t.Errorf("the dated set: %v", err)
	}
	// The project goes on: a list, a dated set and a journal take more after what they had.
	got, err := to.Apply(ctx, broker.Change{Writes: []broker.Write{broker.Push("list", broker.T("z")), broker.AddDated("dated", "n"),
		broker.Append("cmd", broker.AppendOptions{Keep: broker.KeepAll}, broker.F("a", "2"))}})
	must(t, err)
	s, err := to.Get(ctx, broker.Items("list"), broker.Tail("cmd"))
	must(t, err)
	if !slices.Equal(s.Found[0].Items, []string{"b", "a", "b", "z"}) || s.Found[1].Last.ID != got.Results[2] {
		t.Errorf("%+v", s.Found)
	}
}

// A reader goes on where it was: what it did not confirm comes again, with its
// attempts, then what it never had.
func TestAReaderGoesOn(t *testing.T) {
	r, from := world(t)
	key := demo + ":cmd"
	must(t, r.XGroupCreate(ctx, key, "coder", "0").Err())
	msgs, err := r.XReadGroup(ctx, &redis.XReadGroupArgs{Group: "coder", Consumer: "h1", Streams: []string{key, ">"}, Count: 3}).Result()
	must(t, err)
	ids := msgs[0].Messages
	must(t, r.XAck(ctx, key, "coder", ids[0].ID).Err())
	must(t, r.XDel(ctx, key, ids[2].ID).Err()) // removed while it was pending
	must(t, r.XGroupCreate(ctx, key, "idle", "$").Err())
	next, err := from.Read(ctx, broker.ReadRequest{Range: &broker.Range{Journal: "cmd", First: ids[2].ID}, Limit: 1})
	must(t, err)

	to := copied(t, r)
	_, err = to.Apply(ctx, broker.Change{Writes: []broker.Write{broker.Set("lease", broker.T("tok"), 0)}})
	must(t, err)
	take := func() *broker.Taken {
		t.Helper()
		got, err := to.Take(ctx, broker.TakeRequest{Journal: "cmd", Reader: "coder", Consumer: "h1", Lease: broker.ValueIs("lease", "tok")})
		must(t, err)
		return got
	}
	got := take()
	if got == nil || got.ID != ids[1].ID || got.Attempt < 2 || !got.Again {
		t.Fatalf("%+v, want %s again", got, ids[1].ID)
	}
	must(t, to.Ack(ctx, broker.AckRequest{Journal: "cmd", Reader: "coder", ID: got.ID}))
	if got = take(); got == nil || got.ID != ids[2].ID || got.Fields != nil {
		t.Fatalf("%+v, want %s without its fields", got, ids[2].ID)
	}
	must(t, to.Ack(ctx, broker.AckRequest{Journal: "cmd", Reader: "coder", ID: got.ID}))
	if got = take(); got == nil || got.ID != next[0].ID {
		t.Errorf("%+v, want %s", got, next[0].ID)
	}
}

// An id is never given again, even when the last entry was removed, and that entry
// stays counted.
func TestTheLastIDStays(t *testing.T) {
	r, _ := world(t)
	key := demo + ":late"
	at := time.Now().Add(time.Hour).UnixMilli()
	must(t, r.XAdd(ctx, &redis.XAddArgs{Stream: key, ID: "5-1", Values: []string{"a", "1"}}).Err())
	gone, err := r.XAdd(ctx, &redis.XAddArgs{Stream: key, ID: fmt.Sprintf("%d-4", at), Values: []string{"a", "2"}}).Result()
	must(t, err)
	must(t, r.XDel(ctx, key, gone).Err())
	to := copied(t, r)
	got, err := to.Apply(ctx, broker.Change{Writes: []broker.Write{broker.Append("late", broker.AppendOptions{Keep: broker.KeepAll}, broker.F("a", "3"))}})
	must(t, err)
	if want := fmt.Sprintf("%d-5", at); got.Results[0] != want {
		t.Errorf("%s, want %s", got.Results[0], want)
	}
	if s, err := to.Get(ctx, broker.Tail("late")); err != nil || s.Found[0].Added != 3 || s.Found[0].Removed != gone {
		t.Errorf("%+v %v, want 3 entries ever added and %s removed", s.Found, err, gone)
	}
}

// hook runs before each command of a client.
type hook func(redis.Cmder)

func (h hook) DialHook(next redis.DialHook) redis.DialHook { return next }
func (h hook) ProcessPipelineHook(next redis.ProcessPipelineHook) redis.ProcessPipelineHook {
	return next
}
func (h hook) ProcessHook(next redis.ProcessHook) redis.ProcessHook {
	return func(ctx context.Context, cmd redis.Cmder) error { h(cmd); return next(ctx, cmd) }
}

// A journal that changes between the calls that read it is read again: what is
// kept is one instant of it.
func TestAJournalIsReadAtOneInstant(t *testing.T) {
	r, _ := world(t)
	key := demo + ":cmd"
	must(t, r.XGroupCreate(ctx, key, "coder", "0").Err())
	hand := func() []redis.XMessage {
		got, err := r.XReadGroup(ctx, &redis.XReadGroupArgs{Group: "coder", Consumer: "h1", Streams: []string{key, ">"}, Count: 1}).Result()
		must(t, err)
		return got[0].Messages
	}
	first := hand()
	add := func() { must(t, r.XAdd(ctx, &redis.XAddArgs{Stream: key, Values: []string{"a", "late"}}).Err()) }
	c, err := bus.Connect("")
	must(t, err)
	other := c.Redis()
	defer other.Close()
	var at string
	var change func()
	n, on, every := 0, 1, false
	other.AddHook(hook(func(cmd redis.Cmder) {
		if strings.HasPrefix(strings.ToLower(fmt.Sprintln(cmd.Args()...)), at+" ") {
			if n++; n == on || every {
				change()
			}
		}
	}))
	for what, change1 := range map[string]func(){
		"an append":       add,
		"an entry handed": func() { hand() },
		"one confirmed":   func() { must(t, r.XAck(ctx, key, "coder", first[0].ID).Err()) },
		"one removed": func() {
			oldest, err := r.XRangeN(ctx, key, "-", "+", 1).Result()
			must(t, err)
			must(t, r.XDel(ctx, key, oldest[0].ID).Err())
		},
	} {
		for _, at = range []string{"xrange", "xinfo groups"} {
			n, on, change = 0, 1, change1
			if what == "one removed" {
				on = 2 // once the page that holds it is read
			}
			if at == "xinfo groups" && (on == 2 || what == "one confirmed") {
				continue
			}
			got, err := readRecord(ctx, other, key)
			must(t, err)
			want, err := readRecord(ctx, r, key)
			must(t, err)
			if !same(*got, *want) || n < 2 {
				t.Errorf("%s at %s: not the journal as it is now, read %d times", what, at, n)
			}
		}
	}
	at, change, every = "xrange", add, true
	if _, err := readRecord(ctx, other, key); err == nil || !strings.Contains(err.Error(), "it changed each of the 10 times") {
		t.Errorf("a journal that never rests: %v", err)
	}
}

// Each difference is found, in whatever a record holds.
func TestDifferences(t *testing.T) {
	r, _ := world(t)
	must(t, r.XGroupCreate(ctx, demo+":cmd", "coder", "0").Err())
	must(t, r.XReadGroup(ctx, &redis.XReadGroupArgs{Group: "coder", Consumer: "h1", Streams: []string{demo + ":cmd", ">"}, Count: 1}).Err())
	read := func() project {
		p, err := readRedis(ctx, r, demo)
		must(t, err)
		return p
	}
	if d := differences(read(), read()); len(d) > 0 {
		t.Fatalf("the same project: %v", d)
	}
	for name, c := range map[string]struct {
		key  broker.Key
		hurt func(project)
	}{
		"a value":       {"project-id", func(p project) { p["project-id"].value = "b" }},
		"an expiry":     {"pause", func(p project) { p["pause"].expires++ }},
		"a field":       {"board", func(p project) { p["board"].fields["t2"] = "x" }},
		"a member":      {"set", func(p project) { delete(p["set"].fields, "one") }},
		"a date":        {"dated", func(p project) { p["dated"].fields["m"] = "1" }},
		"an order":      {"list", func(p project) { slices.Reverse(p["list"].items[:2]) }},
		"an entry":      {"cmd", func(p project) { p["cmd"].entries[9].fields["a"] = "9" }},
		"an entry's id": {"cmd", func(p project) { p["cmd"].entries[9].id.n += 5000 }},
		"a last id":     {"cmd", func(p project) { p["cmd"].last.n++ }},
		"a count":       {"cmd", func(p project) { p["cmd"].added++ }},
		"a deletion":    {"cmd", func(p project) { p["cmd"].gone.n++ }},
		"a cursor":      {"cmd", func(p project) { p["cmd"].readers["coder"] = id{} }},
		"an attempt":    {"cmd", func(p project) { p["cmd"].pending[0].attempt++ }},
		"a time":        {"cmd", func(p project) { p["cmd"].pending[0].since -= 5000 }},
		"a record less": {"set", func(p project) { delete(p, "set") }},
	} {
		p := read()
		c.hurt(p)
		if d := differences(read(), p); !slices.Equal(d, []string{string(c.key)}) {
			t.Errorf("%s: %v", name, d)
		}
	}
	past := project{"x": {kind: broker.TypeValue, expires: 1}}
	if d := differences(past, project{}); len(d) > 0 {
		t.Errorf("one whose time ran out: %v", d)
	}
}

// The command leaves Redis and its folder as they were.
func TestRehearsal(t *testing.T) {
	r, _ := world(t)
	before, err := readRedis(ctx, r, demo)
	must(t, err)
	dir := t.TempDir()
	call := func(args ...string) (int, string) {
		var out bytes.Buffer
		code := run(ctx, append([]string{"--dir", dir}, args...), &out, &out)
		if left, _ := os.ReadDir(dir); len(left) > 0 {
			t.Errorf("%v: left %v", args, left)
		}
		return code, out.String()
	}
	if code, out := call(demo); code != 0 || !strings.Contains(out, demo+": OK, 7 records, 1005 journal entries, 0 not confirmed") {
		t.Errorf("%d %s", code, out)
	}
	after, err := readRedis(ctx, r, demo)
	must(t, err)
	if d := differences(before, after); len(d) > 0 {
		t.Errorf("Redis changed: %v", d)
	}
	if code, out := call("absent"); code != 1 || !strings.Contains(out, "it is not on this Redis") {
		t.Errorf("%d %s", code, out)
	}
	for _, args := range [][]string{{}, {"--all", demo}, {"Bad*"}} {
		if code, _ := call(args...); code != 2 {
			t.Errorf("%v: %d", args, code)
		}
	}
	for what, hurt := range map[string]func(){
		"not UTF-8": func() { r.HSet(ctx, demo+":bad", "f", "\xff") },
		"twice":     func() { r.XAdd(ctx, &redis.XAddArgs{Stream: demo + ":bad", Values: []string{"a", "1", "a", "2"}}) },
		"no time":   func() { r.ZAdd(ctx, demo+":bad", redis.Z{Score: 1.5, Member: "m"}) },
	} {
		r.Del(ctx, demo+":bad")
		hurt()
		if code, out := call(demo); code != 1 || !strings.Contains(out, demo+":bad: ") || !strings.Contains(out, what) {
			t.Errorf("%s: %d %s", what, code, out)
		}
	}
	// A copy that stays is named, and the last line does not deny it.
	r.Del(ctx, demo+":bad")
	defer func() { removeAll = os.RemoveAll }()
	removeAll = func(p string) error { return errors.Join(os.RemoveAll(p), errors.New("held")) }
	if code, out := call(demo); code != 1 || !strings.Contains(out, "is left: "+dir) || strings.Contains(out, "are deleted") {
		t.Errorf("a copy left: %d %s", code, out)
	}
}
