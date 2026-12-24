package redisbroker_test

import (
	"context"
	"crypto/sha1"
	"encoding/hex"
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

func TestHello(t *testing.T) {
	b, _ := dial(t)
	h, err := b.Hello(ctx)
	if err != nil || h.Protocol != Protocol || h.Project != b.name || time.Since(h.Time).Abs() > time.Minute || h.Caller != "" {
		t.Fatalf("%+v %v", h, err)
	}
}

func TestGet(t *testing.T) {
	b, _ := dial(t)
	seed(t, b)
	s := get(t, b, Value("plain"), Value("none"), Fields("m", "f", "zz"), All("m"), All("none"), Tail("j"), Tail("none"))
	if time.Since(s.Time).Abs() > time.Minute {
		t.Fatalf("time %v", s.Time)
	}
	f := s.Found
	if !f[0].Exists || f[0].Value != "v" || f[1].Exists {
		t.Fatalf("values %+v %+v", f[0], f[1])
	}
	if !reflect.DeepEqual(f[2].Fields, map[string]string{"f": "v"}) || len(f[3].Fields) != 3 || f[3].Rev == "" {
		t.Fatalf("maps %+v %+v", f[2], f[3])
	}
	if len(f[4].Fields) != 0 || f[4].Rev != "" || f[6].Last != nil || f[6].Rev != "" {
		t.Fatalf("absent %+v %+v", f[4], f[6])
	}
	if f[5].Last == nil || f[5].Last.Fields["a"] != "1" || f[5].Last.Journal != "j" {
		t.Fatalf("tail %+v", f[5])
	}
	if one := get(t, b, All("m")); !reflect.DeepEqual(one.Found[0], f[3]) {
		t.Fatalf("alone %+v, with others %+v", one.Found[0], f[3])
	}
	for _, r := range []Read{Value("m"), All("plain"), Tail("m")} {
		if _, err := b.Get(ctx, r); !errors.Is(err, ErrWrongType) {
			t.Errorf("%+v: %v, want ErrWrongType", r, err)
		}
		if _, err := b.Get(ctx, Value("plain"), r); !errors.Is(err, ErrWrongType) {
			t.Errorf("%+v beside another: %v, want ErrWrongType", r, err)
		}
	}
	if _, err := b.Get(ctx, Value("a b")); !errors.Is(err, ErrInvalid) {
		t.Fatal(err)
	}
}

// Every guard, holding and not; a change it refuses writes nothing, and says
// which guard it was.
func TestApplyGuards(t *testing.T) {
	b, _ := dial(t)
	seed(t, b)
	s := get(t, b, All("m"), Tail("j"), All("none"), Tail("none"), Value("plain"), Value("none"))
	m, j := s.Found[0].Rev, s.Found[1].Rev
	for i, c := range []struct {
		g  Guard
		ok bool
	}{
		{ValueIs("lease", "tok"), true}, {ValueIs("lease", "other"), false}, {ValueIs("none", ""), false},
		{ValueIsFor("lease", "tok", 30*time.Second), true}, {ValueIsFor("lease", "tok", 2*time.Minute), false},
		{Absent("none"), true}, {Absent("m"), false}, {Present("m"), true}, {Present("none"), false},
		{NoExpiry("plain"), true}, {NoExpiry("m"), true}, {NoExpiry("none"), true}, {NoExpiry("lease"), false},
		{ValueWas("plain", s.Found[4]), true}, {ValueWas("plain", s.Found[5]), false}, {ValueWas("none", s.Found[5]), true}, {ValueWas("none", s.Found[4]), false},
		{FieldIs("m", "f", "v"), true}, {FieldIs("m", "f", "w"), false}, {FieldIs("m", "zz", ""), false}, {FieldIs("none", "f", "v"), false},
		{FieldAbsent("m", "zz"), true}, {FieldAbsent("none", "f"), true}, {FieldAbsent("m", "f"), false},
		{FieldPresent("m", "f"), true}, {FieldPresent("m", "zz"), false},
		{FieldWas("m", "f", map[string]string{"f": "v"}), true}, {FieldWas("m", "f", nil), false}, {FieldWas("m", "zz", nil), true},
		{Unchanged("m", m), true}, {Unchanged("m", "x"), false}, {Unchanged("none", s.Found[2].Rev), true}, {Unchanged("none", s.Found[3].Rev), true}, {Unchanged("m", s.Found[2].Rev), false}, {Unchanged("m", ""), false},
		{Unchanged("j", j), true}, {Unchanged("j", ""), false},
		{EntryPresent("j", s.Found[1].Last.ID), true}, {EntryPresent("j", "1-1"), false}, {EntryPresent("none", "1-1"), false},
		{NotAfter(time.Now().Add(time.Minute)), true}, {NotAfter(time.Now().Add(-time.Minute)), false},
	} {
		f := "w" + strconv.Itoa(i)
		_, err := b.Apply(ctx, Change{Guards: []Guard{Present("m"), c.g}, Writes: []Write{Put("out", T(f), T("x"))}})
		if c.ok && err != nil {
			t.Errorf("%+v: %v", c.g, err)
		}
		var conflict *Conflict
		if !c.ok && (!errors.Is(err, ErrConflict) || !errors.As(err, &conflict) || conflict.Guard != 1) {
			t.Errorf("%+v: %v, want a conflict on guard 1", c.g, err)
		}
		if _, wrote := get(t, b, All("out")).Found[0].Fields[f]; wrote != c.ok {
			t.Errorf("%+v: wrote %v", c.g, wrote)
		}
	}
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

// A journal's state is its last id, its length and the entries ever added: the
// last id alone would miss an earlier entry's removal. Go and the script name it
// alike.
func TestUnchangedSeesEveryChangeOfAJournal(t *testing.T) {
	b, r := dial(t)
	k := b.key("j")
	var ids []string
	add := func() { ids = append(ids, r.XAdd(ctx, &redis.XAddArgs{Stream: k, Values: []string{"a", "1"}}).Val()) }
	for range 6 {
		add()
	}
	for _, c := range []struct {
		name   string
		change func()
	}{
		{"nothing", func() {}},
		{"an entry more", add},
		{"an earlier entry removed", func() { r.XDel(ctx, k, ids[2]) }},
		{"the last entry removed", func() { r.XDel(ctx, k, ids[len(ids)-1]) }},
		{"one added, one removed", func() { add(); r.XDel(ctx, k, ids[1]) }},
		{"trimmed", func() { r.XTrimMaxLen(ctx, k, 2) }},
		{"emptied", func() { r.XTrimMaxLen(ctx, k, 0) }},
		{"nothing, of an empty one", func() {}},
		{"dropped", func() { r.Del(ctx, k) }},
	} {
		rev := get(t, b, Tail("j")).Found[0].Rev
		c.change()
		_, err := b.Apply(ctx, Change{Guards: []Guard{Unchanged("j", rev)}, Writes: []Write{Put("out", T("f"), T(c.name))}})
		if same := strings.HasPrefix(c.name, "nothing"); same && err != nil || !same && !errors.Is(err, ErrConflict) {
			t.Errorf("%s: %v", c.name, err)
		}
	}
	if f := get(t, b, Tail("j")).Found[0]; f.Rev != "" || f.Last != nil {
		t.Fatalf("dropped: %+v", f)
	}
}

// Entries are found by id, those that left the journal are not; an entry
// removed after the read refuses the change that needs it.
func TestEntries(t *testing.T) {
	b, r := dial(t)
	done := apply(t, b, Change{Writes: []Write{Append("j", keep, F("a", "1")), Append("j", keep, F("a", "2"))}})
	first, second := done.Results[0], done.Results[1]
	s := get(t, b, Entries("j", second, "1-1", first), Entries("none", first), Value("none"))
	if e := s.Found[0].Entries; len(e) != 2 || e[first].Fields["a"] != "1" || e[second].Fields["a"] != "2" || e[first].Journal != "j" {
		t.Fatalf("%+v", e)
	}
	if len(s.Found[1].Entries) != 0 {
		t.Fatalf("%+v", s.Found[1])
	}
	if err := r.XDel(ctx, b.name+":j", first).Err(); err != nil {
		t.Fatal(err)
	}
	if _, err := b.Apply(ctx, Change{Guards: []Guard{EntryPresent("j", first)}, Writes: []Write{Set("out", T("x"), 0)}}); !errors.Is(err, ErrConflict) {
		t.Fatalf("%v, want a conflict", err)
	}
	if _, err := b.Get(ctx, Entries("j")); !errors.Is(err, ErrInvalid) {
		t.Fatalf("no id: %v", err)
	}
}

// Later and Seconds are the time of the change, the one Applied gives.
func TestTimesOfTheChange(t *testing.T) {
	b, _ := dial(t)
	done := apply(t, b, Change{Writes: []Write{Put("m", T("now"), Now()), Put("m", T("later"), Later(90*time.Second)), Put("m", T("sec"), Seconds())}})
	at := done.Time.UnixMilli()
	want := map[string]string{"now": strconv.FormatInt(at, 10), "later": strconv.FormatInt(at+90000, 10), "sec": strconv.FormatInt(at/1000, 10)}
	if got := get(t, b, All("m")).Found[0].Fields; !reflect.DeepEqual(got, want) {
		t.Fatalf("%v, want %v", got, want)
	}
}

// ExpireIfNone sets an expiry once: a later one does not move it.
func TestExpireIfNone(t *testing.T) {
	b, r := dial(t)
	left := func() time.Duration { return r.PTTL(ctx, b.name+":m").Val() }
	apply(t, b, Change{Writes: []Write{Add("m", "n", 1), ExpireIfNone("m", time.Hour)}})
	if d := left(); d <= 59*time.Minute || d > time.Hour {
		t.Fatalf("expires in %v, want an hour", d)
	}
	apply(t, b, Change{Writes: []Write{Add("m", "n", 1), ExpireIfNone("m", 2*time.Hour)}})
	if d := left(); d > time.Hour {
		t.Fatalf("the expiry moved to %v", d)
	}
	apply(t, b, Change{Writes: []Write{Expire("m", 2*time.Hour)}})
	if d := left(); d <= time.Hour {
		t.Fatalf("Expire left it at %v", d)
	}
}

// A chained append links to the entry before it; one that cannot be written is
// left out, and the change it goes with stands.
func TestChain(t *testing.T) {
	b, r := dial(t)
	opts := AppendOptions{Keep: KeepFor, For: time.Hour, Chain: true}
	line := func() Write { return Append("trail", opts, F("action", "a"), Pair{Name: "note", Value: T("x\ny")}) }
	for range 3 {
		if done := apply(t, b, Change{Writes: []Write{line()}}); done.Results[0] == "" {
			t.Fatal("no link")
		}
	}
	links, err := r.XRange(ctx, b.name+":trail", "-", "+").Result()
	if err != nil || len(links) != 3 {
		t.Fatalf("%v %v", links, err)
	}
	prev := ""
	for i, l := range links {
		sum := sha1.Sum([]byte(strings.Join([]string{prev, l.Values["at"].(string), "a", "x\ny"}, "\n")))
		if want := hex.EncodeToString(sum[:]); l.Values["prev"] != prev || l.Values["hash"] != want {
			t.Fatalf("link %d: %v, want prev %q hash %q", i, l.Values, prev, want)
		}
		prev = l.Values["hash"].(string)
	}
	if err := r.Set(ctx, b.name+":broken", "no journal", 0).Err(); err != nil {
		t.Fatal(err)
	}
	done := apply(t, b, Change{Writes: []Write{Append("broken", opts, F("action", "a")), Put("out", T("f"), T("v"))}})
	if done.Results[0] != "" || get(t, b, All("out")).Found[0].Fields["f"] != "v" {
		t.Fatalf("%+v", done)
	}
}

// KeepFor drops what is older than its age, the others keep about their number.
func TestRetentions(t *testing.T) {
	b, r := dial(t)
	if err := r.XAdd(ctx, &redis.XAddArgs{Stream: b.name + ":aged", ID: "1000-0", Values: []string{"a", "old"}}).Err(); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		apply(t, b, Change{Writes: []Write{Append("aged", AppendOptions{Keep: KeepFor, For: time.Hour}, F("a", "new"))}})
	}
	if left, err := r.XRange(ctx, b.name+":aged", "-", "+").Result(); err != nil || len(left) != 2 || left[0].Values["a"] != "new" {
		t.Fatalf("%v %v", left, err)
	}
	for keep, most := range map[Retention]int{KeepEvents: redisbroker.EventEntries, KeepReadings: redisbroker.ReadingEntries} {
		j := b.name + ":" + string(keep)
		pipe := r.Pipeline()
		for range most + 500 {
			pipe.XAdd(ctx, &redis.XAddArgs{Stream: j, Values: []string{"a", "1"}})
		}
		if _, err := pipe.Exec(ctx); err != nil {
			t.Fatal(err)
		}
		apply(t, b, Change{Writes: []Write{Append(Key(keep), AppendOptions{Keep: keep}, F("a", "2"))}})
		if n := r.XLen(ctx, j).Val(); int(n) < most || int(n) > most+200 {
			t.Fatalf("%s: %d entries kept, want about %d", keep, n, most)
		}
	}
}

// NotAfter holds at its own millisecond and no later: "before t" is t less one.
func TestNotAfterHoldsAtItsOwnMillisecond(t *testing.T) {
	b, _ := dial(t)
	held, refused := false, false
	for end := time.Now().Add(20 * time.Second); !(held && refused); {
		if time.Now().After(end) {
			t.Fatalf("never met the edge: held at it %v, refused just after it %v", held, refused)
		}
		limit := get(t, b, Value("none")).Time.Truncate(time.Millisecond)
		done, err := b.Apply(ctx, Change{Guards: []Guard{NotAfter(limit)}})
		switch {
		case err == nil && done.Time.Equal(limit):
			held = true
		case err == nil && done.Time.After(limit):
			t.Fatalf("held at %v, after %v", done.Time, limit)
		case errors.Is(err, ErrConflict):
			if now := get(t, b, Value("none")).Time; !now.After(limit) {
				t.Fatalf("refused at %v, not after %v", now, limit)
			}
			refused = true
		case err != nil:
			t.Fatal(err)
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

func TestApplyWrites(t *testing.T) {
	b, r := dial(t)
	seed(t, b)
	done := apply(t, b, Change{Writes: []Write{
		Add("m", "n", 5), Add("fresh", "n", -2),
		Append("j", keep, F("a", "2"), Pair{Name: "at", Value: Now()}, Pair{Name: "n", Value: Ref(0)}),
		Put("m", Join(T("id:"), Ref(2)), Join(Ref(0), T("|"), Now())),
		Remove("m", "word"), Remove("m", "never"),
		Set("lease", T("next"), time.Hour), Expire("fresh", time.Hour), Drop("plain"), Drop("never"),
		Drop("retyped"), Put("retyped", T("f"), T("v")),
	}})
	if done.Results[0] != "12" || done.Results[1] != "-2" || done.Results[3] != "" || time.Since(done.Time).Abs() > time.Minute {
		t.Fatalf("%+v", done)
	}
	id, now := done.Results[2], strconv.FormatInt(done.Time.UnixMilli(), 10)
	s := get(t, b, All("m"), Tail("j"), Value("lease"), Value("plain"), All("fresh"))
	if want := map[string]string{"f": "v", "n": "12", "id:" + id: "12|" + now}; !reflect.DeepEqual(s.Found[0].Fields, want) {
		t.Fatalf("m %v, want %v", s.Found[0].Fields, want)
	}
	if e := s.Found[1].Last; e.ID != id || !reflect.DeepEqual(e.Fields, map[string]string{"a": "2", "at": now, "n": "12"}) {
		t.Fatalf("j %+v", e)
	}
	if s.Found[2].Value != "next" || s.Found[3].Exists || s.Found[4].Fields["n"] != "-2" {
		t.Fatalf("%+v", s.Found[2:])
	}
	for _, k := range []Key{"lease", "fresh"} {
		if ttl := r.PTTL(ctx, b.key(k)).Val(); ttl < 50*time.Minute || ttl > time.Hour {
			t.Errorf("%s expires in %v", k, ttl)
		}
	}
	// A value with no expiry given loses the one it had, as SET does.
	apply(t, b, Change{Writes: []Write{Set("lease", T("x"), 0)}})
	if ttl := r.PTTL(ctx, b.key("lease")).Val(); ttl != -1 {
		t.Errorf("expires in %v", ttl)
	}
}

// Redis keeps what a script wrote before its error. Whatever the last write
// does wrong, the first ones are not there.
func TestApplyRefusedWritesNothing(t *testing.T) {
	b, _ := dial(t)
	seed(t, b)
	for name, c := range map[string]struct {
		last Write
		want error
	}{
		"put on a value":        {Put("plain", T("f"), T("v")), ErrWrongType},
		"remove on a journal":   {Remove("j", "f"), ErrWrongType},
		"add on a value":        {Add("plain", "f", 1), ErrWrongType},
		"set on a map":          {Set("m", T("v"), 0), ErrWrongType},
		"append on a map":       {Append("m", keep, F("a", "b")), ErrWrongType},
		"append on a made map":  {Append("out", keep, F("a", "b")), ErrWrongType},
		"add on a word":         {Add("m", "word", 1), ErrNotNumber},
		"an unknown retention":  {Append("j", AppendOptions{Keep: "?"}, F("a", "b")), ErrInvalid},
		"an entry too large":    {Append("j", keep, slices.Repeat([]Pair{F("a", "b")}, 1001)...), ErrInvalid},
		"a write no one knows":  {Write{Kind: "?", Key: "m"}, ErrFailed},
		"a reference to a word": {Put("m", T("f"), Ref(0)), ErrInvalid},
	} {
		before := get(t, b, All("m"), Tail("j"), Value("plain"))
		_, err := b.Apply(ctx, Change{Writes: []Write{Put("out", T("f"), T("v")), Append("j", keep, F("a", "x")), Drop("plain2"), c.last}})
		if !errors.Is(err, c.want) {
			t.Errorf("%s: %v, want %v", name, err, c.want)
		}
		after := get(t, b, All("m"), Tail("j"), Value("plain"))
		if !reflect.DeepEqual(before.Found, after.Found) || len(get(t, b, All("out")).Found[0].Fields) != 0 {
			t.Errorf("%s: something was written", name)
		}
	}
	// A number Redis would not add to is refused before the writes, not by them.
	for v, ok := range map[string]bool{"01": false, "007": false, "-0": false, "-01": false, "00": false, "+1": false, " 1": false, "1.0": false, "": false, "-": false,
		"1234567890123456": false, "0": true, "-7": true, "10": true, "123456789012345": true} {
		apply(t, b, Change{Writes: []Write{Put("nums", T("n"), T(v)), Drop("out")}})
		_, err := b.Apply(ctx, Change{Writes: []Write{Put("out", T("f"), T("v")), Add("nums", "n", 1)}})
		if ok && err != nil || !ok && !errors.Is(err, ErrNotNumber) {
			t.Errorf("add to %q: %v", v, err)
		}
		if wrote := len(get(t, b, All("out")).Found[0].Fields) != 0; wrote != ok {
			t.Errorf("add to %q: the write before it done: %v", v, wrote)
		}
	}
	// An Add on a field an earlier Put named by a result: no engine could tell
	// before writing.
	if _, err := b.Apply(ctx, Change{Writes: []Write{Add("fresh", "seq", 1), Put("fresh2", Ref(0), T("bad")), Add("fresh2", "1", 1)}}); !errors.Is(err, ErrInvalid) {
		t.Errorf("an add on a field just put: %v", err)
	}
	// A part no engine knows, which a script would write as it is.
	if _, err := b.Apply(ctx, Change{Writes: []Write{Put("fresh", Text{{Kind: 99, Text: "n"}}, T("bad")), Add("fresh", "n", 1)}}); !errors.Is(err, ErrInvalid) {
		t.Errorf("an unknown part: %v", err)
	}
	if got := get(t, b, All("fresh"), All("fresh2")).Found; len(got[0].Fields)+len(got[1].Fields) != 0 {
		t.Errorf("written %v", got)
	}
	// A guard on a record of another type is an error, not a conflict to retry.
	if _, err := b.Apply(ctx, Change{Guards: []Guard{ValueIs("m", "v")}}); !errors.Is(err, ErrWrongType) || errors.Is(err, ErrConflict) {
		t.Fatal(err)
	}
}

func TestListAndExport(t *testing.T) {
	b, r := dial(t)
	seed(t, b)
	sibling := open(r, b.name+"-2")
	apply(t, sibling, Change{Writes: []Write{Set("plain", T("v"), time.Minute)}})
	r.SAdd(ctx, b.key("set"), "x")
	recs, err := b.List(ctx, "")
	want := []Record{{Key: "j", Type: TypeJournal}, {Key: "lease", Type: TypeValue}, {Key: "m", Type: TypeMap}, {Key: "plain", Type: TypeValue}, {Key: "set", Type: TypeOther}}
	if err != nil || !reflect.DeepEqual(recs, want) {
		t.Fatalf("%v %v, want %v", recs, err, want)
	}
	if recs, err = b.List(ctx, "pl"); err != nil || len(recs) != 1 || recs[0].Key != "plain" {
		t.Fatalf("%v %v", recs, err)
	}
	if recs, err = b.List(ctx, "zz"); err != nil || recs != nil {
		t.Fatalf("%v %v", recs, err)
	}
	if _, err = b.List(ctx, "*"); !errors.Is(err, ErrInvalid) {
		t.Fatal(err)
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

func ids(es []Entry) (out []string) {
	for _, e := range es {
		out = append(out, e.ID)
	}
	return out
}

func TestRead(t *testing.T) {
	b, _ := dial(t)
	var j []string
	for range 5 {
		j = append(j, apply(t, b, Change{Writes: []Write{Append("j", keep, F("a", "1"))}}).Results[0])
	}
	k := apply(t, b, Change{Writes: []Write{Append("k", keep, F("a", "1"))}}).Results[0]
	for name, c := range map[string]struct {
		r    ReadRequest
		want []string
	}{
		"all":            {ReadRequest{After: []From{{Journal: "j"}}}, j},
		"after":          {ReadRequest{After: []From{{Journal: "j", ID: j[1]}}}, j[2:]},
		"after, limited": {ReadRequest{After: []From{{Journal: "j", ID: j[1]}}, Limit: 2}, j[2:4]},
		"two journals":   {ReadRequest{After: []From{{Journal: "j", ID: j[3]}, {Journal: "k"}}}, []string{j[4], k}},
		"nothing new":    {ReadRequest{After: []From{{Journal: "j", ID: j[4]}}}, nil},
		"no journal":     {ReadRequest{After: []From{{Journal: "none"}}}, nil},
		"one entry":      {ReadRequest{Range: &Range{Journal: "j", First: j[2], Last: j[2]}}, j[2:3]},
		"to the end":     {ReadRequest{Range: &Range{Journal: "j", First: j[3]}}, j[3:]},
		"range, limited": {ReadRequest{Range: &Range{Journal: "j"}, Limit: 1}, j[:1]},
		"newest":         {ReadRequest{Newest: "j", Limit: 2}, j[3:]},
	} {
		got, err := b.Read(ctx, c.r)
		if err != nil || !slices.Equal(ids(got), c.want) {
			t.Errorf("%s: %v %v, want %v", name, ids(got), err, c.want)
		}
	}
	for _, r := range []ReadRequest{{}, {Newest: "j"}, {Newest: "j", Limit: 1, Wait: time.Second}, {Newest: "j", Limit: 1, Range: &Range{Journal: "j"}}} {
		if _, err := b.Read(ctx, r); !errors.Is(err, ErrInvalid) {
			t.Errorf("%+v: %v", r, err)
		}
	}
	// A wait ends with nothing after its time, or with the entry that came.
	start := time.Now()
	if got, err := b.Read(ctx, ReadRequest{After: []From{{Journal: "j", ID: j[4]}}, Wait: 50 * time.Millisecond}); err != nil || got != nil || time.Since(start) < 40*time.Millisecond {
		t.Fatalf("%v %v after %v", got, err, time.Since(start))
	}
	go func() {
		time.Sleep(30 * time.Millisecond)
		b.Apply(ctx, Change{Writes: []Write{Append("j", keep, F("a", "late"))}})
	}()
	if got, err := b.Read(ctx, ReadRequest{After: []From{{Journal: "j", ID: j[4]}}, Wait: 5 * time.Second}); err != nil || len(got) != 1 || got[0].Fields["a"] != "late" {
		t.Fatalf("%v %v", got, err)
	}
}

// An entry taken stays pending until it is acknowledged, is handed out again
// under the lease alone, and is told missing when its body was removed.
func TestTakeAndAck(t *testing.T) {
	b, r := dial(t)
	apply(t, b, Change{Writes: []Write{Set("lease", T("tok"), time.Minute)}})
	id := apply(t, b, Change{Writes: []Write{Append("cmd", keep, F("command", "go"), F("target", "coder"))}}).Results[0]
	if err := r.XGroupCreate(ctx, b.key("cmd"), "coder", "0").Err(); err != nil {
		t.Fatal(err)
	}
	req := TakeRequest{Journal: "cmd", Reader: "coder", Consumer: "c1", Lease: ValueIs("lease", "tok")}
	first, err := b.Take(ctx, req)
	if err != nil || first == nil || first.ID != id || first.Again || first.Attempt != 1 || first.Fields["command"] != "go" {
		t.Fatalf("%+v %v", first, err)
	}
	req.Consumer = "c2"
	again, err := b.Take(ctx, req)
	if err != nil || again == nil || again.ID != id || !again.Again || again.Attempt != 2 || !reflect.DeepEqual(again.Fields, first.Fields) {
		t.Fatalf("%+v %v", again, err)
	}
	lost := req
	lost.Lease = ValueIs("lease", "other")
	if _, err := b.Take(ctx, lost); !errors.Is(err, ErrConflict) {
		t.Fatalf("a take without the lease: %v", err)
	}
	pending := func() int64 { return r.XPending(ctx, b.key("cmd"), "coder").Val().Count }
	ack := AckRequest{Journal: "cmd", Reader: "coder", ID: id, Change: Change{
		Guards: []Guard{ValueIs("lease", "other")}, Writes: []Write{Put("board", T("task"), T("read"))}}}
	if err := b.Ack(ctx, ack); !errors.Is(err, ErrConflict) || pending() != 1 || len(get(t, b, All("board")).Found[0].Fields) != 0 {
		t.Fatalf("an ack without the lease: %v, %d pending", err, pending())
	}
	ack.Change.Guards[0] = ValueIs("lease", "tok")
	if err := b.Ack(ctx, ack); err != nil || pending() != 0 || get(t, b, All("board")).Found[0].Fields["task"] != "read" {
		t.Fatalf("%v, %d pending", err, pending())
	}
	if none, err := b.Take(ctx, req); none != nil || err != nil {
		t.Fatalf("%+v %v", none, err)
	}
	// The body goes while the entry is pending: the id is still handed out.
	id = apply(t, b, Change{Writes: []Write{Append("cmd", keep, F("command", "gone"))}}).Results[0]
	if _, err := b.Take(ctx, req); err != nil {
		t.Fatal(err)
	}
	r.XDel(ctx, b.key("cmd"), id)
	for range 2 {
		missing, err := b.Take(ctx, req)
		if err != nil || missing == nil || missing.ID != id || missing.Fields != nil || !missing.Again {
			t.Fatalf("%+v %v", missing, err)
		}
	}
	if err := b.Ack(ctx, AckRequest{Journal: "cmd", Reader: "coder", ID: id}); err != nil || pending() != 0 {
		t.Fatalf("%v, %d pending", err, pending())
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

// An ack of an id that is malformed, or not pending with that reader, is
// refused, and writes nothing of its change.
func TestAckOfWhatIsNotPending(t *testing.T) {
	b, r := dial(t)
	id := pendingOne(t, b, r, time.Minute)
	unread := apply(t, b, Change{Writes: []Write{Append("cmd", keep, F("command", "later"))}}).Results[0]
	ms, _, _ := strings.Cut(id, "-")
	ack := func(id string, guards ...Guard) error {
		return b.Ack(ctx, AckRequest{Journal: "cmd", Reader: "coder", ID: id, Change: Change{Guards: guards, Writes: []Write{Put("board", T("task"), T("read"))}}})
	}
	for name, c := range map[string]struct {
		id   string
		want error
	}{
		"a word": {"bad", ErrInvalid}, "half an id": {ms, ErrInvalid}, "an end": {"+", ErrInvalid}, "three parts": {id + "-1", ErrInvalid},
		"a number too large": {"99999999999999999999-0", ErrInvalid}, "a sign": {"-" + ms + "-0", ErrInvalid},
		"never delivered": {unread, ErrNotPending}, "no such entry": {"1-1", ErrNotPending},
	} {
		if err := ack(c.id); !errors.Is(err, c.want) {
			t.Errorf("%s: %v, want %v", name, err, c.want)
		}
	}
	if n := r.XPending(ctx, b.key("cmd"), "coder").Val().Count; n != 1 || len(get(t, b, All("board")).Found[0].Fields) != 0 {
		t.Fatalf("%d pending, board %v", n, get(t, b, All("board")).Found[0].Fields)
	}
	if err := ack(id); err != nil {
		t.Fatal(err)
	}
	r.HDel(ctx, b.key("board"), "task")
	if err := ack(id); !errors.Is(err, ErrNotPending) || errors.Is(err, ErrConflict) || len(get(t, b, All("board")).Found[0].Fields) != 0 {
		t.Fatalf("acknowledged twice: %v", err)
	}
	if err := ack(id, ValueIs("lease", "other")); !errors.Is(err, ErrConflict) {
		t.Fatalf("a guard is told first: %v", err)
	}
}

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

// A lease guard's time left is checked where the entry is claimed.
func TestTakeWantsItsLeaseLongEnough(t *testing.T) {
	b, r := dial(t)
	id := pendingOne(t, b, r, 10*time.Second)
	req := takeCmd
	req.Consumer, req.Lease = "c2", ValueIsFor("lease", "tok", 30*time.Second)
	if got, err := b.Take(ctx, req); !errors.Is(err, ErrConflict) {
		t.Fatalf("10 s left of the 30 asked: %+v %v", got, err)
	}
	if p := r.XPendingExt(ctx, &redis.XPendingExtArgs{Stream: b.key("cmd"), Group: "coder", Start: "-", End: "+", Count: 9}).Val(); len(p) != 1 || p[0].Consumer != "c1" || p[0].RetryCount != 1 {
		t.Fatalf("claimed all the same: %+v", p)
	}
	req.Lease = ValueIsFor("lease", "tok", 5*time.Second)
	for attempt := int64(2); attempt < 4; attempt++ {
		if got, err := b.Take(ctx, req); err != nil || got == nil || got.ID != id || got.Attempt != attempt {
			t.Fatalf("%+v %v, want attempt %d", got, err, attempt)
		}
	}
	if p := r.XPendingExt(ctx, &redis.XPendingExtArgs{Stream: b.key("cmd"), Group: "coder", Start: "-", End: "+", Count: 9}).Val(); len(p) != 1 || p[0].Consumer != "c2" {
		t.Fatalf("not claimed for c2: %+v", p)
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
