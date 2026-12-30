package dispatchsvc

import (
	"context"
	"errors"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/redis/go-redis/v9"

	"github.com/netbja/agent-bus-monitor/bus"
	"github.com/netbja/agent-bus-monitor/health"
	"github.com/netbja/agent-bus-monitor/internal/bustest"
)

// no-silent-wait S2 (gate-owed), through the bus: the reader on the
// disposable broker, the acts at their destinations. The stall world's clock
// is 20 minutes past the broker's, past one period (quiet_after 15m) and
// short of two: each pass after a rung's write climbs one rung.

func gateOwedWorld(t *testing.T) (*stallWorld, *redis.Client) {
	t.Helper()
	w := newStallWorld(t)
	r, err := bustest.Connect("") // the test broker the stall world opened
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = r.Close() })
	return w, r
}

// challenge opens a gate on reviewer from master, with its challenge entry.
func (w *stallWorld) challenge(reviewer, ref, subject string) string {
	w.t.Helper()
	ctx := context.Background()
	if err := w.b.OpenChallenge(ctx, reviewer, ref, bus.FormatGateMeta("master", subject, "review it")); err != nil {
		w.t.Fatal(err)
	}
	id, err := w.b.Cmd(ctx, "master", reviewer, bus.CmdChallenge, ref, "review it")
	if err != nil {
		w.t.Fatal(err)
	}
	return id
}

// gatePass is one health pass of gate-owed, then its hook.
func (w *stallWorld) gatePass() health.Outcome {
	w.t.Helper()
	out := w.run(w.s.gateOwed)
	if err := w.s.stallWake(context.Background(), "stall-holder", "gate-owed"); err != nil {
		w.t.Fatal(err)
	}
	return out
}

// The delivery rule (foureyes r1 F1): the gate is owed past one period
// whether its challenge is read or not, and the detail says so; but unread,
// then read and not acknowledged (pending), the challenge is the ordinary
// wake's, so the idle reviewer gets no rung-1 directive; acknowledged, it
// gets it. A wake=no challenge is no obligation, so nothing else hides it.
func TestGateOwedDeliveryRuleLive(t *testing.T) {
	w, _ := gateOwedWorld(t)
	ctx := context.Background()
	if err := w.b.OpenChallenge(ctx, "coder", "r1", bus.FormatGateMeta("master", "focus-notice", "review it")); err != nil {
		t.Fatal(err)
	}
	if _, err := w.b.CmdNoWake(ctx, "master", "coder", bus.CmdChallenge, "r1", "review it"); err != nil {
		t.Fatal(err)
	}
	owed := func(when string) {
		t.Helper()
		if out := w.gatePass(); out.Status != health.Warn || !strings.Contains(out.Detail, "coder owes focus-notice (") || !strings.Contains(out.Detail, "m): declared idle since ") {
			t.Fatalf("%s: %+v", when, out)
		}
	}
	owed("unread")
	if got := w.DispatchDirectives("coder"); len(got) != 0 {
		t.Fatalf("unread: rung 1 sent: %q", got)
	}
	failed := errors.New("not now")
	if _, err := w.b.DrainCmd(ctx, "coder", "test", bus.DefaultHorizon, func(bus.Event) error { return failed }); err == nil {
		t.Fatal("a failed delivery must leave the entry pending")
	}
	owed("pending")
	if got := w.DispatchDirectives("coder"); len(got) != 0 {
		t.Fatalf("pending: rung 1 sent: %q", got)
	}
	if _, err := w.b.DrainCmd(ctx, "coder", "test", bus.DefaultHorizon, func(bus.Event) error { return nil }); err != nil {
		t.Fatal(err)
	}
	old := w.env["AGENT_BUS_QUIET_AFTER"]
	w.env["AGENT_BUS_QUIET_AFTER"] = "0"
	if out := w.gatePass(); out.Status != health.Unknown || !strings.Contains(out.Detail, "off") {
		t.Fatalf("off: %+v", out)
	}
	if got := w.DispatchDirectives("coder"); len(got) != 0 {
		t.Fatalf("an off check woke the reviewer: %q", got)
	}
	w.env["AGENT_BUS_QUIET_AFTER"] = old
	owed("acknowledged")
	if got := w.DispatchDirectives("coder"); len(got) != 1 || !strings.Contains(got[0], "gate r1 (focus-notice") {
		t.Fatalf("acknowledged: rung 1 %q", got)
	}
}

// The ladder end to end, the team busy (master working: the review-queue
// gap): rung 1 to the idle reviewer, rung 2 to master, rung 3 to the person,
// each once at its destination; more passes add nothing; the verdict that
// closes the gate ends the episode.
func TestGateOwedLadderLive(t *testing.T) {
	w, _ := gateOwedWorld(t)
	ctx := context.Background()
	if _, err := w.b.Status(ctx, "master", "working", "busy", bus.AgentIdent{PID: os.Getpid(), Provider: "anthropic"}); err != nil {
		t.Fatal(err)
	}
	w.challenge("coder", "r1", "nsw-s2")
	w.drain("coder")
	out := w.gatePass()
	if out.Status != health.Warn || !strings.Contains(out.Detail, "coder owes nsw-s2 (") || !strings.Contains(out.Detail, "m): declared idle since ") {
		t.Fatalf("rung 1 pass: %+v", out)
	}
	coder, master := w.DispatchDirectives("coder"), w.DispatchDirectives("master")
	if len(coder) != 1 || !strings.HasPrefix(coder[0], "Stall guard: gate r1 (nsw-s2, from master, open since ") ||
		!strings.HasSuffix(coder[0], "is open: run agentbus gate coder, then verdict, or verdict inconclusive with why.") || len(master) != 0 {
		t.Fatalf("rung 1: coder %q, master %q", coder, master)
	}
	w.drain("coder") // the reviewer read it and did nothing
	w.gatePass()
	coder, master, person := w.DispatchDirectives("coder"), w.DispatchDirectives("master"), w.PersonNotices()
	if len(coder) != 1 || len(master) != 1 || len(person) != 0 || !strings.Contains(master[0], "coder owes gate r1 (nsw-s2, from master") ||
		!strings.Contains(master[0], "agentbus gate close coder r1") {
		t.Fatalf("rung 2: coder %q, master %q, person %q", coder, master, person)
	}
	w.gatePass()
	coder, master, person = w.DispatchDirectives("coder"), w.DispatchDirectives("master"), w.PersonNotices()
	if len(coder) != 1 || len(master) != 1 || len(person) != 1 || !strings.Contains(person[0], "coder owes gate r1") {
		t.Fatalf("rung 3: coder %q, master %q, person %q", coder, master, person)
	}
	for i := 0; i < 2; i++ {
		w.gatePass()
	}
	if c, m, p := w.DispatchDirectives("coder"), w.DispatchDirectives("master"), w.PersonNotices(); len(c) != 1 || len(m) != 1 || len(p) != 1 {
		t.Fatalf("repeated: coder %q, master %q, person %q", c, m, p)
	}
	if _, err := w.b.CloseReviewGates(ctx, "coder", "master", "nsw-s2", "r1"); err != nil {
		t.Fatal(err)
	}
	if out := w.gatePass(); out.Status != health.OK {
		t.Fatalf("closed: %+v", out)
	}
}

// A reviewer declaring working is never nudged (§6 D3): at 20m (1x) nothing.
func TestGateOwedWorkingReviewerLive(t *testing.T) {
	w, _ := gateOwedWorld(t)
	ctx := context.Background()
	if _, err := w.b.Status(ctx, "coder", "working", "reviewing", bus.AgentIdent{PID: os.Getpid(), Provider: "anthropic"}); err != nil {
		t.Fatal(err)
	}
	w.challenge("coder", "r1", "nsw-s2")
	w.drain("coder")
	if out := w.gatePass(); out.Status != health.Warn || !strings.Contains(out.Detail, "declares working") {
		t.Fatalf("working: %+v", out)
	}
	if c, m := w.DispatchDirectives("coder"), w.DispatchDirectives("master"); len(c)+len(m) != 0 {
		t.Fatalf("woken at 1x: coder %q master %q", c, m)
	}
}

// A challenge trimmed from the cmd history (moved from review-queue, where
// it was "not judged"): the gate is older than the history, so owed: nothing
// else will ever wake its reviewer for it (the K2 hole).
func TestGateOwedTrimmedChallengeLive(t *testing.T) {
	w, _ := gateOwedWorld(t)
	w.challenge("coder", "r1", "focus-notice")
	if _, err := w.b.Purge(context.Background(), []string{"cmd"}); err != nil {
		t.Fatal(err)
	}
	out := w.gatePass()
	if out.Status != health.Warn || !strings.Contains(out.Detail, "coder owes focus-notice (no longer retained)") {
		t.Fatalf("trimmed: %+v", out)
	}
	if c := w.DispatchDirectives("coder"); len(c) != 1 || !strings.Contains(c[0], "open since before the cmd history") {
		t.Fatalf("rung 1: %q", c)
	}
}

// A reviewer the dispatcher retired as done (unregistered, its gate open):
// gate-owed names it for the loop's auto-pop when its auto_pop is any; not
// when it is off, nor when master retired it, nor when the manifest is not read.
func TestGateOwedNamesARetiredReviewerForAutoPopLive(t *testing.T) {
	ctx := context.Background()
	for _, c := range []struct {
		name, by string
		autoPop  func(context.Context) (map[string]string, error)
		start    bool
	}{
		{"retired by the dispatcher, auto_pop any", "dispatch", func(context.Context) (map[string]string, error) { return map[string]string{"architect": "any"}, nil }, true},
		{"auto_pop off", "dispatch", func(context.Context) (map[string]string, error) { return map[string]string{"architect": "off"}, nil }, false},
		{"retired by master", "master", func(context.Context) (map[string]string, error) { return map[string]string{"architect": "any"}, nil }, false},
		{"the manifest not read", "dispatch", func(context.Context) (map[string]string, error) { return nil, errors.New("no manifest") }, false},
	} {
		t.Run(c.name, func(t *testing.T) {
			w, _ := gateOwedWorld(t)
			w.s.autoPop = c.autoPop
			id := w.challenge("architect", "g1", "nsw-s2")
			if err := w.b.RetireSwap(ctx, bus.SwapEvent{Role: "architect", By: c.by, Forgot: "true", Kind: bus.SwapKindRetire}); err != nil {
				t.Fatal(err)
			}
			// A pop by hand since that started nothing changes nothing here.
			if err := w.b.LogSwap(ctx, bus.SwapEvent{Role: "architect", Event: bus.SwapFailed, By: "master", Kind: bus.SwapKindPop, Error: "a holder gives no answer"}); err != nil {
				t.Fatal(err)
			}
			if out := w.gatePass(); out.Status != health.Warn || !strings.Contains(out.Detail, "architect owes nsw-s2") {
				t.Fatalf("retired: %+v", out)
			}
			got := w.s.gateStarts()
			if c.start != (len(got) == 1) || c.start && got["architect"] != (health.GateStart{ChallengeID: id, Author: "master", Ref: "g1"}) {
				t.Fatalf("starts %+v, want a start: %v", got, c.start)
			}
			if d := w.DispatchDirectives("architect"); len(d) != 0 {
				t.Fatalf("an unregistered reviewer got a directive: %q", d)
			}
		})
	}
}

// A decline recorded by auto-pop after the gate wakes master at once with
// agentbus pop and the reason.
func TestGateOwedAutoPopDeclineWakesMasterLive(t *testing.T) {
	w, _ := gateOwedWorld(t)
	ctx := context.Background()
	w.s.autoPop = func(context.Context) (map[string]string, error) { return map[string]string{"architect": "any"}, nil }
	id := w.challenge("architect", "g1", "nsw-s2")
	if err := w.b.RetireSwap(ctx, bus.SwapEvent{Role: "architect", By: "dispatch", Forgot: "true", Kind: bus.SwapKindRetire}); err != nil {
		t.Fatal(err)
	}
	if err := w.b.AutoPopDecline(ctx, "stall-holder", "architect", "held by the person", id, 0); err != nil {
		t.Fatal(err)
	}
	w.s.now = func() time.Time { return w.Later }
	out := w.gatePass()
	if m := w.DispatchDirectives("master"); len(m) != 1 || !strings.Contains(m[0], "agentbus pop architect") || !strings.Contains(m[0], "held by the person") {
		t.Fatalf("master %q, out %+v", m, out)
	}
}

// S2a through the reader: the usage row's tool and the observation's still
// screen give the words; a stuck screen hands the reviewer to the stuck rule.
func TestGateOwedReaderWordsAndStuckLive(t *testing.T) {
	w, _ := gateOwedWorld(t)
	ctx := context.Background()
	w.challenge("coder", "r1", "nsw-s2")
	w.drain("coder")
	tool := w.Later.Add(-6 * time.Minute)
	if err := w.b.SetUsage(ctx, "coder", bus.UsageSnapshot{Model: "m", TS: 1, LastTool: "Bash", LastToolTS: tool.UnixMilli()}); err != nil {
		t.Fatal(err)
	}
	obs := bus.Observation{State: "busy", At: w.Later.UnixMilli(), PID: os.Getpid(), ScreenSince: w.Later.Add(-90 * time.Second).UnixMilli()}
	if err := w.b.FencedPutObserved(ctx, "stall-holder", map[string]bus.Observation{"coder": obs}); err != nil {
		t.Fatal(err)
	}
	w.run(w.s.gateOwed)
	w.s.mu.Lock()
	doing := w.s.lastGate.Reviewers["coder"].Doing
	w.s.mu.Unlock()
	if want := "coder: last tool unknown (no transcript for an unknown client); last output 1m ago"; doing != want {
		t.Fatalf("words %q, want %q", doing, want)
	}
	obs.State, obs.ScreenSince = "unknown", w.Later.Add(-121*time.Second).UnixMilli()
	if err := w.b.FencedPutObserved(ctx, "stall-holder", map[string]bus.Observation{"coder": obs}); err != nil {
		t.Fatal(err)
	}
	if out := w.gatePass(); !strings.Contains(out.Detail, "coder: handed to the stuck rule (screen still since ") {
		t.Fatalf("stuck: %+v", out)
	}
	if c := w.DispatchDirectives("coder"); len(c) != 0 {
		t.Fatalf("a stuck reviewer got a rung: %q", c)
	}
	obs.ScreenSince = w.Later.Add(-120 * time.Second).UnixMilli() // 120 s: not stuck (strictly more)
	if err := w.b.FencedPutObserved(ctx, "stall-holder", map[string]bus.Observation{"coder": obs}); err != nil {
		t.Fatal(err)
	}
	if out := w.gatePass(); strings.Contains(out.Detail, "stuck rule") {
		t.Fatalf("120 s read stuck: %+v", out)
	}
	if c := w.DispatchDirectives("coder"); len(c) != 1 {
		t.Fatalf("after the stuck episode, rung 1: %q", c)
	}
}

// Every read fails closed: the pass is unknown with its phrase, and no rung
// is sent anywhere.
func TestGateOwedReadFailsClosed(t *testing.T) {
	ctx := context.Background()
	for _, c := range []struct {
		key, want string
		unreg     bool
	}{
		{"gate:coder", "gates unavailable", false},
		{"cmd", "cmd history unavailable", false},
		{"agents", "agents unavailable", false},
		{"observed", "observations unavailable", false},
		{"usage", "usage unavailable", false},
		{"asks", "asks unavailable", false},
		{"quota", "stall marks unavailable", false},
		{"swaps", "swap ledger unavailable", true},
		{"autopop", "auto-pop record unavailable", true},
	} {
		t.Run(c.key, func(t *testing.T) {
			w, r := gateOwedWorld(t)
			reviewer := "coder"
			if c.unreg {
				reviewer = "architect"
			}
			w.challenge(reviewer, "r1", "nsw-s2")
			if !c.unreg {
				w.drain("coder")
			}
			key := w.b.Project() + ":" + c.key
			if c.key == "gate:coder" {
				// a gate key of another type, beside a readable one
				key = w.b.Project() + ":gate:zz"
			}
			if err := r.Del(ctx, key).Err(); err != nil {
				t.Fatal(err)
			}
			if err := r.Set(ctx, key, "x", 0).Err(); err != nil {
				t.Fatal(err)
			}
			if out := w.gatePass(); out.Status != health.Unknown || out.Detail != c.want {
				t.Fatalf("%+v, want unknown %q", out, c.want)
			}
			if c.key != "cmd" { // with cmd broken nothing could be written there
				if d := append(w.DispatchDirectives(reviewer), w.DispatchDirectives("master")...); len(d) != 0 {
					t.Fatalf("a partial read woke: %q", d)
				}
			}
			if n, err := r.XLen(ctx, w.b.Project()+":notify").Result(); err != nil || n != 0 {
				t.Fatalf("notices %d %v", n, err)
			}
			if got := w.s.gateStarts(); len(got) != 0 {
				t.Fatalf("a partial read names a start: %v", got)
			}
		})
	}
}
