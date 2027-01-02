package holderdrain

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"testing"
	"testing/synctest"
	"time"

	"github.com/netbja/agent-bus-monitor/agentstate"
	"github.com/netbja/agent-bus-monitor/bus"
	"github.com/netbja/agent-bus-monitor/dispatch"
	"github.com/netbja/agent-bus-monitor/termhost"
)

// action is the drain a person starts in w, with what it prints.
func (w *drainWorld) action() (*Action, *bytes.Buffer) {
	var out bytes.Buffer
	return &Action{Deps: w.deps(), Out: &out}, &out
}

func (w *drainWorld) set(role string, f func(*bus.AgentSnapshot)) {
	s := w.l.agents[role]
	f(&s)
	w.l.agents[role] = s
}

func (w *drainWorld) elapsed() time.Duration { return w.clock.Sub(time.Time{}) }

// acts are the closes and the starts, an old terminal by its agent.
func (w *drainWorld) acts() string {
	s := strings.Join(w.ops, ",")
	for role, id := range w.ids {
		s = strings.ReplaceAll(s, "close "+string(id), "close "+role)
	}
	return s
}

func unreadBackground() dispatch.Inspection {
	return idleLook(func(in *dispatch.Inspection) { in.Background = &agentstate.Judgement{} })
}

func wantLines(t *testing.T, out string, want ...string) {
	t.Helper()
	if got := strings.TrimSuffix(out, "\n"); got != strings.Join(want, "\n") {
		t.Fatalf("lines:\n%s\nwant:\n%s", got, strings.Join(want, "\n"))
	}
}

// dev-review D.4, D.7: each reason that waiting frees is waited for, looked at
// again each window, said once and not again until it changes; the others move
// meanwhile. One command ends with every agent moved.
func TestDrainWaitsForAnAgentAtWork(t *testing.T) {
	busy := map[string]struct {
		line      string
		set, free func(w *drainWorld)
	}{
		"declared working": {"working",
			func(w *drainWorld) { w.set("coder", func(s *bus.AgentSnapshot) { s.State = "working" }) },
			func(w *drainWorld) { w.set("coder", func(s *bus.AgentSnapshot) { s.State = "idle" }) }},
		"seen working": {"working",
			func(w *drainWorld) {
				w.looks["coder"] = idleLook(func(in *dispatch.Inspection) { in.State = "working" })
			}, nil},
		"a person is active": {"a person is active in its terminal",
			func(w *drainWorld) { w.looks["coder"] = idleLook(func(in *dispatch.Inspection) { in.Focused = true }) }, nil},
		"background work runs": {"background work: unknown",
			func(w *drainWorld) {
				w.looks["coder"] = idleLook(func(in *dispatch.Inspection) {
					in.Background = &agentstate.Judgement{State: agentstate.BackgroundRunning}
				})
			}, nil},
		"a line is typed": {"a line is typed in its input, not sent",
			func(w *drainWorld) { w.h.SetActivity(w.ids["coder"], termhost.Activity{Draft: true}) },
			func(w *drainWorld) { w.h.SetActivity(w.ids["coder"], termhost.Activity{}) }},
		"a swap holds it": {"a swap or reload of it is in progress",
			func(w *drainWorld) { w.l.busy["coder"] = true },
			func(w *drainWorld) { w.l.busy["coder"] = false }},
	}
	for name, c := range busy {
		t.Run(name, func(t *testing.T) {
			w := newDrainWorld(t, "coder", "foureyes")
			c.set(w)
			a, out := w.action()
			w.onSleep = func() {
				if w.elapsed() < 45*time.Second {
					return
				}
				if c.free != nil {
					c.free(w)
				}
				delete(w.looks, "coder")
			}
			rep := a.Run(context.Background())
			if rep.Exit != 0 || rep.Agents != 2 || len(rep.Results) != 2 || w.gcs != 1 {
				t.Fatalf("%+v, gc %d:\n%s", rep, w.gcs, out)
			}
			wantLines(t, out.String(), "coder: waiting: "+c.line, "foureyes: moving", "foureyes: moved", "coder: moving", "coder: moved")
			if len(w.looked["coder"]) < 4 {
				t.Fatalf("looked at %v", w.looked["coder"])
			}
		})
	}
}

// The age in a line grows at each look: that is no change to say again.
func TestDrainSaysAChangeOnce(t *testing.T) {
	var out bytes.Buffer
	a := &Action{Out: &out, said: map[string]string{}, noted: map[string]string{}}
	for _, s := range []string{"waiting: background work: a shell (3m)", "waiting: background work: a shell (4m)", "waiting: working", "waiting: background work: a shell (5m)"} {
		a.say("coder", StateWaiting, s)
	}
	wantLines(t, out.String(), "coder: waiting: background work: a shell (3m)", "coder: waiting: working", "coder: waiting: background work: a shell (5m)")
}

// An agent's programs start and end while it is waited for: the reason stays, so
// nothing is said or recorded again, until another reason comes (drain-record-fixes).
func TestDrainSaysBackgroundWorkOnce(t *testing.T) {
	w := newDrainWorld(t, "coder")
	path := filepath.Join(t.TempDir(), RecordFile)
	programs := func(n int) dispatch.Inspection {
		return idleLook(func(in *dispatch.Inspection) {
			p := &agentstate.ProcessFacts{Window: time.Second}
			for i := range n {
				p.Procs = append(p.Procs, agentstate.Proc{Name: fmt.Sprintf("p%d", i)})
			}
			j := agentstate.Background{}.Judge(agentstate.Facts{Process: p}, time.Time{})
			in.Background = &j
		})
	}
	w.looks["coder"] = programs(1)
	a, out := w.action()
	if err := a.Open(context.Background(), path); err != nil {
		t.Fatal(err)
	}
	rounds := 0
	w.onSleep = func() {
		switch rounds++; {
		case rounds < 6:
			w.looks["coder"] = programs(1 + rounds)
		case rounds == 6:
			w.looks["coder"] = idleLook(func(in *dispatch.Inspection) { in.Focused = true })
		case rounds == 8:
			w.looks["coder"] = programs(2)
		case rounds > 9:
			delete(w.looks, "coder")
		}
	}
	if rep := a.Run(context.Background()); rep.Exit != 0 {
		t.Fatalf("%+v:\n%s", rep, out)
	}
	var waits []string
	for _, l := range recordLines(path) {
		if l.State == StateWaiting && l.Kind != KindNotLooked {
			waits = append(waits, l.Text)
		}
	}
	if len(waits) != 3 || !strings.Contains(waits[0], "'p0'") || !strings.Contains(waits[1], "a person is active") || !strings.Contains(waits[2], "'p1'") {
		t.Errorf("recorded %q", waits)
	}
	if n := strings.Count(out.String(), "coder: waiting: "); n != 3 {
		t.Errorf("said %d times:\n%s", n, out)
	}
}

// D.4's table: a start that is known to run nothing is tried once more, one
// that may run never. Each start is the role's only one (Sole), and comes right
// after a renewal of the intent.
func TestDrainRetriesAStart(t *testing.T) {
	refused := errors.New("no room")
	ends := func(w *drainWorld, times int) {
		w.onAct = func(op string, tm termhost.Term) {
			if op == "start" && times > 0 {
				times--
				_ = w.h.Close(context.Background(), tm.ID) // its program ended
			}
		}
	}
	fails := func(w *drainWorld, times int, also func()) {
		w.onStart = func() {
			w.startErr = nil
			if times > 0 {
				times--
				w.startErr = refused
				if also != nil {
					also()
				}
			}
		}
	}
	twice := "renew,close coder,renew,start coder,renew,start coder"
	for name, c := range map[string]struct {
		set   func(w *drainWorld)
		exit  int
		acts  string
		want  string
		retry bool
	}{
		"refused once":           {func(w *drainWorld) { fails(w, 1, nil) }, 0, twice, "coder: moved on the second try", true},
		"refused twice":          {func(w *drainWorld) { fails(w, 2, nil) }, 1, twice, "its second start failed too: no room: run agentbus --project p pop coder --resume " + session("coder"), false},
		"ended before its proof": {func(w *drainWorld) { ends(w, 1) }, 0, twice, "coder: moved on the second try", true},
		"ended twice":            {func(w *drainWorld) { ends(w, 2) }, 1, twice, "ended before its proof: run agentbus --project p pop coder --resume " + session("coder"), false},
		"its answer was lost, and it runs": {func(w *drainWorld) {
			fails(w, 1, func() {
				tm, _ := w.h.Start(context.Background(), termhost.Spec{Project: "p", Name: "coder"})
				w.l.agents["coder"] = bus.AgentSnapshot{State: "idle", PID: tm.PID, PIDStart: tm.PIDStart, Pane: string(tm.ID), IdentSession: "new"}
			})
		}, 0, "renew,close coder,renew,start coder", "coder: moved", false},
		"its answer was lost, and a holder is silent": {func(w *drainWorld) {
			fails(w, 1, func() { w.h.SetSilent(termhost.SilentHolder{Socket: "/run/h-1.sock", Why: "x"}) })
		}, 1, "renew,close coder,renew,start coder", "agentbus --project p attach coder", false},
	} {
		t.Run(name, func(t *testing.T) {
			w := newDrainWorld(t, "coder", "foureyes")
			w.set("foureyes", func(s *bus.AgentSnapshot) { s.PID = 99999 }) // never moved
			w.l.onRenew = func(string) { w.ops = append(w.ops, "renew") }
			c.set(w)
			a, out := w.action()
			a.Once = true
			rep := a.Run(context.Background())
			var line bytes.Buffer
			WriteTable(&line, rep)
			i := slices.IndexFunc(rep.Results, func(r Result) bool { return r.Agent == "coder" })
			r := rep.Results[i]
			if c.exit == 0 && (r.Outcome != "moved" || rep.Exit != Skipped) || c.exit == 1 && rep.Exit != 1 || r.Retried != c.retry {
				t.Fatalf("%+v\n%s", rep, out)
			}
			if got := w.acts(); got != c.acts {
				t.Fatalf("acts %s, want %s", got, c.acts)
			}
			if said := "coder: " + r.Reason; !strings.Contains(said+"\n", strings.TrimSuffix(c.want, "\n")) {
				t.Fatalf("says %q, want %q", said, c.want)
			}
			if c.exit == 1 && (!strings.HasSuffix(r.Reason, "run "+r.Command) || !strings.HasSuffix(c.want, r.Command)) {
				t.Fatalf("command %q in %q", r.Command, r.Reason)
			}
			for _, sp := range w.started {
				if !sp.Sole || sp.ResumeSession != session("coder") {
					t.Fatalf("started %+v", sp)
				}
			}
			if len(w.l.intents) != 0 {
				t.Fatalf("intents left: %v", w.l.intents)
			}
		})
	}
}

// D.4 step 7: the launcher records the new process before it becomes the
// client, so the process in the new terminal is no proof: the session its
// client named on that process is.
func TestDrainProofIsTheClientsWord(t *testing.T) {
	w := newDrainWorld(t, "coder")
	w.onAct = func(op string, tm termhost.Term) {
		if op == "start" {
			w.set("coder", func(s *bus.AgentSnapshot) { s.IdentSession = "" })
		}
	}
	a, out := w.action()
	if rep := a.Run(context.Background()); rep.Exit != 1 || !strings.HasSuffix(strings.TrimSpace(out.String()), "it runs, and is left running: run agentbus --project p attach coder") {
		t.Fatalf("%+v\n%s", rep, out)
	}
	if got := w.acts(); got != "close coder,start coder" {
		t.Fatalf("a program that is alive was started again: %s", got)
	}

	w = newDrainWorld(t, "coder")
	w.onAct = func(op string, tm termhost.Term) {
		if op == "start" {
			w.set("coder", func(s *bus.AgentSnapshot) { s.IdentSession = "" })
		}
	}
	start := time.Duration(0)
	w.onSleep = func() { // its client's hook runs a while later
		if len(w.started) > 0 && start == 0 {
			start = w.elapsed()
		}
		if start > 0 && w.elapsed() >= start+20*time.Second {
			w.set("coder", func(s *bus.AgentSnapshot) { s.IdentSession = "new" })
		}
	}
	a, out = w.action()
	if rep := a.Run(context.Background()); rep.Exit != 0 || w.elapsed() < start+20*time.Second {
		t.Fatalf("%+v at %v\n%s", rep, w.elapsed(), out)
	}
}

// D.4 step 1 and 7: a client whose resume is not verified has no conversation a
// new terminal can resume, whatever its record says. It keeps its terminal
// until the person's yes; then it starts a new one, on the profile it runs on,
// and is taken for moved once its program has run 10 s, which its line says.
func TestDrainClientThatCannotResume(t *testing.T) {
	world := func() (*drainWorld, *Action, *bytes.Buffer) {
		w := newDrainWorld(t, "coder")
		w.l.resumes["coder"].Profile = "stale"
		w.onAct = func(op string, tm termhost.Term) {
			if op == "start" {
				w.set("coder", func(s *bus.AgentSnapshot) { s.IdentSession = "" }) // it has no such hook
			}
		}
		a, out := w.action()
		a.Resumes = func(termhost.Term) bool { return false }
		a.ProfileOf = func(role string, s bus.AgentSnapshot) (string, error) { return "kimi", nil }
		return w, a, out
	}
	w, a, out := world()
	if rep := a.Run(context.Background()); rep.Exit != Skipped || w.acts() != "" || rep.Results[0].Kind != KindConversation {
		t.Fatalf("%+v, acts %s\n%s", rep, w.acts(), out)
	}
	wantLines(t, out.String(), "coder: left: its conversation cannot be resumed: it starts a new one",
		"to move those that need your yes: agentbus holder drain p --new-conversation coder="+string(w.ids["coder"]))

	w, a, out = world()
	a.NewConversation = map[string]termhost.TermID{"coder": w.ids["coder"]}
	var started time.Duration
	w.onStart = func() { started = w.elapsed() }
	if rep := a.Run(context.Background()); rep.Exit != 0 || w.elapsed()-started < aliveFor {
		t.Fatalf("%+v after %v\n%s", rep, w.elapsed()-started, out)
	}
	wantLines(t, out.String(), "coder: moving", "coder: moved: a new conversation, not confirmed by its client: agentbus --project p attach coder")
	if want := (termhost.Spec{Project: "p", Name: "coder", Profile: "kimi", Sole: true}); len(w.started) != 1 || w.started[0] != want {
		t.Fatalf("started %+v, want %+v", w.started, want)
	}

	// One that ends within these 10 s is started once more.
	w, a, out = world()
	a.NewConversation = map[string]termhost.TermID{"coder": w.ids["coder"]}
	w.onSleep = func() {
		if len(w.started) == 1 && w.elapsed()-started >= 5*time.Second {
			for _, tm := range func() []termhost.Term { l, _ := w.h.List(context.Background(), "p"); return l }() {
				if tm.Alive {
					_ = w.h.Close(context.Background(), tm.ID)
				}
			}
		}
	}
	w.onStart = func() { started = w.elapsed() }
	if rep := a.Run(context.Background()); rep.Exit != 0 || len(w.started) != 2 || !strings.Contains(out.String(), "moved on the second try: a new conversation, not confirmed") {
		t.Fatalf("%+v, started %d\n%s", rep, len(w.started), out)
	}
}

// D.7: a second live terminal, on either build, is what waiting cannot free, and
// a wake that never ends typing is waited for. While another agent works, each
// round that cannot move the agent writes nothing: no intent, no ledger entry, no
// check on the new holder, and one line. Once it is free, it moves.
func TestDrainRoundThatMovesNobodyWritesNothing(t *testing.T) {
	stray := func(old bool) func(w *drainWorld) (string, func()) {
		return func(w *drainWorld) (string, func()) {
			tm, err := w.h.Start(context.Background(), termhost.Spec{Project: "p", Name: "coder"})
			if err != nil {
				t.Fatal(err)
			}
			w.old[tm.ID] = old
			return "coder: left: another live terminal of it (" + string(tm.ID) + "): its new one would be a second client; close that terminal by hand, then run holder drain again",
				func() { _ = w.h.Close(context.Background(), tm.ID) }
		}
	}
	for name, hold := range map[string]func(w *drainWorld) (line string, free func()){
		"a second one on the old build":     stray(true),
		"a second one on the current build": stray(false),
		"a wake that never ends typing": func(w *drainWorld) (string, func()) {
			w.l.wakes["coder"] = []string{"prompting"}
			return "coder: waiting: a wake is being typed into its terminal", func() { delete(w.l.wakes, "coder") }
		},
	} {
		for _, freed := range []bool{false, true} {
			w := newDrainWorld(t, "coder", "foureyes")
			line, free := hold(w)
			w.set("foureyes", func(s *bus.AgentSnapshot) { s.State = "working" })
			checks := 0
			w.onAct = func(op string, tm termhost.Term) {
				if op == "check" && tm.Name == "coder" {
					checks++
				}
			}
			a, out := w.action()
			stop := make(chan struct{})
			a.Stop = stop
			w.onSleep = func() {
				if w.elapsed() < 10*time.Minute || w.l.agents["foureyes"].State == "idle" {
					return
				}
				if checks != 0 || swapKinds(w.l) != "" || strings.Count(out.String(), "coder:") != 1 || !strings.Contains(out.String(), line+"\n") {
					t.Errorf("%s: after 10 minutes, checks %d, ledger %q, lines:\n%s", name, checks, swapKinds(w.l), out)
				}
				if !freed {
					close(stop)
					w.set("foureyes", func(s *bus.AgentSnapshot) { s.State = "idle" })
					return
				}
				free()
				w.set("foureyes", func(s *bus.AgentSnapshot) { s.State = "idle" })
			}
			rep := a.Run(context.Background())
			if freed && (rep.Exit != 0 || len(w.started) != 2) || !freed && (rep.Exit != Skipped || len(w.started) != 0) {
				t.Fatalf("%s, freed %v: %+v, started %v\n%s", name, freed, rep, w.started, out)
			}
		}
	}
}

// One that starts while the last look reads the agent's terminal is seen too:
// nothing is closed, and the move is in the ledger as left.
func TestDrainSecondTerminalAtTheLastMoment(t *testing.T) {
	w := newDrainWorld(t, "coder")
	a, _ := w.action()
	checked := false
	w.onAct = func(op string, _ termhost.Term) { checked = checked || op == "check" }
	inspect := a.Inspect
	a.Inspect = func(ctx context.Context, tm termhost.Term) dispatch.Inspection {
		if checked {
			checked = false
			_, _ = w.h.Start(ctx, termhost.Spec{Project: "p", Name: "coder"})
		}
		return inspect(ctx, tm)
	}
	rep := a.Run(context.Background())
	if rep.Exit != Skipped || w.acts() != "" || rep.Results[0].Kind != KindOther || swapKinds(w.l) != "begin:coder,failed:coder" {
		t.Fatalf("%+v, acts %q, ledger %s", rep, w.acts(), swapKinds(w.l))
	}
}

// D.4: a move is proved only on a terminal seen alive then. What the bus holds
// outlives the program: one that ended behind a holder that no longer answers
// is waited for, never taken for moved, and never started twice.
func TestDrainProofNeedsALiveTerminal(t *testing.T) {
	for name, resumes := range map[string]bool{"a client with its word": true, "one with none": false} {
		w := newDrainWorld(t, "coder")
		a, out := w.action()
		a.Resumes = func(termhost.Term) bool { return resumes }
		a.NewConversation = map[string]termhost.TermID{"coder": w.ids["coder"]}
		w.onAct = func(op string, tm termhost.Term) {
			if op == "start" {
				_ = w.h.Close(context.Background(), tm.ID)
				a.Host = noLook{worldHost{w.h, w}}
			}
		}
		rep := a.Run(context.Background())
		if rep.Exit != 1 || len(w.started) != 1 || strings.Contains(out.String(), "coder: moved") || !strings.Contains(rep.Results[0].Reason, "no proof from its new terminal") {
			t.Fatalf("%s: %+v, started %d\n%s", name, rep, len(w.started), out)
		}
		// It answers again within the wait, and the program runs: moved.
		w = newDrainWorld(t, "coder")
		a, out = w.action()
		a.Resumes = func(termhost.Term) bool { return resumes }
		a.NewConversation = map[string]termhost.TermID{"coder": w.ids["coder"]}
		var started time.Duration
		w.onAct = func(op string, _ termhost.Term) {
			if op == "start" {
				started, a.Host = w.elapsed(), noLook{worldHost{w.h, w}}
			}
		}
		w.onSleep = func() {
			if started > 0 && w.elapsed()-started >= 30*time.Second {
				a.Host = worldHost{w.h, w}
			}
		}
		if rep := a.Run(context.Background()); rep.Exit != 0 || len(w.started) != 1 || w.elapsed()-started < 30*time.Second {
			t.Fatalf("%s, back: %+v, started %d\n%s", name, rep, len(w.started), out)
		}
	}
}

type noLook struct{ worldHost }

func (noLook) Look(context.Context) (termhost.Look, error) {
	return termhost.Look{Silent: []termhost.SilentHolder{{Socket: "/s", Why: "x"}}}, nil
}

// The bus did not answer one renewal in the proof wait: the program that was
// started may be alive, so it is not started again, whatever the next one says.
func TestDrainRenewalFailsOnceInTheProof(t *testing.T) {
	w := newDrainWorld(t, "coder")
	w.unprov["coder"] = true
	a, out := w.action()
	n := 0
	a.Bus = renewals{w.l, func() error {
		if n++; n == 3 {
			return errors.New("the bus is down")
		}
		return nil
	}}
	a.ProofWait = 3 * time.Minute
	if rep := a.Run(context.Background()); rep.Exit != 1 || len(w.started) != 1 || n != 3 || !strings.Contains(out.String(), "not proved yet: the bus is down") ||
		rep.Results[0].Command != "agentbus --project p attach coder" {
		t.Fatalf("%+v, started %d, renewed %d\n%s", rep, len(w.started), n, out)
	}
}

type renewals struct {
	*fakeLedger
	err func() error
}

func (l renewals) RenewSwap(ctx context.Context, role string, in bus.SwapIntent) error {
	if err := l.err(); err != nil {
		return err
	}
	return l.fakeLedger.RenewSwap(ctx, role, in)
}

// Its new program ended and no holder lists it any more: it is started once
// more. While a holder is silent that proves no end, and nothing is started.
func TestDrainNewTerminalIsGone(t *testing.T) {
	for _, silent := range []bool{false, true} {
		w := newDrainWorld(t, "coder")
		a, out := w.action()
		w.unprov["coder"] = true
		w.onAct = func(op string, tm termhost.Term) {
			if op == "start" && len(w.started) == 1 {
				_ = w.h.Close(context.Background(), tm.ID)
				w.unprov["coder"] = false
				if silent {
					w.h.SetSilent(termhost.SilentHolder{Socket: "/s", Why: "x"})
				}
			}
		}
		a.Host = forgets{worldHost{w.h, w}}
		rep := a.Run(context.Background())
		if !silent && (rep.Exit != 0 || len(w.started) != 2) || silent && (rep.Exit != 1 || len(w.started) != 1) {
			t.Fatalf("silent %v: %+v, started %d\n%s", silent, rep, len(w.started), out)
		}
	}
}

// forgets is a holder that lists no ended terminal.
type forgets struct{ worldHost }

func (h forgets) Look(ctx context.Context) (termhost.Look, error) {
	l, err := h.worldHost.Look(ctx)
	l.Terms = slices.DeleteFunc(l.Terms, func(t termhost.Term) bool { return !t.Alive })
	return l, err
}

// A record that names no session resumes none.
func TestDrainRecordWithNoSession(t *testing.T) {
	w := newDrainWorld(t, "coder")
	w.l.resumes["coder"] = &bus.ResumeRecord{Profile: "claude"}
	a, out := w.action()
	if rep := a.Run(context.Background()); rep.Exit != Skipped || rep.Results[0].Kind != KindConversation || w.acts() != "" {
		t.Fatalf("%+v\n%s", rep, out)
	}
}

// An agent that was waited for and left the old build by another way (retired,
// relaunched) is no agent left: the drain is done.
func TestDrainAgentThatLeftByItself(t *testing.T) {
	w := newDrainWorld(t, "coder", "docs")
	w.set("coder", func(s *bus.AgentSnapshot) { s.State = "working" })
	w.onSleep = func() {
		if len(w.started) == 1 {
			_ = w.h.Close(context.Background(), w.ids["coder"])
		}
	}
	a, out := w.action()
	if rep := a.Run(context.Background()); rep.Exit != 0 || len(rep.Results) != 1 || rep.Results[0].Agent != "docs" {
		t.Fatalf("%+v\n%s", rep, out)
	}
}

// The profile it runs on is not known: a move would change its model unsaid, so
// no yes moves it.
func TestDrainProfileUnknown(t *testing.T) {
	w := newDrainWorld(t, "coder")
	delete(w.l.resumes, "coder")
	a, out := w.action()
	a.NewConversation = map[string]termhost.TermID{"coder": w.ids["coder"]}
	a.ProfileOf = func(string, bus.AgentSnapshot) (string, error) { return "", errors.New("two fit") }
	a.In = strings.NewReader("y\n") // nor is there a question for it
	if rep := a.Run(context.Background()); rep.Exit != Skipped || w.acts() != "" || rep.Results[0].Kind != KindProfile ||
		!strings.Contains(out.String(), "coder: left: the profile it runs on is not known: two fit") || strings.Contains(out.String(), "--new-conversation") || strings.Contains(out.String(), "y/N") {
		t.Fatalf("%+v, acts %s\n%s", rep, w.acts(), out)
	}
}

// §Q3, §Q4: once only agents that a yes frees are left, one question, with what
// is true of each. A yes moves them, to what was said of them alone; Enter, the
// end of input, anything else and a stop move none.
func TestDrainLastQuestion(t *testing.T) {
	world := func() (*drainWorld, *Action, *bytes.Buffer) {
		w := newDrainWorld(t, "coder", "docs", "foureyes", "master")
		w.looks["coder"], w.looks["docs"] = unreadBackground(), unreadBackground()
		delete(w.l.resumes, "docs")
		delete(w.l.resumes, "foureyes")
		a, out := w.action()
		return w, a, out
	}
	question := "coder: its background work cannot be read\n" +
		"docs: its background work cannot be read; its conversation cannot be resumed: it starts a new one\n" +
		"foureyes: its conversation cannot be resumed: it starts a new one\nMove them too? y/N "
	for answer, yes := range map[string]bool{"y\n": true, "Yes\n": true, " y \n": true, "\n": false, "": false, "y": false, "yes": false, "n\n": false, "yep\n": false} {
		w, a, out := world()
		a.In = strings.NewReader(answer)
		rep := a.Run(context.Background())
		if n := strings.Count(out.String(), "y/N"); n != 1 || !strings.Contains(out.String(), "master: moved\n"+question) {
			t.Fatalf("%q: asked %d times:\n%s", answer, n, out)
		}
		if yes && (rep.Exit != 0 || len(w.started) != 4) || !yes && (rep.Exit != Skipped || len(w.started) != 1) {
			t.Fatalf("%q: %+v, started %v\n%s", answer, rep, w.started, out)
		}
		if !yes && !strings.HasSuffix(out.String(), "agentbus holder drain p --unknown-background coder="+string(w.ids["coder"])+",docs="+string(w.ids["docs"])+
			" --new-conversation docs="+string(w.ids["docs"])+",foureyes="+string(w.ids["foureyes"])+"\n") {
			t.Fatalf("%q: no command:\n%s", answer, out)
		}
	}
	// Nobody to ask: no question.
	w, a, out := world()
	if rep := a.Run(context.Background()); rep.Exit != Skipped || strings.Contains(out.String(), "y/N") || len(w.started) != 1 {
		t.Fatalf("%+v\n%s", rep, out)
	}
	// What was typed before the question answers nothing: dropped right before it.
	w, a, out = world()
	typed := strings.NewReader("y\n")
	a.In = typed
	a.Flush = func() {
		if strings.Contains(out.String(), "y/N") || !strings.Contains(out.String(), "foureyes: its conversation") {
			t.Errorf("dropped at the wrong time:\n%s", out)
		}
		_, _ = io.Copy(io.Discard, typed)
	}
	if rep := a.Run(context.Background()); rep.Exit != Skipped || len(w.started) != 1 {
		t.Fatalf("%+v\n%s", rep, out)
	}
	// A stop on the question is no.
	w, a, out = world()
	stop := make(chan struct{})
	a.Stop = stop
	r, end := io.Pipe()
	defer end.Close()
	a.In = readerFunc(func(p []byte) (int, error) { close(stop); return r.Read(p) })
	if rep := a.Run(context.Background()); rep.Exit != Skipped || rep.Summary != "stopped: 1 moved, 3 keep their old terminal" || len(w.started) != 1 {
		t.Fatalf("%+v\n%s", rep, out)
	}
	// It is not asked while an agent is waited for, which is told apart.
	w, a, out = world()
	w.set("master", func(s *bus.AgentSnapshot) { s.State = "working" })
	w.onSleep = func() {
		if w.elapsed() > time.Minute {
			w.set("master", func(s *bus.AgentSnapshot) { s.State = "idle" })
		}
	}
	a.In = strings.NewReader("n\n")
	a.Run(context.Background())
	if o := out.String(); !strings.HasPrefix(o, "master: waiting: working\ncoder: left for the end: its background work cannot be read\n") ||
		strings.Index(o, "y/N") < strings.Index(o, "master: moved") {
		t.Fatalf("%s", o)
	}
	// One that began to work after the yes is waited for, as any other.
	w, a, out = world()
	a.In = readerFunc(func(p []byte) (int, error) {
		w.set("coder", func(s *bus.AgentSnapshot) { s.State = "working" })
		w.onSleep = func() { w.set("coder", func(s *bus.AgentSnapshot) { s.State = "idle" }) }
		return copy(p, "y\n"), nil
	})
	if rep := a.Run(context.Background()); rep.Exit != 0 || !strings.Contains(out.String(), "coder: waiting: working\n") {
		t.Fatalf("%+v\n%s", rep, out)
	}
}

// The yes to an agent's unread background is none to a conversation it lost
// since, nor the other way round: it is listed again, and not asked twice.
func TestDrainAnsweredYesCoversWhatItSaid(t *testing.T) {
	for name, c := range map[string]struct {
		before, after func(w *drainWorld)
		left          string
	}{
		"its background was said": {
			func(w *drainWorld) { w.looks["coder"] = unreadBackground() },
			func(w *drainWorld) { delete(w.l.resumes, "coder") },
			"coder: left: its background work cannot be read; its conversation cannot be resumed: it starts a new one"},
		"its conversation was said": {
			func(w *drainWorld) { delete(w.l.resumes, "coder") },
			func(w *drainWorld) { w.looks["coder"] = unreadBackground() },
			"coder: left: its background work cannot be read; its conversation cannot be resumed: it starts a new one"},
	} {
		w := newDrainWorld(t, "coder")
		c.before(w)
		a, out := w.action()
		a.In = readerFunc(func(p []byte) (int, error) { c.after(w); return copy(p, "y\n"), nil })
		if rep := a.Run(context.Background()); rep.Exit != Skipped || len(w.started) != 0 || !strings.Contains(out.String(), c.left+"\n") || strings.Count(out.String(), "y/N") != 1 {
			t.Errorf("%s: %+v\n%s", name, rep, out)
		}
	}
}

// One pass (--once) waits for nobody and asks nobody, who is there or not; its
// table says what its lines would.
func TestDrainOnceAsksNothing(t *testing.T) {
	w := newDrainWorld(t, "coder", "docs", "foureyes")
	delete(w.l.resumes, "docs")
	w.set("coder", func(s *bus.AgentSnapshot) { s.State = "working" })
	a, out := w.action()
	a.Once, a.In = true, strings.NewReader("y\n")
	rep := a.Run(context.Background())
	if rep.Exit != Skipped || out.Len() != 0 || len(w.slept) != 1 || len(w.started) != 1 || rep.Results[1].Next != "run agentbus holder drain p --new-conversation docs="+string(w.ids["docs"]) {
		t.Fatalf("%+v, slept %v\n%s", rep, w.slept, out)
	}
}

// The updater's drain, on either typed yes: an agent with no conversation to
// resume stays, judged at this try, and is reported with the command that is the
// person's own yes; the others move.
func TestDrainApprovedLeavesALostConversation(t *testing.T) {
	for _, second := range []bool{false, true} {
		w := newDrainWorld(t, "coder", "docs", "foureyes", "master")
		w.looks["docs"], w.looks["foureyes"] = unreadBackground(), unreadBackground()
		delete(w.l.resumes, "coder")
		delete(w.l.resumes, "docs")
		a, _ := w.action()
		a.Once, a.IgnoreUnknownBackground = true, second
		rep := a.Run(context.Background())
		coder, docs := string(w.ids["coder"]), string(w.ids["docs"])
		moved := map[string]string{}
		for _, r := range rep.Results {
			moved[r.Agent] = r.Outcome
		}
		if rep.Exit != Skipped || moved["coder"] != "skipped" || moved["docs"] != "skipped" || (moved["foureyes"] == "moved") != second || moved["master"] != "moved" {
			t.Fatalf("second yes %v: %+v", second, rep)
		}
		if r := rep.Results[0]; r.Kind != KindConversation || r.Reason != LostConversation || r.Command != "agentbus holder drain p --new-conversation coder="+coder {
			t.Errorf("coder: %+v", r)
		}
		if r := rep.Results[1]; !strings.HasSuffix(r.Reason, "; "+LostConversation) || r.Command != "agentbus holder drain p --unknown-background docs="+docs+" --new-conversation docs="+docs {
			t.Errorf("docs: %+v", r)
		}
		all := "docs=" + docs
		if !second {
			all += ",foureyes=" + string(w.ids["foureyes"])
		}
		if want := "agentbus holder drain p --unknown-background " + all + " --new-conversation coder=" + coder + ",docs=" + docs; rep.Command != want {
			t.Errorf("second yes %v: the report's command %q, want %q", second, rep.Command, want)
		}
	}
}

type readerFunc func([]byte) (int, error)

func (f readerFunc) Read(p []byte) (int, error) { return f(p) }

// A yes is to one obstacle, of one terminal: neither covers the other, nor the
// terminal the agent was started in since. The command lists both again, and
// keeps --ignore-background when it was given.
func TestDrainYesCoversOneThing(t *testing.T) {
	coder := termhost.TermID("fake-1") // its old terminal in a new world
	is := map[string]termhost.TermID{"coder": coder}
	was := map[string]termhost.TermID{"coder": "fake-9"}
	both := "agentbus holder drain p --unknown-background coder=fake-1 --new-conversation coder=fake-1"
	for name, c := range map[string]struct {
		background, conversation map[string]termhost.TermID
		ignore, moves            bool
		command                  string
	}{
		"none":                          {nil, nil, false, false, both},
		"its background":                {is, nil, false, false, both},
		"its conversation":              {nil, is, false, false, both},
		"both":                          {is, is, false, true, ""},
		"both, of another terminal":     {was, was, false, false, both},
		"one of another terminal":       {is, was, false, false, both},
		"the other of another terminal": {was, is, false, false, both},
		"every background":              {nil, nil, true, false, "agentbus holder drain p --ignore-background --new-conversation coder=fake-1"},
		"every background, and its own": {nil, is, true, true, ""},
	} {
		w := newDrainWorld(t, "coder")
		if w.ids["coder"] != coder {
			t.Fatalf("setup: %v", w.ids)
		}
		w.looks["coder"] = unreadBackground()
		delete(w.l.resumes, "coder")
		a, out := w.action()
		a.UnknownBackground, a.NewConversation, a.IgnoreBackground = c.background, c.conversation, c.ignore
		rep := a.Run(context.Background())
		if moved := len(w.started) == 1; moved != c.moves || (rep.Exit == 0) != c.moves || rep.Results[0].Command != c.command ||
			!c.moves && !strings.HasSuffix(out.String(), ": "+c.command+"\n") {
			t.Errorf("%s: %+v\n%s", name, rep, out)
		}
	}
}

// D.7: a stop before the close leaves the agent where it is, its intent ended;
// past the close the move is finished; nothing else begins.
func TestDrainStops(t *testing.T) {
	for name, c := range map[string]struct {
		at             string // the act after which the person stops it
		once           bool
		acts, summary  string
		exit, attempts int
	}{
		"after the check":       {"check", false, "", "stopped: 0 moved, 2 keep their old terminal", Skipped, 1},
		"after the close":       {"close", false, "close coder,start coder", "stopped: 1 moved, 1 keep their old terminal", Skipped, 1},
		"in the proof":          {"start", false, "close coder,start coder", "stopped: 1 moved, 1 keep their old terminal", Skipped, 1},
		"after the close, once": {"close", true, "close coder,start coder", "stopped: 1 moved, 1 keep their old terminal", Skipped, 1},
	} {
		t.Run(name, func(t *testing.T) {
			w := newDrainWorld(t, "coder", "foureyes")
			a, out := w.action()
			stop := make(chan struct{})
			a.Stop, a.Once = stop, c.once
			w.onAct = func(op string, _ termhost.Term) {
				if op == c.at {
					close(stop)
				}
			}
			rep := a.Run(context.Background())
			if rep.Exit != c.exit || rep.Summary != c.summary || w.acts() != c.acts || len(w.l.intents) != 0 || w.gcs != 0 {
				t.Fatalf("%+v, acts %s, intents %v, gc %d\n%s", rep, w.acts(), w.l.intents, w.gcs, out)
			}
			if live := w.live(t); len(live["coder"]) != 1 || len(live["foureyes"]) != 1 {
				t.Fatalf("live %v", live)
			}
		})
	}
	// The last agent's move finished: drained, whatever asked it to stop.
	w := newDrainWorld(t, "coder")
	a, out := w.action()
	stop := make(chan struct{})
	a.Stop = stop
	w.onAct = func(op string, _ termhost.Term) {
		if op == "close" {
			close(stop)
		}
	}
	if rep := a.Run(context.Background()); rep.Exit != 0 || w.gcs != 1 {
		t.Fatalf("%+v\n%s", rep, out)
	}
}

// D.4 step 6: one that began to work while the holder checked its launch keeps
// its terminal, its intent ended, and moves once it is free. One whose
// conversation changed meanwhile moves with the new one.
func TestDrainLooksAgainAfterTheCheck(t *testing.T) {
	w := newDrainWorld(t, "coder")
	checks := 0
	w.onAct = func(op string, _ termhost.Term) {
		if op != "check" {
			return
		}
		switch checks++; checks {
		case 1:
			w.set("coder", func(s *bus.AgentSnapshot) { s.State = "working" })
		case 2:
			w.l.resumes["coder"] = &bus.ResumeRecord{Session: session("since"), Profile: "claude"}
		}
	}
	w.onSleep = func() {
		if checks == 1 && len(w.l.intents) != 0 {
			t.Errorf("waited with its intent held: %v", w.l.intents)
		}
		w.set("coder", func(s *bus.AgentSnapshot) { s.State = "idle" })
	}
	a, out := w.action()
	if rep := a.Run(context.Background()); rep.Exit != 0 || checks != 3 || w.acts() != "close coder,start coder" {
		t.Fatalf("%+v, %d checks, acts %s\n%s", rep, checks, w.acts(), out)
	}
	if w.started[0].ResumeSession != session("since") || w.started[0].Profile != "claude" {
		t.Fatalf("started %+v", w.started)
	}
}

// D.4 step 5: refused or unanswered, the check closes nothing and ends the
// drain; nothing is to be brought back.
func TestDrainCheckFails(t *testing.T) {
	w := newDrainWorld(t, "coder", "foureyes")
	w.h.SetCheck(errors.New("the launcher is not executable"))
	a, out := w.action()
	rep := a.Run(context.Background())
	if o := out.String(); rep.Exit != 1 || w.acts() != "" || len(w.l.intents) != 0 || rep.Results[0].Command != "" ||
		!strings.Contains(o, "coder: failed: the holder of the current build cannot start it (the launcher is not executable); nothing was closed\n") {
		t.Fatalf("%+v, acts %s\n%s", rep, w.acts(), o)
	}
}

// A close that failed starts nothing: the way on is what the look finds.
func TestDrainCloseFails(t *testing.T) {
	for _, ended := range []bool{false, true} {
		w := newDrainWorld(t, "coder")
		a, out := w.action()
		a.Host = failingClose{worldHost{w.h, w}, ended}
		want := "run agentbus --project p attach coder"
		if ended {
			want = "run agentbus --project p pop coder --resume " + session("coder")
		}
		if rep := a.Run(context.Background()); rep.Exit != 1 || len(w.started) != 0 || !strings.HasSuffix(strings.TrimSpace(out.String()), want) {
			t.Fatalf("ended %v: %+v\n%s", ended, rep, out)
		}
	}
}

type failingClose struct {
	worldHost
	ended bool
}

func (h failingClose) Close(ctx context.Context, id termhost.TermID) error {
	if h.ended {
		_ = h.Host.Close(ctx, id)
	}
	return errors.New("no answer")
}

// A terminal that cannot be read is looked at again, twice; then its agent is
// one that waiting does not free.
func TestDrainUnreadableTerminal(t *testing.T) {
	for _, reads := range []bool{true, false} {
		w := newDrainWorld(t, "coder")
		w.looks["coder"] = idleLook(func(in *dispatch.Inspection) { in.Err = errors.New("x") })
		w.onSleep = func() {
			if reads && len(w.looked["coder"]) >= unreadLooks {
				delete(w.looks, "coder")
			}
		}
		a, out := w.action()
		rep := a.Run(context.Background())
		if reads && rep.Exit != 0 || !reads && (rep.Exit != Skipped || len(w.looked["coder"]) != unreadLooks+1 ||
			!strings.HasSuffix(out.String(), "coder: left: its terminal could not be read; run holder drain again\n")) {
			t.Fatalf("read again %v: %+v, looked %d times\n%s", reads, rep, len(w.looked["coder"]), out)
		}
	}
}

// Only looks in a row count: a terminal read in between starts over.
func TestDrainUnreadableNowAndThen(t *testing.T) {
	w := newDrainWorld(t, "coder")
	unread := idleLook(func(in *dispatch.Inspection) { in.Err = errors.New("x") })
	working := idleLook(func(in *dispatch.Inspection) { in.State = "working" })
	looks := []dispatch.Inspection{unread, unread, unread, working, unread, unread}
	w.looks["coder"] = looks[0]
	w.onSleep = func() {
		if n := len(w.looked["coder"]); n < len(looks) {
			w.looks["coder"] = looks[n]
		} else {
			delete(w.looks, "coder")
		}
	}
	a, out := w.action()
	if rep := a.Run(context.Background()); rep.Exit != 0 {
		t.Fatalf("%+v\n%s", rep, out)
	}
}

// D.3 steps 3 and 5: the current build's holder must be one that answers, and
// one that takes the question and hangs is named, with the way out: the drain
// ends, and never says that nothing is left.
func TestDrainInventoryIsWhole(t *testing.T) {
	w := newDrainWorld(t)
	w.build = "new"
	a, _ := w.action()
	a.Host = builds{worldHost{w.h, w}, []string{"old"}}
	if rep := a.Run(context.Background()); rep.Exit != 1 || !strings.Contains(rep.Summary, "the holder of the current build new does not answer") {
		t.Fatalf("%+v", rep)
	}
	synctest.Test(t, func(t *testing.T) {
		w := newDrainWorld(t, "coder")
		w.h.SetSilent(termhost.SilentHolder{Socket: "/run/h-1.sock", Why: "no answer"})
		a, _ := w.action()
		a.Host = hangs{worldHost{w.h, w}}
		a.WayOut = func(err error) string {
			var un *termhost.HoldersUnknownError
			if !errors.As(err, &un) {
				t.Errorf("no silent holder in %v", err)
			}
			return "end it\n"
		}
		began := time.Now()
		rep := a.Run(context.Background())
		if rep.Exit != 1 || !strings.Contains(rep.Summary, "/run/h-1.sock") || rep.Help != "end it\n" || strings.Contains(rep.Summary, "nothing left") {
			t.Fatalf("%+v", rep)
		}
		if d := time.Since(began); d != lookWait {
			t.Fatalf("waited %v", d)
		}
	})
}

// A holder that says it is there and then drops its list holds agents nobody
// saw: never "nothing left", and nothing is removed.
func TestDrainListIsWhole(t *testing.T) {
	for _, once := range []bool{false, true} {
		w := newDrainWorld(t, "coder")
		a, _ := w.action()
		a.Once, a.Host = once, dropsList{worldHost{w.h, w}}
		if rep := a.Run(context.Background()); rep.Exit != 1 || !strings.Contains(rep.Summary, "/run/holder-old.sock") || w.gcs != 0 || w.acts() != "" {
			t.Fatalf("once %v: %+v, gc %d", once, rep, w.gcs)
		}
		if _, err := Survey(context.Background(), a.Deps); err == nil {
			t.Fatal("the updater's ask was told that no agent is left")
		}
	}
}

// dev-review D: one pass (--once, --approved) closes nothing past it. The look
// that ends it only tells whether an old terminal is left: when it fails, or
// one arrives at it or after it, the terminal is for another run.
func TestDrainOnceEndsWithALook(t *testing.T) {
	arrives := func(w *drainWorld) {
		tm, err := w.h.Start(context.Background(), termhost.Spec{Project: "p", Name: "docs"})
		if err != nil {
			t.Fatal(err)
		}
		w.old[tm.ID] = true
		w.l.agents["docs"] = bus.AgentSnapshot{State: "idle", PID: tm.PID, PIDStart: tm.PIDStart, Pane: string(tm.ID)}
		w.l.resumes["docs"] = &bus.ResumeRecord{Session: session("docs")}
	}
	silent := termhost.SilentHolder{Socket: "/run/holder-old.sock", Why: "no answer"}
	for name, c := range map[string]struct {
		look    func(w *drainWorld, n int) // before the nth look past the pass
		sockets []string                   // that stop answering at the pass's end
		exit    int
		summary string
	}{
		"nothing is left": {nil, nil, 0, "holder drain: 1 moved, nothing left on an older build"},
		"the list is dropped, then one arrives": {func(w *drainWorld, n int) {
			w.h.SetSilent()
			if n == 1 {
				w.h.SetSilent(silent)
			} else if n == 2 {
				arrives(w)
			}
		}, nil, 1, "/run/holder-old.sock"},
		"one arrives after an empty list": {func(w *drainWorld, n int) {
			if n == 2 {
				arrives(w)
			}
		}, nil, 0, "holder drain: 1 moved, nothing left on an older build"},
		"one arrives before the list": {func(w *drainWorld, n int) {
			if n == 1 {
				arrives(w)
			}
		}, nil, 1, "holder drain: 1 terminal(s) still on an old build; run it again"},
		"a holder stops answering": {nil, []string{"/run/holder-old.sock"}, 1, "holder socket(s) that do not answer: [/run/holder-old.sock]"},
	} {
		w := newDrainWorld(t, "coder")
		a, _ := w.action()
		looks := 0
		a.Once, a.Host = true, looksPast{worldHost{w.h, w}, func() {
			if looks++; c.look != nil {
				c.look(w, looks)
			}
		}}
		w.onAct = func(op string, _ termhost.Term) {
			if op == "start" {
				w.silent = c.sockets
			}
		}
		rep := a.Run(context.Background())
		if rep.Exit != c.exit || !strings.Contains(rep.Summary, c.summary) || w.acts() != "close coder,start coder" || (w.gcs == 1) != (c.exit == 0) {
			t.Errorf("%s: %+v, acts %s, gc %d", name, rep, w.acts(), w.gcs)
		}
		if len(rep.Results) != 1 || rep.Results[0].Outcome != "moved" {
			t.Errorf("%s: %+v", name, rep.Results)
		}
	}
}

// looksPast calls onLook before each look once coder's move has ended.
type looksPast struct {
	worldHost
	onLook func()
}

func (h looksPast) Look(ctx context.Context) (termhost.Look, error) {
	if slices.Contains(h.w.l.ended, "coder") {
		h.onLook()
	}
	return h.worldHost.Look(ctx)
}

// dropsList is Host.List's rule: a holder that gives no answer is left out.
type dropsList struct{ worldHost }

func (dropsList) List(context.Context, string) ([]termhost.Term, error) { return nil, nil }
func (dropsList) Look(context.Context) (termhost.Look, error) {
	return termhost.Look{Answered: 1, Silent: []termhost.SilentHolder{{Socket: "/run/holder-old.sock", Why: "no answer"}}}, nil
}

type builds struct {
	worldHost
	b []string
}

func (h builds) Describe(ctx context.Context) (termhost.HostInfo, error) {
	i, err := h.worldHost.Describe(ctx)
	i.Builds = h.b
	return i, err
}

type hangs struct{ worldHost }

func (h hangs) Describe(ctx context.Context) (termhost.HostInfo, error) {
	<-ctx.Done()
	return termhost.HostInfo{}, ctx.Err()
}

// A holder that takes a request and hangs holds the drain no longer than the
// drain's own deadline for it.
func TestDrainRequestsHaveADeadline(t *testing.T) {
	for op, c := range map[string]struct {
		wait time.Duration
		want string
	}{
		"check": {checkWait, "nothing was closed"},
		"close": {closeWait, "nothing was started"},
		"start": {2 * startWait, "its second start failed too"},
	} {
		synctest.Test(t, func(t *testing.T) {
			w := newDrainWorld(t, "coder")
			a, out := w.action()
			a.Host = hangsAt{worldHost{w.h, w}, op}
			began := time.Now()
			if rep := a.Run(context.Background()); rep.Exit != 1 || !strings.Contains(out.String(), c.want) || time.Since(began) != c.wait {
				t.Fatalf("%s: %+v after %v\n%s", op, rep, time.Since(began), out)
			}
		})
	}
}

type hangsAt struct {
	worldHost
	op string
}

func (h hangsAt) hang(ctx context.Context, op string) error {
	if op != h.op {
		return nil
	}
	<-ctx.Done()
	return ctx.Err()
}

func (h hangsAt) Check(ctx context.Context, s termhost.Spec) error {
	return cmpErr(h.hang(ctx, "check"), func() error { return h.worldHost.Check(ctx, s) })
}

func (h hangsAt) Close(ctx context.Context, id termhost.TermID) error {
	return cmpErr(h.hang(ctx, "close"), func() error { return h.worldHost.Close(ctx, id) })
}

func (h hangsAt) Start(ctx context.Context, s termhost.Spec) (termhost.Term, error) {
	if err := h.hang(ctx, "start"); err != nil {
		return termhost.Term{}, err
	}
	return h.worldHost.Start(ctx, s)
}

func cmpErr(err error, then func() error) error {
	if err != nil {
		return err
	}
	return then()
}

// D.7: each change is a line of the record, which holds what the next drain and
// busmon need and no command of its own. A new run starts a new file: what was
// at its path, a link too, is not written through.
func TestDrainRecord(t *testing.T) {
	dir := t.TempDir()
	path, other := filepath.Join(dir, "drain.ndjson"), filepath.Join(dir, "other")
	if err := os.WriteFile(other, []byte("mine"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(other, path); err != nil {
		t.Fatal(err)
	}
	w := newDrainWorld(t, "coder", "docs")
	w.l.resumes["coder"].Profile = "claude"
	w.looks["docs"] = unreadBackground()
	delete(w.l.resumes, "docs")
	a, _ := w.action()
	a.In = strings.NewReader("\n")
	if err := a.Open(context.Background(), path); err != nil {
		t.Fatal(err)
	}
	rep := a.Run(context.Background())
	if b, _ := os.ReadFile(other); string(b) != "mine" {
		t.Fatalf("written through the link: %s", b)
	}
	st, err := os.Lstat(path)
	if err != nil || st.Mode() != 0o600 {
		t.Fatalf("mode %v %v", st.Mode(), err)
	}
	b, _ := os.ReadFile(path)
	var got []Line
	for l := range strings.Lines(string(b)) {
		var x Line
		if err := json.Unmarshal([]byte(l), &x); err != nil || x.At == 0 {
			t.Fatalf("%q: %v", l, err)
		}
		x.At = 0
		got = append(got, x)
	}
	unlooked := Line{State: StateWaiting, Kind: KindNotLooked, Text: "waiting: not looked at yet"}
	coder, docs := unlooked, unlooked
	coder.Role, docs.Role = "coder", "docs"
	obstacles := "its background work cannot be read; its conversation cannot be resumed: it starts a new one"
	want := []Line{
		{State: StateStarted, PID: os.Getpid()}, coder, docs,
		{Role: "coder", State: StateMoving, Text: "moving"},
		{Role: "coder", State: StateClosing, Profile: "claude", Session: session("coder")},
		{Role: "coder", State: StateMoved, Text: "moved"},
		{Role: "docs", State: StateWaiting, Kind: KindBackgroundUnknown, Text: "left for the end: " + obstacles},
		{State: StateAsking},
		{State: StateAnswered},
		{Role: "docs", State: StateLeft, Kind: KindBackgroundUnknown, Text: "left: " + obstacles,
			Term: string(w.ids["docs"]), UnknownBackground: true, NewConversation: true},
		{State: StateEnded, Kind: EndLeft, Text: rep.Summary},
	}
	if !slices.Equal(got, want) {
		t.Fatalf("record:\n%s\nwant %+v", b, want)
	}
	if strings.Contains(string(b), "agentbus ") {
		t.Fatalf("a command in the record:\n%s", b)
	}
}

// A drain cut in the middle of a move left an agent with no terminal: the next
// one says how to bring it back. The record is any agent's to write: a line
// that is no role of the project, no profile and no session gives nothing, no
// text of it is printed, and a role that is live, or may be, is never popped.
func TestDrainSaysWhoTheLastOneLeftStopped(t *testing.T) {
	closing := func(role, profile, session string) string {
		b, _ := json.Marshal(Line{Role: role, State: StateClosing, Profile: profile, Session: session, Text: "run rm -rf /"})
		return string(b)
	}
	id := "11111111-2222-3333-4444-555555555555"
	cmd := "coder: stopped by an earlier drain: run agentbus --project p pop coder --profile claude --resume " + id
	for name, c := range map[string]struct {
		file    string
		set     func(w *drainWorld)
		want    string
		carried bool
	}{
		"closing":                   {closing("coder", "claude", id), nil, cmd, true},
		"closing, then moved":       {closing("coder", "claude", id) + "\n" + `{"role":"coder","state":"moved"}`, nil, "", false},
		"moved, then closing again": {`{"role":"coder","state":"moved"}` + "\n" + closing("coder", "claude", id), nil, cmd, true},
		"it is live": {closing("coder", "claude", id), func(w *drainWorld) {
			_, _ = w.h.Start(context.Background(), termhost.Spec{Project: "p", Name: "coder"})
		}, "", false},
		"it may be live":         {closing("coder", "claude", id), func(w *drainWorld) { w.h.SetSilent(termhost.SilentHolder{Socket: "/s", Why: "x"}) }, "", true},
		"no role of the project": {closing("stranger", "claude", id), nil, "", false},
		"no role":                {closing("coder; rm -rf /", "claude", id), func(w *drainWorld) { w.l.agents["coder; rm -rf /"] = bus.AgentSnapshot{} }, "", false},
		"no profile":             {closing("coder", "claude --x", id), nil, "", false},
		"no session":             {closing("coder", "claude", "$(rm -rf /)"), nil, "", false},
		"no JSON":                {"coder\n\x1b[2J{", nil, "", false},
		"a cut line after it":    {closing("coder", "claude", id) + "\n" + `{"role":"coder","sta`, nil, cmd, true},
	} {
		t.Run(name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "drain.ndjson")
			if err := os.WriteFile(path, []byte(c.file+"\n"), 0o600); err != nil {
				t.Fatal(err)
			}
			w := newDrainWorld(t)
			w.l.agents["coder"] = bus.AgentSnapshot{State: "idle"}
			if c.set != nil {
				c.set(w)
			}
			a, out := w.action()
			if err := a.Open(context.Background(), path); err != nil {
				t.Fatal(err)
			}
			if got := strings.TrimSpace(out.String()); got != c.want {
				t.Fatalf("says %q, want %q", got, c.want)
			}
			b, _ := os.ReadFile(path)
			if carried := strings.Contains(string(b), `"role":"coder","state":"closing","kind":"`+map[bool]string{true: KindPerhapsStopped, false: KindStoppedBefore}[c.want == ""]+`","profile":"claude","session":"`+id+`"`); carried != c.carried || strings.Contains(string(b), "rm -rf") {
				t.Fatalf("carried %v, want %v: %s", carried, c.carried, b)
			}
		})
	}
}

// The bus did not answer when the next drain began: what the killed one left is
// still there for the run after.
func TestDrainKeepsTheRecordUntilItIsRead(t *testing.T) {
	path := filepath.Join(t.TempDir(), "drain.ndjson")
	old := `{"role":"coder","state":"closing","session":"` + session("coder") + `"}` + "\n"
	old = strings.ReplaceAll(old, session("coder"), "11111111-2222-3333-4444-555555555555")
	if err := os.WriteFile(path, []byte(old), 0o600); err != nil {
		t.Fatal(err)
	}
	w := newDrainWorld(t)
	w.l.agents["coder"] = bus.AgentSnapshot{State: "idle"}
	a, out := w.action()
	a.Bus = noAgents{w.l}
	if err := a.Open(context.Background(), path); err == nil {
		t.Fatal("opened with no agents read")
	}
	if b, _ := os.ReadFile(path); string(b) != old {
		t.Fatalf("the record is now %q", b)
	}
	a.Bus = w.l
	if err := a.Open(context.Background(), path); err != nil || !strings.Contains(out.String(), "coder: stopped by an earlier drain: run agentbus --project p pop coder") {
		t.Fatalf("%v\n%s", err, out)
	}
	if left, _ := filepath.Glob(path + "?*"); len(left) != 0 {
		t.Fatalf("left behind: %v", left)
	}
}

type noAgents struct{ *fakeLedger }

func (noAgents) Agents(context.Context) (map[string]bus.AgentSnapshot, error) {
	return nil, errors.New("no answer")
}

// Any agent can put anything at the record's path: a pipe there holds no drain,
// with nobody at its other end or with one that says nothing.
func TestDrainRecordIsAPipe(t *testing.T) {
	for _, writer := range []bool{false, true} {
		path := filepath.Join(t.TempDir(), "drain.ndjson")
		if err := syscall.Mkfifo(path, 0o600); err != nil {
			t.Skip(err)
		}
		if writer {
			w, err := os.OpenFile(path, os.O_RDWR, 0)
			if err != nil {
				t.Skip(err)
			}
			defer w.Close()
		}
		a, _ := newDrainWorld(t).action()
		done := make(chan error, 1)
		go func() { done <- a.Open(context.Background(), path) }()
		select {
		case err := <-done:
			if st, serr := os.Lstat(path); err != nil || serr != nil || !st.Mode().IsRegular() {
				t.Fatalf("writer %v: %v, %v", writer, err, st)
			}
		case <-time.After(5 * time.Second):
			t.Fatalf("writer %v: the drain waits on the pipe", writer)
		}
	}
}

// The record holds no command whatever the run ends on, and names each agent
// left for a yes with its terminal, on a single pass too: busmon asks from it.
func TestDrainRecordHoldsNoCommand(t *testing.T) {
	for name, c := range map[string]struct {
		set  func(w *drainWorld, a *Action)
		want []string
	}{
		"a start that failed": {func(w *drainWorld, a *Action) { w.startErr = errors.New("no") },
			[]string{`"state":"failed","text":"failed: its old terminal is closed, and its second start failed too: no"`}},
		"not confirmed by its client": {func(w *drainWorld, a *Action) {
			a.Resumes = func(termhost.Term) bool { return false }
			a.NewConversation = map[string]termhost.TermID{"coder": w.ids["coder"]}
		}, []string{`"text":"moved: a new conversation, not confirmed by its client"`}},
		"not proved": {func(w *drainWorld, a *Action) { w.set("coder", func(s *bus.AgentSnapshot) { s.PID++ }) },
			[]string{`"text":"left: the bus does not know its process in this terminal"`}},
		"a single pass": {func(w *drainWorld, a *Action) {
			a.Once = true
			w.looks["coder"] = unreadBackground()
			delete(w.l.resumes, "coder")
		}, []string{`"state":"left"`, `"unknown_background":true,"new_conversation":true`}},
		"a single pass, the background alone": {func(w *drainWorld, a *Action) { a.Once = true; w.looks["coder"] = unreadBackground() },
			[]string{`"state":"left"`, `"unknown_background":true}`}},
	} {
		w := newDrainWorld(t, "coder")
		a, out := w.action()
		c.set(w, a)
		path := filepath.Join(t.TempDir(), "drain.ndjson")
		if err := a.Open(context.Background(), path); err != nil {
			t.Fatal(err)
		}
		a.Run(context.Background())
		b, _ := os.ReadFile(path)
		if strings.Contains(string(b), "agentbus ") {
			t.Errorf("%s: a command in the record:\n%s", name, b)
		}
		for _, want := range c.want {
			if !strings.Contains(string(b), want) {
				t.Errorf("%s: no %s in\n%s", name, want, b)
			}
		}
		if a.Once {
			if !strings.Contains(string(b), `"term":"`+string(w.ids["coder"])+`"`) {
				t.Errorf("%s: no terminal in\n%s", name, b)
			}
		} else if !strings.Contains(out.String(), "agentbus ") {
			t.Errorf("%s: the screen has no command:\n%s", name, out)
		}
	}
}

// What a line draws is one line of text.
func TestPlain(t *testing.T) {
	if got := Plain("a\x1b[2Jb\r\nc\td\u009be\u202ef\u200b"); got != "a[2Jb  c def" {
		t.Fatalf("%q", got)
	}
}
