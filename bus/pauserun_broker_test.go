package bus

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/redis/go-redis/v9"
)

// The pause, the run and the reboot record as a test sets them; "" or nil is none.
type pauseRun struct {
	pause, reboot string
	run           map[string]string
}

func (s pauseRun) set(b *Bus) {
	ctx, p := context.Background(), b.project
	b.r.Del(ctx, PauseKey(p), RunKey(p), RebootKey(p), StreamKey(p, "cmd"), AuditKey(p))
	if s.pause != "" {
		b.r.Set(ctx, PauseKey(p), s.pause, 0)
	}
	if s.reboot != "" {
		b.r.Set(ctx, RebootKey(p), s.reboot, 0)
	}
	if s.run != nil {
		b.r.HSet(ctx, RunKey(p), s.run)
	}
}

func inMs(d time.Duration) int64 { return time.Now().Add(d).UnixMilli() }

// pausesNow are the pauses a rule can meet, by name.
func pausesNow() map[string]string {
	timed := fmt.Sprintf(`{"until":%d,"reason":"lunch","by":"charlie","notify":"master","at":5,"later":"x"}`, inMs(time.Hour))
	past := fmt.Sprintf(`{"until":%d,"reason":"lunch","by":"charlie","notify":"master","at":5}`, inMs(-time.Hour))
	suspend := `{"until":%d,"reason":"night","by":"charlie","notify":"master","at":5,"kind":"suspend","services":{"dispatch":true}%s}`
	return map[string]string{
		"none": "", "a person's": timed, "one past its end": past, "no JSON": "{",
		"nobody to tell":              fmt.Sprintf(`{"until":%d,"reason":"quota x","by":"dispatch","notify":"","at":5}`, inMs(-time.Hour)),
		"the quota's":                 fmt.Sprintf(`{"until":%d,"reason":"quota x","by":"dispatch","notify":"master","at":5}`, inMs(time.Hour)),
		"another quota's":             fmt.Sprintf(`{"until":%d,"reason":"quota y","by":"dispatch","notify":"master","at":5}`, inMs(time.Hour)),
		"the run's":                   fmt.Sprintf(`{"until":%d,"reason":"run budget","by":"dispatch","notify":"master","at":5,"kind":"run"}`, inMs(300*24*time.Hour)),
		"a suspend":                   fmt.Sprintf(suspend, inMs(300*24*time.Hour), ""),
		"a suspend over a pause":      fmt.Sprintf(suspend, inMs(300*24*time.Hour), `,"prev":`+timed),
		"a suspend over a past pause": fmt.Sprintf(suspend, inMs(-time.Hour), `,"prev":`+past),
	}
}

// runsNow are the runs a rule can meet, last seen 4 minutes ago.
func runsNow() map[string]map[string]string {
	run := func(state, why string) map[string]string {
		seen := strconv.FormatInt(inMs(-4*time.Minute), 10)
		return map[string]string{"started_at": "1700000000000", "paused_ms": "0", "seen_at": seen, "deliveries": "3", "state": state,
			"since": "1700000000000", "why": why, "drains": "1", "d:" + h1: "5"}
	}
	away := run(RunRunning, "")
	away["seen_at"] = strconv.FormatInt(inMs(-8*time.Hour), 10)
	ahead := run(RunRunning, "")
	ahead["seen_at"] = strconv.FormatInt(inMs(time.Hour), 10)
	return map[string]map[string]string{"seen later than now": ahead, "stopped after a quota": run(RunStopped, RunWhyQuota("x")), "none": nil, "running": run(RunRunning, ""), "seen long ago": away, "draining for a quota": run(RunDraining, RunWhyQuota("x")),
		"draining for its limit": run(RunDraining, RunWhyDuration), "stopped": run(RunStopped, RunWhyDuration)}
}

// pauseRunRule is one rule of the family: as the builds before the broker
// interface ran it, script and Go around it, and as it is now. Each says what its
// caller is told.
type pauseRunRule struct {
	was, is func(b *Bus, token string) string
	fenced  bool
}

func told(err error, v ...any) string {
	if err != nil {
		if errors.Is(err, ErrNotHolder) || strings.Contains(err.Error(), "NOTHOLDER") {
			return "not the holder"
		}
		return "refused: " + err.Error()
	}
	return fmt.Sprint(v...)
}

func pauseRunRules() map[string]pauseRunRule {
	ctx := context.Background()
	raw := func(v any) string { j, _ := json.Marshal(v); return string(j) }
	run := func(b *Bus, s *redis.Script, keys []string, args ...any) (any, error) {
		for i := range keys {
			keys[i] = b.project + ":" + keys[i]
		}
		return s.Run(ctx, b.r, keys, args...).Result()
	}
	pauseOf := func(b *Bus) (string, PauseRecord, error) {
		var p PauseRecord
		v := b.r.Get(ctx, PauseKey(b.project)).Val()
		return v, p, json.Unmarshal([]byte(v), &p)
	}
	n := func(v any, err error) string {
		if v == int64(-1) {
			err = ErrNotHolder
		}
		return told(err, v == int64(1))
	}
	until := time.UnixMilli(inMs(2 * time.Hour))
	directive := func(from string, p PauseRecord, text string) []any {
		return []any{"from", from, "target", p.Notify, "type", CmdDirective, "ref", "", "command", text, "text_complete", "yes"}
	}
	spec := SuspendSpec{By: "charlie", Notify: "master", Reason: `a "quoted" <reason>`, Host: "h", Boot: "b1", Services: map[string]bool{"dispatch": true}}
	suspendIn := raw(PauseRecord{Kind: PauseKindSuspend, By: spec.By, Notify: spec.Notify, Reason: spec.Reason, Host: spec.Host, Boot: spec.Boot, Services: spec.Services})
	suspendTold := func(res any, err error) string {
		if err != nil {
			return told(err)
		}
		r := res.([]any)
		if r[0] == int64(-1) {
			return told(ErrNotHolder)
		}
		return fmt.Sprint(r[0] == int64(0))
	}
	pass := func(known bool, heads ...string) pauseRunRule {
		return pauseRunRule{func(b *Bus, tok string) string {
			args := []any{tok, map[bool]string{true: "1", false: "0"}[known], runGap.Milliseconds()}
			for _, h := range heads {
				args = append(args, h)
			}
			v, err := run(b, runPassScript, []string{"dispatch", "run", "pause"}, args...)
			if err != nil || v == int64(0) {
				return told(err, false, runTold(&RunRecord{}))
			}
			rec, err := b.Run(ctx)
			return told(err, v == int64(1), runTold(rec))
		}, func(b *Bus, tok string) string {
			rec, started, err := b.FencedRunPass(ctx, tok, heads, known, runGap)
			return told(err, started, runTold(&rec))
		}, true}
	}
	drain := func(why string) pauseRunRule {
		return pauseRunRule{func(b *Bus, tok string) string {
			v, err := run(b, runDrainScript, []string{"dispatch", "run"}, tok, why)
			if err != nil {
				return told(err)
			}
			r := v.([]any)
			return told(nil, r[1], r[0] == int64(1))
		}, func(b *Bus, tok string) string {
			ep, ok, err := b.FencedRunDrain(ctx, tok, why)
			return told(err, ep, ok)
		}, true}
	}
	return map[string]pauseRunRule{
		"pause": {func(b *Bus, _ string) string {
			v, err := run(b, setPause, []string{"pause"}, raw(PauseRecord{Until: until.UnixMilli(), Reason: "r", By: "charlie", Notify: "lead", At: inMs(0)}))
			if v == int64(0) {
				err = ErrSuspended
			}
			b.AuditAfter(ctx, AuditEntry{Action: "pause", Actor: "charlie", Target: "p", Outcome: AuditOK})
			return told(err)
		}, func(b *Bus, _ string) string {
			_, err := b.SetPause(ctx, "charlie", "lead", "r", until)
			return told(err)
		}, false},
		"resume": {func(b *Bus, _ string) string {
			v, err := run(b, resumePause, []string{"pause"})
			if err != nil {
				return told(err)
			}
			r := v.([]any)
			if r[0] != int64(1) {
				return told(map[any]error{int64(2): ErrSuspended}[r[0]], false)
			}
			var p PauseRecord
			if json.Unmarshal([]byte(r[1].(string)), &p); ValidName(p.Notify) {
				_, err = b.cmd(Composed(ctx), "charlie", p.Notify, CmdDirective, "", resumeText(p, "go"), nil)
			}
			return told(err, true)
		}, func(b *Bus, _ string) string { ok, err := b.Resume(ctx, "charlie", "go"); return told(err, ok) }, false},
		"resume when due": {func(b *Bus, tok string) string {
			v, p, err := pauseOf(b)
			switch {
			case v == "" || p.Suspended():
				return ""
			case err != nil || !ValidName(p.Notify):
				return "refused: " + PauseKey("P") + ": unreadable pause record"
			}
			res, err := run(b, fencedResume, []string{"dispatch", "pause", string(cmdKey)}, append([]any{tok, v, p.Until, streamMaxLen}, directive("dispatch", p, resumeText(p, ""))...)...)
			if res == int64(-1) {
				err = ErrNotHolder
			}
			id, _ := res.(string)
			return told(err, alike(id))
		}, func(b *Bus, tok string) string {
			id, err := b.FencedResume(ctx, tok, "dispatch")
			return told(err, alike(id))
		}, true},
		"quota pause": {func(b *Bus, tok string) string {
			detail := "paused until " + until.UTC().Format(time.RFC3339) + ", lead told"
			return n(run(b, fencedQuotaPause, []string{"dispatch", "pause", "audit"}, append([]any{tok, "quota x", until.UnixMilli(), "lead"},
				fencedAudit(AuditEntry{Action: "quota-pause", Actor: "dispatch", Target: "x", Outcome: AuditOK, Detail: detail})...)...))
		}, func(b *Bus, tok string) string {
			ok, err := b.FencedQuotaPause(ctx, tok, "x", "lead", until.UnixMilli())
			return told(err, ok)
		}, true},
		"quota unpause": {func(b *Bus, tok string) string {
			v, p, err := pauseOf(b)
			if err != nil || p.Reason != "quota x" || p.By != "dispatch" || p.Suspended() {
				return told(nil, false)
			}
			return n(run(b, fencedQuotaUnpause, []string{"dispatch", "pause", string(cmdKey)}, append([]any{tok, "quota x", p.Notify, streamMaxLen, v}, directive("dispatch", p, resumeText(p, "why"))...)...))
		}, func(b *Bus, tok string) string {
			ok, err := b.FencedQuotaUnpauseWhy(ctx, tok, "x", "dispatch", "why")
			return told(err, ok)
		}, true},
		"quota pause of another provider": {func(b *Bus, tok string) string {
			v, p, err := pauseOf(b)
			if err != nil || p.Reason != "quota x" || p.By != "dispatch" || p.Suspended() {
				return told(nil, false)
			}
			detail := "paused until " + until.UTC().Format(time.RFC3339) + ", replacing x's pause"
			return n(run(b, fencedQuotaRepause, []string{"dispatch", "pause", "audit"}, append([]any{tok, v, raw(map[string]any{"until": until.UnixMilli(), "reason": "quota z", "notify": p.Notify})},
				fencedAudit(AuditEntry{Action: "quota-pause", Actor: "dispatch", Target: "z", Outcome: AuditOK, Detail: detail})...)...))
		}, func(b *Bus, tok string) string {
			ok, err := b.FencedQuotaRepause(ctx, tok, "x", "z", until.UnixMilli())
			return told(err, ok)
		}, true},
		"suspend": {func(b *Bus, _ string) string {
			return suspendTold(run(b, suspendScript, []string{"pause"}, suspendIn, suspendHorizon.Milliseconds()))
		},
			func(b *Bus, _ string) string {
				p, v, already, err := b.Suspend(ctx, spec)
				if err == nil && (v != b.r.Get(ctx, PauseKey(b.project)).Val() || !p.Suspended()) {
					return "told another record than the one stored"
				}
				return told(err, already)
			}, false},
		"suspend by the dispatcher": {func(b *Bus, tok string) string {
			return suspendTold(run(b, fencedSuspendScript, []string{"pause", "dispatch"}, suspendIn, suspendHorizon.Milliseconds(), tok))
		}, func(b *Bus, tok string) string {
			_, already, err := b.FencedSuspend(ctx, tok, spec)
			return told(err, already)
		}, true},
		"unsuspend": {func(b *Bus, _ string) string {
			v, p, err := pauseOf(b)
			if err != nil || !p.Suspended() {
				return told(ErrNotSuspended)
			}
			text := "Project resumed after a suspend (" + p.Reason + "). Resume the team's work. go"
			res, err := run(b, unsuspendScript, []string{"pause", string(cmdKey)}, append([]any{v, streamMaxLen}, append(directive("charlie", p, text), "human", "yes")...)...)
			if err != nil {
				return told(err)
			}
			id := ""
			if r := res.([]any); len(r) == 2 {
				id = r[1].(string)
			}
			return told(nil, id == "", alike(id))
		}, func(b *Bus, _ string) string {
			v, err := b.PauseRaw(ctx)
			if err != nil {
				return told(err)
			}
			restored, id, err := b.Unsuspend(ctx, v, "charlie", "go")
			return told(err, restored, alike(id))
		}, false},
		"reboot put": {func(b *Bus, tok string) string {
			return n(run(b, fencedRebootPut, []string{"dispatch", "reboot"}, tok, raw(RebootRecord{Boot: "b2", Verdict: RebootRestarting, N: 1, Max: 3, Window: 5})))
		}, func(b *Bus, tok string) string {
			return told(b.FencedPutReboot(ctx, tok, RebootRecord{Boot: "b2", Verdict: RebootRestarting, N: 1, Max: 3, Window: 5, At: 7}), true)
		}, true},
		"reboot delete": {func(b *Bus, tok string) string {
			v, err := run(b, fencedRebootDel, []string{"dispatch", "reboot"}, tok, "b1")
			if v == int64(-1) {
				err = ErrNotHolder
			}
			return told(err)
		}, func(b *Bus, tok string) string { return told(b.FencedDelReboot(ctx, tok, "b1")) }, true},
		"run pass": pass(true, h1, h2, h2, h3), "run pass, no head": pass(true), "run pass, heads unknown": pass(false, h1, h4),
		"run drain": drain(RunWhyDeliveries), "run drain for a quota": drain(RunWhyQuota("y")),
		"run quota release": {func(b *Bus, tok string) string {
			return n(run(b, runQuotaReleaseScript, []string{"dispatch", "run"}, tok, RunWhyQuota("x")))
		}, func(b *Bus, tok string) string {
			ok, err := b.FencedRunQuotaRelease(ctx, tok, "x")
			return told(err, ok)
		}, true},
		"run stop": {func(b *Bus, tok string) string {
			return n(run(b, runStopScript, []string{"dispatch", "run", "pause"}, tok, "lead", int64(runYearMs)))
		}, func(b *Bus, tok string) string { ok, err := b.FencedRunStop(ctx, tok, "lead"); return told(err, ok) }, true},
		"run reset": {func(b *Bus, _ string) string {
			_, err := run(b, runResetScript, []string{"run", "pause"})
			return told(err)
		},
			func(b *Bus, _ string) string { return told(b.ResetRun(ctx)) }, false},
	}
}

// runTold is a run's record as text, its times of now apart.
func runTold(r *RunRecord) string {
	j, _ := json.Marshal(r)
	return aboutNow(string(j))
}

// nowFrom is a little before these tests began.
var nowFrom = time.Now().Add(-20 * time.Second)

var (
	number   = regexp.MustCompile(`\b1[789]\d{11}\b`)
	pausedMs = regexp.MustCompile(`(paused_ms:|"PausedMs":)(\d+)`)
)

// aboutNow is s with the times of now, and of now in a week or a year, by name, and a
// paused interval in whole minutes: it is some whole minutes when the states are
// made, and grows by what the test takes since, under a minute on a loaded machine.
//
// Now is any time since these tests began: a state is dated once, and a time that
// ceased to be now after a while could do so between the two builds compared.
func aboutNow(s string) string {
	s = number.ReplaceAllStringFunc(s, func(m string) string {
		ms, _ := strconv.ParseInt(m, 10, 64)
		for name, at := range map[string]int64{"NOW": inMs(0), "IN A YEAR": inMs(suspendHorizon), "IN A WEEK": inMs(askRetention)} {
			if d := ms - at; d > -time.Since(nowFrom).Milliseconds() && d <= 0 {
				return name
			}
		}
		return m
	})
	return pausedMs.ReplaceAllStringFunc(s, func(m string) string {
		p := pausedMs.FindStringSubmatch(m)
		ms, _ := strconv.Atoi(p[2])
		return p[1] + strconv.Itoa(ms/60000) + "min"
	})
}

// pauseRunStored is what b's project holds of the family, the commands and the
// audit lines that go with it.
func pauseRunStored(b *Bus) string {
	ctx, p := context.Background(), b.project
	var out strings.Builder
	for _, k := range []string{PauseKey(p), RebootKey(p)} {
		v, err := b.r.Get(ctx, k).Result()
		d := json.NewDecoder(strings.NewReader(v))
		d.UseNumber()
		var o map[string]any
		if d.Decode(&o) == nil {
			j, _ := json.Marshal(o) // the members sorted
			v = string(j)
		}
		fmt.Fprintln(&out, strings.TrimPrefix(k, p), v, err, aboutTTL(b.r.TTL(ctx, k).Val()))
	}
	fmt.Fprintln(&out, b.r.HGetAll(ctx, RunKey(p)).Val())
	for _, m := range b.r.XRange(ctx, StreamKey(p, "cmd"), "-", "+").Val() {
		fmt.Fprintln(&out, m.Values)
	}
	for _, m := range b.r.XRange(ctx, AuditKey(p), "-", "+").Val() {
		if m.Values["actor"] == "dispatch" { // a person's act has its line in a second change, as before
			fmt.Fprintln(&out, m.Values["action"], m.Values["target"], m.Values["outcome"], m.Values["detail"], m.Values["hash"] != "")
		}
	}
	return aboutNow(out.String())
}

// Each rule, on every pause and every run it can meet, with the lease and
// without: it tells its caller, stores and sends what the old script did.
func TestPauseAndRunLikeTheOldScripts(t *testing.T) {
	was, is := leased(t), leased(t)
	rules, pauses, runs := pauseRunRules(), pausesNow(), runsNow()
	boots := map[string]string{"none": "", "b1": `{"boot":"b1","verdict":"suspended","at":5}`, "b0": `{"boot":"b0","verdict":"suspended","at":5}`, "no JSON": "{"}
	n := 0
	for name, r := range rules {
		check := func(on string, s pauseRun, token string) {
			t.Helper()
			n++
			s.set(was)
			s.set(is)
			a, z := strings.ReplaceAll(r.was(was, token), was.project, "P"), strings.ReplaceAll(r.is(is, token), is.project, "P")
			if a != z {
				t.Errorf("%s on %s, token %s: told %q, want %q", name, on, token, z, a)
			}
			if a, z := pauseRunStored(was), pauseRunStored(is); a != z {
				t.Errorf("%s on %s, token %s: stored\n%s\nwant\n%s", name, on, token, z, a)
			}
		}
		tokens := []string{"tok"}
		if r.fenced {
			tokens = append(tokens, "another")
		}
		for _, token := range tokens {
			if strings.HasPrefix(name, "reboot") {
				for _, b := range slices.Sorted(maps.Keys(boots)) {
					check("reboot "+b, pauseRun{reboot: boots[b]}, token)
				}
				continue
			}
			for _, p := range slices.Sorted(maps.Keys(pauses)) {
				if !strings.HasPrefix(name, "run") {
					check(p, pauseRun{pause: pauses[p]}, token)
					continue
				}
				for _, ru := range slices.Sorted(maps.Keys(runs)) {
					check("pause "+p+", run "+ru, pauseRun{pause: pauses[p], run: runs[ru]}, token)
				}
			}
		}
	}
	if n < 1000 {
		t.Fatalf("only %d cases", n)
	}
}

// Every fenced rule is refused to a token that does not hold the lease, one lost
// between the read and the write included, and leaves everything as it was.
func TestPauseAndRunNeedTheLease(t *testing.T) {
	b, ctx := leased(t), context.Background()
	pauses, runs := pausesNow(), runsNow()
	some := pauseRun{pause: pauses["the quota's"], run: runs["draining for a quota"], reboot: `{"boot":"b1"}`}
	on := map[string]pauseRun{"resume when due": {pause: pauses["one past its end"]}, "run drain": {run: runs["running"]}, "run drain for a quota": {run: runs["running"]}}
	for name, r := range pauseRunRules() {
		if !r.fenced {
			continue
		}
		s, ok := on[name]
		if !ok {
			s = some
		}
		s.set(b)
		was := everything(b)
		if got := r.is(before(b, func() { b.r.Set(ctx, DispatchKey(b.project), "next", time.Minute) }), "tok"); got != "not the holder" {
			t.Errorf("%s, a lease lost meanwhile: %s", name, got)
		}
		b.r.Del(ctx, DispatchKey(b.project))
		if got := r.is(b, ""); got != "not the holder" {
			t.Errorf("%s, no lease and no token: %s", name, got)
		}
		if now := everything(b); now != was {
			t.Errorf("%s: a refused write changed\n%s\nto\n%s", name, was, now)
		}
		b.r.Set(ctx, DispatchKey(b.project), "tok", time.Minute)
		if got := r.is(b, "tok"); strings.HasPrefix(got, "not") || everything(b) == was {
			t.Errorf("%s, the holder: %s, changed %v", name, got, everything(b) != was)
		}
	}
}

// What another client did to the pause, the run or the reboot record between a
// rule's read and its write is what the rule goes by: it ends as the old script
// would, run after that change.
func TestPauseAndRunChangedMeanwhile(t *testing.T) {
	was, is := leased(t), leased(t)
	pauses, runs, rules := pausesNow(), runsNow(), pauseRunRules()
	later := func(s string) string { return strings.Replace(s, `"at":5`, `"at":6`, 1) } // the same pause, written again
	reset := map[string]string{}
	due, quota, suspend := pauses["one past its end"], pauses["the quota's"], pauses["a suspend"]
	for _, c := range []struct {
		rule       string
		read, then pauseRun
	}{
		{"pause", pauseRun{}, pauseRun{pause: suspend}},
		{"resume", pauseRun{pause: quota}, pauseRun{pause: suspend}},
		{"resume", pauseRun{pause: quota}, pauseRun{}},
		{"resume", pauseRun{pause: quota}, pauseRun{pause: due}},
		{"quota pause", pauseRun{}, pauseRun{pause: suspend}},
		{"quota pause", pauseRun{}, pauseRun{pause: due}},
		{"quota pause", pauseRun{pause: quota}, pauseRun{}}, // a new pause again: its audit line
		{"quota pause", pauseRun{pause: due}, pauseRun{pause: quota}},
		{"suspend", pauseRun{}, pauseRun{pause: quota}}, // its prev
		{"suspend", pauseRun{pause: quota}, pauseRun{pause: suspend}},
		{"suspend by the dispatcher", pauseRun{}, pauseRun{pause: suspend}},
		{"suspend by the dispatcher", pauseRun{pause: suspend}, pauseRun{}},
		{"reboot delete", pauseRun{reboot: `{"boot":"b1"}`}, pauseRun{reboot: `{"boot":"b0"}`}},
		{"reboot delete", pauseRun{reboot: `{"boot":"b0"}`}, pauseRun{reboot: `{"boot":"b1"}`}},
		{"run pass", pauseRun{}, pauseRun{run: runs["running"]}},
		{"run pass", pauseRun{run: runs["running"]}, pauseRun{}},
		{"run pass", pauseRun{run: runs["running"]}, pauseRun{run: runs["running"], pause: suspend}},
		{"run pass", pauseRun{run: runs["running"], pause: suspend}, pauseRun{run: runs["running"]}},
		{"run drain", pauseRun{run: runs["running"]}, pauseRun{run: reset}},
		{"run drain", pauseRun{run: runs["running"]}, pauseRun{run: runs["draining for a quota"]}},
		{"run quota release", pauseRun{run: runs["draining for a quota"]}, pauseRun{run: runs["draining for its limit"]}},
		{"run stop", pauseRun{run: runs["draining for its limit"]}, pauseRun{run: runs["running"]}},
		{"run stop", pauseRun{run: runs["draining for its limit"]}, pauseRun{run: runs["draining for its limit"], pause: suspend}},
		{"run reset", pauseRun{run: runs["stopped"]}, pauseRun{run: runs["stopped"], pause: pauses["the run's"]}},
		{"run reset", pauseRun{run: runs["stopped"], pause: pauses["the run's"]}, pauseRun{pause: suspend}},
	} {
		if len(c.then.run) == 0 {
			c.then.run = nil
		}
		c.then.set(was)
		want := rules[c.rule].was(was, "tok")
		c.read.set(is)
		moved := false
		got := rules[c.rule].is(before(is, func() { moved = true; c.then.set(is) }), "tok")
		if a, z := pauseRunStored(was), pauseRunStored(is); got != want || a != z {
			t.Errorf("%s, %+v then %+v: told %q, want %q; stored\n%s\nwant\n%s", c.rule, c.read, c.then, got, want, z, a)
		}
		if !moved {
			t.Errorf("%s, %+v: it applied nothing", c.rule, c.read)
		}
	}
	// These end the pause they read and no other, even one that says the same: the
	// next pass, or the person, judges that one.
	for rule, read := range map[string]string{"resume when due": due, "quota unpause": quota, "quota pause of another provider": quota, "unsuspend": suspend,
		"unsuspend over a pause": pauses["a suspend over a pause"]} {
		for _, then := range []string{later(read), "", suspend + " "} {
			pauseRun{pause: read}.set(is)
			got := rules[strings.TrimSuffix(rule, " over a pause")].is(before(is, func() { pauseRun{pause: then}.set(is) }), "tok")
			want := map[bool]string{true: "refused: " + ErrPauseChanged.Error(), false: "false"}[strings.HasPrefix(rule, "unsuspend")]
			if rule == "resume when due" {
				want = ""
			}
			if p, _ := is.PauseRaw(context.Background()); got != want || p != then || is.r.Exists(context.Background(), StreamKey(is.project, "cmd"), AuditKey(is.project)).Val() != 0 {
				t.Errorf("%s, replaced by %q: told %q, want %q; the pause is %q", rule, then, got, want, p)
			}
		}
	}
}

// The pause a suspend replaced comes back until its last millisecond, and not at
// its end: it is judged when it is written, not when the suspend was read.
func TestUnsuspendAtTheEndOfThePauseBefore(t *testing.T) {
	b, ctx := leased(t), context.Background()
	for _, c := range []struct {
		wait     time.Duration
		restored bool
	}{{0, true}, {600 * time.Millisecond, false}} {
		raw := fmt.Sprintf(`{"kind":"suspend","by":"charlie","notify":"master","until":9,"prev":{"until":%d,"by":"charlie","notify":"master","at":1}}`, inMs(300*time.Millisecond))
		pauseRun{pause: raw}.set(b)
		restored, id, err := before(b, func() { time.Sleep(c.wait) }).Unsuspend(ctx, raw, "charlie", "")
		if p, _ := b.Pause(ctx); err != nil || restored != c.restored || (id == "") != c.restored || (p != nil) != c.restored {
			t.Errorf("after %v: restored %v, directive %q, %v; the pause is %+v", c.wait, restored, id, err, p)
		}
	}
}

// Many at once, old builds among them: one pause is ended once and told once, a
// suspend keeps the pause it replaced, and a run counts each head once.
func TestPauseAndRunManyAtOnce(t *testing.T) {
	b, ctx := leased(t), context.Background()
	rules, pauses, runs := pauseRunRules(), pausesNow(), runsNow()
	race := func(rule string, s pauseRun) (told map[string]int) {
		t.Helper()
		s.set(b)
		got := make([]string, 24)
		for i, err := range together(len(got), func(i int) error {
			if r := rules[rule]; i%3 == 0 {
				got[i] = r.was(b, "tok")
			} else {
				got[i] = r.is(b, "tok")
			}
			return nil
		}) {
			if err != nil || strings.HasPrefix(got[i], "refused") && !strings.HasPrefix(got[i], "refused: "+ErrPauseChanged.Error()) && !strings.HasPrefix(got[i], "refused: "+ErrNotSuspended.Error()) {
				t.Errorf("%s: %v %s", rule, err, got[i])
			}
		}
		told = map[string]int{}
		for _, g := range got {
			told[g]++
		}
		return told
	}
	directives := func() int64 { return b.r.XLen(ctx, StreamKey(b.project, "cmd")).Val() }
	if got := race("resume", pauseRun{pause: pauses["a person's"]}); got["true"] != 1 || directives() != 1 {
		t.Errorf("resume: %v, %d directives", got, directives())
	}
	if got := race("resume when due", pauseRun{pause: pauses["one past its end"]}); got["ID"] != 1 || directives() != 1 {
		t.Errorf("resume when due: %v, %d directives", got, directives())
	}
	if got := race("quota unpause", pauseRun{pause: pauses["the quota's"]}); got["true"] != 1 || directives() != 1 {
		t.Errorf("quota unpause: %v, %d directives", got, directives())
	}
	if got := race("unsuspend", pauseRun{pause: pauses["a suspend"]}); got["falseID"] != 1 || directives() != 1 {
		t.Errorf("unsuspend: %v, %d directives", got, directives())
	}
	if got := race("quota pause", pauseRun{}); got["true"] != 24 || b.r.XLen(ctx, AuditKey(b.project)).Val() != 1 {
		t.Errorf("quota pause: %v, %d audit lines, want the first one's", got, b.r.XLen(ctx, AuditKey(b.project)).Val())
	}
	if got := race("suspend", pauseRun{pause: pauses["a person's"]}); got["false"] != 1 || got["true"] != 23 {
		t.Errorf("suspend: %v", got)
	}
	if p, err := b.Pause(ctx); err != nil || !p.Suspended() || p.Prev == nil || p.Prev.Reason != "lunch" || p.Prev.Prev != nil {
		t.Errorf("the suspend: %+v %v", p, err)
	}
	race("run pass", pauseRun{run: runs["running"]})
	if r, err := b.Run(ctx); err != nil || r.Deliveries != 5 || r.PausedMs != 0 {
		t.Errorf("the run: %+v %v, want h2 and h3 counted once each", r, err)
	}
	race("run drain", pauseRun{run: runs["running"]})
	if r, err := b.Run(ctx); err != nil || r.Drains != 2 || r.State != RunDraining {
		t.Errorf("the run: %+v %v, want one drain more", r, err)
	}
	// A reset while the run stops: the run's pause never outlives its run.
	for range 20 {
		pauseRun{run: runs["draining for its limit"]}.set(b)
		together(2, func(i int) error {
			return []func() error{func() error { _, err := b.FencedRunStop(ctx, "tok", "master"); return err }, func() error { return b.ResetRun(ctx) }}[i]()
		})
		if r, _ := b.Run(ctx); r != nil {
			t.Fatalf("the run is still there: %+v", r)
		}
		if p, err := b.Pause(ctx); err != nil || p != nil {
			t.Fatalf("a pause without its run: %+v %v", p, err)
		}
	}
}

// An observer reads the pause, the run and the reboot record.
func TestPauseAndRunOfAnObserver(t *testing.T) {
	b, ctx := leased(t), context.Background()
	pauseRun{pause: pausesNow()["a suspend"], run: runsNow()["running"], reboot: `{"boot":"b1"}`}.set(b)
	o := observerOf(t, b)
	if p, err := o.Pause(ctx); err != nil || !p.Suspended() {
		t.Errorf("pause %+v %v", p, err)
	}
	if r, err := o.Run(ctx); err != nil || r == nil || r.Deliveries != 3 {
		t.Errorf("run %+v %v", r, err)
	}
	if r, ok, err := o.Reboot(ctx); err != nil || !ok || r.Boot != "b1" {
		t.Errorf("reboot %+v %v %v", r, ok, err)
	}
}
