package bus

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/netbja/agent-bus-monitor/broker"
	"github.com/netbja/agent-bus-monitor/health"
	"github.com/redis/go-redis/v9"
)

// A note on a project whose services are not installed is refused and leaves nothing.
func TestHealthNoteNeedsTheInstalledServices(t *testing.T) {
	b, ctx := dialDispatch(t), context.Background()
	note := health.Note{ID: "disk", Author: "sentinel", Text: "checked the volume"}
	refused := func(services string) {
		t.Helper()
		for name, put := range map[string]func(context.Context, health.Note) error{"note": b.PutHealthNote, "accept": b.PutHealthAccept} {
			if err := put(ctx, note); !errors.Is(err, ErrProjectNotInstalled) {
				t.Errorf("%s, %s: %v, want ErrProjectNotInstalled", services, name, err)
			}
		}
		if n := b.r.Exists(ctx, HealthNotesKey(b.project)).Val(); n != 0 {
			t.Errorf("%s: the refused note was stored", services)
		}
	}
	refused("no services record")
	b.r.HSet(ctx, ServicesKey(b.project), "dispatch", `{"state":"active"}`)
	refused("a service's state and no install marker")
}

// A record written as a whole keeps nothing of the one before it.
func TestWholeRecordsReplaceTheOldOne(t *testing.T) {
	b, ctx := dialDispatch(t), context.Background()
	b.r.HSet(ctx, BackgroundKey(b.project, "coder"), "text", "old", "left", "over")
	if err := b.SetBackground(ctx, "coder", "new", "coder", time.Minute); err != nil {
		t.Fatal(err)
	}
	if h := b.r.HGetAll(ctx, BackgroundKey(b.project, "coder")).Val(); len(h) != 3 || h["text"] != "new" || h["left"] != "" {
		t.Errorf("background %v", h)
	}
	for _, v := range []map[string]ModelVerdict{{"coder": {Verdict: "ok"}, "retired": {Verdict: "ok"}}, {"coder": {Verdict: "ok"}}, {}} {
		if err := b.PutModelVerdicts(ctx, v); err != nil {
			t.Fatal(err)
		}
		if got, err := b.ModelVerdicts(ctx); err != nil || len(got) != len(v) {
			t.Errorf("published %v, stored %v, %v", v, got, err)
		}
	}
}

// before is b whose first Apply comes after do: what another client did between
// a rule's read and its write.
func before(b *Bus, do func()) *Bus {
	late := *b
	late.k = &beforeApply{Broker: b.k, do: do}
	return &late
}

// A check-back said again counts what another client said between the read and
// the write; many at once, by this build and by the old script, are all counted.
func TestSetCheckbackCountsEveryOne(t *testing.T) {
	b, ctx := dialDispatch(t), context.Background()
	say := func(b *Bus) (Checkback, error) { return b.SetCheckback(ctx, "master", time.Hour, "Waiting for CI") }
	first, err := say(b)
	if err != nil {
		t.Fatal(err)
	}
	late, err := say(before(b, func() {
		if _, err := say(b); err != nil {
			t.Error(err)
		}
	}))
	if err != nil || late.Count != 3 || late.FirstSetID != first.SetID || late.DueMs != late.SetID+time.Hour.Milliseconds() {
		t.Fatalf("%+v %v", late, err)
	}
	if all, err := b.Checkbacks(ctx); err != nil || all["master"] != late {
		t.Fatalf("stored %+v %v, returned %+v", all, err, late)
	}
	const n = 40
	for i, err := range together(n, func(i int) error {
		if i%2 == 0 {
			return oldCheckback(ctx, b, "master", time.Hour, "waiting for ci").Err()
		}
		_, err := say(b)
		return err
	}) {
		if err != nil {
			t.Fatalf("%d: %v", i, err)
		}
	}
	if all, err := b.Checkbacks(ctx); err != nil || all["master"].Count != 3+n || all["master"].FirstSetID != first.SetID {
		t.Fatalf("%+v %v", all, err)
	}
}

// Clearing says whether there was one when it cleared.
func TestClearCheckbackClearedMeanwhile(t *testing.T) {
	b, ctx := dialDispatch(t), context.Background()
	if _, err := b.SetCheckback(ctx, "master", time.Hour, "x"); err != nil {
		t.Fatal(err)
	}
	had, err := before(b, func() {
		if had, err := b.ClearCheckback(ctx, "master"); err != nil || !had {
			t.Errorf("%v %v", had, err)
		}
	}).ClearCheckback(ctx, "master")
	if err != nil || had {
		t.Fatalf("both cleared it: %v %v", had, err)
	}
}

// A gate's write is lost when another run wrote between its read and its write,
// with a record there or not; of many at once, one is written.
func TestPutCheckOneWriter(t *testing.T) {
	b, ctx := dialDispatch(t), context.Background()
	for expect := NoCheckRecord; expect < 2; expect++ {
		rec := CheckRecord{Head: "mine", Tries: expect + 1}
		ok, err := before(b, func() {
			theirs := CheckRecord{Head: "theirs", Tries: expect + 1}
			if ok, err := b.PutCheck(ctx, "coder", expect, theirs); err != nil || !ok {
				t.Errorf("%v %v", ok, err)
			}
		}).PutCheck(ctx, "coder", expect, rec)
		if err != nil || ok {
			t.Fatalf("expecting %d: wrote over another run's: %v %v", expect, ok, err)
		}
		if got, _, err := b.Check(ctx, "coder"); err != nil || got.Head != "theirs" || got.At == 0 || got.EpisodeAt != got.At {
			t.Fatalf("%+v %v", got, err)
		}
	}
	wrote := make([]bool, 40)
	for i, err := range together(len(wrote), func(i int) (err error) {
		if i%2 == 0 {
			n, err := checkPut.Run(ctx, b.r, []string{ChecksKey(b.project)}, "coder", 2, `{"tries":3,"episode_at":0,"at":0}`).Int()
			wrote[i] = n == 1
			return err
		}
		wrote[i], err = b.PutCheck(ctx, "coder", 2, CheckRecord{Tries: 3})
		return err
	}) {
		if err != nil {
			t.Fatalf("%d: %v", i, err)
		}
	}
	if trues(wrote) != 1 {
		t.Fatalf("%d wrote", trues(wrote))
	}
}

// Only a record whose tries reads as the expected number is replaced, as the old
// script had it: the number, or its text. Any other stays as it is.
func TestPutCheckReadsTheStoredTries(t *testing.T) {
	b, ctx := dialDispatch(t), context.Background()
	key := ChecksKey(b.project)
	for _, stored := range []string{`{"tries":2}`, `{"tries":2.0}`, `{"tries":"2"}`, `{"tries":" 2 "}`, `{"tries":"0x2"}`, `{"tries":"0X2"}`, `{"tries":"+0x2"}`, `{"tries":"0x2.0"}`, `{"tries":"0x2p0"}`, `{"tries":"2e0"}`, `{"tries":"02"}`,
		`{"tries":"0_0"}`, `{"tries":"0x0_0"}`, `{"tries":"0b0"}`, `{"tries":"0x"}`, `{"tries":"\u00a02"}`, `{"tries":"\t2\n"}`, `{"tries":0}`, `{"tries":"0"}`, `{"tries":2.5}`,
		`{"tries":"bad"}`, `{"tries":""}`, `{"tries":null}`, `{"tries":true}`, `{"tries":[2]}`, `{}`, `[]`, `null`, `not json`} {
		for _, expect := range []int{NoCheckRecord, 0, 2} {
			b.r.HSet(ctx, key, "coder", stored)
			old, err := checkPut.Run(ctx, b.r, []string{key}, "coder", expect, `{"tries":9,"episode_at":0,"at":0}`).Int()
			if err != nil {
				t.Fatal(err)
			}
			b.r.HSet(ctx, key, "coder", stored)
			wrote, err := b.PutCheck(ctx, "coder", expect, CheckRecord{Tries: 9})
			if err != nil || wrote != (old == 1) {
				t.Errorf("%s, expecting %d: wrote %v, the old script %v, %v", stored, expect, wrote, old == 1, err)
			}
			if now := b.r.HGet(ctx, key, "coder").Val(); wrote == (now == stored) {
				t.Errorf("%s, expecting %d: wrote %v, and it is now %s", stored, expect, wrote, now)
			}
		}
	}
}

func trues(all []bool) (n int) {
	for _, ok := range all {
		if ok {
			n++
		}
	}
	return n
}

// fillDay puts n other fields in the counts of at's day.
func fillDay(t *testing.T, b *Bus, at time.Time, n int) string {
	t.Helper()
	k := CIUseKey(b.project, CIUseDay(at))
	var kv []string
	for i := range n {
		kv = append(kv, "f"+strconv.Itoa(i), "1")
	}
	if err := b.r.HSet(context.Background(), k, kv).Err(); err != nil {
		t.Fatal(err)
	}
	return k
}

// The cap of a day's fields holds against a field added between the read and the
// write, whether this call adds fields or its own are there; no count is lost.
func TestCountCodeIntelCapMeanwhile(t *testing.T) {
	ctx := context.Background()
	call := func(agent string) CIUseCall {
		return CIUseCall{Agent: agent, Tool: "def", Outcome: CIUseAnswered, Elapsed: time.Millisecond}
	}
	now := time.Now()
	t.Run("new fields", func(t *testing.T) {
		b := dialDispatch(t)
		k := fillDay(t, b, now, CIUseFieldCap-3)
		if err := before(b, func() {
			if err := b.CountCodeIntel(ctx, now, call("coder2")); err != nil {
				t.Error(err)
			}
		}).CountCodeIntel(ctx, now, call("coder")); err != nil {
			t.Fatal(err)
		}
		h := b.r.HGetAll(ctx, k).Val()
		if len(h) != CIUseFieldCap+1 || h[CIUseOther] != "1" || h["coder|def|answered"] != "" {
			t.Fatalf("%d fields, other %q", len(h), h[CIUseOther])
		}
	})
	t.Run("own fields gone", func(t *testing.T) {
		b := dialDispatch(t)
		if err := b.CountCodeIntel(ctx, now, call("coder")); err != nil {
			t.Fatal(err)
		}
		if err := before(b, func() {
			b.r.Del(ctx, CIUseKey(b.project, CIUseDay(now)))
			fillDay(t, b, now, CIUseFieldCap)
		}).CountCodeIntel(ctx, now, call("coder")); err != nil {
			t.Fatal(err)
		}
		h := b.r.HGetAll(ctx, CIUseKey(b.project, CIUseDay(now))).Val()
		if len(h) != CIUseFieldCap+1 || h[CIUseOther] != "1" {
			t.Fatalf("%d fields, other %q", len(h), h[CIUseOther])
		}
	})
	t.Run("many", func(t *testing.T) {
		b := dialDispatch(t)
		const n = 60
		for i, err := range together(n, func(i int) error {
			agent := "a" + strconv.Itoa(i%6)
			if i%2 == 0 {
				return oldCount(ctx, b, now, agent).Err()
			}
			return b.CountCodeIntel(ctx, now, call(agent))
		}) {
			if err != nil {
				t.Fatalf("%d: %v", i, err)
			}
		}
		u, err := b.CodeIntelUsage(ctx, now, 1)
		var calls, ms int64
		for _, r := range u.Rows {
			calls, ms = calls+r.Calls, ms+r.MS
		}
		if err != nil || calls != n || ms != n || len(u.Rows) != 6 || u.Other != 0 {
			t.Fatalf("%d calls, %d ms, %+v %v", calls, ms, u, err)
		}
	})
}

// A receipt written between the read and the write stays the first, and the cap
// counts it; a project deleted there is not revived.
func TestMarkSeenMeanwhile(t *testing.T) {
	ctx := context.Background()
	b := dialDispatch(t)
	if _, err := b.Cmd(ctx, "master", "coder", CmdDirective, "", "x"); err != nil {
		t.Fatal(err)
	}
	mark := func(b *Bus, who string, ids ...string) {
		t.Helper()
		if err := b.MarkSeen(ctx, who, ids...); err != nil {
			t.Error(err)
		}
	}
	mark(before(b, func() { mark(b, "first", "7-1") }), "second", "7-1", "7-2")
	if got, _ := b.Seen(ctx); got["7-1"].By != "first" || got["7-2"].By != "second" {
		t.Fatalf("%+v", got)
	}
	var ids []string
	for i := range SeenMax - 3 {
		ids = append(ids, "9-"+strconv.Itoa(i))
	}
	mark(b, "p", ids...)
	mark(before(b, func() { mark(b, "p", "10-1") }), "p", "10-2")
	got, err := b.Seen(ctx)
	if _, oldest := got["7-1"]; err != nil || len(got) != SeenMax || oldest || got["10-1"].By != "p" || got["10-2"].By != "p" {
		t.Fatalf("%d receipts, the oldest there %v, %v", len(got), oldest, err)
	}
	mark(before(b, func() { b.r.Del(ctx, StreamKey(b.project, "cmd"), SeenKey(b.project)) }), "p", "11-1")
	if n := b.r.Exists(ctx, SeenKey(b.project)).Val(); n != 0 {
		t.Fatal("a deleted project was revived")
	}
}

// A statement too old to hold, said again by an older build between the read and
// the write, stays; one that nobody says again is dropped.
func TestSayMergedKeepsAStatementRenewedMeanwhile(t *testing.T) {
	b, ctx := dialDispatch(t), context.Background()
	old := strconv.FormatInt(time.Now().Add(-MergeSaidKeep-time.Minute).UnixMilli(), 10)
	b.r.HSet(ctx, MergeSaidKey(b.project), "1@a", "dana|"+old, "2@b", "dana|"+old, "3@c", "unreadable")
	if err := before(b, func() {
		if err := oldSaid(ctx, b, "1@a", "eve").Err(); err != nil {
			t.Error(err)
		}
		b.r.HSet(ctx, MergeSaidKey(b.project), "2@b", "dana|"+old)
	}).SayMerged(ctx, "charlie", 4, ordersHead); err != nil {
		t.Fatal(err)
	}
	h := b.r.HGetAll(ctx, MergeSaidKey(b.project)).Val()
	if len(h) != 2 || !strings.HasPrefix(h["1@a"], "eve|") || !strings.HasPrefix(h[MergeSaidField(4, ordersHead)], "charlie|") {
		t.Fatalf("%v", h)
	}
}

// The rules with no many-callers case of their own, many at once: a record is one
// caller's whole, never a mix, and no other caller's field is lost.
func TestSmallRecordsManyAtOnce(t *testing.T) {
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
	t.Run("background", func(t *testing.T) {
		b := dialDispatch(t)
		all(t, func(i int) error {
			if i%2 == 0 {
				return setBackground.Run(ctx, b.r, []string{BackgroundKey(b.project, "coder")}, name(i), name(i), time.Minute.Milliseconds()).Err()
			}
			return b.SetBackground(ctx, "coder", name(i), name(i), time.Minute)
		})
		got, err := b.Backgrounds(ctx, []string{"coder"})
		if bg := got["coder"]; err != nil || bg.Text == "" || bg.Text != bg.By || b.r.PTTL(ctx, BackgroundKey(b.project, "coder")).Val() <= 0 {
			t.Fatalf("%+v %v", bg, err)
		}
	})
	t.Run("model verdicts", func(t *testing.T) {
		b := dialDispatch(t)
		all(t, func(i int) error {
			v := map[string]ModelVerdict{}
			for j := range 3 {
				v[name(i*3+j)] = ModelVerdict{Verdict: "ok", Why: name(i)}
			}
			return b.PutModelVerdicts(ctx, v)
		})
		got, err := b.ModelVerdicts(ctx)
		by := map[string]bool{}
		for _, v := range got {
			by[v.Why] = true
		}
		if err != nil || len(got) != 3 || len(by) != 1 {
			t.Fatalf("not one caller's verdicts: %+v %v", got, err)
		}
	})
	t.Run("a field each", func(t *testing.T) {
		b := dialDispatch(t)
		if err := b.MarkServicesInstalled(ctx, ServicesInstall{Kinds: []string{"dispatch"}}); err != nil {
			t.Fatal(err)
		}
		all(t, func(i int) error {
			_, err := b.PutServiceState(ctx, name(i), ServiceRecord{State: "active"})
			return errors.Join(err, b.WriteHelper(ctx, name(i), HelperRecord{State: HelperOn}),
				b.DropHead(ctx, fmt.Sprintf("%040x", i), "r", name(i)),
				b.PutHealthNote(ctx, health.Note{ID: health.Catalogue[i%len(health.Catalogue)].ID, Author: "sentinel", Text: "x"}))
		})
		_, states, err1 := b.ServiceStates(ctx)
		helpers, err2 := b.Helpers(ctx)
		heads, err3 := b.DroppedHeads(ctx)
		notes := b.r.HLen(ctx, HealthNotesKey(b.project)).Val()
		if err := errors.Join(err1, err2, err3); err != nil || len(states) != n || len(helpers) != n || len(heads) != n || int(notes) != min(n, len(health.Catalogue)) {
			t.Fatalf("%d states, %d helpers, %d heads, %d notes, %v", len(states), len(helpers), len(heads), notes, err)
		}
	})
	t.Run("one removal", func(t *testing.T) {
		b := dialDispatch(t)
		if err := b.DropHead(ctx, ordersHead, "r", "master"); err != nil {
			t.Fatal(err)
		}
		had := make([]bool, n)
		all(t, func(i int) (err error) { had[i], err = b.UndropHead(ctx, ordersHead); return err })
		if trues(had) != 1 {
			t.Fatalf("%d callers put it back", trues(had))
		}
	})
	t.Run("already merged", func(t *testing.T) {
		b := dialDispatch(t)
		past := strconv.FormatInt(time.Now().Add(-MergeSaidKeep-time.Minute).UnixMilli(), 10)
		b.r.HSet(ctx, MergeSaidKey(b.project), "1@old", "dana|"+past, "2@old", "unreadable")
		all(t, func(i int) error {
			if i%2 == 0 {
				return oldSaid(ctx, b, MergeSaidField(i+1, ordersHead), "eve").Err()
			}
			return b.SayMerged(ctx, "dana", i+1, ordersHead)
		})
		said, err := b.MergeSaid(ctx)
		if stored := b.r.HLen(ctx, MergeSaidKey(b.project)).Val(); err != nil || len(said) != n || int(stored) != len(said) {
			t.Fatalf("%d hold of %d stored, %v", len(said), stored, err)
		}
	})
	t.Run("receipts at 511", func(t *testing.T) {
		b := dialDispatch(t)
		if _, err := b.Cmd(ctx, "master", "coder", CmdDirective, "", "x"); err != nil {
			t.Fatal(err)
		}
		var ids []string
		for i := range SeenMax - 1 {
			ids = append(ids, "9-"+strconv.Itoa(i))
		}
		if err := b.MarkSeen(ctx, "p", ids...); err != nil {
			t.Fatal(err)
		}
		all(t, func(i int) error {
			id := "10-" + strconv.Itoa(i/2) // two callers each, one by the old script
			if i%2 == 0 {
				return seenMark.Run(ctx, b.r, []string{StreamKey(b.project, "cmd"), SeenKey(b.project)}, SeenMax, "old", id).Err()
			}
			return b.MarkSeen(ctx, "new", id)
		})
		got, err := b.Seen(ctx)
		if err != nil || len(got) != SeenMax {
			t.Fatalf("%d receipts, %v", len(got), err)
		}
		for i := range n / 2 {
			if got["10-"+strconv.Itoa(i)].By == "" {
				t.Errorf("receipt %d lost", i)
			}
		}
		for i := range SeenMax - 1 { // the oldest went, and no other
			if _, there := got["9-"+strconv.Itoa(i)]; there != (i >= n/2-1) {
				t.Errorf("9-%d there: %v", i, there)
			}
		}
	})
}

// observerOf is b as an observer role connects to it.
func observerOf(t *testing.T, b *Bus) *Bus {
	t.Helper()
	ctx := context.Background()
	user := b.project + "-observer"
	args := []any{"ACL", "SETUSER", user, "reset", "on", "nopass"}
	for _, r := range ACLRules(ACLObserver) {
		args = append(args, r)
	}
	if err := b.r.Do(ctx, args...).Err(); err != nil {
		t.Fatal(err)
	}
	opt := *b.r.Options()
	opt.Username, opt.Password, opt.Dialer = user, "x", nil
	c := redis.NewClient(&opt)
	t.Cleanup(func() { c.Close(); b.r.Do(ctx, "ACL", "DELUSER", user) })
	observer, err := Open(OnRedis(c), b.project)
	if err != nil {
		t.Fatal(err)
	}
	return observer
}

// An observer, who may read one record at a time, reads every agent's
// background work; a read that fails is an error, not an agent without any.
func TestBackgroundsOfAnObserver(t *testing.T) {
	b, ctx := dialDispatch(t), context.Background()
	for _, a := range []string{"master", "coder"} {
		if err := b.SetBackground(ctx, a, a+"'s build", a, time.Minute); err != nil {
			t.Fatal(err)
		}
	}
	observer := observerOf(t, b)
	got, err := observer.Backgrounds(ctx, []string{"master", "docs", "coder"})
	if err != nil || len(got) != 2 || got["master"].By != "master" || got["coder"].Text != "coder's build" {
		t.Fatalf("%+v %v", got, err)
	}
	b.r.Set(ctx, BackgroundKey(b.project, "docs"), "not a map", time.Minute)
	if got, err := observer.Backgrounds(ctx, []string{"master", "docs", "coder"}); !errors.Is(err, broker.ErrWrongType) || got != nil {
		t.Fatalf("one unreadable: %+v %v", got, err)
	}
}

func oldCheckback(ctx context.Context, b *Bus, agent string, d time.Duration, what string) *redis.Cmd {
	return checkbackSet.Run(ctx, b.r, []string{CheckbackKey(b.project)}, agent, d.Milliseconds(), what, strings.ToLower(what))
}

func oldCount(ctx context.Context, b *Bus, at time.Time, agent string) *redis.Cmd {
	return ciuseCount.Run(ctx, b.r, []string{CIUseKey(b.project, CIUseDay(at))}, CIUseFieldCap, int64(CIUseKeep/time.Second), CIUseOther,
		agent+"|def|answered", 1, agent+"|def|ms", 1, agent+"|def|lat:100", 1)
}

func oldSaid(ctx context.Context, b *Bus, field, person string) *redis.Cmd {
	return sayMerged.Run(ctx, b.r, []string{MergeSaidKey(b.project)}, field, person, MergeSaidKeep.Milliseconds())
}

// What the rules store is what the old scripts stored, member for member, and
// whether it expires; the times apart.
func TestSmallRecordsStoredLikeTheOldScripts(t *testing.T) {
	ctx := context.Background()
	was, is := dialDispatch(t), dialDispatch(t)
	now := time.Now()
	run := func(s *redis.Script, keys []string, args ...any) error { return s.Run(ctx, was.r, keys, args...).Err() }
	raw := func(v any) string { j, _ := json.Marshal(v); return string(j) }
	text := `a "quoted" <text> & é/ü`
	inst := ServicesInstall{Kinds: []string{"dispatch"}, Manager: "systemd", Host: "h"}
	svc := ServiceRecord{State: "active", Detail: "d", PID: 42, Host: "h", Build: "v1"}
	note := health.Note{ID: "disk", Author: "sentinel", Text: text}
	helper := HelperRecord{State: HelperOn, Backends: []HelperBackend{}}
	model := ModelVerdict{PID: 42, Configured: "m", Verdict: "ok"}
	check := CheckRecord{Head: "h", Tree: "t", Clean: true, Result: CheckPass, Tries: 0, BaseTip: "b"}
	for _, b := range []*Bus{was, is} {
		if _, err := b.Cmd(ctx, "master", "coder", CmdDirective, "", "x"); err != nil {
			t.Fatal(err)
		}
	}
	var many []string
	for i := range SeenMax {
		many = append(many, "5-"+strconv.Itoa(i))
	}
	seen := func(who string, ids ...string) error {
		args := []any{SeenMax, who}
		for _, id := range ids {
			args = append(args, id)
		}
		return run(seenMark, []string{StreamKey(was.project, "cmd"), SeenKey(was.project)}, args...)
	}
	put := func(expect int, rec CheckRecord) func() error {
		return func() error { _, err := is.PutCheck(ctx, "coder", expect, rec); return err }
	}
	kept := check
	kept.Tries, kept.EpisodeAt = 1, 1798044010123
	for name, c := range map[string][]func() error{
		"background": {func() error {
			return run(setBackground, []string{BackgroundKey(was.project, "coder")}, text, "coder", 60000)
		}, func() error { return is.SetBackground(ctx, "coder", text, "coder", time.Minute) }},
		"check-back": {func() error { return oldCheckback(ctx, was, "master", time.Hour, "Wait "+text).Err() },
			func() error { _, err := is.SetCheckback(ctx, "master", time.Hour, "Wait "+text); return err }},
		"check": {func() error { return run(checkPut, []string{ChecksKey(was.project)}, "coder", -1, raw(check)) }, put(-1, check)},
		"count": {func() error { return oldCount(ctx, was, now, "coder").Err() }, func() error {
			return is.CountCodeIntel(ctx, now, CIUseCall{Agent: "coder", Tool: "def", Outcome: CIUseAnswered, Elapsed: time.Millisecond})
		}},
		"doctor": {func() error { return run(doctorReplace, []string{DoctorKey(was.project)}, "coder", raw(model)) },
			func() error { return is.PutModelVerdicts(ctx, map[string]ModelVerdict{"coder": model}) }},
		"helper": {func() error { return run(helperWrite, []string{HelpersKey(was.project)}, "coder", raw(helper)) },
			func() error { return is.WriteHelper(ctx, "coder", helper) }},
		"seen": {func() error {
			if err := seen("dana", many...); err != nil {
				return err
			}
			return seen("eve", "5-7", "6-1")
		}, func() error {
			if err := is.MarkSeen(ctx, "dana", many...); err != nil {
				return err
			}
			return is.MarkSeen(ctx, "eve", "5-7", "6-1")
		}},
		"drop": {func() error {
			return run(mergeDrop, []string{MergeQueueDroppedKey(was.project)}, ordersHead, text, "master")
		}, func() error { return is.DropHead(ctx, ordersHead, text, "master") }},
		"said": {func() error { return oldSaid(ctx, was, MergeSaidField(4, ordersHead), "charlie").Err() },
			func() error { return is.putSaid(ctx, MergeSaidField(4, ordersHead), "charlie") }},
		"services": {func() error {
			for _, c := range [][]any{{"dispatch", raw(svc), "1"}, {ServicesInstalledField, raw(inst), "0"}, {"missions", raw(svc), "1"}} {
				if err := run(stampedHSet, []string{ServicesKey(was.project)}, c...); err != nil {
					return err
				}
			}
			return run(putHealthNote, []string{HealthNotesKey(was.project), ServicesKey(was.project)}, note.ID, raw(note))
		}, func() error {
			if ok, err := is.PutServiceState(ctx, "dispatch", svc); ok || err != nil {
				return fmt.Errorf("with no marker: %v %v", ok, err)
			}
			if err := is.MarkServicesInstalled(ctx, inst); err != nil {
				return err
			}
			if ok, err := is.PutServiceState(ctx, "missions", svc); !ok || err != nil {
				return fmt.Errorf("%v %v", ok, err)
			}
			return is.PutHealthNote(ctx, note)
		}},
	} {
		for i, do := range c {
			if err := do(); err != nil {
				t.Fatalf("%s, %d: %v", name, i, err)
			}
		}
	}
	// a second check: refused at the wrong tries, then its episode kept
	for i, do := range []func() error{
		func() error {
			return run(checkPut, []string{ChecksKey(was.project)}, "coder", 3, raw(CheckRecord{Head: "lost"}))
		},
		put(3, CheckRecord{Head: "lost"}),
		func() error { return run(checkPut, []string{ChecksKey(was.project)}, "coder", 0, raw(kept)) }, put(0, kept),
	} {
		if err := do(); err != nil {
			t.Fatalf("check %d: %v", i, err)
		}
	}
	a, z := smallRecords(t, was), smallRecords(t, is)
	if a != z {
		t.Fatalf("stored\n%s\nwant\n%s", z, a)
	}
	if n := strings.Count(a, "\n"); n < 11 {
		t.Fatalf("only %d records:\n%s", n, a)
	}
}

var msTime = regexp.MustCompile(`\b1[78]\d{11}\b`)

// smallRecords is every map of b's project, one a line, each time as MS.
func smallRecords(t *testing.T, b *Bus) string {
	t.Helper()
	ctx := context.Background()
	keys := b.r.Keys(ctx, b.project+":*").Val()
	slices.Sort(keys)
	var out strings.Builder
	for _, k := range keys {
		if b.r.Type(ctx, k).Val() != "hash" {
			continue
		}
		h := b.r.HGetAll(ctx, k).Val()
		for f, v := range h {
			var o map[string]any
			d := json.NewDecoder(strings.NewReader(v))
			d.UseNumber()
			if d.Decode(&o) == nil {
				j, _ := json.Marshal(o) // the members sorted
				h[f] = string(j)
			}
		}
		fmt.Fprintf(&out, "%s expires=%v %s\n", strings.TrimPrefix(k, b.project), b.r.TTL(ctx, k).Val() > 0, msTime.ReplaceAllString(fmt.Sprint(h), "MS"))
	}
	return out.String()
}
