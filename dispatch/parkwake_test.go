package dispatch

import (
	"context"
	"errors"
	"strconv"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/netbja/agent-bus-monitor/bus"
	"github.com/redis/go-redis/v9"
)

// parkRecord is a park record of pid/start, written as ParkIntent writes it.
func parkRecord(pid int, start uint64, extra string) string {
	return `{"session":"session-0001","profile":"","client":"claude-code","build":"v","report":"1-0","pid":` +
		strconv.Itoa(pid) + `,"pid_start":` + strconv.FormatUint(start, 10) + `,"at":1,"by":"self"` + extra + `}`
}

// cleaning-up-agents §4.3: while a park intent of the registered process
// stands, the dispatcher types no wake line and escalates nothing (the stop
// judges what came in); an intent of another process, or none, wakes as
// usual.
func TestRunParkIntentBlocksPrompting(t *testing.T) {
	b, r := dialRun(t)
	ctx := context.Background()
	register(t, b, "coder", "p-coder")
	if err := r.HSet(ctx, bus.ParkKey(b.Project()), "coder", parkRecord(testPID, testStart, "")).Err(); err != nil {
		t.Fatal(err)
	}
	send(t, b, "coder", "build it")
	rt := newFakeRT(alwaysReady)
	cfg := fastConfig()
	cfg.EscalateAfter = 50 * time.Millisecond
	start(t, b, rt, cfg)
	time.Sleep(300 * time.Millisecond)
	if n := len(rt.Prompts()); n != 0 {
		t.Fatalf("prompted under a park intent: %d", n)
	}
	if w, _ := wakeOf(t, b, "coder"); w.Escalated != "" {
		t.Fatalf("escalated under a park intent: %+v", w)
	}
	// Another process's intent (a respawn since) is no intent of this one.
	r.HSet(ctx, bus.ParkKey(b.Project()), "coder", parkRecord(testPID+1, testStart, ""))
	waitFor(t, 3*time.Second, "a wake past another process's intent", func() bool { return len(rt.Prompts()) == 1 })
}

// An intent removed (the stop dropped it) wakes the agent as usual.
func TestRunParkIntentDroppedWakes(t *testing.T) {
	b, r := dialRun(t)
	ctx := context.Background()
	register(t, b, "coder", "p-coder")
	r.HSet(ctx, bus.ParkKey(b.Project()), "coder", parkRecord(testPID, testStart, `,"stopping":true`))
	send(t, b, "coder", "build it")
	rt := newFakeRT(alwaysReady)
	start(t, b, rt, fastConfig())
	time.Sleep(300 * time.Millisecond)
	if n := len(rt.Prompts()); n != 0 {
		t.Fatalf("prompted while stopping: %d", n)
	}
	r.HDel(ctx, bus.ParkKey(b.Project()), "coder")
	waitFor(t, 3*time.Second, "a wake once the intent is dropped", func() bool { return len(rt.Prompts()) == 1 })
}

// A record already parked is no intent: with nothing to relaunch it
// (Config.ParkWake nil), what lands for it is judged as for any agent.
func TestRunParkedRecordDoesNotHoldTheWake(t *testing.T) {
	b, r := dialRun(t)
	ctx := context.Background()
	register(t, b, "coder", "p-coder")
	r.HSet(ctx, bus.ParkKey(b.Project()), "coder", parkRecord(testPID, testStart, `,"stopping":true,"parked":true`))
	send(t, b, "coder", "build it")
	rt := newFakeRT(alwaysReady)
	start(t, b, rt, fastConfig())
	waitFor(t, 3*time.Second, "a wake past a parked record", func() bool { return len(rt.Prompts()) == 1 })
}

const parkedMarks = `,"stopping":true,"parked":true`

// cleaning-up-agents §5: a parked agent something waits for is relaunched,
// before any rule about its gone pane, an old escalation or auto-pop; never
// while it is armed, nor when nothing waits.
func TestDecideParked(t *testing.T) {
	gone := Inspection{Gone: true}
	for _, c := range []struct {
		name string
		x    Input
		act  Action
	}{
		{"work waits", Input{Obligation: owed(), Snap: snap(), In: gone, Parked: true}, ActRelaunch},
		{"escalated before", Input{Obligation: owed(), Snap: snap(), In: gone, Parked: true, Wake: mark(3, "true", 1), SinceWake: time.Hour}, ActRelaunch},
		{"a pop auto-pop may start", Input{Obligation: owed(), Snap: snap(), In: gone, Parked: true, AutoPop: true, Trigger: "1000-0"}, ActRelaunch},
		{"nothing waits", Input{Snap: snap(), In: gone, Parked: true}, ActNone},
		{"armed", Input{Obligation: owed(), Snap: snap(), In: gone, Parked: true, Armed: true}, ActNone},
		{"not parked", Input{Obligation: owed(), Snap: snap(), In: gone}, ActDefer},
	} {
		if d := Decide(testPolicy, c.x); d.Action != c.act {
			t.Errorf("%s: %+v, want %v", c.name, d, c.act)
		}
	}
}

// The loop: an entry for a parked agent relaunches it once, with its record
// and its old registration, and the wake line is typed only in its new
// terminal; master hears nothing. While the relaunch runs, no second one.
func TestRunParkedAgentIsRelaunchedOnce(t *testing.T) {
	b, r := dialRun(t)
	ctx := context.Background()
	register(t, b, "coder", "p-old")
	r.HSet(ctx, bus.ParkKey(b.Project()), "coder", parkRecord(testPID, testStart, parkedMarks))
	var mu sync.Mutex
	var up time.Time // the new process registered
	rt := newFakeRT(func(pane string, _ int) Inspection {
		if pane != "p-new" {
			return Inspection{Gone: true}
		}
		mu.Lock()
		defer mu.Unlock()
		in := readyIn()
		in.PIDs, in.Starts = []int{testPID + 1}, map[int]uint64{testPID + 1: testStart}
		in.Ready = time.Since(up) > 300*time.Millisecond // its client starts: older than EscalateAfter
		return in
	})
	cfg := fastConfig()
	cfg.EscalateAfter = 50 * time.Millisecond
	calls := make(chan string, 10)
	cfg.ParkStop = func(context.Context, string, string, bus.Park) ParkStop { return ParkStop{Wait: "x"} }
	cfg.ParkWake = func(_ context.Context, token, role string, p bus.Park, old bus.AgentSnapshot) ParkWake {
		calls <- role + " " + p.Session + " " + old.Pane
		time.Sleep(200 * time.Millisecond) // the proof: several passes
		if _, err := b.Status(ctx, "coder", "idle", "", bus.AgentIdent{Pane: "p-new", PID: testPID + 1, PIDStart: testStart}); err != nil {
			t.Error(err)
		}
		mu.Lock()
		up = time.Now()
		mu.Unlock()
		return ParkWake{Woken: true}
	}
	run := start(t, b, rt, cfg)
	time.Sleep(150 * time.Millisecond)
	if len(calls) != 0 || len(rt.Prompts()) != 0 {
		t.Fatalf("woken with nothing waiting: %d relaunches, %d prompts", len(calls), len(rt.Prompts()))
	}
	send(t, b, "coder", "build it")
	waitForRun(t, run, cfg.Log.(*syncBuf), 5*time.Second, "the wake line in the new terminal", func() bool { return len(rt.Prompts()) > 0 })
	if p := rt.Prompts(); p[0].Pane != "p-new" {
		t.Fatalf("typed in %s", p[0].Pane)
	}
	if n := len(calls); n != 1 {
		t.Fatalf("%d relaunches", n)
	}
	if got := <-calls; got != "coder session-0001 p-old" {
		t.Fatalf("relaunched %q", got)
	}
	waitFor(t, 3*time.Second, "the record of a role that runs again dropped", func() bool {
		return !r.HExists(ctx, bus.ParkKey(b.Project()), "coder").Val()
	})
	for _, m := range entries(t, r, b, "cmd") {
		if m.Values["target"] == "master" {
			t.Fatalf("master told: %v", m.Values)
		}
	}
}

// A wake that starts nothing is not tried at every pass, types nothing and
// escalates nothing: the obligation waits.
func TestRunParkWakeWaits(t *testing.T) {
	b, r := dialRun(t)
	ctx := context.Background()
	register(t, b, "coder", "p-old")
	r.HSet(ctx, bus.ParkKey(b.Project()), "coder", parkRecord(testPID, testStart, parkedMarks))
	send(t, b, "coder", "build it")
	rt := newFakeRT(alwaysReady)
	cfg := fastConfig()
	cfg.EscalateAfter = 50 * time.Millisecond
	calls := make(chan bool, 100)
	cfg.ParkWake = func(context.Context, string, string, bus.Park, bus.AgentSnapshot) ParkWake {
		calls <- true
		return ParkWake{Wait: "budget"}
	}
	start(t, b, rt, cfg)
	time.Sleep(500 * time.Millisecond)
	if len(calls) != 1 || len(rt.Prompts()) != 0 {
		t.Fatalf("%d tries, %d prompts", len(calls), len(rt.Prompts()))
	}
	if w, _ := wakeOf(t, b, "coder"); w.Escalated != "" {
		t.Fatalf("escalated: %+v", w)
	}
}

// Paused, nothing is relaunched.
func TestRunParkedAgentNotWokenWhilePaused(t *testing.T) {
	b, r := dialRun(t)
	ctx := context.Background()
	register(t, b, "coder", "p-old")
	r.HSet(ctx, bus.ParkKey(b.Project()), "coder", parkRecord(testPID, testStart, parkedMarks))
	if _, err := b.SetPause(ctx, "charlie", "master", "", time.Now().Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	send(t, b, "coder", "build it")
	cfg := fastConfig()
	calls := make(chan bool, 100)
	cfg.ParkWake = func(context.Context, string, string, bus.Park, bus.AgentSnapshot) ParkWake {
		calls <- true
		return ParkWake{Wait: "x"}
	}
	start(t, b, newFakeRT(alwaysReady), cfg)
	time.Sleep(300 * time.Millisecond)
	if len(calls) != 0 {
		t.Fatal("relaunched while paused")
	}
}

// The park pass keeps the record of a role that runs again while its
// relaunch's intent is held (its proof is not read yet), and one whose
// process is still the parked one.
func TestParkPassKeepsARecordInFlight(t *testing.T) {
	w := newPopWorld(t, "boot")
	ctx := context.Background()
	key := bus.ParkKey(w.b.Project())
	w.l.cfg.ParkStop = func(context.Context, string, string, bus.Park) ParkStop { return ParkStop{Wait: "x"} }
	pass := func() bool {
		snaps, _ := w.b.Agents(ctx)
		if err := w.l.parkPass(ctx, snaps); err != nil {
			t.Fatal(err)
		}
		return w.r.HExists(ctx, key, "security").Val()
	}
	w.r.HSet(ctx, key, "security", parkRecord(testPID, testStart, parkedMarks))
	if !pass() {
		t.Fatal("dropped the record of the parked process")
	}
	w.r.HSet(ctx, key, "security", parkRecord(testPID+7, testStart, parkedMarks))
	w.r.Set(ctx, bus.SwapKey(w.b.Project(), "security"), `{"kind":"self-repair","nonce":"n"}`, 0)
	if !pass() {
		t.Fatal("dropped under a relaunch not ended")
	}
	w.r.Del(ctx, bus.SwapKey(w.b.Project(), "security"))
	if pass() {
		t.Fatal("kept the record of a role that runs again")
	}
}

// A pass that read the old registration before the relaunch ended does not
// relaunch it again; the new process, parked in its turn, is relaunched.
func TestParkWakeNotOnAStaleRead(t *testing.T) {
	w := newPopWorld(t, "boot")
	calls := 0
	w.l.cfg.ParkWake = func(context.Context, string, string, bus.Park, bus.AgentSnapshot) ParkWake {
		calls++
		return ParkWake{Woken: true}
	}
	wake := func(pid int, at int64) {
		w.l.parkWake(context.Background(), &step{agent: "security", park: &bus.Park{At: at}, snap: &bus.AgentSnapshot{PID: pid, PIDStart: testStart}}, Decision{Action: ActRelaunch})
		w.l.bg.Wait()
	}
	wake(testPID, 7)
	wake(testPID, 7)
	if calls != 1 {
		t.Fatalf("%d relaunches of one registration", calls)
	}
	if wake(testPID+1, 8); calls != 2 {
		t.Fatal("the new process, parked again, is not relaunched")
	}
	if wake(testPID+1, 9); calls != 3 { // proved late, it kept its registration
		t.Fatal("a process that parks twice is not relaunched")
	}
}

// A relaunch that failed its proof leaves a live process on the wrong session:
// the next passes keep the park, type nothing there and escalate nothing. A
// process started by hand in another terminal ends the park, and is woken.
func TestRunUnprovedReplacementIsNotWoken(t *testing.T) {
	b, r := dialRun(t)
	ctx := context.Background()
	register(t, b, "coder", "p-old")
	r.HSet(ctx, bus.ParkKey(b.Project()), "coder", parkRecord(testPID, testStart, parkedMarks))
	rt := newFakeRT(func(pane string, _ int) Inspection {
		in := readyIn()
		pid := testPID + 1
		if pane == "p-hand" {
			pid++
		}
		in.PIDs, in.Starts = []int{pid}, map[int]uint64{pid: testStart}
		return in
	})
	cfg := fastConfig()
	cfg.EscalateAfter = 50 * time.Millisecond
	cfg.ParkStop = func(context.Context, string, string, bus.Park) ParkStop { return ParkStop{Wait: "x"} }
	failed := make(chan bool, 10)
	var failing atomic.Bool // the broker loses the reads of the park record
	r.AddHook(failingHGet{bus.ParkKey(b.Project()), &failing})
	cfg.ParkWake = func(_ context.Context, token, role string, p bus.Park, _ bus.AgentSnapshot) ParkWake {
		ev := bus.SwapEvent{Role: role, By: "dispatch", Episode: bus.ParkWakeEpisode(p.At, time.Now())}
		if err := b.BeginParkWake(ctx, token, role, "n", ev); err != nil {
			t.Error(err)
		}
		if err := b.FencedParkTry(ctx, token, role, p, "", "p-new"); err != nil {
			t.Error(err)
		}
		if _, err := b.Status(ctx, role, "idle", "", bus.AgentIdent{Pane: "p-new", PID: testPID + 1, PIDStart: testStart, Session: "session-0002"}); err != nil {
			t.Error(err)
		}
		ev.Event, ev.NewPane = bus.SwapFailed, "p-new"
		if err := b.FinishSelfRepair(ctx, token, "n", ev); err != nil {
			t.Error(err)
		}
		for i := 0; i < 1100; i++ { // the failure leaves the ledger's window; the park does not
			if err := b.LogSwap(ctx, bus.SwapEvent{Role: "docs", Event: bus.SwapWarning}); err != nil {
				t.Error(err)
			}
		}
		failing.Store(true)
		failed <- true
		return ParkWake{Failed: "no proof"}
	}
	start(t, b, rt, cfg)
	send(t, b, "coder", "build it")
	select {
	case <-failed:
	case <-time.After(30 * time.Second): // 1,100 entries, one by one, on a busy machine
		t.Fatal("never relaunched")
	}
	time.Sleep(300 * time.Millisecond)
	if n := len(rt.Prompts()); n != 0 {
		t.Fatalf("%d prompts while the record could not be read", n)
	}
	failing.Store(false)
	time.Sleep(300 * time.Millisecond)
	if n := len(rt.Prompts()); n != 0 || !r.HExists(ctx, bus.ParkKey(b.Project()), "coder").Val() {
		t.Fatalf("%d prompts, park kept %v", n, r.HExists(ctx, bus.ParkKey(b.Project()), "coder").Val())
	}
	if w, _ := wakeOf(t, b, "coder"); w.Escalated != "" {
		t.Fatalf("escalated: %+v", w)
	}
	if _, err := b.Status(ctx, "coder", "idle", "", bus.AgentIdent{Pane: "p-hand", PID: testPID + 2, PIDStart: testStart, Session: "session-0003"}); err != nil {
		t.Fatal(err)
	}
	waitFor(t, 3*time.Second, "the wake of one started by hand", func() bool { return len(rt.Prompts()) > 0 })
	if p := rt.Prompts()[0].Pane; p != "p-hand" || r.HExists(ctx, bus.ParkKey(b.Project()), "coder").Val() {
		t.Fatalf("typed in %s, park kept", p)
	}
}

// failingHGet fails every HGET of key while on is set.
type failingHGet struct {
	key string
	on  *atomic.Bool
}

func (h failingHGet) DialHook(next redis.DialHook) redis.DialHook { return next }
func (h failingHGet) ProcessPipelineHook(next redis.ProcessPipelineHook) redis.ProcessPipelineHook {
	return next
}
func (h failingHGet) ProcessHook(next redis.ProcessHook) redis.ProcessHook {
	return func(ctx context.Context, cmd redis.Cmder) error {
		if a := cmd.Args(); h.on.Load() && cmd.Name() == "hget" && a[1] == h.key {
			err := errors.New("broker away")
			cmd.SetErr(err)
			return err
		}
		return next(ctx, cmd)
	}
}

// A park record that is not JSON says nothing, now or later: what lands for
// the agent is judged as for any, never held for ever.
func TestRunCorruptParkRecordWakes(t *testing.T) {
	b, r := dialRun(t)
	register(t, b, "coder", "p-coder")
	r.HSet(context.Background(), bus.ParkKey(b.Project()), "coder", "{not json")
	send(t, b, "coder", "build it")
	rt := newFakeRT(alwaysReady)
	cfg := fastConfig()
	cfg.ParkWake = func(context.Context, string, string, bus.Park, bus.AgentSnapshot) ParkWake {
		t.Error("relaunched on a record nobody can read")
		return ParkWake{Wait: "x"}
	}
	start(t, b, rt, cfg)
	waitFor(t, 3*time.Second, "a wake past a corrupt record", func() bool { return len(rt.Prompts()) == 1 })
}
