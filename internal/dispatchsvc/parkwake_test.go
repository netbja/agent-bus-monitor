package dispatchsvc

import (
	"context"
	"errors"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/netbja/agent-bus-monitor/bus"
	"github.com/netbja/agent-bus-monitor/dispatch"
	"github.com/netbja/agent-bus-monitor/internal/bustest"
	"github.com/netbja/agent-bus-monitor/relaunch"
	"github.com/netbja/agent-bus-monitor/rolecfg"
	"github.com/netbja/agent-bus-monitor/selfrepair"
	"github.com/netbja/agent-bus-monitor/termhost"
	"github.com/redis/go-redis/v9"
)

// wakeWorld is a parked coder (process 102, gone) on a disposable broker, its
// lease held as "tok"; the holder is a fake whose start registers coder's new
// process, unless onStart says otherwise.
type wakeWorld struct {
	t       *testing.T
	b       *bus.Bus
	r       *redis.Client
	w       *parkWaker
	park    bus.Park
	old     bus.AgentSnapshot
	terms   []termhost.Term
	silent  []termhost.SilentHolder
	starts  []termhost.Spec
	session string // the session the new process proves
	onLook  func()
	onStart func() error
	startID termhost.TermID // what a start by onStart returns
}

func (w *wakeWorld) Look(context.Context) (termhost.Look, error) {
	if w.onLook != nil {
		w.onLook()
	}
	return termhost.Look{Terms: w.terms, Answered: 1, Silent: w.silent}, nil
}

func (w *wakeWorld) Start(_ context.Context, s termhost.Spec) (termhost.Term, error) {
	w.starts = append(w.starts, s)
	if w.onStart != nil {
		return termhost.Term{ID: w.startID}, w.onStart()
	}
	w.register(202, 77, "k/t9", w.session)
	return termhost.Term{ID: "k/t9"}, nil
}

func (w *wakeWorld) register(pid int, start uint64, pane, session string) {
	w.t.Helper()
	if _, err := w.b.Status(context.Background(), "coder", "idle", "", bus.AgentIdent{Pane: pane, PID: pid, PIDStart: start,
		Client: "claude-code", Provider: "anthropic", Session: session}); err != nil {
		w.t.Fatal(err)
	}
}

func newWakeWorld(t *testing.T) *wakeWorld {
	t.Helper()
	b := notifyBus(t) // holds the lease as "tok"
	r, err := bustest.Connect("")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { r.Close() })
	w := &wakeWorld{t: t, b: b, r: r, session: srSession}
	w.register(102, 99, "k/t2", srSession)
	w.set(bus.ResumeKey(b.Project()), `{"session":"`+srSession+`","profile":"","client":"claude-code"}`)
	w.set(bus.ParkKey(b.Project()), `{"session":"`+srSession+`","profile":"","client":"claude-code","build":"v","report":"1-0","pid":102,"pid_start":99,"at":7,"by":"self","stopping":true,"parked":true}`)
	p, err := b.ParkOf(context.Background(), "coder")
	if err != nil || p == nil {
		t.Fatalf("park %v %v", p, err)
	}
	snaps, _ := b.Agents(context.Background())
	w.park, w.old = *p, snaps["coder"]
	w.w = &parkWaker{b: b, host: w, master: func() string { return "master" },
		manifest:  func() (*rolecfg.Manifest, error) { return srManifest, nil },
		budget:    func() (time.Duration, int) { return 30 * time.Minute, 3 },
		procStart: srProcs(map[int]uint64{202: 77}), proofTries: 3, sleep: func(time.Duration) {}}
	return w
}

func (w *wakeWorld) set(key, v string) {
	w.t.Helper()
	if err := w.r.HSet(context.Background(), key, "coder", v).Err(); err != nil {
		w.t.Fatal(err)
	}
}

func (w *wakeWorld) wake() dispatch.ParkWake {
	return w.w.wake(context.Background(), "tok", "coder", w.park, w.old)
}

func (w *wakeWorld) parked() bool {
	w.t.Helper()
	p, err := w.b.ParkOf(context.Background(), "coder")
	if err != nil {
		w.t.Fatal(err)
	}
	return p != nil && p.Parked
}

func (w *wakeWorld) toMaster() []string {
	return (&actWorld{t: w.t, b: w.b}).toMaster()
}

func (w *wakeWorld) ledger() []string {
	return (&actWorld{t: w.t, b: w.b}).ledger()
}

func (w *wakeWorld) intent() bool {
	held, err := w.b.Swapping(context.Background(), "coder")
	if err != nil {
		w.t.Fatal(err)
	}
	return held
}

// §5.2 and §5.3: a parked agent is relaunched on its session, in a terminal
// its holder starts only when no other has the role; the proof drops the
// record and ends the intent. A wake that works spends no budget: an agent may
// park and wake all day.
func TestParkWakeRelaunches(t *testing.T) {
	w := newWakeWorld(t)
	if r := w.wake(); !r.Woken || !strings.Contains(r.Detail, "pid 202 in k/t9") {
		t.Fatalf("wake %+v", r)
	}
	if len(w.starts) != 1 || w.starts[0] != (termhost.Spec{Project: w.b.Project(), Name: "coder", ResumeSession: srSession, Sole: true}) {
		t.Fatalf("starts %+v", w.starts)
	}
	if w.parked() || w.intent() {
		t.Fatalf("parked %v, intent %v after the proof", w.parked(), w.intent())
	}
	if got := strings.Join(w.ledger(), " "); got != "begin relaunched" {
		t.Fatalf("ledger %q", got)
	}
	if got := w.toMaster(); len(got) != 0 {
		t.Fatalf("master told of a wake that worked: %q", got)
	}
	past, err := w.b.SelfRepairPast(context.Background())
	if err != nil || len(past["coder"].Attempts) != 0 {
		t.Fatalf("attempts %v %v: a wake that worked is no repair", past["coder"].Attempts, err)
	}
}

// The recorded profile: one the local manifest does not allow the role is
// never started, whatever the broker says.
func TestParkWakeTakesTheManifestsProfile(t *testing.T) {
	w := newWakeWorld(t)
	w.set(bus.ResumeKey(w.b.Project()), `{"session":"`+srSession+`","profile":"evil","client":"claude-code"}`)
	w.wake()
	for _, s := range w.starts {
		if s.Profile == "evil" {
			t.Fatalf("started on a profile only the broker names: %+v", s)
		}
	}
}

// §5.1: a hold leaves the obligation waiting: nothing started, nothing
// written, the record kept; and each one is read again right before the start.
func TestParkWakeHolds(t *testing.T) {
	ctx := context.Background()
	holds := []struct {
		name, want string
		set        func(w *wakeWorld)
	}{
		{"paused", "paused", func(w *wakeWorld) {
			if _, err := w.b.SetPause(ctx, "charlie", "master", "", time.Now().Add(time.Hour)); err != nil {
				w.t.Fatal(err)
			}
		}},
		{"suspended", "suspended", func(w *wakeWorld) {
			if _, _, _, err := w.b.Suspend(ctx, bus.SuspendSpec{By: "charlie", Notify: "master"}); err != nil {
				w.t.Fatal(err)
			}
		}},
		{"quota", "quota held: anthropic", func(w *wakeWorld) { w.r.HSet(ctx, bus.QuotaKey(w.b.Project()), "hold:anthropic", "1") }},
		{"login", "login held", func(w *wakeWorld) { w.r.HSet(ctx, bus.QuotaKey(w.b.Project()), bus.LoginHoldField("coder"), "1") }},
	}
	for _, h := range holds {
		t.Run(h.name, func(t *testing.T) {
			w := newWakeWorld(t)
			h.set(w)
			if r := w.wake(); r.Woken || r.Failed != "" || !strings.Contains(r.Wait, h.want) {
				t.Fatalf("wake %+v, want a wait on %q", r, h.want)
			}
			if len(w.starts) != 0 || len(w.ledger()) != 0 || !w.parked() {
				t.Fatalf("starts %v ledger %v parked %v", w.starts, w.ledger(), w.parked())
			}
		})
		t.Run(h.name+"-since-the-begin", func(t *testing.T) {
			w := newWakeWorld(t)
			looks := 0
			w.onLook = func() { // the second look is the start's own, after the begin
				if looks++; looks == 2 {
					h.set(w)
				}
			}
			if r := w.wake(); r.Failed != "" || !strings.Contains(r.Wait, h.want) {
				t.Fatalf("wake %+v, want a wait on %q", r, h.want)
			}
			if len(w.starts) != 0 || !w.parked() || w.intent() || len(w.toMaster()) != 0 {
				t.Fatalf("starts %v parked %v intent %v master %q", w.starts, w.parked(), w.intent(), w.toMaster())
			}
			if past, _ := w.b.SelfRepairPast(ctx); len(past["coder"].Attempts) != 0 {
				t.Fatal("a hold spent the budget")
			}
		})
	}
}

// A role live on any holder, a holder that gives no answer, or another
// operation's intent: nothing started, no failure.
func TestParkWakeNeverNextToAnother(t *testing.T) {
	ctx := context.Background()
	for name, set := range map[string]func(w *wakeWorld){
		"live":   func(w *wakeWorld) { w.terms = []termhost.Term{{ID: "k/t5", Name: "coder", Alive: true}} },
		"silent": func(w *wakeWorld) { w.silent = []termhost.SilentHolder{{Socket: "/run/h.sock", Why: "no key"}} },
		"intent": func(w *wakeWorld) {
			if err := w.b.BeginSwap(ctx, "coder", bus.SwapIntent{By: "master"}, bus.SwapEvent{By: "master"}); err != nil {
				w.t.Fatal(err)
			}
		},
		"lease": func(w *wakeWorld) { w.r.Set(ctx, bus.DispatchKey(w.b.Project()), "another", 0) },
	} {
		t.Run(name, func(t *testing.T) {
			w := newWakeWorld(t)
			set(w)
			if r := w.wake(); r.Wait == "" || r.Woken || r.Failed != "" {
				t.Fatalf("wake %+v", r)
			}
			if len(w.starts) != 0 || !w.parked() || len(w.toMaster()) != 0 {
				t.Fatalf("starts %v parked %v master %q", w.starts, w.parked(), w.toMaster())
			}
			if (name == "live" || name == "silent") && len(w.ledger()) != 0 { // a holder away for an hour: no entry a minute
				t.Fatalf("a wake that cannot start wrote %v", w.ledger())
			}
		})
	}
}

// §5.4: no proof keeps the record, tells master once with the line that brings
// the agent back, and counts: no try inside the spacing, three in a day at
// most. A start on another session is no proof.
func TestParkWakeFailedProof(t *testing.T) {
	for name, set := range map[string]func(w *wakeWorld){
		"nothing registered": func(w *wakeWorld) { w.onStart = func() error { return nil } },
		"start error":        func(w *wakeWorld) { w.onStart = func() error { return errors.New("no pty") } },
		"another session":    func(w *wakeWorld) { w.session = "58b5f18b-aaaa-bbbb-cccc-000000000002" },
		"no session":         func(w *wakeWorld) { w.session = "" },
	} {
		t.Run(name, func(t *testing.T) {
			w := newWakeWorld(t)
			set(w)
			if r := w.wake(); r.Failed == "" || r.Woken {
				t.Fatalf("wake %+v", r)
			}
			if !w.parked() || w.intent() {
				t.Fatalf("parked %v intent %v", w.parked(), w.intent())
			}
			if registered := name == "another session" || name == "no session"; registered != w.unproved() {
				t.Fatalf("the next pass judges the replacement unproved %v", w.unproved())
			}
			got := w.toMaster()
			if (name == "another session" || name == "no session") != strings.Contains(strings.Join(got, ""), "agentbus --project "+w.b.Project()+" retire coder") {
				t.Fatalf("the terminal to close first: %q", got)
			}
			if len(got) != 1 || !strings.Contains(got[0], "could not relaunch coder") || !strings.Contains(got[0], "tries again") ||
				!strings.Contains(got[0], "agentbus --project "+w.b.Project()+" pop coder --resume "+srSession) {
				t.Fatalf("master %q", got)
			}
			if r := w.wake(); !strings.Contains(r.Wait, "budget: next relaunch after") || len(w.starts) != 1 {
				t.Fatalf("a second try at once: %+v, %d starts", r, len(w.starts))
			}
			w.w.budget = func() (time.Duration, int) { return 0, 3 } // the spacing past
			w.wake()
			w.wake()
			if r := w.wake(); !strings.Contains(r.Wait, "budget: 3 relaunches in 24 h") || len(w.starts) != 3 {
				t.Fatalf("a fourth try: %+v, %d starts", r, len(w.starts))
			}
			if got := w.toMaster(); len(got) != 1 {
				t.Fatalf("master told %d times for one park", len(got))
			}
		})
	}
}

// The budget is self-repair's: its own relaunches count, and so does a marked
// crash loop.
func TestParkWakeSharesTheBudget(t *testing.T) {
	ctx := context.Background()
	w := newWakeWorld(t)
	if err := w.b.BeginSelfRepair(ctx, "tok", "coder", "n1", bus.SwapEvent{By: "dispatch"}); err != nil {
		t.Fatal(err)
	}
	if err := w.b.EndSelfRepair(ctx, "tok", "coder", "n1"); err != nil {
		t.Fatal(err)
	}
	if r := w.wake(); !strings.Contains(r.Wait, "budget: next relaunch after") {
		t.Fatalf("wake %+v", r)
	}
	w.w.budget = func() (time.Duration, int) { return 0, 0 }
	if _, err := w.b.MarkCrashLoop(ctx, "tok", "coder"); err != nil {
		t.Fatal(err)
	}
	if r := w.wake(); !strings.Contains(r.Wait, "crash loop") || len(w.starts) != 0 {
		t.Fatalf("wake %+v", r)
	}
}

// A message that could not be written (master being swapped) is written by a
// later try, budget or not, with the ledger's reason.
func TestParkWakeTellsMasterLater(t *testing.T) {
	ctx := context.Background()
	w := newWakeWorld(t)
	w.onStart = func() error { return errors.New("no pty") }
	if err := w.b.BeginSwap(ctx, "master", bus.SwapIntent{By: "charlie"}, bus.SwapEvent{By: "charlie"}); err != nil {
		t.Fatal(err)
	}
	if r := w.wake(); r.Failed == "" || len(w.toMaster()) != 0 {
		t.Fatalf("wake %+v, master %q", r, w.toMaster())
	}
	w.r.Del(ctx, bus.SwapKey(w.b.Project(), "master"))
	w.wake()
	if got := w.toMaster(); len(got) != 1 || !strings.Contains(got[0], "no pty") || len(w.starts) != 1 {
		t.Fatalf("master %q, %d starts", got, len(w.starts))
	}
}

// A park whose resume record is another session's, or names none that
// resumes, starts nothing: master is told once, and that nothing is retried.
// What an agent wrote in the record never reaches the command line as is.
func TestParkWakeUnusableRecord(t *testing.T) {
	w := newWakeWorld(t)
	w.park.Session, w.park.Profile = "x; rm -rf ~", "a b;c"
	for i := 0; i < 2; i++ {
		if r := w.wake(); !strings.Contains(r.Wait, "not relaunched: ") {
			t.Fatalf("wake %+v", r)
		}
	}
	got := w.toMaster()
	if len(got) != 1 || !strings.Contains(got[0], "does not try again") || strings.Contains(got[0], ";") {
		t.Fatalf("master %q", got)
	}
	if len(w.starts) != 0 || len(w.ledger()) != 0 {
		t.Fatalf("starts %v ledger %v", w.starts, w.ledger())
	}
}

// A dispatcher that stops before the proof counts no failure and tells
// nobody: the next one judges again.
func TestParkWakeStoppedBeforeTheProof(t *testing.T) {
	w := newWakeWorld(t)
	ctx, cancel := context.WithCancel(context.Background())
	w.onStart = func() error { cancel(); return nil }
	if r := w.w.wake(ctx, "tok", "coder", w.park, w.old); !strings.Contains(r.Wait, "stopped before the proof") {
		t.Fatalf("wake %+v", r)
	}
	past, _ := w.b.SelfRepairPast(context.Background())
	if w.intent() || !w.parked() || len(w.toMaster()) != 0 || len(past["coder"].Attempts) != 0 {
		t.Fatalf("intent %v parked %v master %q attempts %v", w.intent(), w.parked(), w.toMaster(), past["coder"].Attempts)
	}
}

func TestServiceParkWakeNeedsAHolder(t *testing.T) {
	if serviceParkWake(nil, func(string) string { return "" }, nil, nil) != nil {
		t.Fatal("a wake with no holder")
	}
}

// §4.1: self-repair leaves a parked role alone, required or not; one whose
// record cannot be read too. Its park over, its death is repaired as any.
func TestSelfRepairLeavesAParkedRole(t *testing.T) {
	c, _ := srChore(map[int]uint64{101: 99, 103: 99})
	var f selfrepair.Facts
	pass := func(parked bool) selfrepair.Decision {
		for i := 0; i < 5; i++ {
			r := srReads(srT0.Add(time.Duration(i) * 20 * time.Second))
			r.Parked = map[string]bool{"coder": parked}
			f = c.facts(r)
		}
		for _, d := range selfrepair.Decide(f) {
			if d.Agent == "coder" {
				return d
			}
		}
		t.Fatal("coder not judged")
		return selfrepair.Decision{}
	}
	if d := pass(true); d.Kind != selfrepair.KindSkip || d.Act || !strings.Contains(d.Reason, "parked") {
		t.Fatalf("parked: %+v", d)
	}
	if d := pass(false); d.Kind != selfrepair.KindRelaunch {
		t.Fatalf("not parked: %+v", d)
	}
}

// A required role that parked does not keep a reboot's record for ever.
func TestEndRebootPastAParkedRole(t *testing.T) {
	b := notifyBus(t)
	ctx := context.Background()
	c := &selfRepairChore{b: b}
	r := selfRepairReads{Boot: "boot-1", Reboot: &bus.RebootRecord{Boot: "boot-1"}}
	f := selfrepair.Facts{Agents: []selfrepair.Agent{{Name: "coder", Required: true, Life: relaunch.LifeDead}}}
	raw, err := bustest.Connect("")
	if err != nil {
		t.Fatal(err)
	}
	defer raw.Close()
	kept := func() bool {
		if err := c.endReboot(ctx, "tok", r, f); err != nil {
			t.Fatal(err)
		}
		return raw.Exists(ctx, bus.RebootKey(b.Project())).Val() == 1
	}
	raw.Set(ctx, bus.RebootKey(b.Project()), `{"boot":"boot-1","verdict":"restarting"}`, 0)
	if !kept() {
		t.Fatal("ended with a required role dead")
	}
	f.Agents[0].Parked = true
	if kept() {
		t.Fatal("a parked role keeps the reboot's record")
	}
}

// readSelfRepair reads the parked roles: a record of the registration, and
// one nobody can read (fail closed); not one of another process.
func TestReadSelfRepairParked(t *testing.T) {
	w := newWakeWorld(t)
	parked := func() bool {
		snaps, _ := w.b.Agents(context.Background())
		out, err := parkedRoles(context.Background(), w.b, snaps)
		if err != nil {
			t.Fatal(err)
		}
		return out["coder"]
	}
	if !parked() {
		t.Fatal("a parked role not read")
	}
	w.set(bus.ParkKey(w.b.Project()), "{not json")
	if !parked() {
		t.Fatal("an unreadable record reads as not parked")
	}
	w.set(bus.ParkKey(w.b.Project()), `{"pid":`+strconv.Itoa(5)+`,"pid_start":5,"at":7,"stopping":true,"parked":true}`)
	if parked() {
		t.Fatal("another process's record parks this one")
	}
}

// unproved is what the dispatcher's next pass reads of the registration.
func (w *wakeWorld) unproved() bool {
	w.t.Helper()
	snaps, err := w.b.Agents(context.Background())
	if err != nil {
		w.t.Fatal(err)
	}
	p, err := w.b.ParkOf(context.Background(), "coder")
	if err != nil || p == nil {
		w.t.Fatalf("park %v (%v)", p, err)
	}
	u, err := w.b.ParkUnproved(context.Background(), "coder", *p, snaps["coder"])
	if err != nil {
		w.t.Fatal(err)
	}
	return u
}

// A replacement that names its session only after its proof was given up: the
// next try proves it, starts nothing and spends no budget. Until then its live
// terminal is never doubled.
func TestParkWakeProvesALateReplacement(t *testing.T) {
	w := newWakeWorld(t)
	w.session = ""
	w.wake()
	next := func() dispatch.ParkWake {
		snaps, _ := w.b.Agents(context.Background())
		w.old = snaps["coder"]
		return w.wake()
	}
	w.w.budget = func() (time.Duration, int) { return 0, 0 }
	w.terms = []termhost.Term{{ID: "k/t9", Project: w.b.Project(), Name: "coder", Alive: true}}
	if r := next(); !strings.Contains(r.Wait, "already runs") || len(w.starts) != 1 || !w.parked() {
		t.Fatalf("with no session: %+v, %d starts, parked %v", r, len(w.starts), w.parked())
	}
	w.register(202, 77, "k/t9", srSession)
	if r := next(); !r.Woken || len(w.starts) != 1 || w.parked() {
		t.Fatalf("proved late: %+v, %d starts, parked %v", r, len(w.starts), w.parked())
	}
}

// The dispatcher stopped before the proof: a replacement on another session
// stays unproved for the next dispatcher.
func TestParkWakeStoppedLeavesAnUnprovedReplacement(t *testing.T) {
	w := newWakeWorld(t)
	ctx, cancel := context.WithCancel(context.Background())
	w.startID = "k/t9"
	w.onStart = func() error { cancel(); return nil }
	w.w.wake(ctx, "tok", "coder", w.park, w.old)
	w.register(202, 77, "k/t9", "58b5f18b-aaaa-bbbb-cccc-000000000002")
	if !w.unproved() {
		t.Fatal("taken for a role that came back")
	}
}

// Self-repair leaves an unproved replacement to the park's own relaunch.
func TestSelfRepairLeavesAnUnprovedReplacement(t *testing.T) {
	w := newWakeWorld(t)
	w.session = "58b5f18b-aaaa-bbbb-cccc-000000000002"
	w.wake()
	snaps, _ := w.b.Agents(context.Background())
	if out, err := parkedRoles(context.Background(), w.b, snaps); err != nil || !out["coder"] {
		t.Fatalf("parked %v (%v)", out, err)
	}
}

// A park on another valid session than the resume record's: master is told of
// the mismatch, and neither session is recommended.
func TestParkWakeMismatchNamesNoSession(t *testing.T) {
	w := newWakeWorld(t)
	w.park.Session = "58b5f18b-aaaa-bbbb-cccc-000000000002"
	w.wake()
	got := w.toMaster()
	if len(got) != 1 || !strings.Contains(got[0], "not of the session it parked") || strings.Contains(got[0], w.park.Session) ||
		strings.Contains(got[0], srSession) || strings.Contains(got[0], "pop coder") {
		t.Fatalf("master %q", got)
	}
}

// A wait that no hold explains reaches master, once per park: at once for a
// budget spent before this park, at the second try for what may pass by itself.
func TestParkWakeStuckTellsMaster(t *testing.T) {
	ctx := context.Background()
	spend := func(w *wakeWorld) {
		if err := w.b.BeginSelfRepair(ctx, "tok", "coder", "n1", bus.SwapEvent{By: "dispatch"}); err != nil {
			w.t.Fatal(err)
		}
		if err := w.b.EndSelfRepair(ctx, "tok", "coder", "n1"); err != nil {
			w.t.Fatal(err)
		}
	}
	for name, c := range map[string]struct {
		set    func(w *wakeWorld)
		why    string
		first  int // messages after the first try
		resume bool
	}{
		"crash loop": {func(w *wakeWorld) {
			if _, err := w.b.MarkCrashLoop(ctx, "tok", "coder"); err != nil {
				t.Fatal(err)
			}
		}, "self-repair reset coder", 1, true},
		"day's budget": {func(w *wakeWorld) {
			spend(w)
			w.w.budget = func() (time.Duration, int) { return 0, 1 }
		}, "1 relaunches in 24 h", 1, true},
		"spacing": {spend, "next relaunch after", 1, true},
		"manifest": {func(w *wakeWorld) {
			w.w.manifest = func() (*rolecfg.Manifest, error) { return nil, errors.New("bad toml") }
		}, "bad toml", 0, false},
		"silent holder": {func(w *wakeWorld) { w.silent = []termhost.SilentHolder{{Key: "k"}} }, "", 0, true},
	} {
		t.Run(name, func(t *testing.T) {
			w := newWakeWorld(t)
			c.set(w)
			for i, want := range []int{c.first, 1, 1} {
				if r := w.wake(); r.Wait == "" {
					t.Fatalf("wake %+v", r)
				}
				if got := w.toMaster(); len(got) != want {
					t.Fatalf("try %d: master %q, want %d", i+1, got, want)
				}
			}
			got := w.toMaster()[0]
			if !strings.Contains(got, c.why) || strings.Contains(got, "pop coder --resume "+srSession) != c.resume {
				t.Fatalf("master %q", got)
			}
			if len(w.starts) != 0 || !w.parked() {
				t.Fatalf("%d starts, parked %v", len(w.starts), w.parked())
			}
		})
	}
}

// The holds of §5.1 end by themselves: master is never told, however many
// tries, and one between two other waits starts their count again.
func TestParkWakeHoldTellsNobody(t *testing.T) {
	ctx := context.Background()
	w := newWakeWorld(t)
	silent := []termhost.SilentHolder{{Key: "k"}}
	w.silent = silent
	w.wake()
	if _, err := w.b.SetPause(ctx, "charlie", "master", "", time.Now().Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	before := len(w.toMaster()) // the pause's own notice, if any
	for i := 0; i < 3; i++ {
		if r := w.wake(); !strings.Contains(r.Wait, "paused") {
			t.Fatalf("wake %+v", r)
		}
	}
	w.r.Del(ctx, bus.PauseKey(w.b.Project()))
	w.wake()
	if got := w.toMaster(); len(got) != before {
		t.Fatalf("master %q", got)
	}
	if w.wake(); len(w.toMaster()) != before+1 {
		t.Fatal("a second wait in a row not told")
	}
}

// The failure of an older park says nothing of this one.
func TestParkWakeOlderParksFailure(t *testing.T) {
	w := newWakeWorld(t)
	w.onStart = func() error { return errors.New("no pty") }
	w.wake()
	w.r.Del(context.Background(), bus.QuotaKey(w.b.Project()))
	before := len(w.toMaster())
	w.park.At++
	w.set(bus.ParkKey(w.b.Project()), `{"session":"`+srSession+`","profile":"","client":"claude-code","build":"v","report":"1-0","pid":102,"pid_start":99,"at":8,"by":"self","stopping":true,"parked":true}`)
	w.onStart = nil
	w.w.budget = func() (time.Duration, int) { return 0, 0 }
	if r := w.wake(); !r.Woken || len(w.toMaster()) != before {
		t.Fatalf("wake %+v, master %q", r, w.toMaster())
	}
}

// The mark a relaunch leaves on the park record: none when nothing started,
// even after an earlier relaunch, whose own mark stays; the terminal when it
// is known; else when it began.
func TestParkWakeMarksTheRecord(t *testing.T) {
	w := newWakeWorld(t)
	w.w.budget = func() (time.Duration, int) { return 0, 0 }
	tries := func() string {
		p, err := w.b.ParkOf(context.Background(), "coder")
		if err != nil || p == nil || !p.Parked || p.PIDStart != 99 {
			t.Fatalf("park %+v (%v)", p, err)
		}
		return p.Tries
	}
	seen := "" // the mark while the holder is asked
	w.onStart = func() error { seen = tries(); return errors.New("no pty") }
	w.wake()
	if !strings.HasPrefix(seen, "?") || tries() != seen {
		t.Fatalf("a start of unknown end: %q, then %q", seen, tries())
	}
	first := seen
	w.onStart = func() error { return termhost.ErrRoleLive }
	if w.wake(); tries() != first {
		t.Fatalf("nothing started: %q, want %q", tries(), first)
	}
	w.startID = "k/t9"
	w.onStart = func() error { return nil }
	if w.wake(); tries() != first+" k/t9" {
		t.Fatalf("no proof in k/t9: %q", tries())
	}
}

// A person's pop that ends while this wake looks at the holder, in a terminal
// since gone, is no start of the replacement whose own start got no answer.
func TestParkWakeOtherTerminalStartedByHand(t *testing.T) {
	ctx := context.Background()
	w := newWakeWorld(t)
	pop := func(pane string) {
		if err := w.b.LogSwap(ctx, bus.SwapEvent{Role: "coder", Event: bus.SwapRelaunched, Kind: bus.SwapKindPop, NewPane: pane}); err != nil {
			t.Fatal(err)
		}
	}
	w.onLook = func() { pop("k/old") } // before the begin, then before the start
	w.onStart = func() error {
		w.register(202, 77, "k/new", "58b5f18b-aaaa-bbbb-cccc-000000000002")
		return errors.New("no answer")
	}
	w.wake()
	if !w.unproved() {
		t.Fatal("a pop in another terminal recovers the replacement")
	}
	pop("k/new")
	if w.unproved() {
		t.Fatal("started by hand in its own terminal, still unproved")
	}
}
