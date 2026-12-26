package redisbroker_test

import (
	"context"
	"errors"
	"fmt"
	"os"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	. "github.com/netbja/agent-bus-monitor/broker"
	"github.com/netbja/agent-bus-monitor/broker/brokertest"
	"github.com/netbja/agent-bus-monitor/broker/redisbroker"
	"github.com/netbja/agent-bus-monitor/internal/testredis"
	"github.com/redis/go-redis/v9"
)

var ctx = context.Background()

// project is a Broker with its keys' full names, for what the tests do behind it.
type project struct {
	Broker
	name string
}

func (p project) key(k Key) string { return p.name + ":" + string(k) }

func open(r *redis.Client, name string) project { return project{redisbroker.New(r, name), name} }

func dial(t *testing.T) (project, *redis.Client) {
	t.Helper()
	testredis.Configure(t)
	opt, err := redis.ParseURL(os.Getenv("REDIS_URL"))
	if err != nil {
		t.Fatal(err)
	}
	r := redis.NewClient(opt)
	if err := r.Ping(ctx).Err(); err != nil {
		t.Fatalf("explicit test Redis unavailable: %v", err)
	}
	b := open(r, "tb"+strconv.FormatInt(time.Now().UnixNano(), 36))
	t.Cleanup(func() {
		recs, _ := b.List(ctx, "")
		for _, rec := range recs {
			r.Del(ctx, b.key(rec.Key))
		}
		r.Close()
	})
	return b, r
}

// engine is a project as the common suite wants it.
type engine struct {
	project
	r *redis.Client
}

func (e engine) Project() string { return e.name }

func (e engine) OpenReader(t *testing.T, journal Key, reader string) {
	must(t, e.r.XGroupCreate(ctx, e.key(journal), reader, "0").Err())
}

func (e engine) Pending(t *testing.T, journal Key, reader string) []brokertest.Pending {
	got, err := e.r.XPendingExt(ctx, &redis.XPendingExtArgs{Stream: e.key(journal), Group: reader, Start: "-", End: "+", Count: 99}).Result()
	must(t, err)
	var out []brokertest.Pending
	for _, p := range got {
		out = append(out, brokertest.Pending{ID: p.ID, Consumer: p.Consumer, Attempt: p.RetryCount})
	}
	return out
}

func (e engine) RemoveEntries(t *testing.T, journal Key, ids ...string) {
	must(t, e.r.XDel(ctx, e.key(journal), ids...).Err())
}

func (e engine) AppendAt(t *testing.T, journal Key, id string, fields map[string]string) {
	must(t, e.r.XAdd(ctx, &redis.XAddArgs{Stream: e.key(journal), ID: id, Values: fields}).Err())
}

func (e engine) Left(t *testing.T, k Key) time.Duration {
	left, err := e.r.PTTL(ctx, e.key(k)).Result()
	must(t, err)
	return max(left, 0)
}

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

// What every engine must do. The tests below are Redis's own.
func TestBroker(t *testing.T) {
	brokertest.Run(t, func(t *testing.T) brokertest.Engine {
		b, r := dial(t)
		return engine{b, r}
	})
}

func apply(t *testing.T, b project, c Change) Applied {
	t.Helper()
	done, err := b.Apply(ctx, c)
	if err != nil {
		t.Fatal(err)
	}
	return done
}

func get(t *testing.T, b project, reads ...Read) Snapshot {
	t.Helper()
	s, err := b.Get(ctx, reads...)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

var keep = AppendOptions{Keep: KeepActivity}

// seed is one record of each type.
func seed(t *testing.T, b project) {
	t.Helper()
	apply(t, b, Change{Writes: []Write{
		Set("lease", T("tok"), time.Minute), Set("plain", T("v"), 0),
		Put("m", T("f"), T("v")), Put("m", T("n"), T("7")), Put("m", T("word"), T("abc")),
		Append("j", keep, F("a", "1")),
	}})
}

// Go and the script name a map's state alike, whatever its bytes, and any
// change of it changes the name.
func TestUnchangedSeesEveryChange(t *testing.T) {
	b, r := dial(t)
	var writes []Write
	for i := range 600 { // past a listpack, so the hash gives its fields in another order
		writes = append(writes, Put("m", T(fmt.Sprintf("f%d", i)), T(strings.Repeat("é\x00", i%7))))
	}
	apply(t, b, Change{Writes: append(writes, Put("m", T("a"), T("bc")), Put("m", T("\xff\xfe"), T("\x00")), Put("m", T(""), T("")))})
	rev := get(t, b, All("m")).Found[0].Rev
	guard := Change{Guards: []Guard{Unchanged("m", rev)}, Writes: []Write{Set("ok", T("1"), 0)}}
	apply(t, b, guard)
	for name, change := range map[string]func(){
		"a value":           func() { r.HSet(ctx, b.key("m"), "f3", "other") },
		"a field more":      func() { r.HSet(ctx, b.key("m"), "zz", "") },
		"a field less":      func() { r.HDel(ctx, b.key("m"), "f4") },
		"a moved character": func() { r.HDel(ctx, b.key("m"), "a"); r.HSet(ctx, b.key("m"), "ab", "c") },
	} {
		rev := get(t, b, All("m")).Found[0].Rev
		change()
		if _, err := b.Apply(ctx, Change{Guards: []Guard{Unchanged("m", rev)}}); !errors.Is(err, ErrConflict) {
			t.Errorf("%s: %v, want a conflict", name, err)
		}
	}
}

// commands keeps the names of what a client sends.
type commands struct{ sent []string }

func (c *commands) DialHook(next redis.DialHook) redis.DialHook          { return next }
func (c *commands) ProcessHook(next redis.ProcessHook) redis.ProcessHook { return next }
func (c *commands) ProcessPipelineHook(next redis.ProcessPipelineHook) redis.ProcessPipelineHook {
	return func(ctx context.Context, cmds []redis.Cmder) error {
		for _, cmd := range cmds {
			c.sent = append(c.sent, strings.ToLower(cmd.Name()))
		}
		return next(ctx, cmds)
	}
}

// Every Get is one MULTI with TIME in it, of one record as of several. A user
// with no MULTI reads one record, TIME after it, and is refused several.
func TestGetIsOfOneInstant(t *testing.T) {
	b, r := dial(t)
	seed(t, b)
	last := get(t, b, Tail("j")).Found[0].Last.ID
	user := b.name + "-observer"
	if err := r.Do(ctx, "ACL", "SETUSER", user, "on", "nopass", "-@all", "+@read", "+@connection", "+time", "%R~*").Err(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { r.Do(ctx, "ACL", "DELUSER", user) })
	for _, protocol := range []int{2, 3} {
		client := func(user string) (project, *commands) {
			opt := *r.Options()
			opt.Protocol, opt.Dialer = protocol, nil
			if user != "" {
				opt.Username, opt.Password = user, "x"
			}
			c := redis.NewClient(&opt)
			t.Cleanup(func() { c.Close() })
			seen := &commands{}
			c.AddHook(seen)
			return open(c, b.name), seen
		}
		own, sent := client("")
		want := get(t, b, Value("plain"), Fields("m", "f", "zz"), All("m"), Tail("j"), Tail("none"), Entries("j", last, "1-1"))
		if got := get(t, own, Value("plain"), Fields("m", "f", "zz"), All("m"), Tail("j"), Tail("none"), Entries("j", last, "1-1")); !reflect.DeepEqual(got.Found, want.Found) {
			t.Fatalf("RESP%d: %+v, want %+v", protocol, got.Found, want.Found)
		}
		sent.sent = nil
		get(t, own, All("m"))
		if !slices.Equal(sent.sent, []string{"multi", "hgetall", "time", "exec"}) {
			t.Fatalf("RESP%d: one read sent %v", protocol, sent.sent)
		}
		observer, sent := client(user)
		for i, r := range []Read{Value("plain"), Fields("m", "f", "zz"), All("m"), Tail("j"), Tail("none"), Entries("j", last, "1-1"), Value("none")} {
			before := time.Now()
			s := get(t, observer, r)
			if i < 6 && !reflect.DeepEqual(s.Found[0], want.Found[i]) || i == 6 && s.Found[0].Exists {
				t.Fatalf("RESP%d: the observer's %+v: %+v", protocol, r, s.Found[0])
			}
			if s.Time.Sub(before).Abs() > time.Minute {
				t.Fatalf("time %v", s.Time)
			}
		}
		if last := sent.sent[len(sent.sent)-2:]; !slices.Equal(last, []string{"get", "time"}) {
			t.Fatalf("RESP%d: the observer sent %v", protocol, sent.sent)
		}
		if _, err := observer.Get(ctx, All("m"), Value("plain")); !errors.Is(err, ErrDenied) {
			t.Fatalf("RESP%d: the observer's two reads: %v", protocol, err)
		}
		if _, err := observer.Get(ctx, All("plain")); !errors.Is(err, ErrWrongType) {
			t.Fatalf("RESP%d: the observer's wrong type: %v", protocol, err)
		}
	}
}

// What only Redis can show: a sibling whose name begins with this one's, a score
// no operation wrote, and data that RESTORE takes back.
func TestListAndExport(t *testing.T) {
	b, r := dial(t)
	seed(t, b)
	sibling := open(r, b.name+"-2")
	apply(t, sibling, Change{Writes: []Write{Set("plain", T("v"), time.Minute)}})
	r.ZAdd(ctx, b.key("scored"), redis.Z{Member: "x"})
	recs, err := b.List(ctx, "")
	want := []Record{{Key: "j", Type: TypeJournal}, {Key: "lease", Type: TypeValue}, {Key: "m", Type: TypeMap}, {Key: "plain", Type: TypeValue}, {Key: "scored", Type: TypeDated}}
	if err != nil || !reflect.DeepEqual(recs, want) {
		t.Fatalf("%v %v, want %v", recs, err, want)
	}
	c, err := b.Export(ctx)
	if err != nil || len(c.Records) != len(want) || time.Since(c.Time).Abs() > time.Minute {
		t.Fatalf("%+v %v", c, err)
	}
	for i, rec := range c.Records {
		if rec.Record != want[i] || rec.Expires != (rec.Key == "lease") {
			t.Errorf("%+v", rec.Record)
		}
		if err := r.Restore(ctx, sibling.key("back:"+rec.Key), time.Minute, string(rec.Data)).Err(); err != nil {
			t.Errorf("%s does not restore: %v", rec.Key, err)
		}
	}
}

// before is a hook that runs do once, just before the first command or pipeline
// that holds one named in names, and keeps every command's words.
type before struct {
	names []string
	do    func()
	once  sync.Once
	sent  []string
}

func (h *before) see(cmds ...redis.Cmder) {
	for _, c := range cmds {
		h.sent = append(h.sent, strings.TrimSpace(strings.ToLower(fmt.Sprintln(c.Args()...))))
		if h.do != nil && slices.Contains(h.names, c.Name()) {
			h.once.Do(h.do)
		}
	}
}

func (h *before) DialHook(next redis.DialHook) redis.DialHook { return next }
func (h *before) ProcessHook(next redis.ProcessHook) redis.ProcessHook {
	return func(ctx context.Context, c redis.Cmder) error { h.see(c); return next(ctx, c) }
}
func (h *before) ProcessPipelineHook(next redis.ProcessPipelineHook) redis.ProcessPipelineHook {
	return func(ctx context.Context, cs []redis.Cmder) error { h.see(cs...); return next(ctx, cs) }
}

// hooked is b through a client of its own with h on it.
func hooked(t *testing.T, b project, r *redis.Client, h *before) project {
	t.Helper()
	opt := *r.Options()
	opt.Dialer = nil
	c := redis.NewClient(&opt)
	t.Cleanup(func() { c.Close() })
	c.AddHook(h)
	return open(c, b.name)
}

// pendingOne is journal cmd with one entry pending with coder, lease held.
func pendingOne(t *testing.T, b project, r *redis.Client, lease time.Duration) string {
	t.Helper()
	apply(t, b, Change{Writes: []Write{Set("lease", T("tok"), lease)}})
	id := apply(t, b, Change{Writes: []Write{Append("cmd", keep, F("command", "go"))}}).Results[0]
	if err := r.XGroupCreate(ctx, b.key("cmd"), "coder", "0").Err(); err != nil {
		t.Fatal(err)
	}
	if first, err := b.Take(ctx, takeCmd); err != nil || first == nil || first.ID != id {
		t.Fatalf("%+v %v", first, err)
	}
	return id
}

var takeCmd = TakeRequest{Journal: "cmd", Reader: "coder", Consumer: "c1", Lease: ValueIs("lease", "tok")}

// An entry acknowledged just before it is claimed again is not handed out: the
// next one is.
func TestTakeSkipsWhatWasJustAcknowledged(t *testing.T) {
	b, r := dial(t)
	id := pendingOne(t, b, r, time.Minute)
	next := apply(t, b, Change{Writes: []Write{Append("cmd", keep, F("command", "next"))}}).Results[0]
	b2 := hooked(t, b, r, &before{names: []string{"evalsha", "eval"}, do: func() {
		if err := b.Ack(ctx, AckRequest{Journal: "cmd", Reader: "coder", ID: id}); err != nil {
			t.Error(err)
		}
	}})
	got, err := b2.Take(ctx, takeCmd)
	if err != nil || got == nil || got.ID != next || got.Again || got.Attempt != 1 {
		t.Fatalf("%+v %v, want %s for the first time", got, err, next)
	}
}

// An export is of one instant: a change that updates one record and makes
// another, as it is taken, is in it whole or not at all.
func TestExportIsOneInstant(t *testing.T) {
	b, r := dial(t)
	apply(t, b, Change{Writes: []Write{Set("a", T("old"), 0), Set("c", T("x"), 0)}})
	b2 := hooked(t, b, r, &before{names: []string{"dump", "evalsha", "eval"}, do: func() {
		apply(t, b, Change{Writes: []Write{Set("a", T("new"), 0), Set("b", T("new"), 0), Drop("c"), Put("c", T("f"), T("v"))}})
	}})
	c, err := b2.Export(ctx)
	if err != nil {
		t.Fatal(err)
	}
	types := map[Key]Type{}
	for _, rec := range c.Records {
		types[rec.Key] = rec.Type
		if rec.Key == "a" {
			if err := r.Restore(ctx, b.key("back"), 0, string(rec.Data)).Err(); err != nil {
				t.Fatal(err)
			}
		}
	}
	was := map[Key]Type{"a": TypeValue, "c": TypeValue}
	is := map[Key]Type{"a": TypeValue, "b": TypeValue, "c": TypeMap}
	if v := r.Get(ctx, b.key("back")).Val(); !(v == "old" && reflect.DeepEqual(types, was) || v == "new" && reflect.DeepEqual(types, is)) {
		t.Fatalf("a is %q beside %v", v, types)
	}
}

// A Read is one command, with its limit in it.
func TestReadSendsOneCommand(t *testing.T) {
	b, r := dial(t)
	seed(t, b)
	for _, c := range []struct {
		limit int
		want  string
	}{{1, "xrange " + b.key("j") + " - + count 1"}, {0, "xrange " + b.key("j") + " - +"}} {
		h := &before{}
		b2 := hooked(t, b, r, h)
		if got, err := b2.Read(ctx, ReadRequest{Range: &Range{Journal: "j"}, Limit: c.limit}); err != nil || len(got) != 1 {
			t.Fatalf("%v %v", got, err)
		}
		if sent := slices.DeleteFunc(h.sent, func(s string) bool { return !strings.HasPrefix(s, "xr") }); !slices.Equal(sent, []string{c.want}) {
			t.Errorf("limit %d sent %q, want %q", c.limit, sent, c.want)
		}
	}
}

// A user who may read a record and not write it: refused as Redis reads KEYS,
// served when the guard is ReadOnly, and never a write of that record.
func TestAReadOnlyGuardAsksNoRightToWrite(t *testing.T) {
	b, r := dial(t)
	seed(t, b)
	user := b.name + "-own"
	if err := r.Do(ctx, "ACL", "SETUSER", user, "on", "nopass", "+@all", "%R~*", "~"+b.key("out")).Err(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { r.Do(ctx, "ACL", "DELUSER", user) })
	opt := *r.Options()
	opt.Username, opt.Password, opt.Dialer = user, "x", nil
	as := redis.NewClient(&opt)
	t.Cleanup(func() { as.Close() })
	own := open(as, b.name)
	write := Put("out", T("f"), T("x"))
	holds, fails := FieldIs("m", "f", "v"), FieldIs("m", "f", "w")
	if _, err := own.Apply(ctx, Change{Guards: []Guard{holds}, Writes: []Write{write}}); !errors.Is(err, ErrDenied) {
		t.Fatalf("a plain guard: %v", err)
	}
	if _, err := own.Apply(ctx, Change{Guards: []Guard{fails.Reading()}, Writes: []Write{write}}); !errors.Is(err, ErrConflict) {
		t.Fatalf("one that fails: %v", err)
	}
	if _, err := own.Apply(ctx, Change{Guards: []Guard{holds.Reading()}, Writes: []Write{write, Put("m", T("f"), T("x"))}}); !errors.Is(err, ErrDenied) {
		t.Fatalf("a write of what it may only read: %v", err)
	}
	if n := len(get(t, b, All("out")).Found[0].Fields); n != 0 {
		t.Fatalf("a refusal wrote %d fields", n)
	}
	if _, err := own.Apply(ctx, Change{Guards: []Guard{holds.Reading()}, Writes: []Write{write}}); err != nil {
		t.Fatalf("one that holds: %v", err)
	}
}

// No error of an operation is a Redis type, and a refusal by the ACL says so.
func TestErrorsAreTheBrokers(t *testing.T) {
	b, r := dial(t)
	seed(t, b)
	user := b.name + "-reader"
	if err := r.Do(ctx, "ACL", "SETUSER", user, "on", "nopass", "-@all", "+@read", "+@connection", "+time", "%R~*").Err(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { r.Do(ctx, "ACL", "DELUSER", user) })
	opt := *r.Options()
	opt.Username, opt.Password, opt.Dialer = user, "x", nil
	as := redis.NewClient(&opt)
	reader := open(as, b.name)
	if s, err := reader.Get(ctx, All("m")); err != nil || s.Found[0].Fields["f"] != "v" {
		t.Fatalf("a read-only user reads one record: %v", err)
	}
	_, denied := reader.Apply(ctx, Change{Writes: []Write{Put("m", T("f"), T("x"))}})
	if !errors.Is(denied, ErrDenied) || !strings.Contains(denied.Error(), "NOPERM") {
		t.Fatalf("%v", denied)
	}
	as.Close()
	_, closed := reader.Get(ctx, All("m"))
	_, wrong := b.Get(ctx, Value("m"))
	for _, err := range []error{denied, closed, wrong} {
		var reply redis.Error
		if err == nil || errors.As(err, &reply) || errors.Is(err, redis.Nil) || errors.Is(err, redis.ErrClosed) {
			t.Errorf("%T %v", err, err)
		}
	}
	// One command refused inside the MULTI: its own reason, not the abort's.
	if err := r.Do(ctx, "ACL", "SETUSER", user, "+@all", "-time").Err(); err != nil {
		t.Fatal(err)
	}
	as = redis.NewClient(&opt)
	defer as.Close()
	if _, err := open(as, b.name).Get(ctx, All("m")); !errors.Is(err, ErrDenied) || !strings.Contains(err.Error(), "'time'") {
		t.Errorf("no TIME: %v", err)
	}
	gone, cancel := context.WithCancel(ctx)
	cancel()
	if _, err := b.Get(gone, All("m")); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
}

// The broker's floor is Redis 7.2 (herdr-exit 6.3): no command newer than it,
// a field's expiry the first of them.
func TestScriptsKeepTheFloor(t *testing.T) {
	src, err := os.ReadFile("apply.go")
	if err != nil {
		t.Fatal(err)
	}
	for _, cmd := range []string{"HEXPIRE", "HPEXPIRE", "HSETEX", "HGETDEL", "XACKDEL", "XDELEX"} {
		if strings.Contains(string(src), "'"+cmd+"'") {
			t.Errorf("the script calls %s", cmd)
		}
	}
}
