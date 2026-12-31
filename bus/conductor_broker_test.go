package bus

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/netbja/agent-bus-monitor/broker"
	"github.com/redis/go-redis/v9"
)

// A state of the conductor's and the host operations' records: values and maps by
// key, and an operator command that the conductor has read when taken.
type conductorState struct {
	values map[string]string
	maps   map[string]map[string]string
	taken  bool
}

func (s conductorState) set(b *Bus) {
	ctx, p := context.Background(), b.project+":"
	pipe := b.r.TxPipeline()
	pipe.Del(ctx, append(b.r.Keys(ctx, p+"*").Val(), p+"none")...)
	for k, v := range s.values {
		pipe.Set(ctx, p+k, v, 0)
	}
	for k, h := range s.maps {
		pipe.HSet(ctx, p+k, h)
	}
	pipe.XAdd(ctx, &redis.XAddArgs{Stream: p + "missionops", ID: "5-1", Values: []string{"from", "master", "op", "retry", "args", "[]"}})
	pipe.XGroupCreate(ctx, p+"missionops", "conductor", "0")
	if s.taken {
		pipe.XReadGroup(ctx, &redis.XReadGroupArgs{Group: "conductor", Consumer: "c", Streams: []string{p + "missionops", ">"}})
	}
	if _, err := pipe.Exec(ctx); err != nil {
		panic(err)
	}
}

// updatedNow is a board entry's last transition, in seconds.
var updatedNow = regexp.MustCompile(`"updated":(\d{10})\b`)

// aboutTTL is d, or the whole minutes it was given when that was less than 20 seconds
// ago: two brokers read one after the other, on a loaded machine, are seconds apart.
func aboutTTL(d time.Duration) time.Duration {
	if whole := (d + time.Minute - 1).Truncate(time.Minute); d > 0 && whole-d < 20*time.Second {
		return whole
	}
	return d
}

func TestAboutTTL(t *testing.T) {
	for d, want := range map[time.Duration]time.Duration{-1: -1, -2: -2, 0: 0, 3 * time.Minute: 3 * time.Minute, 179 * time.Second: 3 * time.Minute, 161 * time.Second: 3 * time.Minute,
		160 * time.Second: 160 * time.Second, 181 * time.Second: 181 * time.Second, 6 * time.Minute: 6 * time.Minute} {
		if got := aboutTTL(d); got != want {
			t.Errorf("%s: %s, want %s", d, got, want)
		}
	}
}

// everyRecord is all that b's project holds, its times of now and its ids by name.
func everyRecord(b *Bus) string {
	ctx := context.Background()
	keys := b.r.Keys(ctx, b.project+":*").Val()
	slices.Sort(keys)
	var out strings.Builder
	for _, k := range keys {
		fmt.Fprint(&out, k[len(b.project):], aboutTTL(b.r.TTL(ctx, k).Val()), " ")
		switch b.r.Type(ctx, k).Val() {
		case "string":
			fmt.Fprintln(&out, sameJSON(b.r.Get(ctx, k).Val()))
		case "hash":
			h := b.r.HGetAll(ctx, k).Val()
			for f, v := range h {
				h[f] = sameJSON(v)
			}
			fmt.Fprintln(&out, h)
		case "stream":
			for _, e := range b.r.XRange(ctx, k, "-", "+").Val() {
				fmt.Fprint(&out, e.Values)
			}
			for _, g := range b.r.XInfoGroups(ctx, k).Val() {
				fmt.Fprint(&out, " pending ", g.Pending)
			}
			fmt.Fprintln(&out)
		}
	}
	return updatedNow.ReplaceAllStringFunc(aboutNow(newIDs(b, out.String())), func(m string) string {
		at, _ := strconv.ParseInt(updatedNow.FindStringSubmatch(m)[1], 10, 64)
		if at > nowFrom.Unix() && at <= time.Now().Unix() {
			return `"updated":NOW`
		}
		return m
	})
}

// corruptRecord is what a build says of a record that is no JSON object: the scripts
// cjson's words, or Lua's.
var corruptRecord = regexp.MustCompile(`user_script:|invalid character|unexpected end|cannot unmarshal|corrupt entry`)

func conductorTold(b *Bus, err error, v ...any) string {
	s := newIDs(b, told(err, v...))
	if err != nil && corruptRecord.MatchString(s) {
		return "refused: a corrupt record"
	}
	return s
}

type conductorFamily struct {
	rules  map[string]askRule
	states map[string]conductorState
}

func (f conductorFamily) sets() map[string]func(*Bus) {
	out := map[string]func(*Bus){}
	for name, s := range f.states {
		out[name] = s.set
	}
	return out
}

const (
	missionTask = "chg-t1-1"
	missionText = `do <it> & "é"`
)

// The directives of the host rules: written a minute ago when the tests start, or an
// hour ahead. A window of a day finds the first in time, one of half a minute late.
var (
	hostWritten = strconv.FormatInt(time.Now().Add(-time.Minute).UnixMilli(), 10) + "-3"
	hostAhead   = strconv.FormatInt(time.Now().Add(time.Hour).UnixMilli(), 10) + "-0"
)

// conductorFamilies are the rules as called with tok, the holder's lease being "tok".
func conductorFamilies(tok string) map[string]conductorFamily {
	ctx := context.Background()
	type fields = map[string]string
	ready := func(lease string) conductorState {
		return conductorState{values: fields{lease: "tok"}, maps: map[string]map[string]string{}}
	}
	common := func(lease string, more map[string]conductorState) map[string]conductorState {
		none, other, wrong := ready(lease), ready(lease), ready(lease)
		delete(none.values, lease)
		other.values[lease] = "other"
		delete(wrong.values, lease)
		wrong.values[map[string]string{"dispatch": "conductor", "conductor": "dispatch"}[lease]] = "tok"
		out := map[string]conductorState{"nothing yet": ready(lease), "no lease": none, "another's lease": other, "the other service's lease": wrong}
		for name, s := range more {
			out[name] = s
			lost := conductorState{values: maps.Clone(s.values), maps: s.maps, taken: s.taken}
			lost.values[lease] = "other"
			out[name+", the lease lost"] = lost
		}
		return out
	}

	one := CmdSpec{From: "conductor", Target: "master", Type: CmdComplete, Command: missionText}
	two := []CmdSpec{one, {From: "conductor", Target: "docs", Type: CmdDirective, Command: "write"}}
	conductor := map[string]askRule{
		"a request": {func(b *Bus) string {
			id, err := wasRequest(b, tok, missionTask, "conductor", "kimi", "", missionText)
			return conductorTold(b, err, id)
		}, func(b *Bus) string {
			id, err := b.FencedRequest(ctx, tok, missionTask, "conductor", "kimi", "", missionText)
			return conductorTold(b, err, id)
		}},
		"a request on a thread": {func(b *Bus) string {
			id, err := wasRequest(b, tok, missionTask, "conductor", "kimi", "7-7", missionText)
			return conductorTold(b, err, id)
		}, func(b *Bus) string {
			id, err := b.FencedRequest(ctx, tok, missionTask, "conductor", "kimi", "7-7", missionText)
			return conductorTold(b, err, id)
		}},
		"a state": {func(b *Bus) string {
			if b.r.HGet(ctx, BoardKey(b.project), missionTask).Val() == "{" { // told before the lease now
				return "refused: a corrupt record"
			}
			return conductorTold(b, wasDone(b, fencedBoardState, []string{"conductor", "board"}, tok, missionTask, "superseded"))
		}, func(b *Bus) string { return conductorTold(b, b.FencedBoardState(ctx, tok, missionTask, "superseded")) }},
		"a challenge": {func(b *Bus) string {
			return conductorTold(b, wasChallenge(b, tok, "codex", "r1", "conductor", missionText))
		},
			func(b *Bus) string {
				return conductorTold(b, b.FencedChallenge(ctx, tok, "codex", "r1", "conductor", missionText))
			}},
		"a gate closed": {func(b *Bus) string {
			return conductorTold(b, wasDone(b, fencedHDel, []string{"conductor", "gate:codex"}, tok, "r1"))
		}, func(b *Bus) string { return conductorTold(b, b.FencedResolveChallenge(ctx, tok, "codex", "r1")) }},
		"a result": {func(b *Bus) string {
			_, err := wasFencedAdd(b, "conductor", "missionops:results", tok, "req", "5-1", "ok", "1", "msg", missionText)
			return conductorTold(b, err)
		}, func(b *Bus) string { return conductorTold(b, b.MissionOpResult(ctx, tok, "5-1", true, missionText)) }},
		"a refusal": {func(b *Bus) string {
			_, err := wasFencedAdd(b, "conductor", "missionops:results", tok, "req", "5-1", "ok", "0", "msg", "")
			return conductorTold(b, err)
		}, func(b *Bus) string { return conductorTold(b, b.MissionOpResult(ctx, tok, "5-1", false, "")) }},
		"an ack": {func(b *Bus) string {
			return conductorTold(b, wasDone(b, fencedXAck, []string{"conductor", "missionops"}, tok, "conductor", "5-1"))
		}, func(b *Bus) string { return conductorTold(b, b.AckMissionOp(ctx, tok, "conductor", "5-1")) }},
		"cmds and the change": {func(b *Bus) string { return conductorTold(b, wasSignals(b, tok, "chg", two, `{"rev":2}`)) },
			func(b *Bus) string {
				return conductorTold(b, b.FencedCmdsWithChange(ctx, tok, "chg", two, `{"rev":2}`))
			}},
	}
	for _, noWake := range []bool{false, true} {
		entry := []any{"from", "conductor", "target", "kimi", "type", CmdReply, "ref", "7-7", "command", missionText, "text_complete", "yes"}
		if noWake {
			entry = append(entry, "wake", "no")
		}
		conductor[fmt.Sprintf("a cmd, no wake %v", noWake)] = askRule{func(b *Bus) string {
			id, err := wasFencedAdd(b, "conductor", "cmd", tok, entry...)
			return conductorTold(b, err, id)
		}, func(b *Bus) string {
			id, err := b.FencedCmdRef(ctx, tok, "conductor", "kimi", CmdReply, "7-7", missionText, noWake)
			return conductorTold(b, err, id)
		}}
	}
	for _, k := range []string{"change:chg", "missions:chg"} {
		conductor["a field of "+k] = askRule{func(b *Bus) string {
			return conductorTold(b, wasDone(b, fencedHSet, []string{"conductor", k}, tok, "t1", missionText))
		}, func(b *Bus) string {
			return conductorTold(b, b.FencedHashSet(ctx, tok, b.project+":"+k, "t1", missionText))
		}}
	}
	for name, ms := range map[string]fields{"a batch": {"t1": `{"n":2}`, "t2": "{}"}, "a batch of none": nil} {
		conductor[name] = askRule{func(b *Bus) string { return conductorTold(b, wasBatch(b, tok, "chg", ms, `{"rev":2}`)) },
			func(b *Bus) string {
				return conductorTold(b, b.FencedMissionBatch(ctx, tok, "chg", ms, `{"rev":2}`))
			}}
	}
	for name, record := range map[string]string{"a cmd and the change": `{"rev":2}`, "a cmd and an empty change": ""} {
		conductor[name] = askRule{func(b *Bus) string {
			id, err := wasSignal(b, tok, "chg", one, record)
			return conductorTold(b, err, id)
		}, func(b *Bus) string {
			id, err := b.FencedCmdWithChange(ctx, tok, "chg", one.From, one.Target, one.Type, one.Command, record)
			return conductorTold(b, err, id)
		}}
	}
	conductorStates := map[string]conductorState{}
	for name, h := range map[string]map[string]fields{
		"the task known":            {"board": {missionTask: `{"owner":"kimi","state":"accepted","updated":5,"new":{"x":1},"request":{"id":"4-4","from":"a","later":[1]}}`, "other": "x"}},
		"the task, no request":      {"board": {missionTask: `{"owner":"kimi","state":"accepted"}`}},
		"the task corrupt":          {"board": {missionTask: `{`}},
		"another task":              {"board": {"other": "{}"}},
		"the change as it will be":  {"change:chg": {"record": `{"rev":2}`, "other": "1"}, "missions:chg": {"t1": "{}", "t9": "{}"}},
		"the change before":         {"change:chg": {"record": `{"rev":1}`}},
		"the change with no record": {"change:chg": {"other": "1"}},
		"the change's record empty": {"change:chg": {"record": ""}},
		"the gate open":             {"gate:codex": {"r1": "conductor|x", "r2": "y"}},
		"a run draining, a plan":    {"run": {"state": RunDraining}},
	} {
		s := ready("conductor")
		s.maps = h
		conductorStates[name] = s
	}
	conductorStates["a run draining, a plan"].values["plan"] = `{"file":"{\"tasks\":[{\"id\":\"chg-t1-1\",\"priority\":\"high\"}]}"}`
	for _, role := range []string{"kimi", "codex", "conductor"} {
		s := ready("conductor")
		s.values["swap:"+role] = "{}"
		conductorStates[role+" swapped"] = s
	}
	both := ready("conductor")
	both.values["swap:kimi"], both.maps = "{}", conductorStates["the task known"].maps
	conductorStates["kimi swapped, the task known"] = both
	taken := ready("conductor")
	taken.taken = true
	conductorStates["the command read"] = taken

	op := HostOp{ID: hostWritten, Op: HostRelaunch, Agent: "coder", From: "master"}
	host := map[string]askRule{
		"withdraw": {func(b *Bus) string { ok, err := wasWithdraw(b, op); return conductorTold(b, err, ok) },
			func(b *Bus) string { ok, err := b.WithdrawHostOp(ctx, op); return conductorTold(b, err, ok) }},
		"refuse": {func(b *Bus) string {
			return conductorTold(b, wasHostClose(b, tok, op, HostRefused, "refused: "+missionText, true, true))
		}, func(b *Bus) string { return conductorTold(b, b.FencedHostRefuse(ctx, tok, op, missionText)) }},
		"running": {func(b *Bus) string {
			return conductorTold(b, wasDone(b, hostRunning, []string{"dispatch", "hostops"}, tok, op.ID))
		}, func(b *Bus) string { return conductorTold(b, b.FencedHostRunning(ctx, tok, op)) }},
	}
	for _, st := range []string{HostDone, HostUnknown} { // one wakes nobody
		host["outcome "+st] = askRule{func(b *Bus) string { return conductorTold(b, wasHostOutcome(b, tok, op, st, missionText)) },
			func(b *Bus) string { return conductorTold(b, b.FencedHostOutcome(ctx, tok, op, st, missionText)) }}
	}
	for name, a := range map[string]struct {
		id     string
		window time.Duration
	}{"in time": {hostWritten, 24 * time.Hour}, "late": {hostWritten, 30 * time.Second}, "ahead": {hostAhead, 24 * time.Hour}, "of no id": {"x", time.Hour}, "of half an id": {"5", time.Hour},
		"of the first id": {"0-1", time.Hour}, "past an int64": {"18446744073709551615-0", time.Hour}} {
		at := op
		at.ID = a.id
		host["accept one "+name] = askRule{func(b *Bus) string { v, err := wasHostAccept(b, tok, at, a.window); return conductorTold(b, err, v) },
			func(b *Bus) string {
				v, err := b.FencedHostAccept(ctx, tok, at, a.window)
				return conductorTold(b, err, v)
			}}
	}
	prune := map[string]askRule{}
	for _, age := range []time.Duration{0, 24 * time.Hour, 100 * 365 * 24 * time.Hour} {
		prune["prune "+age.String()] = askRule{func(b *Bus) string { n, err := wasHostPrune(b, tok, age); return conductorTold(b, err, n) },
			func(b *Bus) string {
				n, err := b.FencedPruneHostOps(ctx, tok, age)
				return conductorTold(b, err, n)
			}}
	}
	hostStates := map[string]conductorState{}
	records := func(name string, h fields) {
		s := ready("dispatch")
		s.maps["hostops"] = h
		hostStates[name] = s
	}
	past := func(d time.Duration) string { return strconv.FormatInt(time.Now().Add(-d).UnixMilli(), 10) }
	for _, st := range []string{HostAccepted, HostRunning, HostDone, HostWithdrawn, HostExpired} {
		records(st, fields{op.ID: `{"state":"` + st + `","at":5,"op":"up","agent":"","from":"sentinel","later":{"x":"<"}}`, hostAhead: "{}"})
	}
	records("corrupt", fields{op.ID: "{"})
	records("a number", fields{op.ID: "7"})
	records("STATE, not state", fields{op.ID: `{"STATE":"accepted","state":"done","at":5}`})
	records("many", fields{"1-1": `{"state":"done","at":` + past(25*time.Hour) + `}`, "1-2": `{"state":"done","at":` + past(23*time.Hour) + `}`, "1-3": `{"state":"accepted","at":1}`,
		"1-4": `{"state":"running"}`, "1-5": `{"state":"refused"}`, "1-6": "x", "1-7": "[]", "1-8": `{"at":` + past(time.Hour) + `}`, "1-9": "null", "2-1": `{"state":"Accepted","at":1}`,
		"2-2": `{"state":"done","at":0}`, "2-3": `{"state":"done","at":5.5}`, "2-4": `{"state":"done","AT":1}`})
	return map[string]conductorFamily{"conductor": {conductor, common("conductor", conductorStates)}, "host": {host, common("dispatch", hostStates)},
		"prune": {prune, common("dispatch", hostStates)}}
}

// Each rule of the conductor and of the host operations, on every state it can meet,
// tells its caller and stores what the old script did; so it does when another client
// makes that state between its read and its write. The prune alone sees no record that
// is old and finished only then: its next pass does.
func TestConductorAndHostLikeTheOldScripts(t *testing.T) {
	var all sideBySide
	fs := conductorFamilies("tok")
	delete(fs, "prune")
	for family, f := range fs {
		all.run(t, family, f.rules, f.sets(), everyRecord)
	}
	all.atLeast(t, 20000, 12000, 6000)
}

// Each rule on each state left alone, the prune's too; and by a caller with no token,
// who holds no lease: it is told so, and stores nothing.
func TestConductorAndHostAlone(t *testing.T) {
	was, is, n := dialMerge(t), dialMerge(t), 0
	for _, tok := range []string{"tok", ""} {
		for family, f := range conductorFamilies(tok) {
			for name, r := range f.rules {
				for state, s := range f.states {
					s.set(was)
					s.set(is)
					before := everyRecord(is)
					a, z := r.was(was), r.is(is)
					if a != z {
						t.Errorf("%q, %s, %s on %s: told %q, want %q", tok, family, name, state, z, a)
					}
					if a, z := everyRecord(was), everyRecord(is); a != z {
						t.Errorf("%q, %s, %s on %s: stored\n%s\nwant\n%s", tok, family, name, state, z, a)
					} else if tok == "" && z != before && name != "withdraw" {
						t.Errorf("%s, %s on %s: wrote with no token", family, name, state)
					}
					n++
				}
			}
		}
	}
	if n < 1400 {
		t.Fatalf("%d cases", n)
	}
}

// A record that changed since the prune read it, and one pruned with no lease left.
func TestHostPruneGuardsWhatItRead(t *testing.T) {
	b, ctx := dialMerge(t), context.Background()
	s := conductorFamilies("tok")["prune"].states["many"]
	s.set(b)
	const again = `{"state":"running","at":5}`
	n, err := before(b, func() { b.r.HSet(ctx, HostOpsKey(b.project), "1-1", again) }).FencedPruneHostOps(ctx, "tok", 24*time.Hour)
	if v := b.r.HGet(ctx, HostOpsKey(b.project), "1-1").Val(); err != nil || n != 8 || v != again {
		t.Errorf("pruned %d %v, kept %q", n, err, v)
	}
	s.set(b)
	was := everyRecord(b)
	n, err = before(b, func() { b.r.Set(ctx, DispatchKey(b.project), "other", 0) }).FencedPruneHostOps(ctx, "tok", 24*time.Hour)
	if now := strings.Replace(everyRecord(b), "other", "tok", 1); !errors.Is(err, ErrNotHolder) || n != 0 || now != was {
		t.Errorf("without the lease: %d %v, stored\n%s\nwas\n%s", n, err, now, was)
	}
}

// Many at once, this build and older ones: a request, a signal, an acceptance, a
// refusal and a withdrawal are each one caller's.
func TestConductorAndHostManyAtOnce(t *testing.T) {
	b, fs := dialMerge(t), conductorFamilies("tok")
	for _, c := range []struct{ family, rule, state, one string }{
		{"conductor", "a request", "another task", "NEW0"}, {"conductor", "a cmd and the change", "the change before", "NEW0"}, {"conductor", "cmds and the change", "nothing yet", ""},
		{"conductor", "an ack", "the command read", ""}, {"host", "accept one in time", "nothing yet", HostAccepted}, {"host", "accept one late", "nothing yet", HostExpired},
		{"host", "refuse", "nothing yet", ""}, {"host", "running", HostAccepted, ""}, {"host", "withdraw", "nothing yet", "true"},
	} {
		r, s := fs[c.family].rules[c.rule], fs[c.family].states[c.state]
		if s.values == nil {
			t.Fatalf("no state %q", c.state)
		}
		s.set(b)
		is := make([]string, 24)
		var all sync.WaitGroup
		for i := range is {
			all.Go(func() {
				if i%2 == 1 {
					is[i] = r.was(b)
				} else {
					is[i] = r.is(b)
				}
			})
		}
		all.Wait()
		got := everyRecord(b)
		s.set(b)
		r.was(b)
		if want := everyRecord(b); got != want {
			t.Errorf("%s: stored\n%s\nwant\n%s", c.rule, got, want)
		}
		won := 0
		for _, a := range is {
			if a == c.one {
				won++
			}
		}
		if (c.one != "" || c.rule == "running") && won != 1 {
			t.Errorf("%s: %d callers were told %q: %q", c.rule, won, c.one, is)
		}
	}
	// A withdrawal and an acceptance at once: one of them, never both.
	for range 20 {
		fs["host"].states["nothing yet"].set(b)
		var ok, accepted string
		var both sync.WaitGroup
		both.Go(func() { ok = fs["host"].rules["withdraw"].is(b) })
		both.Go(func() { accepted = fs["host"].rules["accept one in time"].is(b) })
		both.Wait()
		if (ok == "true") == (accepted == HostAccepted) || accepted != HostAccepted && accepted != HostSeen {
			t.Fatalf("withdrawn %q, accepted %q", ok, accepted)
		}
	}
}

// The rules that many callers may each carry out, this build and older ones at once:
// no write of one is lost to another's, nor half of it kept.
func TestConductorAndHostManyWritersAtOnce(t *testing.T) {
	b, ctx, fs := dialMerge(t), context.Background(), conductorFamilies("tok")
	const n = 24
	each := func(r askRule, i int) string {
		if i%2 == 1 {
			return r.was(b)
		}
		return r.is(b)
	}
	all := func(what string, do func(i int) error) {
		t.Helper()
		for i, err := range together(n, do) {
			if err != nil {
				t.Errorf("%s, caller %d: %v", what, i, err)
			}
		}
	}

	// An attempt's state, while others count in the same entry.
	fs["conductor"].states["the task known"].set(b)
	all("a state", func(i int) error {
		if i%3 > 0 {
			if told := each(fs["conductor"].rules["a state"], i); told != "" {
				return errors.New(told)
			}
			return nil
		}
		_, err := b.changeTask(ctx, missionTask, nil, func(rec *boardRecord, _ broker.Snapshot) (*decision, error) {
			rec.e["count"] = broker.Int(rec.e.Int("count") + 1)
			return &decision{}, nil
		})
		return err
	})
	e, err := broker.ParseObject(b.r.HGet(ctx, BoardKey(b.project), missionTask).Val())
	if err != nil || e.Str("state") != "superseded" || e.Int("count") != n/3 || e.Obj("new").Int("x") != 1 || e.Obj("request").Str("id") != "4-4" {
		t.Errorf("the entry is now %v %v", e, err)
	}

	// Reloads of different revisions: one of them, whole.
	fs["conductor"].states["nothing yet"].set(b)
	all("a batch", func(i int) error {
		rev := fmt.Sprintf(`{"rev":%d}`, i)
		ms := map[string]string{"t1": rev, "t2": rev, "t3": rev}
		if i%2 == 1 {
			return wasBatch(b, "tok", "chg", ms, rev)
		}
		return b.FencedMissionBatch(ctx, "tok", "chg", ms, rev)
	})
	rev := b.r.HGet(ctx, ChangeKey(b.project, "chg"), ChangeRecordField).Val()
	if ms := b.r.HGetAll(ctx, MissionsKey(b.project, "chg")).Val(); rev == "" || !maps.Equal(ms, map[string]string{"t1": rev, "t2": rev, "t3": rev}) {
		t.Errorf("the change is %s, its missions %v", rev, ms)
	}

	// Different fields of one record.
	fs["conductor"].states["nothing yet"].set(b)
	missions := MissionsKey(b.project, "chg")
	all("a field", func(i int) error {
		f, v := fmt.Sprintf("t%d", i), fmt.Sprintf(`{"n":%d}`, i)
		if i%2 == 1 {
			return wasDone(b, fencedHSet, []string{"conductor", "missions:chg"}, "tok", f, v)
		}
		return b.FencedHashSet(ctx, "tok", missions, f, v)
	})
	want := map[string]string{}
	for i := range n {
		want[fmt.Sprintf("t%d", i)] = fmt.Sprintf(`{"n":%d}`, i)
	}
	if got := b.r.HGetAll(ctx, missions).Val(); !maps.Equal(got, want) {
		t.Errorf("the missions are %v", got)
	}

	// Challenges of one reviewer: a gate and a cmd each. Then two in three are
	// closed, each by two callers, while others are opened: the rest stay.
	gates, sent := map[string]string{}, map[string]string{}
	open := func(i int) error {
		ref, text := fmt.Sprintf("r%d", i), fmt.Sprintf("review %d", i)
		if i%2 == 1 {
			return wasChallenge(b, "tok", "codex", ref, "conductor", text)
		}
		return b.FencedChallenge(ctx, "tok", "codex", ref, "conductor", text)
	}
	all("a challenge", open)
	check := func(what string) {
		t.Helper()
		if got := b.r.HGetAll(ctx, GateKey(b.project, "codex")).Val(); !maps.Equal(got, gates) {
			t.Errorf("%s: the gates are %v, want %v", what, got, gates)
		}
		cmds := map[string]string{}
		es := b.r.XRange(ctx, StreamKey(b.project, "cmd"), "-", "+").Val()
		for _, e := range es {
			if e.Values["type"] == CmdChallenge && e.Values["target"] == "codex" && e.Values["from"] == "conductor" {
				cmds[fmt.Sprint(e.Values["ref"])] = fmt.Sprint(e.Values["command"])
			}
		}
		if len(es) != len(sent) || !maps.Equal(cmds, sent) {
			t.Errorf("%s: %d cmds, %v, want %v", what, len(es), cmds, sent)
		}
	}
	for i := range n {
		ref, text := fmt.Sprintf("r%d", i), fmt.Sprintf("review %d", i)
		gates[ref], sent[ref] = "conductor|"+text, text
	}
	check("opened")
	if err := errors.Join(together(3*n, func(i int) error {
		switch ref := fmt.Sprintf("r%d", i%n); {
		case i >= 2*n:
			return open(i)
		case i%n%3 == 0:
			return nil
		case i%2 == 1 != (i >= n): // each ref once by either build
			return wasDone(b, fencedHDel, []string{"conductor", "gate:codex"}, "tok", ref)
		default:
			return b.FencedResolveChallenge(ctx, "tok", "codex", ref)
		}
	})...); err != nil {
		t.Error(err)
	}
	for i := range n {
		if i%3 > 0 {
			delete(gates, fmt.Sprintf("r%d", i))
		}
		ref, text := fmt.Sprintf("r%d", 2*n+i), fmt.Sprintf("review %d", 2*n+i)
		gates[ref], sent[ref] = "conductor|"+text, text
	}
	check("two in three closed")

	// Entries on each journal: one each, none lost.
	fs["conductor"].states["nothing yet"].set(b)
	all("an entry", func(i int) error {
		var err error
		switch text := strconv.Itoa(i); i % 4 {
		case 0:
			_, err = b.FencedCmdRef(ctx, "tok", "conductor", "kimi", CmdReply, "7-7", text, false)
		case 1:
			_, err = b.SendHostOp(ctx, HostOp{Op: HostUp, From: "master"})
		case 2:
			err = b.MissionOpResult(ctx, "tok", "5-1", true, text)
		case 3:
			_, err = b.SubmitMissionOp(ctx, "master", "retry", []string{text})
		}
		return err
	})
	for key, want := range map[string]int64{StreamKey(b.project, "cmd"): n / 2, MissionResultsKey(b.project): n / 4, MissionOpsKey(b.project): n/4 + 1} { // one was there
		if got := b.r.XLen(ctx, key).Val(); got != want {
			t.Errorf("%s has %d entries, want %d", key, got, want)
		}
	}

	// Outcomes of one directive: a reply each, the record as the last one says.
	fs["host"].states[HostRunning].set(b)
	all("an outcome", func(i int) error {
		if told := each(fs["host"].rules["outcome "+[]string{HostDone, HostUnknown}[i/2%2]], i); told != "" {
			return errors.New(told)
		}
		return nil
	})
	replies := b.r.XRange(ctx, StreamKey(b.project, "cmd"), "-", "+").Val()
	rec, err := broker.ParseObject(b.r.HGet(ctx, HostOpsKey(b.project), hostWritten).Val())
	if err != nil || len(replies) != n || !strings.HasPrefix(fmt.Sprint(replies[n-1].Values["command"]), rec.Str("state")+": ") || rec.Obj("later").Str("x") != "<" {
		t.Errorf("%d replies, the record %v %v", len(replies), rec, err)
	}

	// Prunes: each old record goes once, and no other.
	fs["prune"].states["many"].set(b)
	pruned := make([]int, n)
	all("a prune", func(i int) (err error) {
		pruned[i], err = strconv.Atoi(each(fs["prune"].rules["prune 24h0m0s"], i))
		return err
	})
	sum := 0
	for _, p := range pruned {
		sum += p
	}
	left := b.r.HKeys(ctx, HostOpsKey(b.project)).Val()
	slices.Sort(left)
	if sum != 9 || !slices.Equal(left, []string{"1-2", "1-3", "1-4", "1-8"}) {
		t.Errorf("pruned %d (%v), left %v", sum, pruned, left)
	}
}

// The window to the millisecond, by the broker's time; and one that ends between the
// read and the write accepts nothing.
func TestHostAcceptWindowToTheMillisecond(t *testing.T) {
	b, ctx := dialMerge(t), context.Background()
	for after, want := range map[time.Duration]string{HostAcceptWindow: HostAccepted, HostAcceptWindow + time.Millisecond: HostExpired, -time.Second: HostAccepted, -1001 * time.Millisecond: HostRefused} {
		conductorFamilies("tok")["host"].states["nothing yet"].set(b)
		now, err := b.ServerTime(ctx)
		if err != nil {
			t.Fatal(err)
		}
		at, op := *b, HostOp{ID: strconv.FormatInt(now.UnixMilli(), 10) + "-0", Op: HostUp, From: "master"}
		at.k = &readAt{b.k, time.UnixMilli(now.UnixMilli()).Add(after)}
		if got, err := at.FencedHostAccept(ctx, "tok", op, HostAcceptWindow); err != nil || got != want {
			t.Errorf("%v after: %q %v, want %q", after, got, err, want)
		}
	}
	conductorFamilies("tok")["host"].states["nothing yet"].set(b)
	late, op := *b, HostOp{ID: hostWritten, Op: HostUp, From: "master"}
	ms, _ := splitID(hostWritten)
	late.k = &readAt{b.k, time.UnixMilli(ms)}
	if got, err := late.FencedHostAccept(ctx, "tok", op, HostAcceptWindow); !errors.Is(err, broker.ErrContended) || got != "" {
		t.Errorf("the window ended before the write: %q %v", got, err)
	}
	if n := b.r.Exists(ctx, HostOpsKey(b.project), StreamKey(b.project, "cmd")).Val(); n != 0 {
		t.Error("written after its window")
	}
}

// A finished record is pruned once it is older than the age, not at the age itself.
func TestHostPruneToTheMillisecond(t *testing.T) {
	b, ctx := dialMerge(t), context.Background()
	for _, c := range []struct {
		age  time.Duration
		ms   int64
		want int
	}{{time.Second, 1000, 0}, {time.Second, 1001, 1}, {time.Second + 500*time.Microsecond, 1000, 0}, {time.Second + 500*time.Microsecond, 1001, 1}} { // an age is whole milliseconds
		s := conductorFamilies("tok")["host"].states["nothing yet"]
		s.maps["hostops"] = map[string]string{"1-1": `{"state":"done","at":5}`}
		s.set(b)
		at := *b
		at.k = &readAt{b.k, time.UnixMilli(5 + c.ms)}
		if n, err := at.FencedPruneHostOps(ctx, "tok", c.age); err != nil || n != c.want {
			t.Errorf("%d ms after, with an age of %v: %d %v, want %d", c.ms, c.age, n, err, c.want)
		}
	}
}

// A time of 0 is a time, and none is not: at a cutoff of 0 the first record stays.
func TestHostPruneTellsNoTimeFromZero(t *testing.T) {
	b, ctx := dialMerge(t), context.Background()
	s := conductorFamilies("tok")["host"].states["nothing yet"]
	s.maps["hostops"] = map[string]string{"1-1": `{"state":"done","at":0}`, "1-2": `{"state":"done"}`, "1-3": `{"state":"done","at":null}`}
	s.set(b)
	at := *b
	at.k = &readAt{b.k, time.UnixMilli(1000)}
	n, err := at.FencedPruneHostOps(ctx, "tok", time.Second)
	if left := b.r.HKeys(ctx, HostOpsKey(b.project)).Val(); err != nil || n != 2 || !slices.Equal(left, []string{"1-1"}) {
		t.Errorf("pruned %d %v, left %v", n, err, left)
	}
}

// A record of another type is told, and nothing is written.
func TestConductorAndHostRefuseAnotherType(t *testing.T) {
	b, ctx, fs := dialMerge(t), context.Background(), conductorFamilies("tok")
	for _, c := range [][3]string{{"conductor", "a request", "board"}, {"conductor", "a request", "cmd"}, {"conductor", "a state", "board"}, {"conductor", "a challenge", "gate:codex"},
		{"conductor", "a challenge", "cmd"}, {"conductor", "a gate closed", "gate:codex"}, {"conductor", "a result", "missionops:results"}, {"conductor", "a batch", "missions:chg"},
		{"conductor", "a batch", "change:chg"}, {"conductor", "cmds and the change", "cmd"}, {"conductor", "cmds and the change", "change:chg"}, {"conductor", "a field of change:chg", "change:chg"},
		{"host", "accept one in time", "hostops"}, {"host", "accept one in time", "cmd"}, {"host", "outcome done", "cmd"}, {"host", "withdraw", "hostops"}, {"prune", "prune 0s", "hostops"}} {
		fs[c[0]].states["nothing yet"].set(b)
		k := b.project + ":" + c[2]
		b.r.Del(ctx, k)
		b.r.RPush(ctx, k, "x")
		before := everyRecord(b)
		if told := fs[c[0]].rules[c[1]].is(b); !strings.HasPrefix(told, "refused: ") || everyRecord(b) != before {
			t.Errorf("%s with %s a list: told %q, stored\n%s\nwas\n%s", c[1], c[2], told, everyRecord(b), before)
		}
	}
}

// What the commands write and read of the two families with no script: the same
// entries as before, read back by any role that may.
func TestConductorAndHostReads(t *testing.T) {
	b, ctx := dialMerge(t), context.Background()
	fs := conductorFamilies("tok")
	fs["conductor"].states["the change as it will be"].set(b)
	b.r.HSet(ctx, ChangeKey(b.project, "a-first"), "record", "{}")
	b.r.HSet(ctx, b.project+":change:Not:ours", "record", "{}")
	for who, r := range map[string]*Bus{"the default user": b, "an observer": observerOf(t, b)} {
		if names, err := r.ChangeNames(ctx); err != nil || !slices.Equal(names, []string{"a-first", "chg"}) {
			t.Errorf("%s: %q %v", who, names, err)
		}
		if h, err := r.ReadMissionHash(ctx, MissionsKey(b.project, "chg")); err != nil || len(h) != 2 || h["t9"] != "{}" {
			t.Errorf("%s: %v %v", who, h, err)
		}
		if h, err := r.ReadMissionHash(ctx, ChangeKey(b.project, "none")); err != nil || len(h) != 0 {
			t.Errorf("%s: %v %v", who, h, err)
		}
	}

	id, err := b.SubmitMissionOp(ctx, "master", "load", []string{"a b", "é"})
	if err != nil {
		t.Fatal(err)
	}
	if es := b.r.XRange(ctx, MissionOpsKey(b.project), id, id).Val(); len(es) != 1 || !maps.Equal(toStringMap(es[0].Values), map[string]string{"from": "master", "op": "load", "args": `["a b","é"]`}) {
		t.Errorf("queued %v", es)
	}
	go func() { // the answers to others, more than one read takes, then this one's, while it waits
		time.Sleep(50 * time.Millisecond)
		for range 70 {
			b.MissionOpResult(ctx, "tok", "5-1", true, "another's")
		}
		b.MissionOpResult(ctx, "tok", id, false, "refused")
	}()
	if ok, msg, found, err := b.WaitMissionOpResult(ctx, id, 10*time.Second); ok || msg != "refused" || !found || err != nil {
		t.Errorf("waited: %v %q %v %v", ok, msg, found, err)
	}

	op := HostOp{Op: HostRetire, Agent: "docs", From: "master", Forget: true, Episode: 9, Reason: "work <done>"}
	first, err := b.SendHostOp(ctx, op)
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]string{"from": "master", "target": "dispatch", "type": "host", "ref": "", "command": op.describe(), "op": "retire", "agent": "docs", "profile": "",
		"ignore_background": "", "forget": "yes", "episode": "9", "reason": "work <done>", "text_complete": "yes", "wake": "no"}
	if es := b.r.XRange(ctx, StreamKey(b.project, "cmd"), "-", "+").Val(); len(es) != 1 || !maps.Equal(toStringMap(es[0].Values), want) {
		t.Errorf("sent %v", es)
	}
	if _, err := b.Cmd(ctx, "master", "dispatch", CmdDirective, "", "no host directive"); err != nil {
		t.Fatal(err)
	}
	drain, err := b.SendHostOp(ctx, HostOp{Op: HostDrain, From: "master", IgnoreBackground: true})
	if err != nil {
		t.Fatal(err)
	}
	last, err := b.Cmd(ctx, "master", "coder", CmdReply, first, "no answer of the dispatcher's")
	if err != nil {
		t.Fatal(err)
	}
	op.ID = first
	if ops, at, err := b.HostOpsAfter(ctx, "0-0"); err != nil || at != last || !slices.Equal(ops, []HostOp{op, {ID: drain, Op: HostDrain, From: "master", IgnoreBackground: true}}) {
		t.Errorf("read %+v %q %v", ops, at, err)
	}
	if ops, at, err := b.HostOpsAfter(ctx, first); err != nil || at != last || len(ops) != 1 || ops[0].ID != drain {
		t.Errorf("after the first: %+v %q %v", ops, at, err)
	}
	if ops, at, err := b.HostOpsAfter(ctx, last); err != nil || at != last || len(ops) != 0 {
		t.Errorf("after the last: %+v %q %v", ops, at, err)
	}
	if text, ok, err := b.HostReply(ctx, first, "master"); text != "" || ok || err != nil {
		t.Errorf("no reply yet: %q %v %v", text, ok, err)
	}
	b.r.Set(ctx, DispatchKey(b.project), "tok", 0)
	for _, o := range []HostOp{{ID: drain, Op: HostDrain, From: "master"}, op} {
		if err := b.FencedHostRefuse(ctx, "tok", o, "no "+o.Op); err != nil {
			t.Fatal(err)
		}
	}
	if text, ok, err := b.HostReply(ctx, first, "master"); text != "refused: no retire" || !ok || err != nil {
		t.Errorf("the reply: %q %v %v", text, ok, err)
	}
	if text, ok, err := b.HostReply(ctx, first, "coder"); text != "" || ok || err != nil {
		t.Errorf("another's reply: %q %v %v", text, ok, err)
	}
}
