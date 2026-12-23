package holderdrain

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"strings"
	"testing"
	"time"

	"github.com/netbja/agent-bus-monitor/agentstate"
	"github.com/netbja/agent-bus-monitor/bus"
	"github.com/netbja/agent-bus-monitor/dispatch"
	"github.com/netbja/agent-bus-monitor/termhost"
	"github.com/netbja/agent-bus-monitor/termhost/fake"
)

// fakeLedger is the bus as the drain sees it.
type fakeLedger struct {
	agents  map[string]bus.AgentSnapshot
	resumes map[string]*bus.ResumeRecord
	intents map[string]bus.SwapIntent
	swaps   []bus.SwapEvent // begin, failed, reloaded, in order
	ended   []string
	wakes   map[string][]string // per agent, the wake states the next reads return (the last one stays)
	events  []bus.TermEvent
	busy    map[string]bool   // a swap already holds the role
	onRenew func(role string) // at each renewal, before it is judged
}

func (l *fakeLedger) Agents(context.Context) (map[string]bus.AgentSnapshot, error) {
	out := map[string]bus.AgentSnapshot{}
	for k, v := range l.agents {
		out[k] = v
	}
	return out, nil
}
func (l *fakeLedger) ResumeOf(_ context.Context, a string) (*bus.ResumeRecord, error) {
	return l.resumes[a], nil
}
func (l *fakeLedger) BeginSwap(_ context.Context, role string, in bus.SwapIntent, ev ...bus.SwapEvent) error {
	if l.busy[role] {
		return bus.ErrSwapInProgress
	}
	if _, held := l.intents[role]; held {
		return bus.ErrSwapInProgress
	}
	l.intents[role] = in
	e := ev[0]
	e.Role, e.Event = role, bus.SwapBegin
	l.swaps = append(l.swaps, e)
	return nil
}
func (l *fakeLedger) RenewSwap(_ context.Context, role string, in bus.SwapIntent) error {
	if l.onRenew != nil {
		l.onRenew(role)
	}
	if l.intents[role] != in || in.Nonce == "" {
		return bus.ErrNotOwnIntent
	}
	return nil
}
func (l *fakeLedger) EndOwnSwap(_ context.Context, role string, in bus.SwapIntent) error {
	if held, ok := l.intents[role]; ok && (held != in || in.Nonce == "") {
		return bus.ErrNotOwnIntent
	}
	delete(l.intents, role)
	l.ended = append(l.ended, role)
	return nil
}
func (l *fakeLedger) LogSwap(_ context.Context, e bus.SwapEvent) error {
	l.swaps = append(l.swaps, e)
	return nil
}
func (l *fakeLedger) FinishReload(_ context.Context, e bus.SwapEvent) error {
	e.Event, e.Kind = bus.SwapReloaded, bus.SwapKindReload
	l.swaps = append(l.swaps, e)
	return nil
}
func (l *fakeLedger) Wake(_ context.Context, a string) (bus.WakeRecord, bool, error) {
	ws := l.wakes[a]
	if len(ws) == 0 {
		return bus.WakeRecord{}, false, nil
	}
	st := ws[0]
	if len(ws) > 1 {
		l.wakes[a] = ws[1:]
	}
	return bus.WakeRecord{State: st}, true, nil
}
func (l *fakeLedger) AppendEvent(_ context.Context, e bus.TermEvent) (string, error) {
	l.events = append(l.events, e)
	return "1-0", nil
}

// drainWorld is a project on the fake host: terminals started before the
// "upgrade" are the old build's, every later one the current build's. Each
// agent proved itself in its old terminal; a new terminal's agent proves
// itself when started (unless unprov).
type drainWorld struct {
	h        *fake.Host
	l        *fakeLedger
	old      map[termhost.TermID]bool
	ids      map[string]termhost.TermID // each agent's old terminal
	looks    map[string]dispatch.Inspection
	unprov   map[string]bool
	ops      []string // the host's acts, in order
	startErr error
	onStart  func()                           // at each start, before startErr
	onAct    func(op string, t termhost.Term) // after each act that went well: check, close, start
	onSleep  func()                           // after each wait
	silent   []string                         // socket files that do not answer
	gcs      int
	looked   map[string][]time.Duration // each Inspect of an agent, at the world's clock
	slept    []time.Duration
	clock    time.Time
	started  []termhost.Spec
	build    string // the current one, "" not checked
}

func newDrainWorld(t *testing.T, agents ...string) *drainWorld {
	t.Helper()
	w := &drainWorld{h: fake.New(), old: map[termhost.TermID]bool{}, ids: map[string]termhost.TermID{}, looks: map[string]dispatch.Inspection{},
		unprov: map[string]bool{},
		l: &fakeLedger{agents: map[string]bus.AgentSnapshot{}, resumes: map[string]*bus.ResumeRecord{}, intents: map[string]bus.SwapIntent{},
			wakes: map[string][]string{}, busy: map[string]bool{}}}
	for _, a := range agents {
		tm, err := w.h.Start(context.Background(), termhost.Spec{Project: "p", Name: a})
		if err != nil {
			t.Fatal(err)
		}
		w.old[tm.ID], w.ids[a] = true, tm.ID
		w.l.agents[a] = bus.AgentSnapshot{State: "idle", PID: tm.PID, PIDStart: tm.PIDStart, Pane: string(tm.ID)}
		w.l.resumes[a] = &bus.ResumeRecord{Session: session(a)}
	}
	return w
}

// session is the conversation a of a drainWorld resumes.
func session(a string) string { return "aaaaaaaa-0000-0000-0000-" + a }

// Drain is the single pass on d; Run prints its table, RunJSON its JSON.
func Drain(ctx context.Context, d Deps) Report { return (&Action{Deps: d, Once: true}).Run(ctx) }

func Run(ctx context.Context, d Deps, out io.Writer) int {
	rep := Drain(ctx, d)
	WriteTable(out, rep)
	return rep.Exit
}

func RunJSON(ctx context.Context, d Deps, out io.Writer) int {
	rep := Drain(ctx, d)
	WriteJSON(out, rep)
	return rep.Exit
}

// worldHost records the host's acts; a started agent proves itself.
type worldHost struct {
	termhost.Host
	w *drainWorld
}

func (h worldHost) Start(ctx context.Context, sp termhost.Spec) (termhost.Term, error) {
	h.w.ops = append(h.w.ops, "start "+sp.Name)
	h.w.started = append(h.w.started, sp)
	if h.w.onStart != nil {
		h.w.onStart()
	}
	if h.w.startErr != nil {
		return termhost.Term{}, h.w.startErr
	}
	t, err := h.Host.Start(ctx, sp)
	if err == nil && !h.w.unprov[sp.Name] {
		h.w.l.agents[sp.Name] = bus.AgentSnapshot{State: "idle", PID: t.PID, PIDStart: t.PIDStart, Pane: string(t.ID), IdentSession: "new"}
	}
	return t, h.done("start", t, err)
}

func (h worldHost) done(op string, t termhost.Term, err error) error {
	if err == nil && h.w.onAct != nil {
		h.w.onAct(op, t)
	}
	return err
}

func (h worldHost) Check(ctx context.Context, sp termhost.Spec) error {
	return h.done("check", termhost.Term{Name: sp.Name}, h.Host.Check(ctx, sp))
}

func (h worldHost) Close(ctx context.Context, id termhost.TermID) error {
	h.w.ops = append(h.w.ops, "close "+string(id))
	return h.done("close", termhost.Term{ID: id}, h.Host.Close(ctx, id))
}

func (h worldHost) Describe(context.Context) (termhost.HostInfo, error) {
	info := termhost.HostInfo{Builds: []string{h.w.build}, Sockets: []string{"/run/holder-cur.sock", "/run/holder-old.sock"}}
	for _, s := range h.w.silent {
		for i, k := range info.Sockets {
			if k == s {
				info.Sockets = append(info.Sockets[:i], info.Sockets[i+1:]...)
				break
			}
		}
	}
	return info, nil
}

func (w *drainWorld) deps() Deps {
	return Deps{
		Project: "p",
		Build:   w.build,
		Host:    worldHost{w.h, w},
		Bus:     w.l,
		Old:     func(t termhost.Term) bool { return w.old[t.ID] },
		Sockets: func() ([]string, error) { return []string{"/run/holder-cur.sock", "/run/holder-old.sock"}, nil },
		Inspect: func(_ context.Context, t termhost.Term) dispatch.Inspection {
			if w.looked == nil {
				w.looked = map[string][]time.Duration{}
			}
			w.looked[t.Name] = append(w.looked[t.Name], w.clock.Sub(time.Time{}))
			if in, ok := w.looks[t.Name]; ok {
				return in
			}
			return idleLook(func(*dispatch.Inspection) {})
		},
		GC: func() error { w.gcs++; return nil },
		Sleep: func(d time.Duration) {
			w.slept = append(w.slept, d)
			if w.clock = w.clock.Add(d); w.onSleep != nil {
				w.onSleep()
			}
		},
		Now:       func() time.Time { return w.clock },
		Window:    10 * time.Second,
		WakeWait:  10 * time.Second,
		ProofWait: time.Minute,
		ProofPoll: time.Second,
	}
}

// idleLook is an idle terminal with no background work, then f.
func idleLook(f func(*dispatch.Inspection)) dispatch.Inspection {
	in := dispatch.Inspection{State: "idle", Background: &agentstate.Judgement{State: agentstate.BackgroundNone}}
	f(&in)
	return in
}

func (w *drainWorld) live(t *testing.T) map[string][]termhost.TermID {
	t.Helper()
	terms, err := w.h.List(context.Background(), "p")
	if err != nil {
		t.Fatal(err)
	}
	out := map[string][]termhost.TermID{}
	for _, tm := range terms {
		if tm.Alive {
			out[tm.Name] = append(out[tm.Name], tm.ID)
		}
	}
	return out
}

func swapKinds(l *fakeLedger) string {
	var out []string
	for _, e := range l.swaps {
		out = append(out, e.Event+":"+e.Role)
	}
	return strings.Join(out, ",")
}

// Every old terminal is moved by the reload protocol, one agent at a time:
// the reload intent (the dispatcher holds off), the old terminal closed
// BEFORE the new one starts (two clients never run one session), the resume
// session passed, the proof, the reloaded entry, the intent ended; the gc
// once nothing is left on the old build.
func TestHolderDrainMovesEachOldTerminal(t *testing.T) {
	w := newDrainWorld(t, "coder", "foureyes", "architect")
	if err := w.h.Close(context.Background(), w.ids["architect"]); err != nil { // its program ended: nothing to move
		t.Fatal(err)
	}
	w.l.resumes["coder"] = &bus.ResumeRecord{Session: "11111111-2222-3333-4444-555555555555", Profile: "claude"}
	var out bytes.Buffer
	if code := Run(context.Background(), w.deps(), &out); code != 0 {
		t.Fatalf("exit %d:\n%s", code, out.String())
	}
	live := w.live(t)
	for _, a := range []string{"coder", "foureyes"} {
		if len(live[a]) != 1 || w.old[live[a][0]] {
			t.Fatalf("%s: live terminals %v", a, live[a])
		}
	}
	if got := strings.Join(w.ops, ","); got != "close "+string(w.ids["coder"])+",start coder,close "+string(w.ids["foureyes"])+",start foureyes" {
		t.Fatalf("host acts %s", got)
	}
	if w.started[0] != (termhost.Spec{Project: "p", Name: "coder", Profile: "claude", ResumeSession: "11111111-2222-3333-4444-555555555555", Sole: true}) ||
		w.started[1] != (termhost.Spec{Project: "p", Name: "foureyes", ResumeSession: session("foureyes"), Sole: true}) {
		t.Fatalf("started %+v", w.started)
	}
	if got := swapKinds(w.l); got != "begin:coder,reloaded:coder,begin:foureyes,reloaded:foureyes" {
		t.Fatalf("ledger %s", got)
	}
	if b := w.l.swaps[0]; b.Kind != bus.SwapKindReload || b.By != "holder-drain" || b.OldPID != w.l.swaps[0].OldPID || b.OldPane != string(w.ids["coder"]) {
		t.Fatalf("begin %+v", b)
	}
	if r := w.l.swaps[1]; r.NewPane != string(live["coder"][0]) || r.NewPID == 0 {
		t.Fatalf("reloaded %+v (live %v)", r, live["coder"])
	}
	if len(w.l.intents) != 0 || strings.Join(w.l.ended, ",") != "coder,foureyes" {
		t.Fatalf("intents left %v, ended %v", w.l.intents, w.l.ended)
	}
	var kinds []string
	for _, e := range w.l.events {
		kinds = append(kinds, e.Kind+":"+e.Agent)
	}
	if got := strings.Join(kinds, ","); got != "relaunch:coder,relaunch:foureyes,holder-drained:" {
		t.Fatalf("events %s", got)
	}
	if w.gcs != 1 {
		t.Fatalf("gc ran %d times", w.gcs)
	}
	if len(w.slept) == 0 || w.slept[0] < 10*time.Second { // two looks a window apart judge background work
		t.Fatalf("no sampling window: %v", w.slept)
	}
	for _, a := range []string{"coder", "foureyes"} { // each looked at once before the window, then after it
		if l := w.looked[a]; len(l) < 2 || l[0] != 0 || l[1] < 10*time.Second {
			t.Fatalf("%s looked at %v", a, l)
		}
	}
}

// What skips an agent: its old terminal stays, nothing is started for it,
// no intent is left, the gc does not run, and the exit says to run it again.
func TestHolderDrainSkips(t *testing.T) {
	cases := map[string]func(w *drainWorld){
		"declared working": func(w *drainWorld) { s := w.l.agents["coder"]; s.State = "working"; w.l.agents["coder"] = s },
		"seen working": func(w *drainWorld) {
			w.looks["coder"] = idleLook(func(in *dispatch.Inspection) { in.State = "working" })
		},
		"blocked": func(w *drainWorld) {
			w.looks["coder"] = idleLook(func(in *dispatch.Inspection) { in.State = "blocked" })
		},
		"person active": func(w *drainWorld) { w.looks["coder"] = idleLook(func(in *dispatch.Inspection) { in.Focused = true }) },
		"unreadable": func(w *drainWorld) {
			w.looks["coder"] = idleLook(func(in *dispatch.Inspection) { in.Err = errors.New("x") })
		},
		"gone": func(w *drainWorld) { w.looks["coder"] = idleLook(func(in *dispatch.Inspection) { in.Gone = true }) },
		"background running": func(w *drainWorld) {
			w.looks["coder"] = idleLook(func(in *dispatch.Inspection) {
				in.Background = &agentstate.Judgement{State: agentstate.BackgroundRunning}
			})
		},
		"background unknown": func(w *drainWorld) {
			w.looks["coder"] = idleLook(func(in *dispatch.Inspection) { in.Background = &agentstate.Judgement{} })
		},
		"no judgement": func(w *drainWorld) {
			w.looks["coder"] = idleLook(func(in *dispatch.Inspection) { in.Background = nil })
		},
		"draft": func(w *drainWorld) { w.h.SetActivity(w.ids["coder"], termhost.Activity{Draft: true}) },
		"not proved here": func(w *drainWorld) {
			s := w.l.agents["coder"]
			s.PID = 99999
			w.l.agents["coder"] = s
		},
		"unknown to the bus":  func(w *drainWorld) { delete(w.l.agents, "coder") },
		"a swap in progress":  func(w *drainWorld) { w.l.busy["coder"] = true },
		"a wake still typing": func(w *drainWorld) { w.l.wakes["coder"] = []string{"prompting"} },
	}
	for name, set := range cases {
		t.Run(name, func(t *testing.T) {
			w := newDrainWorld(t, "coder", "foureyes")
			set(w)
			var out bytes.Buffer
			if code := Run(context.Background(), w.deps(), &out); code != Skipped {
				t.Fatalf("exit %d, want %d:\n%s", code, Skipped, out.String())
			}
			live := w.live(t)
			if len(live["coder"]) != 1 || live["coder"][0] != w.ids["coder"] {
				t.Fatalf("coder was touched: %v", live["coder"])
			}
			if len(live["foureyes"]) != 1 || w.old[live["foureyes"][0]] {
				t.Fatalf("foureyes was not moved: %v", live["foureyes"])
			}
			for _, sp := range w.started {
				if sp.Name == "coder" {
					t.Fatal("a terminal was started for a skipped agent")
				}
			}
			if w.gcs != 0 || len(w.l.intents) != 0 {
				t.Fatalf("gc %d, intents left %v", w.gcs, w.l.intents)
			}
			row := false // the table's row for coder (holder-drain-ux)
			for _, l := range strings.Split(out.String(), "\n") {
				if f := strings.Fields(l); len(f) > 2 && f[0] == "coder" && f[1] == "skipped" {
					row = true
				}
			}
			if !row {
				t.Fatalf("output:\n%s", out.String())
			}
		})
	}
}

// A wake being typed when the intent is written is waited out, then the
// agent is moved.
func TestHolderDrainWaitsOutAWake(t *testing.T) {
	w := newDrainWorld(t, "coder")
	w.l.wakes["coder"] = []string{"prompting", "prompting", "prompted"}
	var out bytes.Buffer
	if code := Run(context.Background(), w.deps(), &out); code != 0 {
		t.Fatalf("exit %d:\n%s", code, out.String())
	}
}

// After the intent, the same idle process is checked again: one that
// changed, or started working, is left as it is.
func TestHolderDrainRechecksAfterTheIntent(t *testing.T) {
	for name, change := range map[string]func(s *bus.AgentSnapshot){
		"another process": func(s *bus.AgentSnapshot) { s.PIDStart++ },
		"now working":     func(s *bus.AgentSnapshot) { s.State = "working" },
	} {
		w := newDrainWorld(t, "coder")
		d := w.deps()
		d.Bus = &changingLedger{fakeLedger: w.l, after: func() { s := w.l.agents["coder"]; change(&s); w.l.agents["coder"] = s }}
		var out bytes.Buffer
		if code := Run(context.Background(), d, &out); code != Skipped || len(w.ops) != 0 {
			t.Fatalf("%s: exit %d, acts %v:\n%s", name, code, w.ops, out.String())
		}
		if got := swapKinds(w.l); got != "begin:coder,failed:coder" || len(w.l.intents) != 0 {
			t.Fatalf("%s: ledger %s, intents %v", name, got, w.l.intents)
		}
	}
}

// changingLedger changes the agent right after the intent is written.
type changingLedger struct {
	*fakeLedger
	after func()
}

func (c *changingLedger) BeginSwap(ctx context.Context, role string, in bus.SwapIntent, ev ...bus.SwapEvent) error {
	err := c.fakeLedger.BeginSwap(ctx, role, in, ev...)
	if err == nil {
		c.after()
	}
	return err
}

// --ignore-background (the person's) moves an agent whose background work
// runs or is unknown; it lifts nothing else.
func TestHolderDrainIgnoreBackground(t *testing.T) {
	for name, look := range map[string]dispatch.Inspection{
		"running": idleLook(func(in *dispatch.Inspection) {
			in.Background = &agentstate.Judgement{State: agentstate.BackgroundRunning}
		}),
		"unknown": idleLook(func(in *dispatch.Inspection) { in.Background = &agentstate.Judgement{} }),
		"nil":     idleLook(func(in *dispatch.Inspection) { in.Background = nil }),
	} {
		w := newDrainWorld(t, "coder")
		w.looks["coder"] = look
		d := w.deps()
		d.IgnoreBackground = true
		var out bytes.Buffer
		if code := Run(context.Background(), d, &out); code != 0 {
			t.Fatalf("%s: exit %d:\n%s", name, code, out.String())
		}
	}
	w := newDrainWorld(t, "coder")
	w.looks["coder"] = idleLook(func(in *dispatch.Inspection) { in.Focused = true })
	d := w.deps()
	d.IgnoreBackground = true
	var out bytes.Buffer
	if code := Run(context.Background(), d, &out); code != Skipped {
		t.Fatalf("--ignore-background lifted a person active: exit %d", code)
	}
}

// A holder socket that does not answer: its terminals are unseen, so the
// drain does nothing and never calls the project drained (reviewer-codex).
func TestHolderDrainNeedsEveryHolder(t *testing.T) {
	w := newDrainWorld(t, "coder")
	w.silent = []string{"/run/holder-old.sock"}
	var out bytes.Buffer
	if code := Run(context.Background(), w.deps(), &out); code != 1 || len(w.ops) != 0 || w.gcs != 0 || len(w.l.events) != 0 {
		t.Fatalf("exit %d acts %v gc %d events %v:\n%s", code, w.ops, w.gcs, w.l.events, out.String())
	}
	if !strings.Contains(out.String(), "do not answer") {
		t.Fatalf("output:\n%s", out.String())
	}
	// One that goes silent during the drain: moved, but not called drained.
	w = newDrainWorld(t, "coder")
	d := w.deps()
	d.GC = func() error { w.gcs++; return nil }
	silence := d.Host.(worldHost)
	d.Bus = &changingLedger{fakeLedger: w.l, after: func() { w.silent = []string{"/run/holder-old.sock"} }}
	d.Host = silence
	out.Reset()
	if code := Run(context.Background(), d, &out); code != 1 || w.gcs != 0 {
		t.Fatalf("exit %d gc %d:\n%s", code, w.gcs, out.String())
	}
	for _, e := range w.l.events {
		if e.Kind == bus.EventHolderDrained {
			t.Fatal("called drained with a holder silent")
		}
	}
}

// A start that fails after the old terminal closed: exit 1, the failure in
// the ledger with the way back, the intent ended, the drain stopped.
func TestHolderDrainStartFails(t *testing.T) {
	w := newDrainWorld(t, "coder", "foureyes")
	w.startErr = errors.New("refused")
	w.l.resumes["coder"] = &bus.ResumeRecord{Session: "11111111-2222", Profile: "claude"}
	var out bytes.Buffer
	if code := Run(context.Background(), w.deps(), &out); code != 1 {
		t.Fatalf("exit %d:\n%s", code, out.String())
	}
	if got := swapKinds(w.l); got != "begin:coder,failed:coder" || !strings.Contains(w.l.swaps[1].Error, "start:") || len(w.l.intents) != 0 {
		t.Fatalf("ledger %s %+v", got, w.l.swaps)
	}
	// The way back is the pop of this very agent: up would not start a pop role.
	if !strings.Contains(out.String(), "agentbus --project p pop coder --profile claude --resume 11111111-2222") || strings.Contains(out.String(), "agentbus up") ||
		strings.Contains(out.String(), "attach") || w.gcs != 0 {
		t.Fatalf("output:\n%s", out.String())
	}
	if live := w.live(t); len(live["foureyes"]) != 1 || live["foureyes"][0] != w.ids["foureyes"] {
		t.Fatalf("the drain went on: %v", live)
	}
}

// A new terminal that never proves itself is left running (the old one is
// already closed: closing it would leave no agent); exit 1, said so.
func TestHolderDrainUnproved(t *testing.T) {
	w := newDrainWorld(t, "coder")
	w.unprov["coder"] = true
	var out bytes.Buffer
	if code := Run(context.Background(), w.deps(), &out); code != 1 {
		t.Fatalf("exit %d:\n%s", code, out.String())
	}
	live := w.live(t)
	if len(live["coder"]) != 1 || w.old[live["coder"][0]] {
		t.Fatalf("coder: %v", live["coder"])
	}
	if got := swapKinds(w.l); got != "begin:coder,failed:coder" || !strings.Contains(out.String(), "left running") || w.gcs != 0 || len(w.l.intents) != 0 {
		t.Fatalf("ledger %s gc %d intents %v:\n%s", got, w.gcs, w.l.intents, out.String())
	}
	if !strings.Contains(out.String(), "agentbus --project p attach coder") || strings.Contains(out.String(), " pop ") { // it is alive: a pop would be refused
		t.Fatalf("output:\n%s", out.String())
	}
}

// Nothing on an old build: nothing started, no window waited, the gc runs.
func TestHolderDrainNothingToDo(t *testing.T) {
	w := newDrainWorld(t)
	if _, err := w.h.Start(context.Background(), termhost.Spec{Project: "p", Name: "coder"}); err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	if code := Run(context.Background(), w.deps(), &out); code != 0 || len(w.started) != 0 || w.gcs != 1 || len(w.slept) != 0 {
		t.Fatalf("exit %d started %v gc %d slept %v:\n%s", code, w.started, w.gcs, w.slept, out.String())
	}
}

// inTerm: the agent's verified process is the terminal's program or in its
// tree, with the same start time; never another process.
func TestInTerm(t *testing.T) {
	h := fake.New()
	nt, err := h.Start(context.Background(), termhost.Spec{Project: "p", Name: "coder"})
	if err != nil {
		t.Fatal(err)
	}
	h.SetProcesses(nt.ID, termhost.Proc{PID: 4242, PPID: nt.PID, Start: 77})
	for _, c := range []struct {
		name string
		s    bus.AgentSnapshot
		want bool
	}{
		{"the program", bus.AgentSnapshot{PID: nt.PID, PIDStart: nt.PIDStart}, true},
		{"a descendant", bus.AgentSnapshot{PID: 4242, PIDStart: 77}, true},
		{"a descendant's pid, another start", bus.AgentSnapshot{PID: 4242, PIDStart: 78}, false},
		{"the program's pid, another start", bus.AgentSnapshot{PID: nt.PID, PIDStart: nt.PIDStart + 1}, false},
		{"another process", bus.AgentSnapshot{PID: 9, PIDStart: 1}, false},
		{"unverified", bus.AgentSnapshot{}, false},
	} {
		if got, err := inTerm(context.Background(), h, c.s, nt); got != c.want || err != nil {
			t.Errorf("%s: %v %v", c.name, got, err)
		}
	}
}

// A terminal that appears on an old build during the drain (an old holder
// still takes one) leaves the project not drained: no gc, no event.
func TestHolderDrainNewOldTerminal(t *testing.T) {
	w := newDrainWorld(t, "coder")
	d := w.deps()
	d.Bus = &changingLedger{fakeLedger: w.l, after: func() {
		tm, err := w.h.Start(context.Background(), termhost.Spec{Project: "p", Name: "sentinel"})
		if err != nil {
			t.Fatal(err)
		}
		w.old[tm.ID] = true
	}}
	var out bytes.Buffer
	if code := Run(context.Background(), d, &out); code != 1 || w.gcs != 0 {
		t.Fatalf("exit %d gc %d:\n%s", code, w.gcs, out.String())
	}
	for _, e := range w.l.events {
		if e.Kind == bus.EventHolderDrained {
			t.Fatal("called drained with an old terminal left")
		}
	}
}

// quiet-update-drain §5.2, §6: IgnoreUnknownBackground, the second yes,
// moves an agent whose background state is unknown (no judgement, or one
// judged unknown: every Codex, Grok, Kimi, agy), never one whose background
// work is running; it lifts nothing else.
func TestHolderDrainIgnoreUnknownBackground(t *testing.T) {
	for name, c := range map[string]struct {
		look dispatch.Inspection
		code int
	}{
		"unknown": {idleLook(func(in *dispatch.Inspection) { in.Background = &agentstate.Judgement{} }), 0},
		"nil":     {idleLook(func(in *dispatch.Inspection) { in.Background = nil }), 0},
		"running": {idleLook(func(in *dispatch.Inspection) {
			in.Background = &agentstate.Judgement{State: agentstate.BackgroundRunning}
		}), Skipped},
		"person active, unknown": {idleLook(func(in *dispatch.Inspection) { in.Background, in.Focused = nil, true }), Skipped},
		"working, unknown":       {idleLook(func(in *dispatch.Inspection) { in.Background, in.State = nil, "working" }), Skipped},
	} {
		w := newDrainWorld(t, "coder")
		w.looks["coder"] = c.look
		d := w.deps()
		d.IgnoreUnknownBackground = true
		var out bytes.Buffer
		if code := Run(context.Background(), d, &out); code != c.code {
			t.Fatalf("%s: exit %d, want %d:\n%s", name, code, c.code, out.String())
		}
	}
}

// The survey says which agents no yes of the updater's ask moves: a session lost,
// and a client whose resume is not verified.
func TestHolderDrainSurveyNoResume(t *testing.T) {
	w := newDrainWorld(t, "coder", "docs", "reviewer-codex")
	delete(w.l.resumes, "docs")
	d := w.deps()
	d.Resumes = func(tm termhost.Term) bool { return tm.Name != "reviewer-codex" }
	got, err := Survey(context.Background(), d)
	if err != nil || len(got) != 3 || got[0].NoResume || !got[1].NoResume || !got[2].NoResume {
		t.Fatalf("%+v %v", got, err)
	}
}

// Survey is the ask's list (§4): each agent on an old build, its build, and
// whether its background state is unknown; a silent holder socket refuses.
func TestHolderDrainSurvey(t *testing.T) {
	w := newDrainWorld(t, "coder", "foureyes", "reviewer-codex")
	w.looks["reviewer-codex"] = idleLook(func(in *dispatch.Inspection) { in.Background = &agentstate.Judgement{} })
	w.looks["foureyes"] = idleLook(func(in *dispatch.Inspection) { in.Background = nil })
	got, err := Survey(context.Background(), w.deps())
	if err != nil {
		t.Fatal(err)
	}
	want := "coder:false foureyes:true reviewer-codex:true"
	var parts []string
	for _, a := range got {
		if a.Build == "" {
			t.Errorf("%s: no build", a.Name)
		}
		parts = append(parts, fmt.Sprintf("%s:%v", a.Name, a.Unknown))
	}
	if strings.Join(parts, " ") != want {
		t.Fatalf("survey %v, want %s", parts, want)
	}
	if len(w.ops) != 0 || w.gcs != 0 {
		t.Fatalf("a survey acted: %v gcs %d", w.ops, w.gcs)
	}
	d := w.deps()
	d.Sockets = func() ([]string, error) { return []string{"/x/silent.sock"}, nil }
	if _, err := Survey(context.Background(), d); err == nil {
		t.Fatal("a silent socket: surveyed")
	}
}

// dev-review D.5: the intent is the drain's own, proved right before the
// close, right before the start, and every minute of the proof wait.
func TestHolderDrainRenewsItsIntent(t *testing.T) {
	w := newDrainWorld(t, "coder")
	w.l.onRenew = func(role string) { w.ops = append(w.ops, "renew "+role) }
	if code := Run(context.Background(), w.deps(), &bytes.Buffer{}); code != 0 {
		t.Fatalf("exit %d", code)
	}
	if got := strings.Join(w.ops, ","); got != "renew coder,close "+string(w.ids["coder"])+",renew coder,start coder" {
		t.Fatalf("acts %s", got)
	}
	w = newDrainWorld(t, "coder")
	w.unprov["coder"] = true
	var at []time.Duration
	w.l.onRenew = func(string) { at = append(at, w.clock.Sub(time.Time{})) }
	d := w.deps()
	d.ProofWait = 3 * time.Minute
	if code := Run(context.Background(), d, &bytes.Buffer{}); code != 1 {
		t.Fatal("unproved, yet drained")
	}
	if len(at) < 4 {
		t.Fatalf("renewed at %v", at)
	}
	for i := 2; i < len(at); i++ {
		if gap := at[i] - at[i-1]; gap < 59*time.Second || gap > 61*time.Second {
			t.Fatalf("renewed at %v", at)
		}
	}
}

// The intent lost to another operation (it expired, and the other took it):
// before the close nothing is closed; between the close and the start nothing
// is started, and the way back is said; in the proof wait the new terminal
// stays, with no second start, and attach is said. The other's intent stays,
// and the drain writes nothing after the other's begin.
func TestHolderDrainLosesItsIntent(t *testing.T) {
	other := bus.SwapIntent{Kind: bus.SwapKindRetire, By: "master", Nonce: "theirs"}
	for _, c := range []struct {
		name        string
		renewal     int // the one that finds it lost
		acts        string
		wants, nots []string
	}{
		{"before the close", 1, "", []string{"nothing was closed"}, []string{"pop", "attach"}},
		{"before the start", 2, "close OLD", []string{"nothing was started", "agentbus --project p pop coder"}, []string{"attach"}},
		{"in the proof wait", 3, "close OLD,start coder", []string{"agentbus --project p attach coder"}, []string{" pop "}},
	} {
		t.Run(c.name, func(t *testing.T) {
			w := newDrainWorld(t, "coder", "foureyes")
			w.unprov["coder"] = true
			n := 0
			w.l.onRenew = func(role string) {
				if n++; n == c.renewal {
					w.l.intents[role] = other
					w.l.swaps = append(w.l.swaps, bus.SwapEvent{Role: role, Event: bus.SwapBegin, Kind: other.Kind, By: other.By})
				}
			}
			d := w.deps()
			d.ProofWait = 3 * time.Minute
			var out bytes.Buffer
			if code := Run(context.Background(), d, &out); code != 1 {
				t.Fatalf("exit %d:\n%s", code, out.String())
			}
			if got := strings.ReplaceAll(strings.Join(w.ops, ","), string(w.ids["coder"]), "OLD"); got != c.acts {
				t.Fatalf("acts %q, want %q", got, c.acts)
			}
			if w.l.intents["coder"] != other {
				t.Fatalf("the other's intent: %+v", w.l.intents)
			}
			if got := swapKinds(w.l); got != "begin:coder,begin:coder" {
				t.Fatalf("ledger %s", got)
			}
			for _, x := range c.wants {
				if !strings.Contains(out.String(), x) {
					t.Errorf("lacks %q:\n%s", x, out.String())
				}
			}
			for _, x := range c.nots {
				if strings.Contains(out.String(), x) {
					t.Errorf("says %q:\n%s", x, out.String())
				}
			}
		})
	}
}

// dev-review D.6, before the close: a holder gone silent since the inventory
// (one whose key file was removed too, security N1), or a look that fails,
// stops the drain with nothing closed. Another live terminal of the role, on
// any build, leaves the agent where it is: its new one would be a second
// client.
func TestHolderDrainLooksBeforeTheClose(t *testing.T) {
	for _, c := range []struct {
		name string
		set  func(w *drainWorld, h *lookHost)
		exit int
		want string
	}{
		{"a holder gone silent", func(w *drainWorld, _ *lookHost) {
			w.h.SetSilent(termhost.SilentHolder{Socket: "/run/h-1.sock", Why: "something listens there, and no valid key file names its build"})
		}, 1, "/run/h-1.sock"},
		{"a look that fails", func(_ *drainWorld, h *lookHost) { h.err = errors.New("permission denied") }, 1, "permission denied"},
		{"another terminal on the current build", func(w *drainWorld, _ *lookHost) {
			_, _ = w.h.Start(context.Background(), termhost.Spec{Project: "p", Name: "coder"})
		}, Skipped, "another live terminal of it (fake-3)"},
	} {
		t.Run(c.name, func(t *testing.T) {
			w := newDrainWorld(t, "coder", "foureyes")
			d := w.deps()
			h := &lookHost{worldHost: worldHost{w.h, w}}
			d.Host = h
			d.Bus = &changingLedger{fakeLedger: w.l, after: func() { c.set(w, h) }}
			var out bytes.Buffer
			if code := Run(context.Background(), d, &out); code != c.exit || !strings.Contains(out.String(), c.want) {
				t.Fatalf("exit %d:\n%s", code, out.String())
			}
			for _, op := range w.ops {
				if op == "close "+string(w.ids["coder"]) || op == "start coder" {
					t.Fatalf("acts %v", w.ops)
				}
			}
			if len(w.l.intents) != 0 || !strings.HasPrefix(swapKinds(w.l), "begin:coder,failed:coder") {
				t.Fatalf("intents %v, ledger %s", w.l.intents, swapKinds(w.l))
			}
		})
	}
}

// A terminal of the role whose program has ended is no client: the agent moves.
func TestHolderDrainPastADeadTerminal(t *testing.T) {
	w := newDrainWorld(t, "coder")
	dead, err := w.h.Start(context.Background(), termhost.Spec{Project: "p", Name: "coder"})
	if err != nil {
		t.Fatal(err)
	}
	if err := w.h.Close(context.Background(), dead.ID); err != nil {
		t.Fatal(err)
	}
	l, err := w.h.Look(context.Background())
	if err != nil || len(l.Terms) != 2 {
		t.Fatalf("the dead terminal is not listed: %+v %v", l, err)
	}
	var out bytes.Buffer
	if code := Run(context.Background(), w.deps(), &out); code != 0 || len(w.started) != 1 {
		t.Fatalf("exit %d, started %v:\n%s", code, w.started, out.String())
	}
}

// lookHost is worldHost whose look can fail.
type lookHost struct {
	worldHost
	err error
}

func (h *lookHost) Look(ctx context.Context) (termhost.Look, error) {
	if h.err != nil {
		return termhost.Look{}, h.err
	}
	return h.worldHost.Look(ctx)
}

// A start whose answer was lost, or refused because the role runs: the look
// finds it live, so the way on is attach, never a pop. When no look can tell,
// it is attach too.
func TestHolderDrainStartFailedButLive(t *testing.T) {
	for name, set := range map[string]func(w *drainWorld){
		"the answer was lost": func(w *drainWorld) {
			_, _ = w.h.Start(context.Background(), termhost.Spec{Project: "p", Name: "coder"})
		},
		"a holder is silent": func(w *drainWorld) { w.h.SetSilent(termhost.SilentHolder{Socket: "/run/h-1.sock", Why: "x"}) },
	} {
		w := newDrainWorld(t, "coder")
		w.startErr = errors.New("no answer")
		w.onStart = func() { set(w) }
		var out bytes.Buffer
		if code := Run(context.Background(), w.deps(), &out); code != 1 || !strings.Contains(out.String(), "agentbus --project p attach coder") || strings.Contains(out.String(), " pop ") {
			t.Errorf("%s: exit %d:\n%s", name, code, out.String())
		}
	}
}
