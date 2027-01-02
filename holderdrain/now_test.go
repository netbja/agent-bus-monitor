package holderdrain

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/netbja/agent-bus-monitor/agentstate"
	"github.com/netbja/agent-bus-monitor/bus"
	"github.com/netbja/agent-bus-monitor/dispatch"
	"github.com/netbja/agent-bus-monitor/termhost"
)

// Step dl1 (docs/superpowers/specs/2027-01-01-drain-line-design.md §3).

// opened is w's drain with its record open, and that record's path.
func (w *drainWorld) opened(t *testing.T) (*Action, string) {
	t.Helper()
	a, _ := w.action()
	path := filepath.Join(t.TempDir(), RecordFile)
	if err := a.Open(context.Background(), path); err != nil {
		t.Fatal(err)
	}
	return a, path
}

// steps are role's lines at path: the state, then the kind.
func steps(path, role string) (out []string) {
	b, _ := os.ReadFile(path) // not recordLines: the fake host's terminals have no id of a holder's
	for raw := range strings.Lines(string(b)) {
		var l Line
		if json.Unmarshal([]byte(raw), &l) == nil && l.Role == role {
			out = append(out, strings.TrimSuffix(l.State+" "+l.Kind, " "))
		}
	}
	return out
}

func wantSteps(t *testing.T, path, role string, want ...string) {
	t.Helper()
	if got := steps(path, role); !slices.Equal(got, want) {
		t.Errorf("%s: %q, want %q", role, got, want)
	}
}

func working(w *drainWorld, role string, yes bool) {
	w.set(role, func(s *bus.AgentSnapshot) { s.State = map[bool]string{true: "working", false: "idle"}[yes] })
}

func running(procs ...agentstate.Proc) dispatch.Inspection {
	return idleLook(func(in *dispatch.Inspection) {
		j := agentstate.Background{}.Judge(agentstate.Facts{Process: &agentstate.ProcessFacts{Window: time.Second, Procs: procs}}, time.Time{})
		in.Background = &j
	})
}

// §3.1: an agent that an earlier run may have stopped, and that is live on an
// old build, has its own waiting line and can be gone as any other. One that is
// on no old build is never said to be gone.
func TestDrainPerhapsStoppedAndLive(t *testing.T) {
	w := newDrainWorld(t, "coder", "docs")
	w.l.agents["foureyes"] = bus.AgentSnapshot{State: "idle"}
	path := filepath.Join(t.TempDir(), RecordFile)
	if err := os.WriteFile(path, []byte(`{"role":"coder","state":"closing"}`+"\n"+`{"role":"foureyes","state":"closing"}`+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	a, _ := w.action()
	a.Host = noLook{worldHost{w.h, w}}
	if err := a.Open(context.Background(), path); err != nil {
		t.Fatal(err)
	}
	a.Host = w.deps().Host
	working(w, "coder", true)
	w.onSleep = func() {
		if len(w.started) == 1 {
			_ = w.h.Close(context.Background(), w.ids["coder"])
		}
	}
	if rep := a.Run(context.Background()); rep.Exit != 0 {
		t.Fatalf("%+v", rep)
	}
	wantSteps(t, path, "coder", "closing "+KindPerhapsStopped, "waiting "+KindNotLooked, "waiting "+KindWorking, "gone")
	wantSteps(t, path, "foureyes", "closing "+KindPerhapsStopped)
	wantSteps(t, path, "docs", "waiting "+KindNotLooked, "moving", "closing", "moved")
}

// An agent gone that comes back on an old build is waited for again.
func TestDrainGoneThenBack(t *testing.T) {
	w := newDrainWorld(t, "coder", "docs")
	working(w, "coder", true)
	working(w, "docs", true)
	a, path := w.opened(t)
	n := 0
	w.onSleep = func() {
		switch n++; n {
		case 2:
			_ = w.h.Close(context.Background(), w.ids["coder"])
		case 4:
			tm, err := w.h.Start(context.Background(), termhost.Spec{Project: "p", Name: "coder"})
			if err != nil {
				t.Error(err)
			}
			w.old[tm.ID], w.ids["coder"] = true, tm.ID
			working(w, "coder", false)
			w.set("coder", func(s *bus.AgentSnapshot) { s.PID, s.PIDStart = tm.PID, tm.PIDStart })
			working(w, "docs", false)
		}
	}
	if rep := a.Run(context.Background()); rep.Exit != 0 {
		t.Fatalf("%+v", rep)
	}
	wantSteps(t, path, "coder", "waiting "+KindNotLooked, "waiting "+KindWorking, "gone", "waiting "+KindNotLooked, "moving", "closing", "moved")
	if r := ReadProgress(path); len(r.Agents) != 2 || r.Agents[1].Role != "coder" || r.Agents[1].State != StateMoved {
		t.Errorf("%+v", r.Agents)
	}
}

// drain.now is the last look's: 0600, written at most once per Window, with the
// agents waited for with background work alone, and gone at the end.
func TestDrainNow(t *testing.T) {
	w := newDrainWorld(t, "coder", "docs", "foureyes")
	working(w, "docs", true)
	w.looks["coder"] = running(agentstate.Proc{Name: "make"}, agentstate.Proc{Name: "make"}, agentstate.Proc{Name: "go"})
	a, path := w.opened(t)
	now := filepath.Join(filepath.Dir(path), NowFile)
	var ats []int64
	w.onSleep = func() {
		v := ReadWork(now)
		if v.At == 0 || len(ats) > 0 && ats[len(ats)-1] == v.At {
			return
		}
		ats = append(ats, v.At)
		if st, err := os.Lstat(now); err != nil || st.Mode() != 0o600 {
			t.Errorf("mode %v %v", st, err)
		}
		switch len(ats) {
		case 1:
			if want := []agentstate.Work{{What: agentstate.WorkProgram, Name: "make", N: 2}, {What: agentstate.WorkProgram, Name: "go", N: 1}}; v.PID != os.Getpid() || len(v.Agents) != 1 || !slices.Equal(v.Agents["coder"], want) {
				t.Errorf("%+v", v)
			}
			delete(w.looks, "coder")
			working(w, "coder", true)
		case 2:
			if len(v.Agents) != 0 {
				t.Errorf("nothing runs: %+v", v)
			}
			working(w, "coder", false)
			working(w, "docs", false)
		}
	}
	if rep := a.Run(context.Background()); rep.Exit != 0 || len(ats) != 2 {
		t.Fatalf("%+v, written at %v", rep, ats)
	}
	if left, _ := filepath.Glob(filepath.Dir(path) + "/*now*"); len(left) != 0 {
		t.Errorf("left behind: %v", left)
	}
}

// Two looks within a Window write once; what cannot be written stops nothing;
// a killed run's file is taken away by the next.
func TestDrainNowIsWrittenOncePerWindow(t *testing.T) {
	w := newDrainWorld(t)
	dir := t.TempDir()
	now := filepath.Join(dir, NowFile)
	if err := os.WriteFile(now, []byte(`{"pid":1}`), 0o600); err != nil {
		t.Fatal(err)
	}
	a, _ := w.action()
	if err := a.Open(context.Background(), filepath.Join(dir, RecordFile)); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Lstat(now); !os.IsNotExist(err) {
		t.Errorf("the killed run's is there: %v", err)
	}
	w.clock = time.Unix(1, 0)
	s := sight{term: termhost.Term{Name: "coder"}}
	for i, c := range []struct {
		after time.Duration
		want  int
	}{{0, 1}, {a.Window - time.Millisecond, 1}, {time.Millisecond, 3}} {
		w.clock = w.clock.Add(c.after)
		s.work = []agentstate.Work{{What: agentstate.WorkTask, N: i + 1}}
		a.sayWork([]sight{s})
		if got := ReadWork(now).Agents["coder"]; len(got) != 1 || got[0].N != c.want {
			t.Errorf("look %d: %+v, want %d", i, got, c.want)
		}
	}
	a.Record.work = filepath.Join(dir, RecordFile, "no", NowFile) // under a file
	w.clock = w.clock.Add(a.Window)
	a.sayWork([]sight{s})
	a.Record.End(Report{})
}

// At most 40 names, the most frequent first, the rest in one group.
func TestDrainNowNamesAtMost40(t *testing.T) {
	in := []agentstate.Work{{What: agentstate.WorkSubagent, N: 1}, {What: agentstate.WorkTask, N: 2}, {What: agentstate.WorkBroker, Name: "redis-server", N: 1}}
	for i := range 45 {
		in = append(in, agentstate.Work{What: agentstate.WorkProgram, Name: fmt.Sprintf("p%02d", i), N: 100 - i})
	}
	got := atMost(in, maxNames)
	if len(got) != 2+40+1 || !slices.Equal(got[:3], []agentstate.Work{in[0], in[1], in[3]}) || got[41] != in[42] {
		t.Fatalf("%+v", got)
	}
	// Left out: the broker (1) and p40 to p44 (60 to 56).
	if want := (agentstate.Work{What: agentstate.WorkOthers, N: 1 + 60 + 59 + 58 + 57 + 56}); got[42] != want {
		t.Errorf("the rest: %+v, want %+v", got[42], want)
	}
	if got := atMost(in[:43], maxNames); len(got) != 43 || got[42] != (agentstate.Work{What: agentstate.WorkOthers, N: 1}) {
		t.Errorf("40 names and one: %+v", got)
	}
	if got := atMost(in[:42], maxNames); len(got) != 42 || slices.ContainsFunc(got, func(g agentstate.Work) bool { return g.What == agentstate.WorkOthers }) {
		t.Errorf("40 names: %+v", got)
	}
}

// What is written can be read, whatever the agents and the names.
func TestDrainNowFitsItsReader(t *testing.T) {
	w := newDrainWorld(t)
	a, path := w.opened(t)
	var ss []sight
	for i := range 40 {
		s := sight{term: termhost.Term{Name: fmt.Sprintf("agent%d", i)}}
		for j := range 40 {
			s.work = append(s.work, agentstate.Work{What: agentstate.WorkProgram, Name: fmt.Sprintf("%02d%s", j, strings.Repeat("<", 38)), N: 1})
		}
		ss = append(ss, s)
	}
	a.sayWork(ss)
	v := ReadWork(filepath.Join(filepath.Dir(path), NowFile))
	if len(v.Agents) != 40 {
		t.Fatalf("%d agents read", len(v.Agents))
	}
	for role, gs := range v.Agents {
		n := 0
		for _, g := range gs {
			n += g.N
		}
		if n != 40 {
			t.Errorf("%s: %d counted", role, n)
		}
	}
}

// Every agent can write drain.now: a name that is no role's, a what it does not
// know and a count under 1 are dropped; what is long, or no file, is nothing.
func TestReadWorkForged(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, NowFile)
	read := func(s string) Work {
		t.Helper()
		if err := os.WriteFile(path, []byte(s), 0o600); err != nil {
			t.Fatal(err)
		}
		return ReadWork(path)
	}
	good := `{"pid":42,"at":7,"work":{"docs":[{"what":"task","n":1}],`
	v := read(good + `"a b":[{"what":"task","n":1}],"coder":[{"what":"virus","n":1},{"what":"program","name":"x","n":0},{"what":"program","name":"y","n":-3}],` +
		`"foureyes":[{"what":"program","name":"a\u001b[31m\nb","n":2},{"what":"others","n":3}]}}`)
	want := map[string][]agentstate.Work{"docs": {{What: "task", N: 1}}, "foureyes": {{What: "program", Name: "a[31m b", N: 2}, {What: "others", N: 3}}}
	if v.PID != 42 || v.At != 7 || len(v.Agents) != 2 || !slices.Equal(v.Agents["docs"], want["docs"]) || !slices.Equal(v.Agents["foureyes"], want["foureyes"]) {
		t.Errorf("%+v", v)
	}
	body := good + `"x":[]}}`
	if v := read(body + strings.Repeat(" ", maxWork-len(body))); v.PID != 42 {
		t.Errorf("of 64 KiB: %+v", v)
	}
	if v := read(body + strings.Repeat(" ", maxWork-len(body)+1)); v.PID != 0 || len(v.Agents) != 0 {
		t.Errorf("over 64 KiB: %+v", v)
	}
	if v := read("not json"); v.PID != 0 {
		t.Errorf("%+v", v)
	}
	pipe := filepath.Join(dir, "pipe")
	if err := syscall.Mkfifo(pipe, 0o600); err != nil {
		t.Fatal(err)
	}
	done := make(chan struct{})
	go func() {
		defer close(done)
		for _, p := range []string{pipe, dir, filepath.Join(dir, "none")} {
			if v := ReadWork(p); v.PID != 0 || len(v.Agents) != 0 {
				t.Errorf("%s: %+v", p, v)
			}
		}
	}()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("a pipe holds the reader")
	}
}

// §3.3: what a reader gets of each agent.
func TestReadProgressOfARun(t *testing.T) {
	r := progressOf(t,
		`{"at":1,"state":"started","pid":42}`,
		`{"at":1,"role":"foureyes","state":"closing","kind":"stopped before"}`,
		`{"at":1,"role":"sentinel","state":"closing","kind":"perhaps stopped before"}`,
		`{"at":2,"role":"coder","state":"waiting","kind":"not looked at yet","text":"waiting: not looked at yet"}`,
		`{"at":2,"role":"docs","state":"waiting","kind":"not looked at yet"}`,
		`{"at":2,"role":"master","state":"waiting","kind":"not looked at yet"}`,
		`{"at":3,"role":"coder","state":"waiting","kind":"background\u001b work","text":"waiting: x"}`,
		`{"at":4,"role":"docs","state":"moving"}`, `{"at":5,"role":"docs","state":"closing"}`, `{"at":6,"role":"docs","state":"moved"}`,
		`{"at":7,"role":"master","state":"gone"}`,
		`{"at":8,"role":"architect","state":"failed","kind":"terminal ended"}`,
		`{"at":8,"role":"updater","state":"failed"}`,
		`{"at":9,"state":"ended","kind":"stopped","text":"stopped"}`,
		`{"at":9,"state":"started","pid":43}`,
	)
	if r.PID != 42 || r.ID() != (RunID{42, 1}) || !r.Ended || r.EndKind != EndStopped || r.At != 9 {
		t.Errorf("%+v", r)
	}
	var got []string
	for _, g := range r.Agents {
		got = append(got, fmt.Sprintf("%s %s %q since %d moved %d stopped %v", g.Role, g.State, g.Kind, g.Since, g.MovedAt, g.MayBeStopped))
	}
	want := []string{
		`foureyes closing "stopped before" since 1 moved 0 stopped true`,
		`sentinel closing "perhaps stopped before" since 1 moved 0 stopped true`,
		`coder waiting "background work" since 2 moved 0 stopped false`,
		`docs moved "" since 2 moved 6 stopped false`,
		`architect failed "terminal ended" since 8 moved 0 stopped true`,
		`updater failed "" since 8 moved 0 stopped false`,
	}
	if !slices.Equal(got, want) {
		t.Errorf("got:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
	if r := progressOf(t, `{"role":"docs","state":"moving"}`, `{"role":"docs","state":"closing"}`); r.PID != 0 || !r.Agents[0].MayBeStopped || r.Agents[0].State != StateMoving {
		t.Errorf("cut in its move: %+v", r)
	}
}

// §3.3: an older busmon drops the states it does not know and ignores the
// fields: it still reads who stands where, and the end.
func TestAnOlderBusmonReadsTheRecord(t *testing.T) {
	w := newDrainWorld(t, "coder", "docs")
	w.looks["docs"] = unreadBackground()
	a, path := w.opened(t)
	a.Run(context.Background())
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	old := map[string]string{} // as that reader: its states, its fields
	ended := ""
	for raw := range strings.Lines(string(b)) {
		var l struct{ Role, State, Text string }
		if err := json.Unmarshal([]byte(raw), &l); err != nil {
			t.Fatal(err)
		}
		switch l.State {
		case "waiting", "moving", "moved", "left", "failed":
			old[l.Role] = l.State
		case "ended":
			ended = l.Text
		}
	}
	if old["coder"] != "moved" || old["docs"] != "left" || len(old) != 2 || ended == "" {
		t.Errorf("%v, ended %q:\n%s", old, ended, b)
	}
}

// §3.1: each end has its kind, and the single pass has one too.
func TestDrainEndKinds(t *testing.T) {
	for want, set := range map[string]func(w *drainWorld, a *Action){
		EndDrained: func(*drainWorld, *Action) {},
		EndLeft:    func(w *drainWorld, _ *Action) { w.looks["coder"] = unreadBackground() },
		EndFailed:  func(w *drainWorld, _ *Action) { w.startErr = os.ErrPermission },
		EndStopped: func(w *drainWorld, a *Action) {
			stop := make(chan struct{})
			close(stop)
			a.Stop = stop
		},
	} {
		for _, once := range []bool{false, true} {
			w := newDrainWorld(t, "coder")
			a, path := w.opened(t)
			a.Once = once
			set(w, a)
			a.Run(context.Background())
			if r := ReadProgress(path); !r.Ended || r.EndKind != want {
				t.Errorf("once %v: %q, want %q", once, r.EndKind, want)
			}
		}
	}
}

// §3.1: an agent asked about has its waiting line with its kind, in the record
// alone: the question already says it.
func TestDrainRecordsWhoItAsksAbout(t *testing.T) {
	w := newDrainWorld(t, "coder", "docs", "foureyes")
	w.looks["coder"], w.looks["docs"] = unreadBackground(), unreadBackground()
	delete(w.l.resumes, "docs")
	delete(w.l.resumes, "foureyes")
	a, out := w.action()
	path := filepath.Join(t.TempDir(), RecordFile)
	if err := a.Open(context.Background(), path); err != nil {
		t.Fatal(err)
	}
	a.In = strings.NewReader("n\n")
	a.Run(context.Background())
	for role, kind := range map[string]string{"coder": KindBackgroundUnknown, "docs": KindBackgroundUnknown, "foureyes": KindConversation} {
		wantSteps(t, path, role, "waiting "+KindNotLooked, "waiting "+kind, "left "+kind)
	}
	if strings.Contains(out.String(), "left for the end") || strings.Contains(out.String(), KindNotLooked) {
		t.Errorf("printed:\n%s", out)
	}
}

// The same words of another kind are another reason; the same of both are none.
func TestDrainNotesAChangeOfKind(t *testing.T) {
	a, path := newDrainWorld(t).opened(t)
	a.said, a.noted = map[string]string{}, map[string]string{}
	for _, kind := range []string{KindWorking, KindWorking, KindBusy} {
		a.tell(Line{Role: "coder", State: StateWaiting, Kind: kind, Text: "waiting"}, "")
	}
	wantSteps(t, path, "coder", "waiting "+KindWorking, "waiting "+KindBusy)
}

// An agent that waiting does not free is left with its kind.
func TestDrainLeftHasItsKind(t *testing.T) {
	w := newDrainWorld(t, "coder")
	w.set("coder", func(s *bus.AgentSnapshot) { s.PID++ })
	a, path := w.opened(t)
	a.Run(context.Background())
	wantSteps(t, path, "coder", "waiting "+KindNotLooked, "left "+KindNotProved)
}

// An agent lost before any move is named by the next drain with its way back.
func TestDrainNamesOneLostBeforeAnyMove(t *testing.T) {
	w := newDrainWorld(t)
	w.l.agents["coder"] = bus.AgentSnapshot{State: "idle"}
	a, path := w.opened(t)
	a.Record.Failed(Result{Agent: "coder", Reason: "its terminal ended", Profile: "claude"})
	a.Record.End(Report{Exit: 1})
	next, out := w.action()
	if err := next.Open(context.Background(), path); err != nil {
		t.Fatal(err)
	}
	wantLines(t, out.String(), "coder: stopped by an earlier drain: run agentbus --project p pop coder --profile claude")
}
