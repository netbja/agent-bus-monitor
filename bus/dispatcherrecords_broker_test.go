package bus

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/netbja/agent-bus-monitor/broker"
	"github.com/redis/go-redis/v9"
)

// leased is a project whose dispatch lease "tok" holds, its services installed.
func leased(t *testing.T) *Bus {
	t.Helper()
	b, ctx := dialDispatch(t), context.Background()
	if ok, err := b.AcquireDispatch(ctx, "tok", time.Minute); err != nil || !ok {
		t.Fatalf("no lease: %v", err)
	}
	if err := b.MarkServicesInstalled(ctx, ServicesInstall{Kinds: []string{"dispatch"}}); err != nil {
		t.Fatal(err)
	}
	return b
}

func ciHead(i int) string { return fmt.Sprintf("%040x", i) }

var bgProc = ProcID{PID: 42, Start: 7}

func bgStop(ids ...string) BgTasks {
	rec := BgTasks{Event: "Stop"}
	for _, id := range ids {
		rec.Tasks = append(rec.Tasks, BgTask{IDHash: BgIDHash(id), Type: "shell", Status: "running", Program: "go"})
	}
	return rec
}

// dispatcherWrites is every fenced write of the dispatcher's records, each on a
// project where it has something to change.
func dispatcherWrites() map[string]func(b *Bus, token string) error {
	ctx := context.Background()
	quarter := map[string]TokenRow{TokenQuarterKey(time.Now().Unix(), "coder", "x"): {In: 1}}
	return map[string]func(b *Bus, token string) error{
		"context": func(b *Bus, tok string) error {
			return b.FencedPutContext(ctx, tok, map[string]ContextFill{"coder": {Pct: 12.5}})
		},
		"losable": func(b *Bus, tok string) error { return b.FencedPutLosable(ctx, tok, map[string]Losable{"coder": {}}) },
		"observed": func(b *Bus, tok string) error {
			return b.FencedPutObserved(ctx, tok, map[string]Observation{"coder": {State: "idle"}})
		},
		"notified":          func(b *Bus, tok string) error { return b.FencedNotifiedSent(ctx, tok, "ask|1|desktop") },
		"notified baseline": func(b *Bus, tok string) error { return b.FencedNotifiedBaseline(ctx, tok, "desktop", "ask|1|desktop") },
		"notified del":      func(b *Bus, tok string) error { return b.FencedNotifiedDel(ctx, tok, "left") },
		"notified clear":    func(b *Bus, tok string) error { return b.FencedNotifiedClear(ctx, tok) },
		"sessions": func(b *Bus, tok string) error {
			return b.FencedRecordSessions(ctx, tok, map[string]SessionRecord{"s1": {Agent: "coder"}})
		},
		"tokens": func(b *Bus, tok string) error {
			return b.FencedPutTokens(ctx, tok, map[string]TokenRow{"d|a|p": {In: 1}}, false)
		},
		"quarters": func(b *Bus, tok string) error { return b.FencedPutTokenQuarters(ctx, tok, quarter, false) },
		"readings": func(b *Bus, tok string) error {
			return b.FencedAddQuotaHist(ctx, tok, []QuotaSample{{Provider: "x", Window: "5h", Pct: 1}})
		},
		"quota":     func(b *Bus, tok string) error { return b.FencedQuotaSet(ctx, tok, "hold:x", "1") },
		"quota del": func(b *Bus, tok string) error { return b.FencedQuotaDel(ctx, tok, "left") },
		"budgets": func(b *Bus, tok string) error {
			return b.FencedPutBudgets(ctx, tok, map[string]BudgetSnapshot{"x": {}})
		},
		"held":     func(b *Bus, tok string) error { return b.FencedPutHeld(ctx, tok, "coder", HeldRecord{Provider: "x"}) },
		"held del": func(b *Bus, tok string) error { return b.FencedDelHeld(ctx, tok, "left") },
		"usage":    func(b *Bus, tok string) error { return b.FencedSetUsage(ctx, tok, "coder", UsageSnapshot{Ctx: "12k"}) },
		"bgtasks drop": func(b *Bus, tok string) error {
			_, err := b.FencedDropBgTasks(ctx, tok, BgTasksKey(b.project, "coder", bgProc), true)
			return err
		},
		"cihist": func(b *Bus, tok string) error {
			_, err := b.FencedCIHistPut(ctx, tok, []CIHistEntry{{Head: ordersHead, PR: 1, Author: "coder"}})
			return err
		},
	}
}

// mapsFilled gives each of the dispatcher's maps a field "left" and the agent's
// process a record.
func mapsFilled(b *Bus) {
	ctx, p := context.Background(), b.project
	for _, k := range []string{ContextKey(p), LosableKey(p), ObservedKey(p), NotifiedKey(p), TokensKey(p), TokenQuartersKey(p), QuotaKey(p), BudgetKey(p), HeldKey(p)} {
		b.r.HSet(ctx, k, "left", "{}")
	}
	b.r.Set(ctx, BgTasksKey(p, "coder", bgProc), "{}", 0)
}

// everything is all of b's records as Redis would store them, but its lease.
func everything(b *Bus) string {
	ctx := context.Background()
	keys := b.r.Keys(ctx, b.project+":*").Val()
	slices.Sort(keys)
	var out strings.Builder
	for _, k := range keys {
		if k != DispatchKey(b.project) {
			fmt.Fprintf(&out, "%s %x\n", k, b.r.Dump(ctx, k).Val())
		}
	}
	return out.String()
}

// Every write of the dispatcher's records is refused to a token that does not
// hold the lease, one lost between the read and the write included, and leaves
// everything as it was; the holder's does write.
func TestDispatcherRecordsNeedTheLease(t *testing.T) {
	ctx := context.Background()
	for name, write := range dispatcherWrites() {
		t.Run(name, func(t *testing.T) {
			b := leased(t)
			mapsFilled(b)
			was := everything(b)
			if err := write(b, "other"); !errors.Is(err, ErrNotHolder) {
				t.Errorf("another token: %v, want ErrNotHolder", err)
			}
			if err := write(before(b, func() { b.r.Set(ctx, DispatchKey(b.project), "next", time.Minute) }), "tok"); !errors.Is(err, ErrNotHolder) {
				t.Errorf("a lease lost meanwhile: %v, want ErrNotHolder", err)
			}
			b.r.Del(ctx, DispatchKey(b.project))
			if err := write(b, ""); !errors.Is(err, ErrNotHolder) {
				t.Errorf("no lease and no token: %v, want ErrNotHolder", err)
			}
			if now := everything(b); now != was {
				t.Fatalf("a refused write changed\n%s\nto\n%s", was, now)
			}
			b.r.Set(ctx, DispatchKey(b.project), "tok", time.Minute)
			if err := write(b, "tok"); err != nil || everything(b) == was {
				t.Fatalf("the holder's write: %v, changed %v", err, everything(b) != was)
			}
		})
	}
}

// A record the dispatcher publishes whole keeps nothing of the one before, and
// with nothing to publish there is none; those a stopped dispatcher must not
// leave behind expire.
func TestDispatcherRecordsReplaceTheOldOne(t *testing.T) {
	b, ctx := leased(t), context.Background()
	p := b.project
	for _, c := range []struct {
		name, key string
		ttl       int64
		fields    int // with one row, its meta among them
		put       func(rows bool) error
	}{
		{"context", ContextKey(p), ContextTTL, 1, func(r bool) error { return b.FencedPutContext(ctx, "tok", one(r, ContextFill{})) }},
		{"losable", LosableKey(p), losableTTL, 1, func(r bool) error { return b.FencedPutLosable(ctx, "tok", one(r, Losable{})) }},
		{"observed", ObservedKey(p), ObservedTTL, 1, func(r bool) error { return b.FencedPutObserved(ctx, "tok", one(r, Observation{})) }},
		{"budgets", BudgetKey(p), 0, 1, func(r bool) error { return b.FencedPutBudgets(ctx, "tok", one(r, BudgetSnapshot{})) }},
		{"tokens", TokensKey(p), 0, 2, func(r bool) error { return b.FencedPutTokens(ctx, "tok", one(r, TokenRow{}), false) }},
		{"quarters", TokenQuartersKey(p), 0, 1 /* "coder" names no bucket */, func(r bool) error { return b.FencedPutTokenQuarters(ctx, "tok", one(r, TokenRow{}), false) }},
	} {
		b.r.HSet(ctx, c.key, "left", "over")
		if err := c.put(true); err != nil {
			t.Fatalf("%s: %v", c.name, err)
		}
		h, ttl := b.r.HGetAll(ctx, c.key).Val(), b.r.PTTL(ctx, c.key).Val()
		if len(h) != c.fields || h["left"] != "" {
			t.Errorf("%s: %v", c.name, h)
		}
		if most := time.Duration(c.ttl) * time.Millisecond; c.ttl == 0 && ttl >= 0 || c.ttl > 0 && (ttl <= most-time.Minute || ttl > most) {
			t.Errorf("%s expires in %v, want %v", c.name, ttl, most)
		}
		if err := c.put(false); err != nil {
			t.Fatalf("%s, nothing: %v", c.name, err)
		}
		h = b.r.HGetAll(ctx, c.key).Val()
		if delete(h, TokensMetaField); len(h) != 0 {
			t.Errorf("%s, nothing: %v", c.name, h)
		}
	}
	for name, err := range map[string]error{ // a name that is none is left out
		"context":  b.FencedPutContext(ctx, "tok", map[string]ContextFill{"Not A Name": {}, "coder": {}}),
		"losable":  b.FencedPutLosable(ctx, "tok", map[string]Losable{"Not A Name": {}, "coder": {}}),
		"observed": b.FencedPutObserved(ctx, "tok", map[string]Observation{"Not A Name": {}, "coder": {}}),
	} {
		if h := b.r.HGetAll(ctx, p+":"+name).Val(); err != nil || len(h) != 1 || h["coder"] == "" {
			t.Errorf("%s: %v %v", name, h, err)
		}
	}
	// Notified: a clear leaves nothing, a removal the other fields.
	if err := errors.Join(b.FencedNotifiedBaseline(ctx, "tok", "desk", "a", "b"), b.FencedNotifiedSent(ctx, "tok", "c"), b.FencedNotifiedDel(ctx, "tok", "a", "zz")); err != nil {
		t.Fatal(err)
	}
	h, err := b.Notified(ctx)
	if err != nil || len(h) != 3 || h["b"] != "baseline" || !msTime.MatchString(h["c"]) || !msTime.MatchString(h["_target|desk"]) {
		t.Fatalf("%v %v", h, err)
	}
	if err := b.FencedNotifiedClear(ctx, "tok"); err != nil || b.r.Exists(ctx, NotifiedKey(p)).Val() != 0 {
		t.Fatalf("not cleared: %v", err)
	}
}

// one is a single row, or none.
func one[V any](some bool, v V) map[string]V {
	if !some {
		return nil
	}
	return map[string]V{"coder": v}
}

// With nothing to say, these writes do nothing: not even the lease is asked.
func TestDispatcherRecordsNothingToWrite(t *testing.T) {
	b, ctx := dialDispatch(t), context.Background()
	if err := errors.Join(b.FencedNotifiedSent(ctx, ""), b.FencedNotifiedDel(ctx, ""), b.FencedQuotaSet(ctx, ""), b.FencedQuotaDel(ctx, ""), b.FencedAddQuotaHist(ctx, "", nil)); err != nil {
		t.Fatal(err)
	}
	if n, err := b.FencedCIHistPut(ctx, "", nil); n != 0 || err != nil {
		t.Fatal(n, err)
	}
	if err := b.FencedQuotaSet(ctx, "", "odd"); err == nil {
		t.Fatal("an odd list was taken")
	}
}

// A session recorded between the read and the write keeps its place, and the cap
// counts it; one dropped as old there and proved again stays.
func TestSessionsRecordedMeanwhile(t *testing.T) {
	b, ctx := leased(t), context.Background()
	now := time.Now().UnixMilli()
	put := func(id string, last int64) {
		b.r.HSet(ctx, SessionsKey(b.project), id, fmt.Sprintf(`{"agent":"coder","first":1,"last":%d}`, last))
	}
	for i := range SessionsCap - 1 {
		put(fmt.Sprintf("s%04d", i), now-int64(SessionsCap-i)*1000)
	}
	put("old", now-SessionsKeep-60000)
	b.r.HSet(ctx, SessionsKey(b.project), "unreadable", "not json", "no-last", `{"agent":"coder","last":"soon"}`)
	record := func(b *Bus, id string) {
		t.Helper()
		if err := b.FencedRecordSessions(ctx, "tok", map[string]SessionRecord{id: {Agent: "master", Provider: "p", Client: "c"}, "": {Agent: "master"}, "bad": {Agent: "Not A Name"}}); err != nil {
			t.Error(err)
		}
	}
	record(before(b, func() { put("old", now); put("theirs", now) }), "mine")
	s, err := b.Sessions(ctx)
	if err != nil || len(s) != SessionsCap || b.r.HLen(ctx, SessionsKey(b.project)).Val() != SessionsCap {
		t.Fatalf("%d sessions, %v", len(s), err)
	}
	for _, id := range []string{"mine", "theirs", "old", "s0002"} {
		if s[id].Agent == "" {
			t.Errorf("%s was lost", id)
		}
	}
	if s["s0000"].Agent+s["s0001"].Agent != "" {
		t.Error("the oldest survived the cap")
	}
	if m := s["mine"]; m.First < now || m.First != m.Last || m.Provider != "p" || m.Client != "c" {
		t.Errorf("%+v", m)
	}
	record(b, "theirs")
	if s, _ := b.Sessions(ctx); s["theirs"].First != 1 || s["theirs"].Last < now || s["theirs"].Agent != "master" {
		t.Errorf("a known session: %+v", s["theirs"])
	}
}

// A session last seen longer ago than SessionsKeep goes, whatever the room left;
// one of them proved again stays, its first kept.
func TestSessionsTooOldGo(t *testing.T) {
	b, ctx := leased(t), context.Background()
	now := time.Now().UnixMilli()
	for id, last := range map[string]int64{"gone": now - SessionsKeep - 60000, "back": now - SessionsKeep - 60000, "kept": now - SessionsKeep + 60000} {
		b.r.HSet(ctx, SessionsKey(b.project), id, fmt.Sprintf(`{"agent":"coder","first":5,"last":%d}`, last))
	}
	if err := b.FencedRecordSessions(ctx, "tok", map[string]SessionRecord{"back": {Agent: "coder"}}); err != nil {
		t.Fatal(err)
	}
	s, err := b.Sessions(ctx)
	if err != nil || len(s) != 2 || s["kept"].First != 5 || s["back"].First != 5 || s["back"].Last < now {
		t.Fatalf("%+v %v", s, err)
	}
}

// A session that gets too old between the read and the write goes with that write.
func TestSessionsTooOldMeanwhile(t *testing.T) {
	b, ctx := leased(t), context.Background()
	now := time.Now().UnixMilli()
	for id, last := range map[string]int64{"turning": now - SessionsKeep + 300, "kept": now - SessionsKeep + 60000} {
		b.r.HSet(ctx, SessionsKey(b.project), id, fmt.Sprintf(`{"agent":"coder","first":5,"last":%d}`, last))
	}
	late := before(b, func() { time.Sleep(600 * time.Millisecond) })
	if err := late.FencedRecordSessions(ctx, "tok", map[string]SessionRecord{"new": {Agent: "coder"}}); err != nil {
		t.Fatal(err)
	}
	if s, err := b.Sessions(ctx); err != nil || len(s) != 2 || s["kept"].First != 5 || s["new"].Last < now+600 {
		t.Fatalf("%+v %v", s, err)
	}
}

// lateHello is a broker whose first Hello was a quarter of an hour ago.
type lateHello struct {
	broker.Broker
	asked int
}

func (b *lateHello) Hello(ctx context.Context) (broker.Hello, error) {
	h, err := b.Broker.Hello(ctx)
	if b.asked++; b.asked == 1 {
		h.Time = h.Time.Add(-15 * time.Minute)
	}
	return h, err
}

// The window of the quarters is the one at the write, not at the read.
func TestTokenQuartersWindowMovedMeanwhile(t *testing.T) {
	b, ctx := leased(t), context.Background()
	late := &lateHello{Broker: b.k}
	b.k = late
	if err := b.FencedPutTokenQuarters(ctx, "tok", map[string]TokenRow{"no bucket": {}, TokenQuarterKey(time.Now().Unix(), "coder", "x"): {In: 1}}, false); err != nil {
		t.Fatal(err)
	}
	rows, meta, ok, err := b.TokenQuartersOf(ctx, b.project)
	at := meta.At / 1000
	if err != nil || !ok || len(rows) != 1 || meta.Partial || late.asked != 2 || meta.From != at-at%900-(TokenQuarters-1)*900 {
		t.Fatalf("asked %d times: %v %+v %v %v", late.asked, rows, meta, ok, err)
	}
}

// Another project's tokens are read from its own records.
func TestTokensOfAnotherProject(t *testing.T) {
	b, other, ctx := leased(t), leased(t), context.Background()
	row := map[string]TokenRow{TokenQuarterKey(time.Now().Unix(), "coder", "x"): {In: 5}}
	if err := errors.Join(other.FencedPutTokens(ctx, "tok", row, true), other.FencedPutTokenQuarters(ctx, "tok", row, true)); err != nil {
		t.Fatal(err)
	}
	rows, meta, ok, err := b.TokensOf(ctx, other.project)
	if err != nil || !ok || len(rows) != 1 || !meta.Partial {
		t.Fatalf("%v %+v %v %v", rows, meta, ok, err)
	}
	quarters, _, ok, err := b.TokenQuartersOf(ctx, other.project)
	if err != nil || !ok || len(quarters) != 1 {
		t.Fatalf("%v %v %v", quarters, ok, err)
	}
	if _, _, ok, err := b.Tokens(ctx); ok || err != nil {
		t.Fatalf("its own: %v %v", ok, err)
	}
}

// The services uninstalled between the caller's look and the write: no usage row.
func TestFencedSetUsageNeedsTheInstalledServices(t *testing.T) {
	b, ctx := leased(t), context.Background()
	late := before(b, func() { b.r.HDel(ctx, ServicesKey(b.project), ServicesInstalledField) })
	b.r.HSet(ctx, ServicesKey(b.project), "dispatch", "{}")
	if err := late.FencedSetUsage(ctx, "tok", "coder", UsageSnapshot{Ctx: "12k"}); !errors.Is(err, ErrProjectNotInstalled) {
		t.Fatalf("%v, want ErrProjectNotInstalled", err)
	}
	if u, err := b.Usage(ctx); err != nil || len(u) != 0 {
		t.Fatalf("%v %v", u, err)
	}
}

// What another hook of the same process wrote between the read and the write
// keeps its tasks' first_seen, and a record another process left does not count.
func TestWriteBgTasksMeanwhile(t *testing.T) {
	b, ctx := dialDispatch(t), context.Background()
	key := BgTasksKey(b.project, "coder", bgProc)
	stored := func(pid int, first string) {
		b.r.Set(ctx, key, fmt.Sprintf(`{"pid":%d,"tasks":[{"id_hash":%q,"first_seen":%s}]}`, pid, BgIDHash("a"), first), time.Hour)
	}
	write := func(b *Bus) BgTasks {
		t.Helper()
		if err := b.WriteBgTasks(ctx, "coder", bgProc, bgStop("a", "b")); err != nil {
			t.Fatal(err)
		}
		got, ok, err := b.BgTasks(ctx, "coder", bgProc)
		if err != nil || !ok || len(got.Tasks) != 2 || got.Tasks[1].FirstSeen != got.At || got.At == 0 {
			t.Fatalf("%+v %v %v", got, ok, err)
		}
		return got
	}
	if got := write(before(b, func() { stored(bgProc.PID, "1700000000000") })); got.Tasks[0].FirstSeen != 1700000000000 {
		t.Errorf("with none read: %+v", got)
	}
	if ttl := b.r.PTTL(ctx, key).Val(); ttl != -1 {
		t.Errorf("a local agent's record expires in %v", ttl)
	}
	if got := write(before(b, func() { stored(bgProc.PID, "1600000000000") })); got.Tasks[0].FirstSeen != 1600000000000 {
		t.Errorf("with one read: %+v", got)
	}
	for name, seed := range map[string]func(){
		"another process": func() { stored(bgProc.PID+1, "1700000000000") },
		"no time":         func() { stored(bgProc.PID, `"soon"`) },
		"not json":        func() { b.r.Set(ctx, key, "junk", 0) },
	} {
		seed()
		if got := write(b); got.Tasks[0].FirstSeen != got.At {
			t.Errorf("%s: %+v", name, got)
		}
	}
}

// A record that got an expiry between the pass's look and the write is a relayed
// agent's and stays; one gone there is not reported as dropped.
func TestFencedDropBgTasksMeanwhile(t *testing.T) {
	b, ctx := leased(t), context.Background()
	key := BgTasksKey(b.project, "coder", bgProc)
	b.r.Set(ctx, key, "{}", 0)
	drop := func(do func(), judged bool) bool {
		t.Helper()
		dropped, err := before(b, do).FencedDropBgTasks(ctx, "tok", key, judged)
		if err != nil {
			t.Fatal(err)
		}
		return dropped
	}
	if drop(func() { b.r.Expire(ctx, key, time.Hour) }, true) || b.r.Exists(ctx, key).Val() != 1 {
		t.Error("a relayed agent's record was dropped")
	}
	if !drop(func() {}, false) || b.r.Exists(ctx, key).Val() != 0 {
		t.Error("not dropped, whatever its expiry")
	}
	b.r.Set(ctx, key, "{}", 0)
	if drop(func() { b.r.Del(ctx, key) }, true) || drop(func() {}, false) {
		t.Error("dropped one that was gone")
	}
	b.r.Set(ctx, b.project+":bgtasks:a b", "{}", 0) // no name the broker takes: left out, and it stops no pass
	t.Cleanup(func() { b.r.Del(ctx, b.project+":bgtasks:a b") })
	if keys, err := b.BgTasksKeys(ctx); err != nil || len(keys) != 0 {
		t.Errorf("%q %v", keys, err)
	}
}

// A head recorded between the read and the write keeps its result, the order goes
// on from it, and the cap counts it.
func TestCIHistMeanwhile(t *testing.T) {
	b, ctx := leased(t), context.Background()
	was := ciHistMax
	ciHistMax = 10
	t.Cleanup(func() { ciHistMax = was })
	put := func(b *Bus, want int, heads ...int) {
		t.Helper()
		var es []CIHistEntry
		for _, h := range heads {
			es = append(es, CIHistEntry{Head: ciHead(h), PR: h, Author: "coder"})
		}
		if n, err := b.FencedCIHistPut(ctx, "tok", es); err != nil || n != want {
			t.Errorf("%v: wrote %d, %v; want %d", heads, n, err, want)
		}
	}
	theirs := CIHistEntry{Head: ciHead(1), PR: 1, Author: "docs", Red: true, Failing: []string{"test"}}
	put(before(b, func() {
		if _, err := b.FencedCIHistPut(ctx, "tok", []CIHistEntry{theirs}); err != nil {
			t.Error(err)
		}
	}), 1, 1, 2, 2)
	got, err := b.CIHist(ctx)
	if err != nil || len(got) != 2 || got[0].Author != "docs" || !got[0].Red || got[0].N != 1 || got[1].PR != 2 || got[1].N != 2 || got[1].At == 0 {
		t.Fatalf("%+v %v", got, err)
	}
	b.r.HSet(ctx, CIHistKey(b.project), ciHead(99), "unreadable") // the oldest, whatever its age
	put(b, 6, 3, 4, 5, 6, 7, 8)
	put(before(b, func() { // 9 stored as it is read, 11 when it is written
		put(b, 1, 9)
		if n := b.r.HLen(ctx, CIHistKey(b.project)).Val(); n != 11 { // the 10 of the cap and seq
			t.Errorf("%d fields at the cap itself: swept too early", n)
		}
	}), 1, 10)
	got, err = b.CIHist(ctx)
	if err != nil || len(got) != 9 || got[0].PR != 2 || got[8].PR != 10 || b.r.HLen(ctx, CIHistKey(b.project)).Val() != 10 {
		t.Fatalf("%d entries %+v %v", len(got), got, err)
	}
	put(b, 12, 11, 12, 13, 14, 15, 16, 17, 18, 19, 20, 21, 22) // more than the cap at once
	if got, err = b.CIHist(ctx); err != nil || len(got) != 9 || got[0].PR != 14 || got[8].N != 22 {
		t.Fatalf("%d entries %+v %v", len(got), got, err)
	}
	put(b, 0, 22, 21)
	b.r.HSet(ctx, CIHistKey(b.project), ciHistSeqField, "many")
	if n, err := b.FencedCIHistPut(ctx, "tok", []CIHistEntry{{Head: ciHead(30), PR: 30, Author: "coder"}}); err == nil || n != 0 {
		t.Fatalf("no number in seq: %d %v", n, err)
	}
	if got, _ := b.CIHist(ctx); len(got) != 9 {
		t.Fatalf("a refused put wrote: %+v", got)
	}
}

// Many callers at once, those of an older build among them: a record published
// whole is one caller's, no field of another's is lost, and the caps hold.
func TestDispatcherRecordsManyAtOnce(t *testing.T) {
	const n = 40
	ctx := context.Background()
	all := func(t *testing.T, f func(i int) error) {
		t.Helper()
		for i, err := range together(n, f) {
			if err != nil {
				t.Fatalf("%d: %v", i, err)
			}
		}
	}
	name := func(i int) string { return "a" + strconv.Itoa(i) }
	three := func(i int) []string { return []string{name(3 * i), name(3*i + 1), name(3*i + 2)} }
	t.Run("whole", func(t *testing.T) {
		b := leased(t)
		all(t, func(i int) error {
			fills, obs, lost, budgets, rows := map[string]ContextFill{}, map[string]Observation{}, map[string]Losable{}, map[string]BudgetSnapshot{}, map[string]TokenRow{}
			quarters := map[string]TokenRow{}
			for _, a := range three(i) {
				fills[a], obs[a], lost[a], budgets[a], rows[a] = ContextFill{}, Observation{}, Losable{}, BudgetSnapshot{}, TokenRow{}
				quarters[TokenQuarterKey(time.Now().Unix(), a, "x")] = TokenRow{}
			}
			if i%4 == 0 {
				args := []any{"tok", ContextTTL}
				for _, a := range three(i) {
					args = append(args, a, "{}")
				}
				return errors.Join(contextReplace.Run(ctx, b.r, []string{DispatchKey(b.project), ContextKey(b.project)}, args...).Err(),
					observedReplace.Run(ctx, b.r, []string{DispatchKey(b.project), ObservedKey(b.project)}, args...).Err())
			}
			return errors.Join(b.FencedPutContext(ctx, "tok", fills), b.FencedPutObserved(ctx, "tok", obs), b.FencedPutLosable(ctx, "tok", lost),
				b.FencedPutBudgets(ctx, "tok", budgets), b.FencedPutTokens(ctx, "tok", rows, false), b.FencedPutTokenQuarters(ctx, "tok", quarters, false))
		})
		for _, k := range []string{ContextKey(b.project), ObservedKey(b.project), LosableKey(b.project), BudgetKey(b.project), TokensKey(b.project), TokenQuartersKey(b.project)} {
			var got []int
			for f := range b.r.HGetAll(ctx, k).Val() {
				if f == TokensMetaField {
					continue
				}
				if p := strings.Split(f, "|"); len(p) == 3 {
					f = p[1]
				}
				i, _ := strconv.Atoi(f[1:])
				got = append(got, i/3)
			}
			if len(got) != 3 || got[0] != got[1] || got[1] != got[2] {
				t.Errorf("%s is no caller's: %v", k, got)
			}
		}
	})
	t.Run("a field each", func(t *testing.T) {
		b := leased(t)
		for i := range n {
			b.r.HSet(ctx, QuotaKey(b.project), "gone"+strconv.Itoa(i), "1")
			b.r.HSet(ctx, HeldKey(b.project), "gone"+strconv.Itoa(i), "{}")
		}
		all(t, func(i int) error {
			gone := "gone" + strconv.Itoa(i)
			return errors.Join(b.FencedQuotaSet(ctx, "tok", name(i), "1", name(i)+":at", "2"), b.FencedQuotaDel(ctx, "tok", gone),
				b.FencedPutHeld(ctx, "tok", name(i), HeldRecord{}), b.FencedDelHeld(ctx, "tok", gone),
				b.FencedNotifiedBaseline(ctx, "tok", name(i), name(i)), b.FencedSetUsage(ctx, "tok", name(i), UsageSnapshot{}),
				b.FencedAddQuotaHist(ctx, "tok", []QuotaSample{{Provider: name(i), Window: "5h"}}))
		})
		held, err1 := b.Held(ctx)
		usage, err2 := b.Usage(ctx)
		marks, err3 := b.QuotaMarks(ctx)
		notified, err4 := b.Notified(ctx)
		hist, err5 := b.QuotaHist(ctx, 0)
		if err := errors.Join(err1, err2, err3, err4, err5); err != nil || len(held) != n || len(usage) != n || len(marks) != 2*n || len(notified) != 2*n || len(hist) != n {
			t.Fatalf("%d held, %d usage, %d marks, %d notified, %d readings, %v", len(held), len(usage), len(marks), len(notified), len(hist), err)
		}
	})
	t.Run("sessions at 511", func(t *testing.T) {
		b := leased(t)
		now := time.Now().UnixMilli()
		for i := range SessionsCap - 1 {
			b.r.HSet(ctx, SessionsKey(b.project), fmt.Sprintf("s%04d", i), fmt.Sprintf(`{"agent":"coder","first":1,"last":%d}`, now-int64(SessionsCap-i)*1000))
		}
		all(t, func(i int) error {
			if i%2 == 0 {
				return sessionsRecord.Run(ctx, b.r, []string{DispatchKey(b.project), SessionsKey(b.project)}, "tok", SessionsKeep, SessionsCap, name(i), "coder", "", "").Err()
			}
			return b.FencedRecordSessions(ctx, "tok", map[string]SessionRecord{name(i): {Agent: "coder"}})
		})
		s, err := b.Sessions(ctx)
		if err != nil || len(s) != SessionsCap {
			t.Fatalf("%d sessions, %v", len(s), err)
		}
		for i := range n {
			if s[name(i)].Agent == "" {
				t.Errorf("session %d lost", i)
			}
		}
		for i := range SessionsCap - 1 {
			if _, there := s[fmt.Sprintf("s%04d", i)]; there != (i >= n-1) {
				t.Errorf("s%04d there: %v", i, there)
			}
		}
	})
	t.Run("ci history", func(t *testing.T) {
		b := leased(t)
		wrote := make([]int, n)
		all(t, func(i int) (err error) {
			e := CIHistEntry{Head: ciHead(i / 2), PR: i/2 + 1, Author: "coder"} // two callers each, one by the old script
			if i%2 == 0 {
				wrote[i], err = ciHistPut.Run(ctx, b.r, []string{DispatchKey(b.project), CIHistKey(b.project)}, "tok", ciHistMax, e.Head,
					fmt.Sprintf(`{"pr":%d,"author":"coder","result":"green"}`, e.PR)).Int()
				return err
			}
			wrote[i], err = b.FencedCIHistPut(ctx, "tok", []CIHistEntry{e})
			return err
		})
		got, err := b.CIHist(ctx)
		if err != nil || len(got) != n/2 {
			t.Fatalf("%d entries, %v", len(got), err)
		}
		for i, e := range got {
			if e.N != int64(i+1) {
				t.Errorf("entry %d is number %d", i, e.N)
			}
			if wrote[2*(e.PR-1)]+wrote[2*(e.PR-1)+1] != 1 {
				t.Errorf("PR %d written twice, or never", e.PR)
			}
		}
	})
	t.Run("background tasks", func(t *testing.T) {
		b := leased(t)
		if err := b.WriteBgTasks(ctx, "coder", bgProc, bgStop("a")); err != nil {
			t.Fatal(err)
		}
		first, _, _ := b.BgTasks(ctx, "coder", bgProc)
		all(t, func(i int) error {
			if i%2 == 0 {
				raw, _ := json.Marshal(BgTasks{Source: "hooks", Event: "Stop", PID: bgProc.PID, Tasks: bgStop("a", name(i)).Tasks, Crons: []BgCron{}})
				return bgTasksWrite.Run(ctx, b.r, []string{BgTasksKey(b.project, "coder", bgProc)}, string(raw)).Err()
			}
			return b.WriteBgTasks(ctx, "coder", bgProc, bgStop("a", name(i)))
		})
		got, ok, err := b.BgTasks(ctx, "coder", bgProc)
		if err != nil || !ok || len(got.Tasks) != 2 || got.Tasks[0].FirstSeen != first.At {
			t.Fatalf("%+v %v %v, first seen %d", got, ok, err, first.At)
		}
		dropped := make([]bool, n)
		all(t, func(i int) (err error) {
			dropped[i], err = b.FencedDropBgTasks(ctx, "tok", BgTasksKey(b.project, "coder", bgProc), true)
			return err
		})
		if trues(dropped) != 1 {
			t.Fatalf("%d dropped it", trues(dropped))
		}
	})
	t.Run("notified cleared", func(t *testing.T) {
		b := leased(t)
		all(t, func(i int) error {
			if i == n/2 {
				return b.FencedNotifiedClear(ctx, "tok")
			}
			return b.FencedNotifiedBaseline(ctx, "tok", name(i), name(i))
		})
		h, err := b.Notified(ctx)
		for i := range n {
			if _, field := h[name(i)]; field != (h["_target|"+name(i)] != "") {
				t.Errorf("target %d has half a baseline: %v", i, err)
			}
		}
	})
}

// An observer, who may read one record at a time, reads every agent's tasks and
// another project's tokens.
func TestDispatcherRecordsOfAnObserver(t *testing.T) {
	b, ctx := leased(t), context.Background()
	procs := map[string]ProcID{"coder": bgProc, "master": {PID: 43, Start: 8}, "docs": {PID: 44, Start: 9}}
	for _, a := range []string{"coder", "master"} {
		if err := b.WriteBgTasks(ctx, a, procs[a], bgStop("a")); err != nil {
			t.Fatal(err)
		}
	}
	if err := b.FencedPutTokens(ctx, "tok", map[string]TokenRow{"d|a|p": {In: 1}}, false); err != nil {
		t.Fatal(err)
	}
	for who, reader := range map[string]*Bus{"master": b, "an observer": observerOf(t, b)} {
		got, err := reader.BgTasksOf(ctx, procs)
		if err != nil || len(got) != 2 || len(got["coder"].Tasks) != 1 || got["master"].PID != 43 {
			t.Fatalf("%s: %+v %v", who, got, err)
		}
		if rows, _, ok, err := reader.TokensOf(ctx, b.project); err != nil || !ok || len(rows) != 1 {
			t.Fatalf("%s: %v %v %v", who, rows, ok, err)
		}
	}
	other, err := Open(OnRedis(observerOf(t, b).r), "other")
	if err != nil {
		t.Fatal(err)
	}
	if rows, _, ok, err := other.TokensOf(ctx, b.project); err != nil || !ok || len(rows) != 1 {
		t.Fatalf("from another project: %v %v %v", rows, ok, err)
	}
}

// What the rules store is what the old scripts stored, member for member, and
// whether it expires; the times apart.
func TestDispatcherRecordsStoredLikeTheOldScripts(t *testing.T) {
	ctx := context.Background()
	was, is := leased(t), leased(t)
	p := was.project
	run := func(s *redis.Script, key string, args ...any) error {
		n, err := s.Run(ctx, was.r, []string{DispatchKey(p), key, ServicesKey(p)}, append([]any{"tok"}, args...)...).Result()
		if n == int64(0) {
			return errors.New("the old script refused")
		}
		return err
	}
	raw := func(v any) string { j, _ := json.Marshal(v); return string(j) }
	text := `a "quoted" <text> & é/ü`
	at := time.Now().UnixMilli()
	fill := ContextFill{Pct: 12.5, ObservedAt: at, Session: "s", At: at}
	obs := Observation{State: "idle", PID: 42, At: at, Since: at}
	budget := BudgetSnapshot{Provider: "x", TS: at}
	row, bucket := TokenRow{In: 1, Out: 2, N: 3}, TokenQuarterKey(time.Now().Unix(), "coder", "x")
	start, _, _ := strings.Cut(bucket, "|")
	usage := UsageSnapshot{Ctx: "12k", Session: text, TS: 1}
	stop := bgStop("a", "b")
	stop.Source, stop.PID, stop.Mono, stop.Crons = "hooks", bgProc.PID, 5, []BgCron{{IDHash: BgIDHash("c"), Schedule: "* * * * *"}}
	bg := func() error {
		return bgTasksWrite.Run(ctx, was.r, []string{BgTasksKey(p, "coder", bgProc)}, raw(stop)).Err()
	}
	newBg := func() error { return is.WriteBgTasks(ctx, "coder", bgProc, stop) }
	red := CIHistEntry{Head: ciHead(1), PR: 1, Author: "coder", Red: true, Result: "red", Failing: []string{text}}
	green := CIHistEntry{Head: ciHead(2), PR: 2, Author: "docs", Result: "green"}
	hist := func() error { _, err := is.FencedCIHistPut(ctx, "tok", []CIHistEntry{red, green}); return err }
	session := func() error {
		return is.FencedRecordSessions(ctx, "tok", map[string]SessionRecord{"s1": {Agent: "coder", Client: text}})
	}
	for name, c := range map[string][]func() error{
		"context": {func() error { return run(contextReplace, ContextKey(p), ContextTTL, "coder", raw(fill)) },
			func() error { return is.FencedPutContext(ctx, "tok", map[string]ContextFill{"coder": fill}) }},
		"observed": {func() error { return run(observedReplace, ObservedKey(p), ObservedTTL, "coder", raw(obs)) },
			func() error { return is.FencedPutObserved(ctx, "tok", map[string]Observation{"coder": obs}) }},
		"losable": {func() error {
			return run(losableReplace, LosableKey(p), losableTTL, "coder", `{"branches":["b"],"stashes":[],"at":`)
		},
			func() error {
				return is.FencedPutLosable(ctx, "tok", map[string]Losable{"coder": {Branches: []string{"b"}}})
			}},
		"notified": {func() error {
			return errors.Join(run(notifiedSet, NotifiedKey(p), "", "a", "b"), run(notifiedBaseline, NotifiedKey(p), "_target|d", "c"), run(quotaHDel, NotifiedKey(p), "b"))
		}, func() error {
			return errors.Join(is.FencedNotifiedSent(ctx, "tok", "a", "b"), is.FencedNotifiedBaseline(ctx, "tok", "d", "c"), is.FencedNotifiedDel(ctx, "tok", "b"))
		}},
		"sessions": {func() error {
			s := func() error {
				return run(sessionsRecord, SessionsKey(p), SessionsKeep, SessionsCap, "s1", "coder", "", text)
			}
			return errors.Join(s(), s())
		}, func() error { return errors.Join(session(), session()) }},
		"tokens": {func() error {
			return errors.Join(run(tokensReplace, TokensKey(p), "1", "d|a|p", raw(row)), run(tokenQuartersReplace, TokenQuartersKey(p), "0", bucket, raw(row), "900|a|p", raw(row), start, raw(row), "+"+bucket, raw(row), "|a|p", raw(row)))
		}, func() error {
			return errors.Join(is.FencedPutTokens(ctx, "tok", map[string]TokenRow{"d|a|p": row}, true), is.FencedPutTokenQuarters(ctx, "tok", map[string]TokenRow{bucket: row, "900|a|p": row, start: row, "+" + bucket: row, "|a|p": row}, false))
		}},
		"readings": {func() error {
			return run(quotaHistAdd, QuotaHistKey(p), "x", "5h", "98.5", "y", "7d", "3", QuotaHistMax)
		}, func() error {
			return is.FencedAddQuotaHist(ctx, "tok", []QuotaSample{{Provider: "x", Window: "5h", Pct: 98.5}, {Provider: "y", Window: "7d", Pct: 3}})
		}},
		"quota": {func() error { return run(quotaHSet, QuotaKey(p), "hold:x", "1", "warn:x:5h", "2") },
			func() error { return is.FencedQuotaSet(ctx, "tok", "hold:x", "1", "warn:x:5h", "2") }},
		"budgets": {func() error { return run(quotaReplace, BudgetKey(p), "x", raw(budget)) },
			func() error { return is.FencedPutBudgets(ctx, "tok", map[string]BudgetSnapshot{"x": budget}) }},
		"usage": {func() error { return run(fencedSetUsage, UsageKey(p), "coder", raw(usage)) },
			func() error { return is.FencedSetUsage(ctx, "tok", "coder", usage) }},
		"background": {func() error { return errors.Join(bg(), bg()) }, func() error { return errors.Join(newBg(), newBg()) }},
		"ci": {func() error {
			return run(ciHistPut, CIHistKey(p), ciHistMax, red.Head, raw(red), green.Head, raw(green))
		},
			func() error { return errors.Join(hist(), hist()) }},
	} {
		for i, do := range c {
			if err := do(); err != nil {
				t.Fatalf("%s, %d: %v", name, i, err)
			}
		}
	}
	// the two that are no map
	other := func(b *Bus) string {
		var out strings.Builder
		k := BgTasksKey(b.project, "coder", bgProc)
		var o map[string]any
		if err := json.Unmarshal([]byte(b.r.Get(ctx, k).Val()), &o); err != nil {
			t.Fatal(err)
		}
		fmt.Fprintln(&out, raw(o), b.r.PTTL(ctx, k).Val())
		for _, m := range b.r.XRange(ctx, QuotaHistKey(b.project), "-", "+").Val() {
			fmt.Fprintln(&out, raw(m.Values))
		}
		return msTime.ReplaceAllString(out.String(), "MS")
	}
	a, z := smallRecords(t, was)+other(was), smallRecords(t, is)+other(is)
	if a != z {
		t.Fatalf("stored\n%s\nwant\n%s", z, a)
	}
	if n := strings.Count(a, "\n"); n < 14 {
		t.Fatalf("only %d records:\n%s", n, a)
	}
}

// What the rules drop, and say they dropped, is what the old scripts did.
func TestDispatcherRecordsDroppedLikeTheOldScripts(t *testing.T) {
	ctx := context.Background()
	was, is := leased(t), leased(t)
	keys := func(b *Bus, key string) []string { return []string{DispatchKey(b.project), key} }
	for _, there := range []bool{true, false} {
		for _, b := range []*Bus{was, is} {
			if there {
				b.r.HSet(ctx, NotifiedKey(b.project), "a", "1", "_target|d", "2")
			}
		}
		if n, err := notifiedClear.Run(ctx, was.r, keys(was, NotifiedKey(was.project)), "tok").Int(); err != nil || n != 1 {
			t.Fatal(n, err)
		}
		if err := is.FencedNotifiedClear(ctx, "tok"); err != nil {
			t.Fatal(err)
		}
		if a, z := was.r.Exists(ctx, NotifiedKey(was.project)).Val(), is.r.Exists(ctx, NotifiedKey(is.project)).Val(); a != 0 || z != 0 {
			t.Errorf("notified, there before: %v: %d left by the script, %d by the rule", there, a, z)
		}
	}
	for _, token := range []string{"tok", "another"} {
		for _, judged := range []bool{true, false} {
			for name, ttl := range map[string]time.Duration{"no expiry": 0, "expires": time.Hour, "gone": -1} {
				for _, b := range []*Bus{was, is} {
					b.r.Del(ctx, BgTasksKey(b.project, "coder", bgProc))
					if ttl >= 0 {
						b.r.Set(ctx, BgTasksKey(b.project, "coder", bgProc), "{}", ttl)
					}
				}
				mode := ""
				if judged {
					mode = "local"
				}
				a, err := fencedDropBgTasks.Run(ctx, was.r, keys(was, BgTasksKey(was.project, "coder", bgProc)), token, mode).Text()
				if err != nil {
					t.Fatal(err)
				}
				dropped, err := is.FencedDropBgTasks(ctx, token, BgTasksKey(is.project, "coder", bgProc), judged)
				if errors.Is(err, ErrNotHolder) != (a == "not-holder") || (err != nil && a != "not-holder") || dropped != (a == "dropped") {
					t.Errorf("%s, judged %v, token %s: %v %v, the script said %s", name, judged, token, dropped, err, a)
				}
				if x, z := was.r.PTTL(ctx, BgTasksKey(was.project, "coder", bgProc)).Val(), is.r.PTTL(ctx, BgTasksKey(is.project, "coder", bgProc)).Val(); (x > 0) != (z > 0) || (x <= 0 && x != z) {
					t.Errorf("%s, judged %v, token %s: expiry left %v, by the script %v", name, judged, token, z, x)
				}
			}
		}
	}
}

// The readings of the quota are capped at about QuotaHistMax, read from a time on.
func TestQuotaHistKeepsItsNumber(t *testing.T) {
	b, ctx := leased(t), context.Background()
	many := make([]QuotaSample, 500)
	for i := range many {
		many[i] = QuotaSample{Provider: "x", Window: "5h", Pct: float64(i)}
	}
	for range 6 {
		if err := b.FencedAddQuotaHist(ctx, "tok", many); err != nil {
			t.Fatal(err)
		}
	}
	all, err := b.QuotaHist(ctx, 0)
	if err != nil || len(all) < QuotaHistMax || len(all) > QuotaHistMax+100 {
		t.Fatalf("%d readings, %v", len(all), err)
	}
	last := all[len(all)-1]
	since, err := b.QuotaHist(ctx, last.At)
	if err != nil || len(since) == 0 || len(since) == len(all) || since[len(since)-1] != last || last.Pct != 499 {
		t.Fatalf("%d since %d, %v", len(since), last.At, err)
	}
	if none, err := b.QuotaHist(ctx, last.At+1); err != nil || len(none) != 0 {
		t.Fatalf("%v %v", none, err)
	}
}
