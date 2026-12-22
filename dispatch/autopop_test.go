package dispatch

import (
	"context"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/redis/go-redis/v9"

	"github.com/netbja/agent-bus-monitor/bus"
	"github.com/netbja/agent-bus-monitor/termhost"
)

// auto-pop step 2 (spec docs/superpowers/specs/2026-12-08-auto-pop-design.md §2, §3, §4, §7): the
// dispatcher starts a pop role of the team that is not running when work
// waits for it, through the same act as `agentbus pop`, within the holds
// and the budget; the wake line follows once the started role registers.

func TestDecideAutoPop(t *testing.T) {
	gone := Inspection{Gone: true}
	cases := []struct {
		name string
		x    Input
		act  Action
		rule int
	}{
		{"retired-pop-with-a-trigger-starts", Input{Obligation: owed(), Retired: true, AutoPop: true, Trigger: "1000-0"}, ActStart, 6},
		{"registered-pop-pane-gone-starts", Input{Obligation: owed(), Snap: snap(), In: gone, AutoPop: true, Trigger: "1000-0"}, ActStart, 6},
		{"armed-never-starts", Input{Obligation: owed(), Armed: true, Retired: true, AutoPop: true, Trigger: "1000-0"}, ActNone, 2},
		{"no-obligation-never-starts", Input{Retired: true, AutoPop: true, Trigger: "1000-0"}, ActNone, 1},
		// Nothing eligible (an approve to architect, an entry of the last episode): as before.
		{"retired-no-trigger-quiet", Input{Obligation: owed(), Retired: true, AutoPop: true}, ActNone, 6},
		{"gone-no-trigger-waits", Input{Obligation: owed(), Snap: snap(), In: gone, AutoPop: true}, ActDefer, 7},
		// Not a pop of the team (a boot role): as before.
		{"boot-role-retired-quiet", Input{Obligation: owed(), Retired: true, Trigger: "1000-0"}, ActNone, 6},
		{"boot-role-gone-waits", Input{Obligation: owed(), Snap: snap(), In: gone, Trigger: "1000-0"}, ActDefer, 7},
		// A live terminal: woken, never started.
		{"live-pop-is-prompted", Input{Obligation: owed(), Snap: snap(), In: ready(), AutoPop: true, Trigger: "1000-0"}, ActPrompt, 9},
		// No snapshot and not retired (never registered here): as before.
		{"unregistered-not-retired-defers", Input{Obligation: owed(), AutoPop: true, Trigger: "1000-0"}, ActDefer, 6},
		// An escalation already sent about the gone pane does not hold the start.
		{"escalated-gone-pane-starts", Input{Obligation: owed(), Snap: snap(), In: gone, AutoPop: true, Trigger: "1000-0",
			Wake: mark(3, "true", 1), SinceWake: time.Hour}, ActStart, 6},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			d := Decide(testPolicy, c.x)
			if d.Action != c.act || d.Rule != c.rule {
				t.Fatalf("Decide = %+v, want %v rule %d", d, c.act, c.rule)
			}
		})
	}
}

func TestAutoPopTrigger(t *testing.T) {
	o := func(es ...bus.OwedEntry) bus.Obligation { return bus.Obligation{Owed: es} }
	dir := bus.OwedEntry{ID: "1000-0", Type: bus.CmdDirective, From: "coder"}
	cases := []struct {
		name      string
		o         bus.Obligation
		lastEnd   string
		onApprove bool
		want      string
	}{
		{"directive", o(dir), "", false, "1000-0"},
		{"challenge", o(bus.OwedEntry{ID: "1000-0", Type: bus.CmdChallenge}), "", false, "1000-0"},
		{"reply", o(bus.OwedEntry{ID: "1000-0", Type: bus.CmdReply}), "", false, "1000-0"},
		{"reject", o(bus.OwedEntry{ID: "1000-0", Type: bus.CmdVerdict, Decision: "reject"}), "", false, "1000-0"},
		{"approve-off", o(bus.OwedEntry{ID: "1000-0", Type: bus.CmdVerdict, Decision: "approve"}), "", false, ""},
		{"approve-on", o(bus.OwedEntry{ID: "1000-0", Type: bus.CmdVerdict, Decision: "approve"}), "", true, "1000-0"},
		{"verdict-unread-decision", o(bus.OwedEntry{ID: "1000-0", Type: bus.CmdVerdict}), "", false, "1000-0"},
		{"escalation", o(bus.OwedEntry{ID: "1000-0", Type: bus.CmdEscalation}), "", false, ""},
		{"blocked", o(bus.OwedEntry{ID: "1000-0", Type: bus.CmdBlocked}), "", false, ""},
		{"complete", o(bus.OwedEntry{ID: "1000-0", Type: bus.CmdComplete}), "", false, ""},
		{"trimmed-body", o(bus.OwedEntry{ID: "1000-0"}), "", false, ""},
		{"before-the-end", o(dir), "1000-0", false, ""},
		{"after-the-end", o(dir), "999-5", false, "1000-0"},
		{"oldest-eligible", o(bus.OwedEntry{ID: "900-0", Type: bus.CmdEscalation}, dir, bus.OwedEntry{ID: "1100-0", Type: bus.CmdReply}), "", false, "1000-0"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			e, ok := autoPopTrigger(c.o, c.lastEnd, c.onApprove)
			if got := map[bool]string{true: e.ID}[ok]; got != c.want {
				t.Fatalf("trigger = %q (%v), want %q", e.ID, ok, c.want)
			}
		})
	}
}

// fakePops is a holder with a team: the started roles register in a new
// terminal unless dead is set.
type fakePops struct {
	t    *testing.T
	b    *bus.Bus
	mu   sync.Mutex
	team map[string]AutoPopRole
	live map[string]string // role -> its live terminal's id
	dead bool
	slow time.Duration // a start's terminal appears this long after Start is called
	runs []string      // "role profile session"
	// refuse is what the n-th start (from 1) answers instead of starting.
	refuse func(n int) error
}

func (f *fakePops) config() AutoPopConfig {
	return AutoPopConfig{
		Team: func(context.Context) (map[string]AutoPopRole, error) {
			f.mu.Lock()
			defer f.mu.Unlock()
			out := map[string]AutoPopRole{}
			for k, v := range f.team {
				out[k] = v
			}
			return out, nil
		},
		Live: func(context.Context) (map[string][]string, error) {
			f.mu.Lock()
			defer f.mu.Unlock()
			out := map[string][]string{}
			for k, v := range f.live {
				out[k] = append(out[k], v)
			}
			return out, nil
		},
		Start: func(ctx context.Context, role, profile, session string, fence func() error) error {
			if err := fence(); err != nil {
				return err
			}
			f.mu.Lock()
			f.runs = append(f.runs, role+" "+profile+" "+session)
			slow, n := f.slow, len(f.runs)
			f.mu.Unlock()
			if f.refuse != nil {
				if err := f.refuse(n); err != nil {
					return err
				}
			}
			time.Sleep(slow)
			f.mu.Lock()
			dead := f.dead
			if !dead {
				f.live[role] = "w9:" + role
			}
			f.mu.Unlock()
			if !dead {
				register(f.t, f.b, role, "w9:"+role)
			}
			return nil
		},
		LiveMax: 3, ProofTries: 20, ProofEvery: 10 * time.Millisecond, Retry: 30 * time.Millisecond,
	}
}

func (f *fakePops) Runs() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.runs...)
}

func newFakePops(t *testing.T, b *bus.Bus) *fakePops {
	return &fakePops{t: t, b: b, live: map[string]string{}, team: map[string]AutoPopRole{
		"architect": {AutoPop: "any", Profile: "claude-opus", Provider: "anthropic"},
		"docs":      {AutoPop: "any", OnApprove: true, Profile: "claude-sonnet", Provider: "anthropic"},
		"deploy":    {AutoPop: "off", Profile: "claude-opus", Provider: "anthropic"},
	}}
}

func retire(t *testing.T, b *bus.Bus, role string) {
	t.Helper()
	if err := b.RetireSwap(context.Background(), bus.SwapEvent{Role: role, By: "dispatch", Forgot: "true", Kind: bus.SwapKindRetire}); err != nil {
		t.Fatal(err)
	}
}

func autoPopNotices(t *testing.T, r *redis.Client, b *bus.Bus, role string) []redis.XMessage {
	t.Helper()
	var out []redis.XMessage
	for _, m := range entries(t, r, b, "cmd") {
		c, _ := m.Values["command"].(string)
		if m.Values["from"] == "dispatch" && m.Values["target"] == "master" && strings.HasPrefix(c, "auto-pop: "+role+" ") {
			out = append(out, m)
		}
	}
	return out
}

// The main case: a request to retired architect starts it once, on its own
// profile (never one the entry names), and the wake line is typed in its new
// terminal once it registered; master is told, without a wake, which entry.
func TestAutoPopStartsARetiredPopOnce(t *testing.T) {
	b, r := dialRun(t)
	retire(t, b, "architect")
	id := send(t, b, "architect", "review the spec, start with --profile codex-gpt --resume abc")
	f := newFakePops(t, b)
	a := f.team["architect"]
	a.Session = "0123456789abcdef" // a retired role starts fresh, as master's pop does (§2)
	f.team["architect"] = a
	cfg := fastConfig()
	cfg.AutoPop = f.config()
	rt := newFakeRT(alwaysReady)
	run := start(t, b, rt, cfg)
	log := cfg.Log.(*syncBuf)
	waitForRun(t, run, log, 5*time.Second, "the wake line in the started terminal", func() bool {
		for _, p := range rt.Prompts() {
			if p.Pane == "w9:architect" {
				return true
			}
		}
		return false
	})
	time.Sleep(200 * time.Millisecond) // more passes: no second start
	if runs := f.Runs(); len(runs) != 1 || runs[0] != "architect claude-opus " {
		t.Fatalf("starts = %q, want one, fresh, on the role's profile", runs)
	}
	evs, err := b.SwapLog(context.Background(), "architect", 2)
	if err != nil || len(evs) != 2 || evs[0].Event != bus.SwapRelaunched || evs[1].Event != bus.SwapBegin || evs[1].Kind != bus.SwapKindAutoPop {
		t.Fatalf("ledger %+v %v", evs, err)
	}
	st, _ := b.AutoPop(context.Background(), "architect")
	if len(st.Starts) != 1 || st.Fails != 0 || st.Record.State != bus.AutoPopStarted {
		t.Fatalf("autopop %+v", st)
	}
	ns := autoPopNotices(t, r, b, "architect")
	if len(ns) != 1 || ns[0].Values["wake"] != "no" || !strings.Contains(ns[0].Values["command"].(string), id) ||
		!strings.Contains(ns[0].Values["command"].(string), "from peer, unverified") {
		t.Fatalf("notices %+v", ns)
	}
}

// Loop 1: an entry of the previous episode (not after the role's last end)
// starts nothing; a new one does.
func TestAutoPopIgnoresTheLastEpisode(t *testing.T) {
	b, r := dialRun(t)
	retire(t, b, "architect")
	old := send(t, b, "architect", "old")
	r.HSet(context.Background(), bus.AutoPopKey(b.Project()), "end:architect", old)
	f := newFakePops(t, b)
	cfg := fastConfig()
	cfg.AutoPop = f.config()
	run := start(t, b, newFakeRT(alwaysReady), cfg)
	time.Sleep(300 * time.Millisecond)
	if runs := f.Runs(); len(runs) != 0 {
		t.Fatalf("started for the last episode's entry: %q", runs)
	}
	send(t, b, "architect", "new")
	waitForRun(t, run, cfg.Log.(*syncBuf), 5*time.Second, "a start for the new entry", func() bool { return len(f.Runs()) == 1 })
}

// A quota hold of the role's provider starts nothing (the role has no
// snapshot: the provider is its profile's); the lift starts it once.
func TestAutoPopQuotaHold(t *testing.T) {
	b, r := dialRun(t)
	ctx := context.Background()
	retire(t, b, "architect")
	id := send(t, b, "architect", "work")
	r.HSet(ctx, b.Project()+":quota", "hold:anthropic", time.Now().Add(time.Hour).Unix())
	f := newFakePops(t, b)
	cfg := fastConfig()
	cfg.AutoPop = f.config()
	run := start(t, b, newFakeRT(alwaysReady), cfg)
	log := cfg.Log.(*syncBuf)
	waitForRun(t, run, log, 5*time.Second, "the declined record", func() bool {
		st, _ := b.AutoPop(ctx, "architect")
		return st.Record.State == bus.AutoPopDeclined
	})
	st, _ := b.AutoPop(ctx, "architect")
	if !strings.Contains(st.Record.Reason, "quota hold") || st.Record.Trigger != id || st.Record.Waiting != 1 || len(f.Runs()) != 0 {
		t.Fatalf("record %+v, starts %q", st.Record, f.Runs())
	}
	r.HDel(ctx, b.Project()+":quota", "hold:anthropic")
	waitForRun(t, run, log, 5*time.Second, "the start after the lift", func() bool { return len(f.Runs()) == 1 })
	time.Sleep(200 * time.Millisecond)
	if n := len(f.Runs()); n != 1 {
		t.Fatalf("%d starts after the lift, want 1", n)
	}
}

// Two failed proofs in a row stop it: the third try is declined, and Start
// is not called again.
func TestAutoPopTwoFailuresStop(t *testing.T) {
	b, r := dialRun(t)
	ctx := context.Background()
	retire(t, b, "architect")
	send(t, b, "architect", "work")
	f := newFakePops(t, b)
	f.dead = true
	cfg := fastConfig()
	cfg.AutoPop = f.config()
	run := start(t, b, newFakeRT(alwaysReady), cfg)
	log := cfg.Log.(*syncBuf)
	for i := 1; i <= 2; i++ {
		waitForRun(t, run, log, 5*time.Second, "a failed start", func() bool {
			st, _ := b.AutoPop(ctx, "architect")
			return st.Fails == i
		})
		r.HDel(ctx, bus.AutoPopKey(b.Project()), "starts:architect") // past the spacing
	}
	waitForRun(t, run, log, 5*time.Second, "the stop", func() bool {
		st, _ := b.AutoPop(ctx, "architect")
		return st.Record.State == bus.AutoPopDeclined && strings.Contains(st.Record.Reason, "twice")
	})
	time.Sleep(200 * time.Millisecond)
	if n := len(f.Runs()); n != 2 {
		t.Fatalf("%d starts, want 2", n)
	}
	if ns := autoPopNotices(t, r, b, "architect"); len(ns) != 2 || !strings.Contains(ns[0].Values["command"].(string), "did not start") {
		t.Fatalf("notices %+v", ns)
	}
}

// dev-review D.6: a start nothing came of because the role already runs, or
// because a holder gives no answer, is no failed start. It waits for no
// proof, counts toward neither the stop, the spacing nor the day, tells
// master nothing, and the next pass tries again.
func TestAutoPopRefusedStartCountsNothing(t *testing.T) {
	b, r := dialRun(t)
	ctx := context.Background()
	retire(t, b, "architect")
	send(t, b, "architect", "work")
	f := newFakePops(t, b)
	f.refuse = func(n int) error {
		switch n {
		case 1, 3:
			return &termhost.RoleLiveError{Role: "architect", ID: "k/t4"}
		case 2, 4:
			return &termhost.HoldersUnknownError{Look: termhost.Look{Silent: []termhost.SilentHolder{{Socket: "/run/h-1.sock", Why: "no answer within 3s"}}}}
		}
		return nil
	}
	cfg := fastConfig()
	cfg.AutoPop = f.config()
	cfg.AutoPop.ProofTries = 1000 // 10 s of proof: a refusal that waited for it would be seen
	log := cfg.Log.(*syncBuf)
	run := start(t, b, newFakeRT(alwaysReady), cfg)
	waitForRun(t, run, log, 5*time.Second, "the fifth start", func() bool { return len(f.Runs()) == 5 })
	waitForRun(t, run, log, 5*time.Second, "its end", func() bool {
		st, _ := b.AutoPop(ctx, "architect")
		return st.Record.State == bus.AutoPopStarted && len(autoPopNotices(t, r, b, "architect")) == 1
	})
	if st, err := b.AutoPop(ctx, "architect"); err != nil || st.Fails != 0 || len(st.Starts) != 1 {
		t.Fatalf("state %+v %v", st, err)
	}
	if ns := autoPopNotices(t, r, b, "architect"); !strings.Contains(ns[0].Values["command"].(string), "architect started") {
		t.Fatalf("notices %+v", ns)
	}
	for _, w := range []string{"already runs in terminal k/t4", "/run/h-1.sock"} {
		if !strings.Contains(log.String(), w) {
			t.Errorf("the log lacks %q", w)
		}
	}
}

// A verified registration with a live terminal resets the stop (§3.3).
func TestAutoPopRegistrationResetsTheStop(t *testing.T) {
	b, r := dialRun(t)
	ctx := context.Background()
	r.HSet(ctx, bus.AutoPopKey(b.Project()), "fails:architect", "2")
	register(t, b, "architect", "t1") // the holder's AGENTBUS_TERM_ID: the bare terminal id
	f := newFakePops(t, b)
	cfg := fastConfig()
	cfg.AutoPop = f.config()
	run := start(t, b, newFakeRT(alwaysReady), cfg)
	time.Sleep(300 * time.Millisecond) // registered, no live terminal in the holder's list: the stop stands
	if st, _ := b.AutoPop(ctx, "architect"); st.Fails != 2 {
		t.Fatalf("reset without a live terminal: %+v", st)
	}
	f.mu.Lock()
	f.live["architect"] = "0123abcd/t9" // another terminal of the role (a start hung at a login): not its registration's
	f.mu.Unlock()
	time.Sleep(300 * time.Millisecond)
	if st, _ := b.AutoPop(ctx, "architect"); st.Fails != 2 {
		t.Fatalf("reset by a terminal that is not the registration's: %+v", st)
	}
	f.mu.Lock()
	f.live["architect"] = "0123abcd/t1" // the holder's id, "<build key>/<terminal>" (foureyes r2)
	f.mu.Unlock()
	waitForRun(t, run, cfg.Log.(*syncBuf), 5*time.Second, "the reset", func() bool {
		st, _ := b.AutoPop(ctx, "architect")
		return st.Fails == 0
	})
}

// A boot role (not in the team), and a pop whose auto_pop is off, are never
// started, nor judged by the rule: rule 6 stays quiet for them, as before
// (foureyes r1 F1; step 3's Needs you reads auto_pop from the manifest).
func TestAutoPopNeverStartsABootOrOffRole(t *testing.T) {
	b, _ := dialRun(t)
	ctx := context.Background()
	retire(t, b, "coder")
	retire(t, b, "deploy")
	send(t, b, "coder", "work")
	send(t, b, "deploy", "deploy it")
	f := newFakePops(t, b)
	cfg := fastConfig()
	cfg.AutoPop = f.config()
	start(t, b, newFakeRT(alwaysReady), cfg)
	time.Sleep(300 * time.Millisecond)
	if runs := f.Runs(); len(runs) != 0 {
		t.Fatalf("started %q", runs)
	}
	if st, _ := b.AutoPop(ctx, "deploy"); st.Record.State != "" {
		t.Fatalf("deploy judged: %+v", st.Record)
	}
	if st, _ := b.AutoPop(ctx, "coder"); st.Record.State != "" {
		t.Fatalf("coder judged: %+v", st.Record)
	}
}

// A registered pop whose pane is gone is resumed on its recorded session.
func TestAutoPopResumesAGonePane(t *testing.T) {
	b, _ := dialRun(t)
	register(t, b, "docs", "w1:p1")
	send(t, b, "docs", "notes")
	f := newFakePops(t, b)
	d := f.team["docs"]
	d.Session = "0123456789abcdef"
	f.team["docs"] = d
	cfg := fastConfig()
	cfg.AutoPop = f.config()
	rt := newFakeRT(func(pane string, n int) Inspection {
		if pane == "w1:p1" {
			return Inspection{Gone: true}
		}
		return readyIn()
	})
	run := start(t, b, rt, cfg)
	waitForRun(t, run, cfg.Log.(*syncBuf), 5*time.Second, "the wake line in the new terminal", func() bool {
		for _, p := range rt.Prompts() {
			if p.Pane == "w9:docs" {
				return true
			}
		}
		return false
	})
	if runs := f.Runs(); len(runs) != 1 || runs[0] != "docs claude-sonnet 0123456789abcdef" {
		t.Fatalf("starts %q", runs)
	}
}

// The live limit counts the pop roles the holder runs.
func TestAutoPopLiveLimit(t *testing.T) {
	b, _ := dialRun(t)
	ctx := context.Background()
	retire(t, b, "architect")
	send(t, b, "architect", "work")
	f := newFakePops(t, b)
	f.live["docs"], f.live["deploy"], f.live["coder"] = "w9:docs", "w9:deploy", "w9:coder" // coder: not a pop, not counted
	cfg := fastConfig()
	cfg.AutoPop = f.config()
	cfg.AutoPop.LiveMax = 2
	run := start(t, b, newFakeRT(alwaysReady), cfg)
	waitForRun(t, run, cfg.Log.(*syncBuf), 5*time.Second, "the limit's refusal", func() bool {
		st, _ := b.AutoPop(ctx, "architect")
		return st.Record.State == bus.AutoPopDeclined && strings.Contains(st.Record.Reason, "2 pops live, the limit is 2")
	})
	if runs := f.Runs(); len(runs) != 0 {
		t.Fatalf("started %q", runs)
	}
}

// Off (no limit configured): nothing is started, rule 6 stays quiet.
func TestAutoPopOffStartsNothing(t *testing.T) {
	b, _ := dialRun(t)
	retire(t, b, "architect")
	send(t, b, "architect", "work")
	f := newFakePops(t, b)
	cfg := fastConfig()
	cfg.AutoPop = f.config()
	cfg.AutoPop.LiveMax = 0
	start(t, b, newFakeRT(alwaysReady), cfg)
	time.Sleep(300 * time.Millisecond)
	if runs := f.Runs(); len(runs) != 0 {
		t.Fatalf("started %q", runs)
	}
	if log := cfg.Log.(*syncBuf).String(); strings.Contains(log, `"action":"start"`) || strings.Contains(log, "auto-pop") {
		t.Fatalf("judged while off:\n%s", log)
	}
}

// A registered pop whose pane is gone, started but never registering again:
// its old registration proves nothing, the start fails and is counted.
func TestAutoPopGonePaneOldRegistrationIsNoProof(t *testing.T) {
	b, r := dialRun(t)
	ctx := context.Background()
	register(t, b, "docs", "w1:p1")
	send(t, b, "docs", "notes")
	f := newFakePops(t, b)
	f.dead = true
	cfg := fastConfig()
	cfg.AutoPop = f.config()
	cfg.AutoPop.Retry = time.Hour
	rt := newFakeRT(func(string, int) Inspection { return Inspection{Gone: true} })
	run := start(t, b, rt, cfg)
	// The run records the failure (EndAutoPop) before it sends master's
	// notice: wait for both, or a loaded host reads the notices in between.
	waitForRun(t, run, cfg.Log.(*syncBuf), 5*time.Second, "the failed start and its notice", func() bool {
		st, _ := b.AutoPop(ctx, "docs")
		return st.Fails == 1 && len(autoPopNotices(t, r, b, "docs")) > 0
	})
	time.Sleep(100 * time.Millisecond) // a second notice would land here
	if st, _ := b.AutoPop(ctx, "docs"); st.Fails != 1 {
		t.Fatalf("fails %d, want 1", st.Fails)
	}
	if ns := autoPopNotices(t, r, b, "docs"); len(ns) != 1 || !strings.Contains(ns[0].Values["command"].(string), "did not start") {
		t.Fatalf("notices %+v", ns)
	}
}

// dev-review D.6: a pop by hand that started nothing leaves the role as its
// ledger had it, retired or after an auto-pop that failed: auto-pop still
// starts it when work waits.
func TestAutoPopPastAPopThatStartedNothing(t *testing.T) {
	for name, last := range map[string]bus.SwapEvent{
		"retired":         {Event: bus.SwapRetire, Kind: bus.SwapKindRetire, By: "dispatch", Forgot: "true"},
		"auto-pop failed": {Event: bus.SwapFailed, Kind: bus.SwapKindAutoPop, By: "dispatch", Error: "no proof"},
	} {
		t.Run(name, func(t *testing.T) {
			b, _ := dialRun(t)
			for _, e := range []bus.SwapEvent{last, {Event: bus.SwapBegin, Kind: bus.SwapKindPop, By: "master"},
				{Event: bus.SwapFailed, Kind: bus.SwapKindPop, By: "master", Error: "a holder gives no answer"}} {
				e.Role = "architect"
				if err := b.LogSwap(context.Background(), e); err != nil {
					t.Fatal(err)
				}
			}
			send(t, b, "architect", "work")
			f := newFakePops(t, b)
			cfg := fastConfig()
			cfg.AutoPop = f.config()
			run := start(t, b, newFakeRT(alwaysReady), cfg)
			waitForRun(t, run, cfg.Log.(*syncBuf), 5*time.Second, "the start", func() bool { return len(f.Runs()) == 1 })
		})
	}
}

// A retired role whose terminal the holder still lists is not started again.
func TestAutoPopNotWhileItsTerminalRuns(t *testing.T) {
	b, _ := dialRun(t)
	ctx := context.Background()
	retire(t, b, "architect")
	send(t, b, "architect", "work")
	f := newFakePops(t, b)
	f.live["architect"] = "w9:architect"
	cfg := fastConfig()
	cfg.AutoPop = f.config()
	run := start(t, b, newFakeRT(alwaysReady), cfg)
	waitForRun(t, run, cfg.Log.(*syncBuf), 5*time.Second, "the refusal", func() bool {
		st, _ := b.AutoPop(ctx, "architect")
		return st.Record.State == bus.AutoPopDeclined && strings.Contains(st.Record.Reason, "still runs")
	})
	if runs := f.Runs(); len(runs) != 0 {
		t.Fatalf("started %q", runs)
	}
}

// An escalation already sent when its tries ran out (no pane cause) does not
// hold the start once the pane is gone: the pane is read before rule 3.
func TestAutoPopAfterAnEscalation(t *testing.T) {
	b, r := dialRun(t)
	register(t, b, "docs", "w1:p1")
	id := send(t, b, "docs", "notes")
	r.HSet(context.Background(), bus.WakeKey(b.Project(), "docs"), "state", "escalated", "escalated", "true", "tries", "3",
		"pid", testPID, "pid_start", testStart, "high_id", id, "at", time.Now().UnixMilli())
	f := newFakePops(t, b)
	cfg := fastConfig()
	cfg.AutoPop = f.config()
	rt := newFakeRT(func(pane string, n int) Inspection {
		if pane == "w1:p1" {
			return Inspection{Gone: true}
		}
		return readyIn()
	})
	run := start(t, b, rt, cfg)
	waitForRun(t, run, cfg.Log.(*syncBuf), 5*time.Second, "the start", func() bool { return len(f.Runs()) == 1 })
}

// foureyes r1 F1: a pop the rule cannot start keeps today's gone-pane
// escalation: one whose auto_pop is off, and one the begin refused (here its
// failure stop), while its retry waits.
func TestAutoPopKeepsTheEscalation(t *testing.T) {
	for _, c := range []struct{ role, why string }{{"deploy", "off"}, {"architect", "stopped"}} {
		t.Run(c.why, func(t *testing.T) {
			b, r := dialRun(t)
			ctx := context.Background()
			register(t, b, c.role, "w1:p1")
			send(t, b, c.role, "work")
			r.HSet(ctx, bus.AutoPopKey(b.Project()), "fails:architect", "2")
			f := newFakePops(t, b)
			cfg := fastConfig()
			cfg.EscalateAfter = 100 * time.Millisecond
			cfg.AutoPop = f.config()
			cfg.AutoPop.Retry = time.Hour
			rt := newFakeRT(func(string, int) Inspection { return Inspection{Gone: true} })
			run := start(t, b, rt, cfg)
			waitForRun(t, run, cfg.Log.(*syncBuf), 5*time.Second, "the escalation", func() bool { return len(escalations(t, r, b, c.role)) == 1 })
			if runs := f.Runs(); len(runs) != 0 {
				t.Fatalf("started %q", runs)
			}
		})
	}
}

// Retry spacing: a refused role is not judged again (the record not
// rewritten) before Retry.
func TestAutoPopRetrySpacing(t *testing.T) {
	b, r := dialRun(t)
	ctx := context.Background()
	retire(t, b, "architect")
	send(t, b, "architect", "work")
	r.HSet(ctx, bus.AutoPopKey(b.Project()), "fails:architect", "2")
	f := newFakePops(t, b)
	cfg := fastConfig()
	cfg.AutoPop = f.config()
	cfg.AutoPop.Retry = time.Hour
	run := start(t, b, newFakeRT(alwaysReady), cfg)
	waitForRun(t, run, cfg.Log.(*syncBuf), 5*time.Second, "the refusal", func() bool {
		st, _ := b.AutoPop(ctx, "architect")
		return st.Record.State == bus.AutoPopDeclined
	})
	first, _ := b.AutoPop(ctx, "architect")
	time.Sleep(300 * time.Millisecond)
	if again, _ := b.AutoPop(ctx, "architect"); again.Record.At != first.Record.At {
		t.Fatalf("judged again within Retry: %+v then %+v", first.Record, again.Record)
	}
}

func TestSameTerm(t *testing.T) {
	for _, c := range []struct {
		id, pane string
		want     bool
	}{{"0123abcd/t1", "t1", true}, {"t1", "t1", true}, {"0123abcd/t10", "t1", false}, {"0123abcd/xt1", "t1", false},
		{"0123abcd/t1", "", false}, {"0123abcd/t1", "0123abcd/t1", true}} {
		if got := sameTerm(c.id, c.pane); got != c.want {
			t.Errorf("sameTerm(%q, %q) = %v, want %v", c.id, c.pane, got, c.want)
		}
	}
}

// reviewer-codex r3: two roles in one pass both read the holder's list before
// either started terminal appears; a start in flight counts as live, so the
// limit holds.
func TestAutoPopLiveLimitCountsStartsInFlight(t *testing.T) {
	b, _ := dialRun(t)
	ctx := context.Background()
	retire(t, b, "architect")
	retire(t, b, "docs")
	send(t, b, "architect", "work")
	send(t, b, "docs", "notes")
	f := newFakePops(t, b)
	f.slow = 500 * time.Millisecond
	cfg := fastConfig()
	cfg.AutoPop = f.config()
	cfg.AutoPop.LiveMax = 1
	cfg.AutoPop.Retry = time.Hour
	run := start(t, b, newFakeRT(alwaysReady), cfg)
	waitForRun(t, run, cfg.Log.(*syncBuf), 5*time.Second, "the second role's refusal", func() bool {
		st, _ := b.AutoPop(ctx, "docs")
		return st.Record.State == bus.AutoPopDeclined && strings.Contains(st.Record.Reason, "1 pops live, the limit is 1")
	})
	time.Sleep(700 * time.Millisecond)
	if runs := f.Runs(); len(runs) != 1 || !strings.HasPrefix(runs[0], "architect ") {
		t.Fatalf("starts %q, want architect's only", runs)
	}
}
