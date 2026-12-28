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
	"sync/atomic"
	"testing"
	"time"

	"github.com/netbja/agent-bus-monitor/broker"
	"github.com/netbja/agent-bus-monitor/health"
	"github.com/redis/go-redis/v9"
)

// loopState is what the rules of the dispatcher's loops can meet: the lease, the
// project's marker, a sentinel, the roles being swapped and the loops' own records.
type loopState struct {
	lease                    string
	installed, sentinel      bool
	swapped                  []string
	health, quota, ci, confl map[string]string
	daily, mining            string
}

func (s loopState) set(b *Bus) {
	ctx, p := context.Background(), b.project
	pipe := b.r.TxPipeline()
	pipe.Del(ctx, append(b.r.Keys(ctx, p+":*").Val(), p+":none")...)
	for k, v := range map[string]string{DispatchKey(p): s.lease, HealthDailyKey(p): s.daily, MiningKey(p): s.mining} {
		if v != "" {
			pipe.Set(ctx, k, v, 0)
		}
	}
	for k, h := range map[string]map[string]string{HealthKey(p): s.health, QuotaKey(p): s.quota, CIKey(p): s.ci, ConflictsKey(p): s.confl} {
		if len(h) > 0 {
			pipe.HSet(ctx, k, h)
		}
	}
	if s.installed {
		pipe.HSet(ctx, ServicesKey(p), ServicesInstalledField, "{}")
	}
	if s.sentinel {
		pipe.HSet(ctx, AgentsKey(p), "sentinel", "{}")
	}
	for _, r := range s.swapped {
		pipe.Set(ctx, SwapKey(p, r), "{}", 0)
	}
	if _, err := pipe.Exec(ctx); err != nil {
		panic(err)
	}
}

// loopStored is what b's project holds of the loops and what their rules send. The
// chain's own fields hold the time, so the chain is checked and they are left out.
func loopStored(b *Bus) string {
	ctx, p := context.Background(), b.project
	var out strings.Builder
	for _, k := range []string{HealthKey(p), QuotaKey(p), CIKey(p), ConflictsKey(p)} {
		h := b.r.HGetAll(ctx, k).Val()
		for f, v := range h {
			h[f] = sameJSON(v)
		}
		fmt.Fprintln(&out, k[len(p):], h)
	}
	fmt.Fprintln(&out, "daily", b.r.Get(ctx, HealthDailyKey(p)).Val(), b.r.TTL(ctx, HealthDailyKey(p)).Val().Round(time.Hour))
	fmt.Fprintln(&out, "mining", b.r.Get(ctx, MiningKey(p)).Val(), aboutTTL(b.r.TTL(ctx, MiningKey(p)).Val()))
	for _, k := range []string{StreamKey(p, "cmd"), StreamKey(p, "notify"), HealthLogKey(p), AuditKey(p)} {
		for _, e := range b.r.XRange(ctx, k, "-", "+").Val() {
			delete(e.Values, "hash")
			delete(e.Values, "prev")
			fmt.Fprintln(&out, k[len(p):], e.Values)
		}
	}
	c, err := b.AuditVerify(ctx)
	fmt.Fprintln(&out, "audit", c.OK, c.Entries, err)
	return loopNow(b, out.String())
}

// conflictFirst is a conflict's first time, in seconds, as stored and as told.
var conflictFirst = regexp.MustCompile(`(\|)(\d+)(\|[01]\b)`)

func loopNow(b *Bus, s string) string {
	return conflictFirst.ReplaceAllStringFunc(strings.ReplaceAll(aboutNow(newIDs(b, s)), b.project, "P"), func(m string) string {
		p := conflictFirst.FindStringSubmatch(m)
		if at, _ := strconv.ParseInt(p[2], 10, 64); at > time.Now().Unix()-20 && at <= time.Now().Unix() {
			return p[1] + "NOW IN SECONDS" + p[3]
		}
		return m
	})
}

func loopTold(b *Bus, err error, v ...any) string {
	return loopNow(b, told(err, v...))
}

// loopFamily is some rules and the states they can meet.
type loopFamily struct {
	rules  map[string]askRule
	states map[string]loopState
}

// loopFamilies are the rules as called with tok, the holder's lease being "tok".
func loopFamilies(tok string) map[string]loopFamily {
	ctx := context.Background()
	ready := loopState{lease: "tok", installed: true, sentinel: true}
	with := func(do func(s *loopState)) loopState { s := ready; do(&s); return s }
	common := func(more map[string]loopState) map[string]loopState {
		out := map[string]loopState{
			"nothing yet":           ready,
			"no lease":              with(func(s *loopState) { s.lease = "" }),
			"another's lease":       with(func(s *loopState) { s.lease = "other" }),
			"not installed":         with(func(s *loopState) { s.installed = false }),
			"no sentinel":           with(func(s *loopState) { s.sentinel = false }),
			"the author swapped":    with(func(s *loopState) { s.swapped = []string{"coder"} }),
			"master swapped":        with(func(s *loopState) { s.swapped = []string{"master"} }),
			"not ours, nor a thing": {lease: "other"},
		}
		maps.Copy(out, more)
		return out
	}

	const check = "services"
	healthRules := map[string]askRule{
		"daily": {func(b *Bus) string { ok, err := wasHealthDaily(b, tok); return loopTold(b, err, ok) },
			func(b *Bus) string {
				ok, err := b.FencedHealthDailyWake(ctx, tok, "master")
				return loopTold(b, err, ok)
			}},
	}
	for _, st := range []health.Status{health.OK, health.Warn, health.Fail, health.Unknown} {
		rec := health.Record{ID: check, Status: st, Detail: "a <b> & c", Fingerprint: "f1", Reason: "r"}
		healthRules["put "+string(st)] = askRule{func(b *Bus) string { return loopTold(b, wasHealthPut(b, tok, "master", rec)) },
			func(b *Bus) string { return loopTold(b, b.FencedHealthPut(ctx, tok, "master", rec)) }}
	}
	begun := time.Now().Add(-36 * time.Hour).UnixMilli()
	for name, a := range map[string]struct {
		start             int64
		has               bool
		merged, days, prs int
	}{"no window": {0, false, 9, 1, 1}, "neither trigger": {5, true, 9, 0, 0}, "a day passed": {begun, true, -1, 1, 0}, "two days not": {begun, true, -1, 2, 3},
		"enough merges": {begun, true, 3, 2, 3}, "one merge short": {begun, true, 2, 0, 3}, "an old window": {5, true, 0, 1, 0}, "its start as 0": {0, true, 9, 1, 1}, "more days than an int64 of ms": {begun, true, -1, 106751991168, 0}} {
		healthRules["mining, "+name] = askRule{func(b *Bus) string {
			v, err := wasMiningWake(b, tok, a.start, a.has, a.merged, a.days, a.prs)
			return loopTold(b, err, v)
		}, func(b *Bus) string {
			v, err := b.FencedMiningWake(ctx, tok, a.start, a.has, a.merged, a.days, a.prs)
			return loopTold(b, err, v)
		}}
	}
	healthStates := map[string]loopState{
		"today done":               with(func(s *loopState) { s.daily = strconv.FormatInt(time.Now().UnixMilli()/86400000, 10) }),
		"another day done":         with(func(s *loopState) { s.daily = "9" }),
		"the same, no sentinel":    with(func(s *loopState) { s.daily, s.sentinel = "9", false }),
		"a window":                 with(func(s *loopState) { s.mining = strconv.FormatInt(begun, 10) }),
		"a window, no sentinel":    with(func(s *loopState) { s.mining, s.sentinel = strconv.FormatInt(begun, 10), false }),
		"a window, not installed":  with(func(s *loopState) { s.mining, s.installed = strconv.FormatInt(begun, 10), false }),
		"an old window":            with(func(s *loopState) { s.mining = "5" }),
		"an old window, no holder": with(func(s *loopState) { s.mining, s.lease = "5", "" }),
	}
	for name, rec := range map[string]string{
		"ok":                                  `{"id":"services","status":"ok","observed_at":7,"since":5,"fingerprint":"f0","last_known":"ok"}`,
		"warn":                                `{"id":"services","status":"warn","observed_at":7,"since":5,"fingerprint":"f0","last_known":"warn"}`,
		"fail":                                `{"id":"services","status":"fail","observed_at":7,"since":5,"fingerprint":"f0","last_known":"fail"}`,
		"unknown after a fail":                `{"id":"services","status":"unknown","since":5,"last_known":"fail"}`,
		"unknown after an ok":                 `{"id":"services","status":"unknown","since":5,"last_known":"ok"}`,
		"unknown from the start":              `{"id":"services","status":"unknown","since":5,"last_known":""}`,
		"fail, by a build with no last_known": `{"id":"services","status":"fail","since":5}`,
		"fail, of no time":                    `{"id":"services","status":"fail","since":0}`,
		"no JSON":                             `{`,
		"no object":                           `7`,
		"STATUS, not status":                  `{"STATUS":"fail","since":5}`,
	} {
		healthStates[name] = with(func(s *loopState) { s.health = map[string]string{check: rec} })
	}
	healthStates["fail, no sentinel"] = with(func(s *loopState) { s.sentinel = false; s.health = healthStates["ok"].health })

	const mark = "resumed:openai:coder"
	entry := []any{"from", "dispatch", "target", "coder", "type", "directive", "ref", "", "command", "go", "text_complete", "yes", "episode", mark + "=2"}
	sent := func(id string) bool { return id != "" }
	cmd := func(noWake bool) askRule {
		more := entry
		if noWake {
			more = append(entry[:len(entry):len(entry)], "wake", "no")
		}
		return askRule{func(b *Bus) string {
			id, err := wasOnce(b, fencedEntryOnce, tok, mark, "2", "cmd", "coder", more...)
			return loopTold(b, err, sent(id))
		}, func(b *Bus) string {
			ok, err := b.FencedCmdOnce(ctx, tok, mark, "2", "dispatch", "coder", CmdDirective, "go", noWake)
			return loopTold(b, err, ok)
		}}
	}
	onceRules := map[string]askRule{
		"a cmd": cmd(false), "a cmd that wakes nobody": cmd(true),
		"a cmd and two marks": {func(b *Bus) string {
			id, err := wasOnce(b, fencedEntryOnceMarks, tok, mark, "2", "cmd", "coder", append([]any{2, "one", "two"}, entry...)...)
			return loopTold(b, err, sent(id))
		}, func(b *Bus) string {
			ok, err := b.FencedCmdOnceMarks(ctx, tok, mark, "2", []string{"one", "two"}, "dispatch", "coder", CmdDirective, "go", false)
			return loopTold(b, err, ok)
		}},
		"a cmd and its time": {func(b *Bus) string {
			id, err := wasOnce(b, fencedEntryOnceAt, tok, mark, "2", "cmd", "coder", entry...)
			return loopTold(b, err, id)
		}, func(b *Bus) string {
			id, err := b.FencedCmdOnceAt(ctx, tok, mark, "2", "dispatch", "coder", CmdDirective, "go", false)
			return loopTold(b, err, id)
		}},
		"a notice": {func(b *Bus) string {
			id, err := wasOnce(b, fencedEntryOnce, tok, mark, "2", "notify", "", "from", "dispatch", "message", "m")
			return loopTold(b, err, sent(id))
		}, func(b *Bus) string {
			ok, err := b.FencedNotifyOnce(ctx, tok, mark, "2", "dispatch", "m")
			return loopTold(b, err, ok)
		}},
		"a notice to the person": {func(b *Bus) string {
			id, err := wasOnce(b, fencedEntryOnce, tok, mark, "2", "notify", "", "from", "dispatch", "message", "m", "for", "person", "mark", mark)
			return loopTold(b, err, sent(id))
		}, func(b *Bus) string {
			ok, err := b.FencedNotifyOnceForPerson(ctx, tok, mark, "2", "dispatch", "m")
			return loopTold(b, err, ok)
		}},
		"resolved": {func(b *Bus) string {
			id, err := wasOnce(b, fencedEntryOnce, tok, "resolved:coder", "1-1", "cmd", "", "from", "dispatch", "target", "master", "type", "resolved",
				"ref", "1-1", "command", "x", "text_complete", "yes", "agent", "coder", "wake", "no")
			return loopTold(b, err, sent(id))
		}, func(b *Bus) string {
			ok, err := b.FencedResolvedOnce(ctx, tok, "dispatch", "master", "coder", "1-1", "x")
			return loopTold(b, err, ok)
		}},
		"a swap's resume": {func(b *Bus) string {
			n, err := wasRun(b, cmdOnce, []string{"quota", "cmd"}, append([]any{mark, "2", streamMaxLen}, "from", "master", "target", "coder", "type", "directive", "ref", "",
				"command", "go", "text_complete", "yes")...)
			return loopTold(b, err, n == int64(1))
		}, func(b *Bus) string {
			ok, err := b.CmdOnce(ctx, mark, "2", "master", "coder", "go")
			return loopTold(b, err, ok)
		}},
	}
	marked := func(f ...string) map[string]string {
		m := map[string]string{"other": "2"}
		for i := 0; i < len(f); i += 2 {
			m[f[i]] = f[i+1]
		}
		return m
	}
	onceStates := map[string]loopState{
		"another mark":            with(func(s *loopState) { s.quota = marked() }),
		"sent":                    with(func(s *loopState) { s.quota = marked(mark, "2", mark+":at", "1-1") }),
		"sent, the lease lost":    with(func(s *loopState) { s.quota, s.lease = marked(mark, "2"), "other" }),
		"sent, no lease":          with(func(s *loopState) { s.quota, s.lease = marked(mark, "2"), "" }),
		"sent, the role swapped":  with(func(s *loopState) { s.quota, s.swapped = marked(mark, "2"), []string{"coder"} }),
		"sent in an episode past": with(func(s *loopState) { s.quota = marked(mark, "1", mark+":at", "1-1", "one", "1") }),
		"resolved":                with(func(s *loopState) { s.quota = marked("resolved:coder", "1-1") }),
		"another one resolved":    with(func(s *loopState) { s.quota = marked("resolved:coder", "0-9") }),
		"an empty mark":           with(func(s *loopState) { s.quota = marked(mark, "") }),
	}

	ciRules := map[string]askRule{
		"forget 42": {func(b *Bus) string {
			return loopTold(b, wasForget(b, ciForgetScript, []string{"dispatch", "ci"}, tok, "pr:42"))
		}, func(b *Bus) string { return loopTold(b, b.FencedCIForget(ctx, tok, []int{42})) }},
		"forget two": {func(b *Bus) string {
			return loopTold(b, wasForget(b, ciForgetScript, []string{"dispatch", "ci"}, tok, "pr:7", "pr:42"))
		}, func(b *Bus) string { return loopTold(b, b.FencedCIForget(ctx, tok, []int{7, 42})) }},
		"reset": {func(b *Bus) string {
			n, err := b.r.HDel(ctx, CIKey(b.project), "pr:42").Result()
			return loopTold(b, err, n == 1)
		}, func(b *Bus) string { ok, err := b.ResetCI(ctx, 42); return loopTold(b, err, ok) }},
	}
	step := func(name string, s CIStep) {
		ciRules[name] = askRule{func(b *Bus) string { v, err := wasCIStep(b, tok, s); return loopTold(b, err, v) },
			func(b *Bus) string { v, err := b.FencedCIStep(ctx, tok, s); return loopTold(b, err, v) }}
	}
	step("a step", ciStep(ciDigA, "coder"))
	step("a step of master's PR", ciStep(ciDigA, "master"))
	none, secret := ciStep(ciDigA, "coder"), ciStep(ciDigB, "coder")
	none.Cap, secret.Handoff[1] = 0, " <&> \"é\""
	step("a step, no hand-off allowed", none)
	step("a step of another digest", secret)
	ciStates := map[string]loopState{}
	for _, v := range []string{ciDigA + "|1|0|", ciDigA + "|1|0|o", ciDigA + "|1|0|m", ciDigA + "|1|0|om", ciDigA + "|2|0|mo", ciDigA + "|3|0|o", ciDigB + "|1|0|o", ciDigB + "|2|0|om",
		ciDigB + "|3|0|om", ciDigB + "|4|0|", ciDigB + "|3|1|mn", ciDigB + "|3|1|m", ciDigA + "|3|1|", ciDigA + "|3|1|m", ciDigA + "|3|1|n", ciDigA + "|3|1|mn", ciDigA + "|x|0|", "|9|0|",
		"x", ciDigA + "|1|0", ciDigA + "|1|0|o|m", ciDigA + "|1||o"} {
		ciStates[v] = with(func(s *loopState) { s.ci = map[string]string{"pr:42": v, "pr:7": "7"} })
	}
	for _, v := range []string{ciDigA + "|1|0|o", ciDigA + "|1|0|m", ciDigA + "|1|0|om", ciDigA + "|3|1|m"} {
		ciStates[v+", the lease lost"] = with(func(s *loopState) { s.ci, s.lease = map[string]string{"pr:42": v}, "other" })
		for _, r := range []string{"coder", "master"} {
			ciStates[v+", "+r+" swapped"] = with(func(s *loopState) { s.ci, s.swapped = map[string]string{"pr:42": v}, []string{r} })
		}
	}

	conflRules := map[string]askRule{
		"forgotten": {func(b *Bus) string { return loopTold(b, wasConflictForget(b, tok, "pr:42", "br:x")) },
			func(b *Bus) string {
				return loopTold(b, b.FencedConflictForget(ctx, tok, []string{"pr:42", "br:x"}))
			}},
	}
	entryTold := func(e ConflictEntry) string {
		return fmt.Sprintf("%s|%d|%d|%d", e.Last, e.Count, e.First, map[bool]int{true: 1}[e.Escalated])
	}
	for name, tr := range map[string]ConflictTrack{"held": {}, "counted": {Count: true}, "escalated": {Escalate: true}, "counted and escalated": {Count: true, Escalate: true}} {
		tr.Field, tr.Digest = "pr:42", ciDigA
		conflRules[name] = askRule{func(b *Bus) string { e, err := wasConflictTrack(b, tok, tr); return loopTold(b, err, entryTold(e)) },
			func(b *Bus) string {
				e, err := b.FencedConflictTrack(ctx, tok, tr)
				return loopTold(b, err, entryTold(e))
			}}
	}
	conflStates := map[string]loopState{}
	for _, v := range []string{"|0|5|0", ciDigA + "|1|5|0", ciDigB + "|2|5|0", ciDigA + "|1|5|1", ciDigB + "|1|5|1", ciDigB + "|2||0", "x", ciDigB + "|x|5|0", ciDigB + "|1|x|0", ciDigB + "|1|5|", ciDigB + "|1|5|0|1", "1|2|3"} {
		conflStates[v] = with(func(s *loopState) {
			s.confl = map[string]string{"pr:42": v, "pr:7": "x"}
			s.quota = marked("conflict:pr:42", "1", "conflict-copy:pr:42", "1", "conflict-esc:pr:42", "1", "conflict:br:x", "1", "conflict:pr:7", "1")
		})
	}
	return map[string]loopFamily{"health": {healthRules, common(healthStates)}, "once": {onceRules, common(onceStates)},
		"ci": {ciRules, common(ciStates)}, "conflicts": {conflRules, common(conflStates)}}
}

// Each rule, on every state it can meet: it tells its caller, and stores, what the
// old script did. So it does when another client makes that state between its read
// and its write: it ends as the old script would, run after it.
func TestLoopsLikeTheOldScripts(t *testing.T) {
	var all sideBySide
	for family, f := range loopFamilies("tok") {
		states := map[string]func(*Bus){}
		for name, s := range f.states {
			states[name] = s.set
		}
		all.run(t, family, f.rules, states, loopStored)
	}
	all.atLeast(t, 15000, 6000, 6000)
}

// sideBySide counts the cases of rules run beside the scripts they replace.
type sideBySide struct{ n, late, done atomic.Int64 }

// run has each rule on each state, made by its function, beside its script: alone,
// then with every other state made between its read and its write. stored is what a
// project holds of the family.
func (c *sideBySide) run(t *testing.T, family string, rules map[string]askRule, states map[string]func(*Bus), stored func(*Bus) string) {
	t.Helper()
	type pair struct{ was, is *Bus }
	free := make(chan pair, 4)
	for range cap(free) {
		free <- pair{dialMerge(t), dialMerge(t)}
	}
	var all sync.WaitGroup
	for name, r := range rules {
		for first := range states {
			on := <-free
			all.Go(func() {
				defer func() { free <- on }()
				for then := range states {
					states[first](on.is)
					b, met := on.is, first
					if first != then {
						b = before(on.is, func() { met = then; states[then](on.is) })
					}
					z := r.is(b)
					states[met](on.was)
					a := r.was(on.was)
					if a != z {
						t.Errorf("%s, %s on %s, then %s: told %q, want %q", family, name, first, then, z, a)
					}
					if a, z := stored(on.was), stored(on.is); a != z {
						t.Errorf("%s, %s on %s, then %s: stored\n%s\nwant\n%s", family, name, first, then, z, a)
					}
					c.n.Add(1)
					if met != first {
						c.late.Add(1)
					}
					if !strings.HasPrefix(z, "refused") && z != "not the holder" {
						c.done.Add(1)
					}
				}
			})
		}
	}
	all.Wait()
	for range cap(free) {
		on := <-free
		wipe(t, on.was)
		wipe(t, on.is)
	}
}

func (c *sideBySide) atLeast(t *testing.T, n, late, done int64) {
	t.Helper()
	t.Logf("%d cases, %d changed meanwhile, %d done", c.n.Load(), c.late.Load(), c.done.Load())
	if c.n.Load() < n || c.late.Load() < late || c.done.Load() < done {
		t.Fatal("too few")
	}
}

// Many at once, this build and older ones: an episode is told once, a hand-off and a
// digest are counted once, a window and a day end once, a failure wakes once.
func TestLoopsManyAtOnce(t *testing.T) {
	b, fs := dialMerge(t), loopFamilies("tok")
	for _, c := range []struct {
		family, rule, state, one string // one is told to a single caller, "" to any
		cmds                     int
	}{
		{"once", "a cmd", "another mark", "true", 1}, {"once", "a cmd and two marks", "another mark", "true", 1},
		{"once", "a cmd and its time", "another mark", "NEW0", 1}, {"once", "a swap's resume", "sent in an episode past", "true", 1},
		{"ci", "a step", ciDigB + "|2|0|om", CISent, 2}, {"ci", "a step", ciDigB + "|3|0|om", CIStopped, 1}, {"ci", "reset", ciDigA + "|1|0|om", "true", 0},
		{"conflicts", "counted", "|0|5|0", "", 0}, {"health", "put fail", "ok", "", 1},
		{"health", "daily", "another day done", "true", 1}, {"health", "mining, a day passed", "a window", MiningSent, 1}, {"health", "mining, no window", "nothing yet", MiningStarted, 0},
	} {
		r, s := fs[c.family].rules[c.rule], fs[c.family].states[c.state]
		if s.lease == "" {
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
		got := loopStored(b)
		s.set(b)
		r.was(b)
		if want := loopStored(b); got != want {
			t.Errorf("%s: stored\n%s\nwant\n%s", c.rule, got, want)
		}
		won := 0
		for _, a := range is {
			if a == c.one {
				won++
			}
		}
		if c.one != "" && won != 1 {
			t.Errorf("%s: %d callers were told %q: %q", c.rule, won, c.one, is)
		}
		if n := strings.Count(got, "\n:cmd map["); n != c.cmds {
			t.Errorf("%s: %d cmds, want %d", c.rule, n, c.cmds)
		}
	}
}

// A caller with no token holds no lease, whether there is one or not: it is told
// so, and stores nothing, as by the old scripts.
func TestLoopsWithNoToken(t *testing.T) {
	was, is := dialMerge(t), dialMerge(t)
	n := 0
	for family, f := range loopFamilies("") {
		for name, r := range f.rules {
			for state, s := range f.states {
				s.set(was)
				s.set(is)
				before := loopStored(is)
				a, z := r.was(was), r.is(is)
				if a != z {
					t.Errorf("%s, %s on %s: told %q, want %q", family, name, state, z, a)
				}
				if a, z := loopStored(was), loopStored(is); a != z {
					t.Errorf("%s, %s on %s: stored\n%s\nwant\n%s", family, name, state, z, a)
				} else if z != before && name != "a swap's resume" && name != "reset" {
					t.Errorf("%s, %s on %s: wrote with no token", family, name, state)
				}
				n++
			}
		}
	}
	if n < 400 {
		t.Fatalf("%d cases", n)
	}
}

// A day that ends between the read and the write is not marked for the next one.
func TestHealthDailyGuardsItsDay(t *testing.T) {
	b, ctx := dialMerge(t), context.Background()
	loopFamilies("tok")["health"].states["another day done"].set(b)
	late := *b
	late.k = &readAt{b.k, time.Now().Add(-24 * time.Hour)}
	if _, err := late.FencedHealthDailyWake(ctx, "tok", "master"); !errors.Is(err, broker.ErrContended) {
		t.Fatalf("a day passed: %v", err)
	}
	if v := b.r.Get(ctx, HealthDailyKey(b.project)).Val(); v != "9" || b.r.XLen(ctx, StreamKey(b.project, "cmd")).Val() != 0 {
		t.Fatalf("a day passed: marked %q", v)
	}
}

// A window is due at the very end of its days.
func TestMiningIsDueAtTheEndOfItsDays(t *testing.T) {
	b, ctx := dialMerge(t), context.Background()
	s := loopFamilies("tok")["health"].states["nothing yet"]
	s.mining = "5"
	for ms, want := range map[int64]string{4: MiningNotDue, 5: MiningSent} {
		s.set(b)
		at := *b
		at.k = &readAt{b.k, time.UnixMilli(2*86400000 + ms)}
		if got, err := at.FencedMiningWake(ctx, "tok", 5, true, 0, 2, 0); err != nil || got != want {
			t.Errorf("two days and %d ms after 0: %q %v, want %q", ms, got, err, want)
		}
	}
}

// readAt reads as if it were at.
type readAt struct {
	broker.Broker
	at time.Time
}

func (r *readAt) Get(ctx context.Context, reads ...broker.Read) (broker.Snapshot, error) {
	got, err := r.Broker.Get(ctx, reads...)
	got.Time = r.at
	return got, err
}

// A record of another type is told, and nothing is written.
func TestLoopsRefuseAnotherType(t *testing.T) {
	b, ctx, fs := dialMerge(t), context.Background(), loopFamilies("tok")
	for _, c := range [][3]string{{"health", "put fail", "health"}, {"health", "put fail", "cmd"}, {"health", "put fail", "health:log"}, {"health", "put ok", "agents"},
		{"health", "daily", "health:daily"}, {"health", "daily", "cmd"}, {"health", "mining, no window", "mining"}, {"health", "mining, no window", "services"},
		{"once", "a cmd", "quota"}, {"once", "a cmd", "cmd"}, {"once", "a notice", "notify"}, {"conflicts", "counted", "conflicts"}, {"conflicts", "forgotten", "conflicts"},
		{"conflicts", "forgotten", "quota"}, {"ci", "forget 42", "ci"}, {"ci", "a step", "cmd"}, {"ci", "a step", "notify"}, {"ci", "a step", "ci"}} {
		fs[c[0]].states["nothing yet"].set(b)
		k := b.project + ":" + c[2]
		b.r.Del(ctx, k)
		b.r.RPush(ctx, k, "x")
		keys := b.r.Keys(ctx, b.project+":*").Val()
		slices.Sort(keys)
		told := fs[c[0]].rules[c[1]].is(b)
		now := b.r.Keys(ctx, b.project+":*").Val()
		slices.Sort(now)
		if !strings.HasPrefix(told, "refused: ") || !slices.Equal(keys, now) {
			t.Errorf("%s with %s a list: told %q, %v is now %v", c[1], c[2], told, keys, now)
		}
	}
	b.r.RPush(ctx, ConflictsKey(b.project), "x")
	if _, err := b.FencedConflictTrack(ctx, "tok", ConflictTrack{Field: "pr:42", Digest: ciDigA}); !errors.Is(err, ErrConflictBadType) {
		t.Errorf("conflicts a list: %v", err)
	}
	for _, m := range [][2]string{{"", "1"}, {"m", ""}} {
		if ok, err := b.FencedCmdOnce(ctx, "tok", m[0], m[1], "dispatch", "coder", CmdDirective, "go", false); ok || err == nil || !strings.Contains(err.Error(), "mark and episode required") {
			t.Errorf("mark %q, episode %q: %v %v", m[0], m[1], ok, err)
		}
	}
	// An audit line of its own says that it was not written; an act's never stops it.
	b.r.RPush(ctx, AuditKey(b.project), "x")
	if id, err := b.Audit(ctx, auditOK("merge")); id != "" || err == nil {
		t.Errorf("a line that cannot be written: %q %v", id, err)
	}
}

// The audit line alone, beside the old script's: the same fields, kept as long, on one chain.
func TestAuditLikeTheOldScript(t *testing.T) {
	b, ctx := dialMerge(t), context.Background()
	past := strconv.FormatInt(time.Now().Add(-2*time.Hour).UnixMilli(), 10) + "-0"
	b.r.XAdd(ctx, &redis.XAddArgs{Stream: AuditKey(b.project), ID: past, Values: []string{"action", "merge"}})
	for i, keep := range []time.Duration{3 * time.Hour, 3 * time.Hour, time.Hour, time.Hour} {
		e := AuditEntry{Action: "merge", Actor: "master", Human: "yes", Typed: "yes", Target: "é <b>", Ref: "1-1", Outcome: AuditOK, Detail: "n " + strconv.Itoa(i/2)}
		if i%2 == 1 {
			args, err := auditArgs(e, keep)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := wasRun(b, auditAppend, []string{"audit"}, args...); err != nil {
				t.Fatal(err)
			}
		} else if id, err := b.AuditWith(ctx, e, keep); err != nil || id == "" {
			t.Fatalf("%q %v", id, err)
		}
		es, err := b.AuditEntries(ctx, 0)
		if err != nil || len(es) != i+1+map[bool]int{true: 1}[i < 2] {
			t.Fatalf("after %d lines: %+v %v", i+1, es, err)
		}
		if i%2 == 1 {
			a, z := es[1], es[0]
			if z.Prev != a.Hash || z.Hash != AuditHash(z) {
				t.Fatalf("%+v does not follow %+v", z, a)
			}
			a.ID, a.At, a.Prev, a.Hash = z.ID, z.At, z.Prev, z.Hash
			if a != z {
				t.Fatalf("%+v, was %+v", z, a)
			}
		}
	}
	if last, err := b.AuditLast(ctx, 2); err != nil || len(last) != 2 || last[0].Detail != "n 1" || last[0].At < last[1].At {
		t.Fatalf("the last two: %+v %v", last, err)
	}
}

// An observer reads what the loops recorded.
func TestLoopReads(t *testing.T) {
	b, ctx := dialMerge(t), context.Background()
	s := loopFamilies("tok")["health"].states["ok"]
	s.mining, s.ci, s.confl = "5", map[string]string{"pr:42": ciDigA + "|1|0|o", "x": "x", "pr:0": ciDigA + "|1|0|o"}, map[string]string{"pr:42": ciDigA + "|1|5|1", "y": "y"}
	s.set(b)
	for _, st := range []health.Status{health.Fail, health.OK, health.Fail} {
		if err := b.FencedHealthPut(ctx, "tok", "master", health.Record{ID: "services", Status: st}); err != nil {
			t.Fatal(err)
		}
	}
	if err := b.PutHealthAccept(ctx, health.Note{ID: "services", Author: "charlie", Text: "ok"}); err != nil {
		t.Fatal(err)
	}
	for who, r := range map[string]*Bus{"the default user": b, "an observer": observerOf(t, b)} {
		if h, err := r.Health(ctx); err != nil || len(h) != 1 || h["services"].Status != health.Fail || h["services"].Since == 5 {
			t.Errorf("%s: %+v %v", who, h, err)
		}
		if a, err := r.HealthAccepts(ctx); err != nil || a["services"].Text != "ok" {
			t.Errorf("%s: %+v %v", who, a, err)
		}
		if start, has, err := r.MiningStart(ctx); start != 5 || !has || err != nil {
			t.Errorf("%s: %d %v %v", who, start, has, err)
		}
		if c, err := r.CIRecord(ctx); err != nil || len(c) != 1 || c[42] != (CIEntry{ciDigA, 1, false, "o"}) {
			t.Errorf("%s: %+v %v", who, c, err)
		}
		if c, err := r.ConflictRecord(ctx); err != nil || len(c) != 1 || c["pr:42"] != (ConflictEntry{ciDigA, 1, 5, true}) {
			t.Errorf("%s: %+v %v", who, c, err)
		}
		all, floor, err := r.HealthTransitions(ctx, "", 9)
		if err != nil || len(all) != 3 || floor != all[0].StreamID || all[0].Previous != health.OK || all[2].Previous != health.OK {
			t.Fatalf("%s: %+v %q %v", who, all, floor, err)
		}
		if two, _, err := r.HealthTransitions(ctx, "", 2); err != nil || !slices.Equal(two, all[1:]) {
			t.Errorf("%s: the newest two: %+v %v", who, two, err)
		}
		if one, at, err := r.HealthTransitions(ctx, floor, 1); err != nil || !slices.Equal(one, all[1:2]) || at != floor {
			t.Errorf("%s: one after the first: %+v %v", who, one, err)
		}
	}
	ready := loopFamilies("tok")["health"].states["nothing yet"]
	ready.set(b)
	if rows, floor, err := b.HealthTransitions(ctx, "", 0); len(rows) != 0 || floor != "" || err != nil {
		t.Errorf("no log: %v %q %v", rows, floor, err)
	}
	if start, has, err := b.MiningStart(ctx); start != 0 || has || err != nil {
		t.Errorf("no window: %d %v %v", start, has, err)
	}
}
