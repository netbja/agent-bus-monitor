package update

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/netbja/agent-bus-monitor/bus"
	"github.com/netbja/agent-bus-monitor/holderdrain"
)

// quiet-update-drain (spec docs/superpowers/specs/2026-11-30-quiet-update-drain-design.md):
// an install that restarted a project's dispatcher opens the drain ask
// (§4), auto.json keeps the record (§5.1), and the updater's tick runs the
// approved drain until it is done or a newer install voids it (§5, §8).

// drainOpener records each project the installed binary was asked to open
// the drain ask for; asks[p] is its record, absent: no old terminal.
type drainOpener struct {
	called []string
	asks   map[string]DrainRecord
	err    map[string]error
}

func (o *drainOpener) open(_ context.Context, p string) (DrainRecord, bool, error) {
	o.called = append(o.called, p)
	if err := o.err[p]; err != nil {
		return DrainRecord{}, false, err
	}
	r, ok := o.asks[p]
	return r, ok, nil
}

func newOpener() *drainOpener {
	return &drainOpener{asks: map[string]DrainRecord{
		"a": {Ask: "1-1", QID: "drain-aaaa", Tag: "v0.2.0", Build: "v0.2.0+new", Agents: []bus.DrainAgent{{Name: "coder", Build: "v0.1.0+old"}}},
	}, err: map[string]error{}}
}

func (f *flow) drains(t *testing.T) map[string]DrainRecord {
	t.Helper()
	return ReadAuto(Dir(f.env["XDG_STATE_HOME"])).Drains
}

func TestDrainAskOpened(t *testing.T) {
	t.Run("an automatic install", func(t *testing.T) {
		f := newFlow(t)
		// an earlier install's record, for a project this one does not restart: void
		if err := WriteAuto(Dir(f.env["XDG_STATE_HOME"]), AutoState{Drains: map[string]DrainRecord{"c": {Ask: "0-1", QID: "drain-old"}}}); err != nil {
			t.Fatal(err)
		}
		o := newOpener()
		d := f.autoDeps(quiet)
		d.DrainSetting, d.OpenDrainAsk = func() string { return "ask" }, o.open
		if code := InstallPass(context.Background(), d); code != 0 {
			t.Fatalf("exit %d\n%s", code, f.errw.String())
		}
		// a and b had their dispatcher restarted: each asked; only a has old terminals.
		if strings.Join(o.called, ",") != "a,b" {
			t.Fatalf("asked for %v", o.called)
		}
		got := f.drains(t)
		if len(got) != 1 || got["a"].Ask != "1-1" || got["a"].QID != "drain-aaaa" || !got["a"].AskedAt.Equal(autoNow) {
			t.Fatalf("records %+v", got)
		}
		if got := f.lastPass(t); got != "installed" {
			t.Fatalf("last_pass %q", got)
		}
	})
	t.Run("updates.drain = off", func(t *testing.T) {
		f := newFlow(t)
		if err := WriteAuto(Dir(f.env["XDG_STATE_HOME"]), AutoState{Drains: map[string]DrainRecord{"a": {Ask: "0-1", QID: "drain-old"}}}); err != nil {
			t.Fatal(err)
		}
		o := newOpener()
		d := f.autoDeps(quiet)
		d.DrainSetting, d.OpenDrainAsk = func() string { return "off" }, o.open
		if code := InstallPass(context.Background(), d); code != 0 {
			t.Fatalf("exit %d", code)
		}
		if len(o.called) != 0 || len(f.drains(t)) != 0 {
			t.Fatalf("off: asked %v, records %+v", o.called, f.drains(t))
		}
	})
	t.Run("a failed ask", func(t *testing.T) {
		f := newFlow(t)
		o := newOpener()
		o.err["a"] = errors.New("broker down")
		d := f.autoDeps(quiet)
		d.DrainSetting, d.OpenDrainAsk = func() string { return "ask" }, o.open
		if code := InstallPass(context.Background(), d); code != 0 || f.lastPass(t) != "installed" {
			t.Fatalf("exit %d, last pass %q", code, f.lastPass(t))
		}
		if len(f.drains(t)) != 0 || !strings.Contains(f.errw.String(), "the drain ask of a could not be opened: broker down") {
			t.Fatalf("records %+v, err %q", f.drains(t), f.errw.String())
		}
	})
	t.Run("a manual update", func(t *testing.T) {
		f := newFlow(t)
		o := newOpener()
		d := f.deps(false)
		d.DrainSetting, d.OpenDrainAsk = func() string { return "ask" }, o.open
		if code := Run(context.Background(), d, Options{Project: "a", Yes: true}); code != 0 {
			t.Fatalf("exit %d\n%s", code, f.errw.String())
		}
		// only a's services were restarted by it
		if strings.Join(o.called, ",") != "a" || f.drains(t)["a"].Ask != "1-1" {
			t.Fatalf("asked %v, records %+v", o.called, f.drains(t))
		}
	})
	t.Run("nothing installed", func(t *testing.T) {
		f := newFlow(t)
		o := newOpener()
		d := f.autoDeps(func(string, int) (Judged, error) { return working(Judged{}), nil })
		d.DrainSetting, d.OpenDrainAsk = func() string { return "ask" }, o.open
		_ = InstallPass(context.Background(), d)
		if len(o.called) != 0 {
			t.Fatalf("a deferred pass asked %v", o.called)
		}
	})
}

// TestDrainRestartedOnly: a project left in work at its restart, or one the
// pass could not judge, keeps its dispatcher on the old build: no ask.
func TestDrainRestartedOnly(t *testing.T) {
	for name, judge := range map[string]func(string, int) (Judged, error){
		"in work": func(p string, call int) (Judged, error) {
			if p == "b" && call > 1 {
				return working(Judged{}), nil
			}
			return Judged{Now: autoNow}, nil
		},
		"not judged": func(p string, call int) (Judged, error) {
			if p == "b" && call > 1 {
				return Judged{}, errors.New("broker down")
			}
			return Judged{Now: autoNow}, nil
		},
	} {
		f := newFlow(t)
		o := newOpener()
		o.asks["b"] = DrainRecord{Ask: "2-1", QID: "drain-bbbb"}
		d := f.autoDeps(judge)
		d.DrainSetting, d.OpenDrainAsk = func() string { return "ask" }, o.open
		if code := InstallPass(context.Background(), d); code != 0 {
			t.Fatalf("%s: exit %d\n%s", name, code, f.errw.String())
		}
		if slices.Contains(o.called, "b") || f.drains(t)["b"].Ask != "" {
			t.Fatalf("%s: asked %v, records %+v", name, o.called, f.drains(t))
		}
	}
}

// tickWorld is DrainPass with a fake broker, a fake drain child and a clock.
type tickWorld struct {
	t       *testing.T
	env     map[string]string
	now     time.Time
	choice  map[string]string
	reads   int
	results []drainResult // the drain child's exits, in order
	runs    []string
	kept    []string
	notices []Notice
	out     bytes.Buffer
}

type drainResult struct {
	code int
	out  string
}

func newTickWorld(t *testing.T, recs map[string]DrainRecord) *tickWorld {
	w := &tickWorld{t: t, env: map[string]string{"XDG_STATE_HOME": t.TempDir()}, now: autoNow, choice: map[string]string{}}
	if err := WriteAuto(Dir(w.env["XDG_STATE_HOME"]), AutoState{Drains: recs}); err != nil {
		t.Fatal(err)
	}
	return w
}

func (w *tickWorld) deps() Deps {
	return Deps{Getenv: func(k string) string { return w.env[k] }, Now: func() time.Time { return w.now }, Out: &w.out, Err: &w.out,
		MaxWait: func() time.Duration { return 7 * 24 * time.Hour },
		DrainChoice: func(_ context.Context, p, ask, qid string) (string, error) {
			w.reads++
			c := w.choice[p]
			if c == "error" {
				return "", errors.New("broker down")
			}
			return c, nil
		},
		Drain: func(_ context.Context, p, ask string) (int, string) {
			w.runs = append(w.runs, p+" "+ask)
			if len(w.results) == 0 {
				w.t.Fatalf("an unexpected drain of %s", p)
			}
			r := w.results[0]
			w.results = w.results[1:]
			return r.code, r.out
		},
		Notify: func(_ context.Context, n Notice) error { w.notices = append(w.notices, n); return nil },
		KeepDrainAsk: func(_ context.Context, p, ask string) error {
			w.kept = append(w.kept, p+" "+ask)
			return nil
		},
	}
}

func (w *tickWorld) tick() int { return DrainPass(context.Background(), w.deps()) }

func (w *tickWorld) rec(p string) (DrainRecord, bool) {
	r, ok := ReadAuto(Dir(w.env["XDG_STATE_HOME"])).Drains[p]
	return r, ok
}

func pending() map[string]DrainRecord {
	return map[string]DrainRecord{"a": {Ask: "1-1", QID: "drain-aaaa", Tag: "v0.2.0", Build: "v0.2.0+new", AskedAt: autoNow,
		Agents: []bus.DrainAgent{{Name: "coder", Build: "v0.1.0+old"}, {Name: "reviewer-codex", Build: "v0.1.0+old", Unknown: true}}}}
}

// drainJSON is holder drain --json's output for rep (holder-drain-ux).
func drainJSON(rep holderdrain.Report) string {
	b, err := json.Marshal(rep)
	if err != nil {
		panic(err)
	}
	return string(b) + "\n"
}

var (
	skippedOut = drainJSON(holderdrain.Report{Project: "a", Build: "v0.2.0+new", Agents: 2, Exit: 3, Summary: "holder drain: 1 moved, 1 left on an older build; run it again later",
		Results: []holderdrain.Result{
			{Agent: "coder", From: "v0.1.0+old", Outcome: "moved", Kind: holderdrain.KindMoved, Reason: "moved to the current build, its old terminal closed"},
			{Agent: "reviewer-codex", From: "v0.1.0+old", Outcome: "skipped", Kind: holderdrain.KindBackgroundUnknown, Reason: "background work: cannot inspect: its client reports none"}}})
	doneOut = drainJSON(holderdrain.Report{Project: "a", Build: "v0.2.0+new", Agents: 1, Exit: 0, Summary: "holder drain: 1 moved, nothing left on an older build",
		Results: []holderdrain.Result{{Agent: "reviewer-codex", From: "v0.1.0+old", Outcome: "moved", Kind: holderdrain.KindMoved}}})
)

func TestUpdaterDrainTick(t *testing.T) {
	t.Run("unanswered, then max_wait", func(t *testing.T) {
		w := newTickWorld(t, pending())
		if code := w.tick(); code != 0 || len(w.runs) != 0 || len(w.notices) != 0 {
			t.Fatalf("unanswered: exit %d runs %v notices %v", code, w.runs, w.notices)
		}
		w.now = autoNow.Add(7*24*time.Hour + time.Minute)
		w.tick()
		w.tick()
		if len(w.notices) != 1 || w.notices[0].Wake || !strings.Contains(w.notices[0].Text, "drain ask 1-1 unanswered") ||
			!strings.Contains(w.notices[0].Text, "2 agent(s)") || strings.Join(w.notices[0].Projects, ",") != "a" {
			t.Fatalf("max_wait notices %+v", w.notices)
		}
		if _, ok := w.rec("a"); !ok || len(w.runs) != 0 || len(w.kept) != 0 {
			t.Fatalf("max_wait dropped the record, drained or kept an unanswered ask: %v %v", w.runs, w.kept)
		}
	})
	t.Run("No", func(t *testing.T) {
		w := newTickWorld(t, pending())
		w.choice["a"] = bus.DrainNo
		w.tick()
		if _, ok := w.rec("a"); ok || len(w.runs) != 0 || len(w.notices) != 0 {
			t.Fatalf("No: runs %v notices %v", w.runs, w.notices)
		}
	})
	t.Run("a failed read", func(t *testing.T) {
		w := newTickWorld(t, pending())
		w.choice["a"] = "error"
		w.tick()
		if r, ok := w.rec("a"); !ok || r.Choice != "" || len(w.runs) != 0 {
			t.Fatalf("a failed read: %+v runs %v", r, w.runs)
		}
	})
	t.Run("skipped, retried, then drained", func(t *testing.T) {
		w := newTickWorld(t, pending())
		w.choice["a"] = bus.DrainYes
		w.results = []drainResult{{3, skippedOut}, {3, skippedOut}, {0, doneOut}}
		w.tick()
		r, ok := w.rec("a")
		if !ok || r.Choice != bus.DrainYes || !r.YesAt.Equal(autoNow) || len(w.notices) != 0 {
			t.Fatalf("after exit 3: %+v notices %v", r, w.notices)
		}
		if strings.Join(r.Left, "|") != "reviewer-codex: background state unknown" || strings.Join(r.Moved, ",") != "coder" {
			t.Fatalf("left %v moved %v", r.Left, r.Moved)
		}
		w.now = w.now.Add(5 * time.Minute)
		w.tick()
		w.now = w.now.Add(5 * time.Minute)
		w.tick()
		if len(w.runs) != 3 || w.reads != 1 {
			t.Fatalf("runs %v, choice read %d times (once: the yes holds)", w.runs, w.reads)
		}
		if strings.Join(w.kept, ",") != "a 1-1,a 1-1,a 1-1" {
			t.Fatalf("the ask kept %v, want at each try", w.kept)
		}
		if _, ok := w.rec("a"); ok {
			t.Fatal("drained: the record is kept")
		}
		if len(w.notices) != 1 || w.notices[0].Wake || !strings.Contains(w.notices[0].Text, "2 agent(s) of a moved to v0.2.0") ||
			!strings.Contains(w.notices[0].Text, "coder, reviewer-codex") {
			t.Fatalf("done notices %+v", w.notices)
		}
		w.tick()
		if len(w.notices) != 1 || len(w.runs) != 3 {
			t.Fatal("a done drain told or ran again")
		}
	})
	t.Run("three failures in a row", func(t *testing.T) {
		w := newTickWorld(t, pending())
		w.choice["a"] = bus.DrainYesUnknown
		fail := drainResult{1, drainJSON(holderdrain.Report{Project: "a", Exit: 1, Summary: "holder drain stopped at coder",
			Results: []holderdrain.Result{{Agent: "coder", Outcome: "failed", Kind: holderdrain.KindFailed, Reason: "its old terminal is closed and the start failed: boom"}}})}
		w.results = []drainResult{fail, fail, fail, fail, {3, skippedOut}, fail, fail, fail}
		w.tick()
		w.tick()
		if len(w.notices) != 0 {
			t.Fatalf("two failures told: %+v", w.notices)
		}
		w.tick()
		if len(w.notices) != 1 || !w.notices[0].Wake || !strings.Contains(w.notices[0].Text, "holder drain stopped") {
			t.Fatalf("third failure: %+v", w.notices)
		}
		if r, ok := w.rec("a"); !ok || r.Fails != 3 {
			t.Fatalf("after 3 failures: %+v", r)
		}
		w.tick() // a fourth try runs, and tells nothing more
		if len(w.runs) != 4 || len(w.notices) != 1 {
			t.Fatalf("fourth: runs %d notices %d", len(w.runs), len(w.notices))
		}
		w.tick() // a success of the drain (agents skipped) resets the count
		if r, _ := w.rec("a"); r.Fails != 0 || r.LastError != "" {
			t.Fatalf("after exit 3: fails %d, error %q", r.Fails, r.LastError)
		}
		for i := 0; i < 3; i++ {
			w.tick()
		}
		if len(w.notices) != 1 {
			t.Fatalf("a second streak told again: %+v", w.notices)
		}
	})
	t.Run("agents left 24 h after the yes, then daily", func(t *testing.T) {
		w := newTickWorld(t, pending())
		w.choice["a"] = bus.DrainYes
		for i := 0; i < 8; i++ {
			w.results = append(w.results, drainResult{3, skippedOut})
		}
		w.tick() // the yes, at autoNow
		w.now = autoNow.Add(23 * time.Hour)
		w.tick()
		if len(w.notices) != 0 {
			t.Fatalf("before 24 h: %+v", w.notices)
		}
		w.now = autoNow.Add(24 * time.Hour)
		w.tick()
		if len(w.notices) != 1 || w.notices[0].Wake {
			t.Fatalf("at 24 h: %+v", w.notices)
		}
		txt := w.notices[0].Text
		for _, want := range []string{"reviewer-codex: background state unknown", "agentbus holder drain a --ignore-background", "the second option at the next prompt"} {
			if !strings.Contains(txt, want) {
				t.Errorf("the 24 h report lacks %q: %s", want, txt)
			}
		}
		if strings.Contains(txt, "busy") {
			t.Errorf("an unknown background reported as busy: %s", txt)
		}
		w.now = autoNow.Add(30 * time.Hour)
		w.tick()
		if len(w.notices) != 1 {
			t.Fatal("told twice in a day")
		}
		w.now = autoNow.Add(48 * time.Hour)
		w.tick()
		if len(w.notices) != 2 {
			t.Fatalf("no daily report: %d", len(w.notices))
		}
		if _, ok := w.rec("a"); !ok {
			t.Fatal("the record was dropped: the tries go on")
		}
	})
	t.Run("a held lock", func(t *testing.T) {
		w := newTickWorld(t, pending())
		w.choice["a"] = bus.DrainYes
		unlock, err := Lock(Dir(w.env["XDG_STATE_HOME"]))
		if err != nil {
			t.Fatal(err)
		}
		defer unlock()
		if code := w.tick(); code != 0 || w.reads != 0 || len(w.runs) != 0 {
			t.Fatalf("a held lock: exit %d reads %d runs %v", code, w.reads, w.runs)
		}
	})
	t.Run("a newer install while it ran", func(t *testing.T) {
		w := newTickWorld(t, pending())
		w.choice["a"] = bus.DrainYes
		w.results = []drainResult{{3, skippedOut}}
		d := w.deps()
		run := d.Drain
		d.Drain = func(ctx context.Context, p, ask string) (int, string) {
			// the install replaced the record meanwhile
			if err := WriteAuto(Dir(w.env["XDG_STATE_HOME"]), AutoState{Drains: map[string]DrainRecord{"a": {Ask: "9-9", QID: "drain-new"}}}); err != nil {
				t.Fatal(err)
			}
			return run(ctx, p, ask)
		}
		DrainPass(context.Background(), d)
		if r, _ := w.rec("a"); r.Ask != "9-9" || r.Choice != "" || len(r.Left) != 0 {
			t.Fatalf("the newer record was overwritten: %+v", r)
		}
	})
}

// dev-review D.2: a try that only met another drain's lock looked at nobody: no
// failure, and the agents left stay as the last look found them. No yes of the
// updater's moves an agent whose conversation cannot be resumed: the daily
// report gives the person's command for it.
func TestUpdaterDrainLeavesALostConversation(t *testing.T) {
	cmd := "agentbus holder drain a --unknown-background docs=old/t2 --new-conversation docs=old/t2"
	left := drainJSON(holderdrain.Report{Exit: 3, Summary: "s", Command: cmd, Results: []holderdrain.Result{
		{Agent: "docs", Outcome: "skipped", Kind: holderdrain.KindBackgroundUnknown, Reason: "background work: unknown; " + holderdrain.LostConversation, Command: cmd},
		{Agent: "coder", Outcome: "skipped", Kind: holderdrain.KindConversation, Reason: holderdrain.LostConversation}}})
	locked := drainJSON(holderdrain.Report{Exit: 3, Summary: "holder drain: a drain is already running (pid 7)", Results: []holderdrain.Result{}})
	w := newTickWorld(t, pending())
	w.choice["a"] = bus.DrainYes
	w.results = []drainResult{{3, left}, {3, locked}, {3, locked}}
	w.tick()
	w.now = w.now.Add(5 * time.Minute)
	w.tick()
	want := "docs: background state unknown, and its conversation cannot be resumed|coder: its conversation cannot be resumed"
	if r, _ := w.rec("a"); strings.Join(r.Left, "|") != want || r.Command != cmd || r.Fails != 0 || r.LastError != "" {
		t.Fatalf("after a try that met the lock: %+v", r)
	}
	w.now = w.now.Add(25 * time.Hour)
	w.tick()
	if len(w.notices) != 1 || w.notices[0].Wake || !strings.Contains(w.notices[0].Text, strings.ReplaceAll(want, "|", ", ")) ||
		!strings.HasSuffix(w.notices[0].Text, "starts a new one when it moves, which is the person's own yes: "+cmd) {
		t.Fatalf("%+v", w.notices)
	}
}

// The loop's drain step runs at every tick with a pending record, whatever
// updates.auto says and outside the window (§5); none pending, no child.
func TestUpdaterDrainTickInTheLoop(t *testing.T) {
	for _, auto := range []string{"notify", "install"} {
		drains, passes := 0, 0
		st := AutoState{Drains: pending(), LastCheck: at(28, 11, 0)}
		l := Loop{Now: func() time.Time { return at(28, 12, 0) }, Auto: func() string { return auto }, Window: func() string { return "03:00-05:00" },
			State: func() AutoState { return st }, Log: &bytes.Buffer{},
			Pass:   func(context.Context, bool) int { passes++; return 0 },
			Drains: func(context.Context) int { drains++; return 0 }}
		l.Tick(context.Background())
		if drains != 1 || passes != 0 {
			t.Fatalf("%s: drains %d passes %d", auto, drains, passes)
		}
		st.Drains = nil
		l.Tick(context.Background())
		if drains != 1 {
			t.Fatalf("%s: a tick with no record ran the drain step", auto)
		}
	}
}

// holder drain's report as master reads it (§6; holder-drain-ux: the JSON
// report, by each result's kind): an unknown background state is
// "background state unknown", never busy; a failure's last line names it.
func TestParseDrainLabels(t *testing.T) {
	out := drainJSON(holderdrain.Report{Exit: 3, Summary: "holder drain: 1 moved, 4 left on an older build; run it again later",
		Results: []holderdrain.Result{
			{Agent: "a", Outcome: "skipped", Kind: holderdrain.KindBackgroundUnknown, Reason: "background work: cannot inspect: its client reports none"},
			{Agent: "b", Outcome: "skipped", Kind: holderdrain.KindBackgroundUnknown, Reason: "background work: unknown: its process list could not be read"},
			{Agent: "c", Outcome: "skipped", Kind: holderdrain.KindBackground, Reason: "background work: process 'cargo' 30s"},
			{Agent: "d", Outcome: "skipped", Kind: holderdrain.KindWorking, Reason: "it declares working"},
			{Agent: "e", Outcome: "moved", Kind: holderdrain.KindMoved, Reason: "moved to the current build, its old terminal closed"},
		}})
	moved, left, _, last := parseDrain(out)
	want := "a: background state unknown|b: background state unknown|c: background running (process 'cargo' 30s)|d: it declares working"
	if strings.Join(left, "|") != want || strings.Join(moved, ",") != "e" || last != "holder drain: 1 moved, 4 left on an older build; run it again later" {
		t.Fatalf("left %q moved %v last %q", left, moved, last)
	}
	// a failure: its row's reason with the stop; a line that is no report
	// (a refusal on stderr) is the last line as it is
	moved, left, _, last = parseDrain(drainJSON(holderdrain.Report{Exit: 1, Summary: "holder drain stopped at coder",
		Results: []holderdrain.Result{{Agent: "coder", Outcome: "failed", Kind: holderdrain.KindFailed, Reason: "boom"}}}))
	if len(moved)+len(left) != 0 || last != "holder drain stopped at coder: boom" {
		t.Fatalf("failed: moved %v left %v last %q", moved, left, last)
	}
	if _, _, _, last = parseDrain("holder drain: no typed yes for this drain (none)\n"); last != "holder drain: no typed yes for this drain (none)" {
		t.Fatalf("a refusal: last %q", last)
	}
}
