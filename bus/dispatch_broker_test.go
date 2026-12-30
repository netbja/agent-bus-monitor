package bus

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/netbja/agent-bus-monitor/broker"
)

// dispatching is the family as both builds have it.
type dispatching interface {
	AcquireDispatch(ctx context.Context, token string, ttl time.Duration) (bool, error)
	RenewDispatch(ctx context.Context, token string, ttl time.Duration) (bool, error)
	ReleaseDispatch(ctx context.Context, token string) error
	DispatchAlive(ctx context.Context) (bool, error)
	HoldsDispatch(ctx context.Context, token string) (bool, error)
	AcquireConductor(ctx context.Context, token string, ttl time.Duration) (bool, error)
	RenewConductor(ctx context.Context, token string, ttl time.Duration) (bool, error)
	ReleaseConductor(ctx context.Context, token string) error
	ConductorAlive(ctx context.Context) (bool, error)
	Wake(ctx context.Context, agent string) (WakeRecord, bool, error)
	ReserveWake(ctx context.Context, agent, token string, next WakeRecord, retry, minPTTL time.Duration) (WakeRecord, bool, error)
	PutWake(ctx context.Context, agent, token string, rec WakeRecord) error
	DeleteWake(ctx context.Context, agent, token string) error
	FencedCmd(ctx context.Context, token, from, target, typ, command string) (string, error)
	FencedEscalation(ctx context.Context, token, from, target, agent, command string) (string, error)
	FencedNotify(ctx context.Context, token, from, message string) (string, error)
	FencedNotifyForPerson(ctx context.Context, token, from, message string) (string, error)
	AppendEvent(ctx context.Context, e TermEvent) (string, error)
	FencedAppendEvent(ctx context.Context, token string, e TermEvent) (string, error)
	MarkMergeQueueDue(ctx context.Context) error
	MergeQueueDue(ctx context.Context) (int64, error)
	FencedPutMergeQueue(ctx context.Context, token string, rec MergeQueueRecord) error
}

var _, _ dispatching = (*Bus)(nil), oldBus{}

// dispatchStart is when these tests began: a wake is dated from it.
var dispatchStart = time.Now()

// justPrompted has a name of its own in aboutNow: on a slow run it stops being near
// now, maybe between the two builds.
var justPrompted = strconv.FormatInt(dispatchStart.Add(-time.Second).UnixMilli(), 10)

const (
	leaseLeft = 5 * time.Minute // what the holder's lease has left
	leaseMin  = 2 * time.Minute // what a reservation asks of it
	wakeRetry = 30 * time.Minute
)

// dispatchTold is what a rule told, an entry's id by its journal and its place.
func dispatchTold(b *Bus, err error, v ...any) string {
	return aboutNow(entryPlaces(b, told(err, v...)))
}

func entryPlaces(b *Bus, s string) string {
	for _, kind := range []string{"cmd", "notify", "events"} {
		for i, e := range b.r.XRange(context.Background(), StreamKey(b.project, kind), "-", "+").Val() {
			s = strings.ReplaceAll(s, e.ID, fmt.Sprint(kind, i))
		}
	}
	return s
}

// dispatchStored is everyRecord, the time of a pass told as now.
func dispatchStored(b *Bus) string { return aboutNow(entryPlaces(b, everyRecord(b))) }

func dispatchRule(f func(b dispatching) (error, []any)) askRule {
	return askRule{
		func(b *Bus) string { err, v := f(oldBus{b}); return dispatchTold(b, err, v...) },
		func(b *Bus) string { err, v := f(b); return dispatchTold(b, err, v...) },
	}
}

var aWake = WakeRecord{State: "prompting", At: 77, Tries: 2, HighID: "4-1", PID: 42, PIDStart: 1<<63 + 12345, Escalated: "true", EscCause: "blocked", EscID: "3-1",
	LastDelivered: "2-1", PendingTotal: 1<<53 + 1, Drained: true, GapNotified: true, Reason: "é \"x\"\n"}

func aPass() MergeQueueRecord {
	return MergeQueueRecord{Source: "gh", Forge: "github", Base: "dev", CI: "ci: no", ConflictCheck: "git too old", Unapproved: 3, BaseTip: "abc",
		Items: []MergeItem{{Number: 1, Head: "h1", Title: "a <b> & é"}}, Conflicting: []MergeConflict{{Number: 2}}, Undelivered: []MergeUndelivered{{Head: "h3"}},
		Blocked: []MergeItem{{Number: 4}}, PRBases: map[string]int{"dev": 3, "main": 1}}
}

// dispatchRules are the family's rules, by whether another client can come between
// the read and the write of one: a wake reserved, a pass stored.
func dispatchRules(tok string) (pairs, alone map[string]askRule) {
	ctx := context.Background()
	one := func(f func(b dispatching) error) askRule {
		return dispatchRule(func(b dispatching) (error, []any) { return f(b), nil })
	}
	is := func(f func(b dispatching) (bool, error)) askRule {
		return dispatchRule(func(b dispatching) (error, []any) { ok, err := f(b); return err, []any{ok} })
	}
	id := func(f func(b dispatching) (string, error)) askRule {
		return dispatchRule(func(b dispatching) (error, []any) { id, err := f(b); return err, []any{id} })
	}
	reserve := func(next WakeRecord, retry, least time.Duration) askRule {
		return dispatchRule(func(b dispatching) (error, []any) {
			rec, ok, err := b.ReserveWake(ctx, "coder", tok, next, retry, least)
			return err, []any{ok, fmt.Sprintf("%+v", rec)}
		})
	}
	pass := func(rec MergeQueueRecord) askRule {
		return one(func(b dispatching) error { return b.FencedPutMergeQueue(ctx, tok, rec) })
	}
	failed := aPass()
	failed.Reason = "the forge did not answer"
	event := TermEvent{Kind: EventRelaunch, Agent: "coder", Term: "coder:1", By: "dispatch", Detail: "a\nb"}
	pairs = map[string]askRule{
		"reserve": reserve(aWake, wakeRetry, leaseMin), "reserve an empty one": reserve(WakeRecord{}, wakeRetry, leaseMin), "reserve at once": reserve(aWake, 0, leaseMin),
		"reserve in 60 years": reserve(aWake, 60*365*24*time.Hour, leaseMin), "reserve on any lease": reserve(aWake, wakeRetry, 0),
		"pass": pass(aPass()), "pass with nothing": pass(MergeQueueRecord{}), "failed pass": pass(failed),
	}
	alone = map[string]askRule{
		"acquire":           is(func(b dispatching) (bool, error) { return b.AcquireDispatch(ctx, tok, 3*time.Minute) }),
		"acquire as nobody": is(func(b dispatching) (bool, error) { return b.AcquireDispatch(ctx, "", 3*time.Minute) }),
		"renew":             is(func(b dispatching) (bool, error) { return b.RenewDispatch(ctx, tok, 3*time.Minute) }),
		"release":           one(func(b dispatching) error { return b.ReleaseDispatch(ctx, tok) }),
		"alive":             is(func(b dispatching) (bool, error) { return b.DispatchAlive(ctx) }),
		"holds":             is(func(b dispatching) (bool, error) { return b.HoldsDispatch(ctx, tok) }),
		"conductor acquire": is(func(b dispatching) (bool, error) { return b.AcquireConductor(ctx, tok, 3*time.Minute) }),
		"conductor renew":   is(func(b dispatching) (bool, error) { return b.RenewConductor(ctx, tok, 3*time.Minute) }),
		"conductor release": one(func(b dispatching) error { return b.ReleaseConductor(ctx, tok) }),
		"conductor alive":   is(func(b dispatching) (bool, error) { return b.ConductorAlive(ctx) }),
		"wake": dispatchRule(func(b dispatching) (error, []any) {
			rec, ok, err := b.Wake(ctx, "coder")
			return err, []any{ok, fmt.Sprintf("%+v", rec)}
		}),
		"put":          one(func(b dispatching) error { return b.PutWake(ctx, "coder", tok, aWake) }),
		"put an empty": one(func(b dispatching) error { return b.PutWake(ctx, "coder", tok, WakeRecord{}) }),
		"delete":       one(func(b dispatching) error { return b.DeleteWake(ctx, "coder", tok) }),
		"cmd": id(func(b dispatching) (string, error) {
			return b.FencedCmd(ctx, tok, "dispatch", "coder", CmdDirective, "go é")
		}),
		"escalation": id(func(b dispatching) (string, error) {
			return b.FencedEscalation(ctx, tok, "dispatch", "master", "coder", "stuck")
		}),
		"notice":        id(func(b dispatching) (string, error) { return b.FencedNotify(ctx, tok, "dispatch", "hello") }),
		"person's":      id(func(b dispatching) (string, error) { return b.FencedNotifyForPerson(ctx, tok, "dispatch", "hello") }),
		"event":         id(func(b dispatching) (string, error) { return b.FencedAppendEvent(ctx, tok, event) }),
		"event, a user": id(func(b dispatching) (string, error) { return b.AppendEvent(ctx, event) }),
		"event, of none": id(func(b dispatching) (string, error) {
			return b.FencedAppendEvent(ctx, tok, TermEvent{Kind: EventRelaunch})
		}),
		"mark due": one(func(b dispatching) error { return b.MarkMergeQueueDue(ctx) }),
		"due": dispatchRule(func(b dispatching) (error, []any) {
			at, err := b.MergeQueueDue(ctx)
			if err != nil {
				at, err = 0, errors.New("no number")
			}
			return err, []any{at}
		}),
	}
	return pairs, alone
}

type dispatchState struct {
	agentState
	left time.Duration // of both leases, 0 for no expiry
}

func (s dispatchState) set(b *Bus) {
	s.agentState.set(b)
	if s.left > 0 {
		for _, k := range []string{DispatchKey(b.project), ConductorKey(b.project)} {
			b.r.PExpire(context.Background(), k, s.left)
		}
	}
}

// dispatchStates are a dispatcher at work, and that with one thing changed.
func dispatchStates() map[string]dispatchState {
	type fields = map[string]string
	ago := func(d time.Duration) string { return strconv.FormatInt(dispatchStart.Add(-d).UnixMilli(), 10) }
	drop := func(at string) string { return `{"reason":"x","by":"master","at":` + at + `}` }
	work := func() dispatchState {
		return dispatchState{agentState{
			values: fields{"dispatch": "tok", "conductor": "tok"},
			maps: map[string]map[string]string{
				"wake:coder": {"state": "prompted", "at": ago(2 * time.Hour), "tries": "1", "pid": "7", "later": "x"}, "wake:docs": {"at": "5"},
				"mergequeue": {"attempted_at": "5", "items_at": "4", "pr_bases_at": "3", "items": "[1]", "reason": "old", "later": "x"},
			},
			read: -1,
		}, leaseLeft}
	}
	out := map[string]dispatchState{"nothing": {agentState{read: -1}, 0}, "at work": work()}
	each := func(name string, change func(s *dispatchState)) { s := work(); change(&s); out[name] = s }
	value := func(name, k, v string) { each(name, func(s *dispatchState) { s.values[k] = v }) }
	wake := func(name, at string) { each(name, func(s *dispatchState) { s.maps["wake:coder"]["at"] = at }) }
	drops := func(name string, h fields) { each(name, func(s *dispatchState) { s.maps["mergequeue:dropped"] = h }) }
	each("another's leases", func(s *dispatchState) { s.values = fields{"dispatch": "other", "conductor": "other"} })
	each("no leases", func(s *dispatchState) { s.values, s.left = nil, 0 })
	each("leases near their end", func(s *dispatchState) { s.left = time.Minute })
	each("leases with no end", func(s *dispatchState) { s.left = 0 })
	value("paused", "pause", `{"by":"person"}`)
	each("paused, near its end", func(s *dispatchState) { s.values["pause"], s.left = "x", time.Minute })
	each("no wake", func(s *dispatchState) { delete(s.maps, "wake:coder") })
	wake("never prompted", "0")
	wake("just prompted", justPrompted)
	each("just prompted, near its end", func(s *dispatchState) { s.maps["wake:coder"]["at"], s.left = justPrompted, time.Minute })
	wake("prompted at no time", "x")
	each("prompted, undated", func(s *dispatchState) { delete(s.maps["wake:coder"], "at") })
	each("another state", func(s *dispatchState) { s.maps["wake:coder"]["state"] = "deferred" })
	each("no pass yet", func(s *dispatchState) { delete(s.maps, "mergequeue") })
	value("due", "mergequeue:due", "1766500000123")
	value("due at no time", "mergequeue:due", "x")
	recent, past := drop(ago(MergeDropKeep-time.Hour)), drop(ago(MergeDropKeep+time.Hour))
	drops("one dropped", fields{"h1": recent})
	drops("one dropped long ago", fields{"h1": past})
	drops("some dropped", fields{"h1": past, "h2": recent, "h3": "{", "h4": "[1]", "h5": `{"at":"5"}`, "h6": "{}", "h7": "7", "h8": drop("null"), "h9": drop("99999999999999.5")})
	return out
}

// Each rule, on every state, tells its caller and stores what the old script did; so
// does one that reads first when another client makes any other state meanwhile.
func TestDispatchLikeTheOldScripts(t *testing.T) {
	var all sideBySide
	sets := map[string]func(*Bus){}
	for name, s := range dispatchStates() {
		sets[name] = s.set
	}
	pairs, alone := dispatchRules("tok")
	all.run(t, "pairs", pairs, sets, dispatchStored)
	for name, set := range sets {
		all.run(t, "alone", alone, map[string]func(*Bus){name: set}, dispatchStored)
	}
	all.atLeast(t, 3000, 2000, 1500)
}

// Many at once, half of them the older build: a lease is taken once, a wake reserved
// once, a drop removed once, and every notice written.
func TestDispatchManyAtOnce(t *testing.T) {
	b, ctx := dialMerge(t), context.Background()
	pairs, alone := dispatchRules("tok")
	for _, c := range []struct {
		rule        askRule
		state, told string
		winners     int
	}{
		{alone["acquire"], "no leases", "true", 1}, {alone["conductor acquire"], "no leases", "true", 1}, {alone["renew"], "at work", "true", 24},
		{pairs["reserve"], "at work", "true", 1}, {pairs["reserve"], "no wake", "true", 1}, {pairs["pass"], "some dropped", "", 24}, {alone["notice"], "at work", "notify", 24},
	} {
		s := dispatchStates()[c.state]
		s.set(b)
		answers := make([]string, 24)
		together(len(answers), func(i int) error {
			answers[i] = []func(*Bus) string{c.rule.is, c.rule.was}[i%2](b)
			return nil
		})
		got, won := dispatchStored(b), 0
		if n := b.r.XLen(ctx, StreamKey(b.project, "notify")).Val(); c.told == "notify" && n != 24 {
			t.Errorf("%d notices of 24", n)
		}
		for _, a := range answers {
			if a == c.told || c.told != "" && strings.HasPrefix(a, c.told) { // "": done, with nothing to tell
				won++
			}
		}
		s.set(b)
		c.rule.was(b)
		if want := dispatchStored(b); won != c.winners || c.told != "notify" && got != want {
			t.Errorf("on %s: %d did it, want %d; stored\n%s\nwant\n%s\n%q", c.state, won, c.winners, got, want, answers)
		}
	}
}

// Many at once, half of them the older build: a token's lease released again and again
// is not taken from the one who has it next, who is one alone.
func TestReleaseManyAtOnce(t *testing.T) {
	b, ctx := dialMerge(t), context.Background()
	for _, l := range []struct {
		key     string
		acquire func(b dispatching, token string) (bool, error)
		release func(b dispatching) error
	}{
		{DispatchKey(b.project), func(b dispatching, token string) (bool, error) { return b.AcquireDispatch(ctx, token, leaseLeft) },
			func(b dispatching) error { return b.ReleaseDispatch(ctx, "tok") }},
		{ConductorKey(b.project), func(b dispatching, token string) (bool, error) { return b.AcquireConductor(ctx, token, leaseLeft) },
			func(b dispatching) error { return b.ReleaseConductor(ctx, "tok") }},
	} {
		for range 10 {
			dispatchStates()["at work"].set(b)
			var next atomic.Pointer[string]
			var won atomic.Int64
			for i, err := range together(24, func(i int) error {
				build, token := []dispatching{b, oldBus{b}}[i%2], fmt.Sprint("next", i)
				for next.Load() == nil {
					if i%4 < 2 {
						if err := l.release(build); err != nil {
							return err
						}
					} else if ok, err := l.acquire(build, token); err != nil {
						return err
					} else if ok {
						won.Add(1)
						next.Store(&token)
					}
				}
				return l.release(build)
			}) {
				if err != nil {
					t.Fatalf("%s, caller %d: %v", l.key, i, err)
				}
			}
			if got := b.r.Get(ctx, l.key).Val(); won.Load() != 1 || got != *next.Load() {
				t.Fatalf("%s: %d took it, %s last; held by %q", l.key, won.Load(), *next.Load(), got)
			}
		}
	}
}

// Many at once, half of them the older build: a wake put is one caller's whole, and
// one deleted leaves nothing; with the lease released meanwhile, a caller refused has
// written nothing.
func TestPutAndDeleteWakeManyAtOnce(t *testing.T) {
	b, ctx := dialMerge(t), context.Background()
	key := WakeKey(b.project, "coder")
	for _, c := range []struct {
		name                   string
		puts, deletes, release bool
	}{{"put", true, false, false}, {"deleted", false, true, false}, {"put and deleted", true, true, false}, {"put, deleted, the lease released", true, true, true}} {
		for range 10 {
			dispatchStates()["at work"].set(b)
			before := b.r.HGetAll(ctx, key).Val()
			wakes := make([]map[string]string, 24)
			errs := together(len(wakes), func(i int) error {
				build := []dispatching{b, oldBus{b}}[i%2]
				if c.release && i/2 == 5 {
					return build.ReleaseDispatch(ctx, "tok")
				}
				if c.deletes && (!c.puts || i%4 < 2) {
					return build.DeleteWake(ctx, "coder", "tok")
				}
				n := fmt.Sprint(i)
				rec := WakeRecord{State: n, At: int64(i), Tries: i, HighID: n, PID: i, PIDStart: uint64(i), Escalated: n, EscCause: n, EscID: n,
					LastDelivered: n, PendingTotal: int64(i), Drained: i%4 == 3, GapNotified: i%4 == 3, Reason: n}
				wakes[i] = map[string]string{"state": n, "at": n, "tries": n, "high_id": n, "pid": n, "pid_start": n, "escalated": n, "esc_cause": n, "esc_id": n,
					"last_delivered": n, "pending_total": n, "drained": fmt.Sprint(rec.Drained), "gap_notified": fmt.Sprint(rec.GapNotified), "reason": n}
				return build.PutWake(ctx, "coder", "tok", rec)
			})
			got, ends, did := b.r.HGetAll(ctx, key).Val(), []map[string]string{}, 0
			for i, err := range errs {
				switch {
				case err == nil && c.release && i/2 == 5:
				case err == nil:
					did++
					ends = append(ends, wakes[i]) // nil: deleted
				case !c.release || !errors.Is(err, ErrNotHolder):
					t.Fatalf("%s, caller %d: %v", c.name, i, err)
				}
			}
			if did == 0 {
				ends = append(ends, before)
			}
			if !slices.ContainsFunc(ends, func(w map[string]string) bool { return maps.Equal(w, got) }) {
				t.Fatalf("%s: left %v, which none of the %d who did it wrote", c.name, got, did)
			}
			if held := b.r.Exists(ctx, DispatchKey(b.project)).Val() == 1; held == c.release {
				t.Fatalf("%s: the lease held: %v", c.name, held)
			}
		}
	}
}

// A lease for less than 1 ms is an error, and the one there stays; one taken for 0 has no end.
func TestALeaseForNoTime(t *testing.T) {
	b, ctx := dialMerge(t), context.Background()
	for _, ttl := range []time.Duration{0, 500 * time.Microsecond} {
		dispatchStates()["at work"].set(b)
		was := dispatchStored(b)
		for name, renew := range map[string]func(context.Context, string, time.Duration) (bool, error){"dispatch": b.RenewDispatch, "conductor": b.RenewConductor} {
			if ok, err := renew(ctx, "tok", ttl); ok || err == nil {
				t.Errorf("%s renewed for %v: %v %v", name, ttl, ok, err)
			}
		}
		if got := dispatchStored(b); got != was {
			t.Errorf("for %v: wrote\n%s\nto\n%s", ttl, got, was)
		}
	}
	dispatchStates()["no leases"].set(b)
	if ok, err := b.AcquireDispatch(ctx, "tok", 500*time.Microsecond); ok || err == nil || b.r.Exists(ctx, DispatchKey(b.project)).Val() != 0 {
		t.Errorf("taken for 500 µs: %v %v", ok, err)
	}
	for key, acquire := range map[string]func(context.Context, string, time.Duration) (bool, error){DispatchKey(b.project): b.AcquireDispatch, ConductorKey(b.project): b.AcquireConductor} {
		ok, err := acquire(ctx, "tok", 0)
		if left := b.r.PTTL(ctx, key).Val(); !ok || err != nil || left != -1 { // -1: no end
			t.Errorf("%s taken for 0: %v %v, %v left", key, ok, err, left)
		}
	}
}

// A reservation is refused on what is true when it writes: the lease lost, or near its
// end, a pause, a wake of another. One that found its lease near its end says so even
// when it was renewed since: the next pass reserves.
func TestReserveWakeOnWhatIsTrueThen(t *testing.T) {
	b, ctx := dialMerge(t), context.Background()
	states := dispatchStates()
	stored := WakeRecord{State: "prompted", At: dispatchStart.Add(-2 * time.Hour).UnixMilli(), Tries: 1, PID: 7}
	for _, c := range []struct {
		name string
		then func()
		err  error
		want WakeRecord
	}{
		{"lost", func() { b.r.Set(ctx, DispatchKey(b.project), "other", leaseLeft) }, ErrNotHolder, WakeRecord{}},
		{"ended", func() { b.r.Del(ctx, DispatchKey(b.project)) }, ErrNotHolder, WakeRecord{}},
		{"near its end", func() { b.r.PExpire(ctx, DispatchKey(b.project), time.Minute) }, nil, stored},
		{"paused", func() { b.r.Set(ctx, PauseKey(b.project), "x", 0) }, ErrPaused, WakeRecord{}},
	} {
		states["at work"].set(b)
		rec, ok, err := before(b, c.then).ReserveWake(ctx, "coder", "tok", aWake, wakeRetry, leaseMin)
		if ok || !errors.Is(err, c.err) || rec != c.want {
			t.Errorf("%s: %+v %v %v", c.name, rec, ok, err)
		}
		if w, _, _ := b.Wake(ctx, "coder"); w != stored {
			t.Errorf("%s: wrote %+v", c.name, w)
		}
	}
	states["at work"].set(b)
	other := aWake
	other.Tries = 9
	rec, ok, err := before(b, func() { b.ReserveWake(ctx, "coder", "tok", other, wakeRetry, leaseMin) }).ReserveWake(ctx, "coder", "tok", aWake, wakeRetry, leaseMin)
	if ok || err != nil || rec.Tries != 9 || time.Since(time.UnixMilli(rec.At)).Abs() > time.Minute {
		t.Errorf("reserved by another meanwhile: %+v %v %v", rec, ok, err)
	}
	states["at work"].set(b)
	rec, ok, err = b.ReserveWake(ctx, "coder", "tok", aWake, wakeRetry, leaseMin)
	if w, _, _ := b.Wake(ctx, "coder"); !ok || err != nil || w != rec {
		t.Errorf("reserved %+v, stored %+v: %v %v", rec, w, ok, err)
	}
}

// A drop renewed between the read of a pass and its write is kept.
func TestAPassKeepsADropRenewed(t *testing.T) {
	b, ctx := dialMerge(t), context.Background()
	dispatchStates()["one dropped long ago"].set(b)
	fresh := `{"reason":"again","by":"master","at":` + strconv.FormatInt(time.Now().UnixMilli(), 10) + `}`
	late := before(b, func() { b.r.HSet(ctx, MergeQueueDroppedKey(b.project), "h1", fresh) })
	if err := late.FencedPutMergeQueue(ctx, "tok", aPass()); err != nil {
		t.Fatal(err)
	}
	if got := b.r.HGetAll(ctx, MergeQueueDroppedKey(b.project)).Val(); len(got) != 1 || got["h1"] != fresh {
		t.Errorf("left %v", got)
	}
	if q, err := b.MergeQueue(ctx); err != nil || len(q.Items) != 1 {
		t.Errorf("the pass: %+v %v", q, err)
	}
}

// Nobody holds a lease with no token, whether there is one or not.
func TestDispatchOfNoToken(t *testing.T) {
	b := dialMerge(t)
	pairs, alone := dispatchRules("")
	for _, state := range []string{"at work", "no leases"} {
		s := dispatchStates()[state]
		s.set(b)
		was := dispatchStored(b)
		for name, r := range pairs {
			if got := r.is(b); got != "not the holder" {
				t.Errorf("%s, %s: %s", name, state, got)
			}
		}
		for _, name := range []string{"acquire", "renew", "release", "holds", "conductor acquire", "conductor renew", "conductor release", "put", "delete", "cmd", "event"} {
			if got := alone[name].is(b); strings.Contains(got, "true") {
				t.Errorf("%s, %s: %s", name, state, got)
			}
		}
		if got := dispatchStored(b); got != was {
			t.Errorf("%s: wrote\n%s\nto\n%s", state, got, was)
		}
	}
}

// The services do all of it with the dispatcher's user, an agent dates an event of its
// own, and master marks the queue due, to the same end.
func TestACLDispatch(t *testing.T) {
	b := dialMerge(t)
	pairs, alone := dispatchRules("tok")
	dispatcher, master, agent := aclPromoteAs(t, b, ACLDispatcher), aclPromoteAs(t, b, ACLMaster), aclPromoteAs(t, b, ACLAgent)
	as := func(rules map[string]askRule, who func(string) []*Bus) {
		for name, r := range rules {
			for state, s := range dispatchStates() {
				s.set(b)
				want := r.is(b) + "\n" + dispatchStored(b)
				for _, u := range who(name) {
					s.set(b)
					if got := r.is(u) + "\n" + dispatchStored(b); got != want {
						t.Errorf("%s on %s: as its role\n%s\nwant\n%s", name, state, got, want)
					}
				}
			}
		}
	}
	as(pairs, func(string) []*Bus { return []*Bus{dispatcher} })
	as(alone, func(name string) []*Bus {
		switch name {
		case "event, a user":
			return []*Bus{agent, master}
		case "mark due":
			return []*Bus{master}
		case "alive", "conductor alive", "wake":
			return []*Bus{dispatcher, master, agent}
		}
		return []*Bus{dispatcher}
	})
}

// A record of another type is told, and nothing is written. A wake put or deleted reads
// none: it replaces or drops what is there.
func TestDispatchRefusesAnotherType(t *testing.T) {
	b, ctx, told := dialMerge(t), context.Background(), 0
	pairs, alone := dispatchRules("tok")
	for _, rules := range []map[string]askRule{pairs, alone} {
		for name, r := range rules {
			for _, key := range []string{"dispatch", "conductor", "wake:coder", "mergequeue", "mergequeue:dropped", "mergequeue:due", "cmd", "notify", "events"} {
				dispatchStates()["at work"].set(b)
				b.r.Del(ctx, b.project+":"+key)
				b.r.RPush(ctx, b.project+":"+key, "x")
				was := dispatchStored(b)
				if got := r.is(b); strings.Contains(got, "WRONGTYPE") {
					if told++; dispatchStored(b) != was {
						t.Errorf("%s, %s a list: %s, and wrote", name, key, got)
					}
				}
			}
		}
	}
	if told < 30 {
		t.Fatal("too few", told)
	}
}

// A wake put on a record of another type is there whole, and one deleted leaves nothing.
func TestAWakeReplacesAnotherType(t *testing.T) {
	b, ctx := dialMerge(t), context.Background()
	key := WakeKey(b.project, "coder")
	list := func() {
		dispatchStates()["at work"].set(b)
		b.r.Del(ctx, key)
		b.r.RPush(ctx, key, "x")
	}
	list()
	if err := b.PutWake(ctx, "coder", "tok", aWake); err != nil {
		t.Errorf("put on a list: %v", err)
	}
	if got, _, err := b.Wake(ctx, "coder"); err != nil || got != aWake {
		t.Errorf("put on a list: left %+v %v", got, err)
	}
	list()
	if err := b.DeleteWake(ctx, "coder", "tok"); err != nil || b.r.Exists(ctx, key).Val() != 0 {
		t.Errorf("deleted, a list: %v, left a %s", err, b.r.Type(ctx, key).Val())
	}
}

// A pass says none where it found none, never unknown.
func TestAPassWithNothingSaysNone(t *testing.T) {
	b, ctx := dialMerge(t), context.Background()
	dispatchStates()["at work"].set(b)
	if err := b.FencedPutMergeQueue(ctx, "tok", MergeQueueRecord{}); err != nil {
		t.Fatal(err)
	}
	got, err := b.k.Get(ctx, broker.All(mergeQueueKey))
	if err != nil {
		t.Fatal(err)
	}
	for f, want := range map[string]string{"items": "[]", "conflicting": "[]", "undelivered": "[]", "blocked": "[]", "pr_bases": "{}", "unapproved": "0", "later": "x"} {
		if v := got.Found[0].Fields[f]; v != want {
			t.Errorf("%s: %q, want %q", f, v, want)
		}
	}
}
