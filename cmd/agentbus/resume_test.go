package main

import (
	"bytes"
	"cmp"
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/netbja/agent-bus-monitor/bus"
	"github.com/netbja/agent-bus-monitor/dispatch"
	"github.com/netbja/agent-bus-monitor/lifecycle"
	"github.com/netbja/agent-bus-monitor/service"
)

// resumeWorld is a suspended project: the suspend world after a suspend,
// with fakes for the holder and up.
type resumeWorld struct {
	*suspendWorld
	upCode  int        // what up returns (1: the holder unreachable)
	upArgs  [][]string // every up call
	onUp    func()     // what up brings back
	boot    []string   // the template's agents
	bootErr error      // the template cannot be read
	lock    func(string) (func(), error)
	proof   time.Duration // ProofWait; 60 ms unless set
	wsOpen  bool          // the project's workspace is open (resume --all)
}

func newResumeWorld(t *testing.T, agents ...string) *resumeWorld {
	t.Helper()
	w := &resumeWorld{suspendWorld: newSuspendWorld(t), boot: agents}
	for _, a := range agents {
		w.agent(a, "idle")
	}
	// The project's services env file, as up writes it.
	paths, err := service.PathsFrom(func(k string) string { return w.env[k] })
	if err != nil {
		t.Fatal(err)
	}
	if _, err := service.WriteEnvFile(paths.EnvFile(w.b.Project()), map[string]string{"PATH": "/bin"}); err != nil {
		t.Fatal(err)
	}
	return w
}

// suspendNow suspends the project the way agentbus suspend does.
func (w *resumeWorld) suspendNow(args ...string) {
	w.t.Helper()
	if code, out, errw := w.run(args...); code != 0 {
		w.t.Fatalf("suspend = %d\n%s\n%s", code, out, errw)
	}
}

// kill makes an agent's process gone: its snapshot names a pid that is not
// alive (its tier kept: a proof replaces the whole identity).
func (w *resumeWorld) kill(name string, tier ...string) {
	w.t.Helper()
	dead := bus.AgentIdent{PID: 1 << 22, PIDStart: 1, Pane: "p-" + name}
	if len(tier) > 0 {
		dead.Tier = tier[0]
	}
	if _, err := w.b.Status(context.Background(), name, "idle", "", dead); err != nil {
		w.t.Fatal(err)
	}
}

func (w *resumeWorld) resumeDeps() resumeDeps {
	return resumeDeps{
		Getenv:   func(k string) string { return w.env[k] },
		Bus:      func(string) (*bus.Bus, error) { return w.b, nil },
		Services: func() (service.Manager, string) { return w.mgr, "" },
		Up: func(args []string, _ io.Writer) int {
			w.upArgs = append(w.upArgs, args)
			if w.onUp != nil {
				w.onUp()
			}
			return w.upCode
		},
		BootRoles:   func(string) ([]string, error) { return w.boot, w.bootErr },
		Lock:        w.lock,
		ProcStart:   dispatch.ProcStart,
		StateDir:    func(string) string { return w.state },
		Person:      func() string { return "charlie" },
		AgentCaller: func(context.Context) (string, error) { return "", nil },
		ProofWait:   cmp.Or(w.proof, 60*time.Millisecond),
		Poll:        5 * time.Millisecond,
	}
}

func (w *resumeWorld) resume(args ...string) (int, string, string) {
	var out, errw bytes.Buffer
	o := parseResumeArgs(args)
	code := runSuspendedResume(context.Background(), w.b.Project(), o, w.resumeDeps(), &out, &errw)
	return code, out.String(), errw.String()
}

func TestResumeBringsTheProjectBack(t *testing.T) {
	w := newResumeWorld(t, "master", "coder")
	w.mgr.Active[w.b.Project()+"/missions"] = false // missions was off before the suspend
	w.suspendNow("--reason", "reboot")
	w.kill("coder")
	w.onUp = func() { w.agent("coder", "idle") } // up relaunches coder on its session
	code, out, errw := w.resume("back", "to", "work")
	if code != 0 {
		t.Fatalf("resume = %d\n%s\n%s", code, out, errw)
	}
	// Services from the record: dispatch was active, missions was not.
	if !w.mgr.Active[w.b.Project()+"/dispatch"] || w.mgr.Active[w.b.Project()+"/missions"] {
		t.Fatalf("services after resume: %v", w.mgr.Active)
	}
	want := []string{w.b.Project(), "--no-dispatch", "--no-missions"}
	if len(w.upArgs) != 1 || strings.Join(w.upArgs[0], " ") != strings.Join(want, " ") {
		t.Fatalf("up calls = %q, want %q", w.upArgs, want)
	}
	if p := w.pause(); p != nil {
		t.Fatalf("still paused: %+v", p)
	}
	evs, _, _ := w.b.Recent(context.Background(), []string{"cmd"}, 10)
	last := evs[len(evs)-1]
	if last.Target != "master" || !last.Human || !strings.Contains(last.Message, "resumed after a suspend") ||
		!strings.Contains(last.Message, "back to work") || !strings.Contains(last.Message, "coder") {
		t.Fatalf("resume directive = %+v", last)
	}
	if _, err := os.Stat(filepath.Join(w.state, "suspend.json")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("the snapshot was not set aside: %v", err)
	}
	if kept, _ := filepath.Glob(filepath.Join(w.state, "suspend.*.json")); len(kept) != 1 {
		t.Fatalf("kept snapshots = %v", kept)
	}
}

// A boot agent that does not come back keeps the suspend, unless --partial.
func TestResumeKeepsTheSuspendWhileAnAgentIsMissing(t *testing.T) {
	w := newResumeWorld(t, "master", "coder")
	w.suspendNow()
	w.kill("coder")
	code, _, errw := w.resume()
	if code != 1 || !strings.Contains(errw, "coder") || !strings.Contains(errw, "--partial") {
		t.Fatalf("resume with coder missing = %d %q", code, errw)
	}
	if p := w.pause(); p == nil || !p.Suspended() {
		t.Fatalf("pause = %+v, want the suspend kept", p)
	}
	if !w.mgr.Active[w.b.Project()+"/dispatch"] {
		t.Fatal("services not started: they run while the suspend is kept")
	}
	if code, out, errw := w.resume("--partial"); code != 0 {
		t.Fatalf("--partial = %d\n%s\n%s", code, out, errw)
	}
	if p := w.pause(); p != nil {
		t.Fatalf("--partial left the pause: %+v", p)
	}
}

// up fails (the holder unreachable): services only, the pause kept, the way
// out said.
func TestResumeWhenUpFails(t *testing.T) {
	w := newResumeWorld(t, "master")
	w.suspendNow()
	w.kill("master")
	w.upCode = 1
	code, _, errw := w.resume()
	if code != 1 || len(w.upArgs) != 1 || !strings.Contains(errw, "did not complete") || !strings.Contains(errw, "then agentbus resume again") {
		t.Fatalf("resume when up fails = %d, up %v, %q", code, w.upArgs, errw)
	}
	if p := w.pause(); p == nil || !p.Suspended() {
		t.Fatalf("pause = %+v", p)
	}
}

// A previous timed pause still due comes back; no directive.
func TestResumeRestoresAPreviousPause(t *testing.T) {
	w := newResumeWorld(t, "master")
	until := time.Now().Add(time.Hour)
	if _, err := w.b.SetPause(context.Background(), "dana", "master", "lunch", until); err != nil {
		t.Fatal(err)
	}
	w.suspendNow()
	code, out, errw := w.resume()
	if code != 0 || !strings.Contains(out, "lunch") {
		t.Fatalf("resume = %d\n%s\n%s", code, out, errw)
	}
	if p := w.pause(); p == nil || p.Suspended() || p.Reason != "lunch" {
		t.Fatalf("pause after = %+v", p)
	}
}

// A record with no Services starts every installed kind.
func TestResumeWithoutServicesStartsEveryInstalledKind(t *testing.T) {
	w := newResumeWorld(t, "master")
	if _, _, _, err := w.b.Suspend(context.Background(), bus.SuspendSpec{By: "charlie", Notify: "master"}); err != nil {
		t.Fatal(err)
	}
	for _, k := range service.Kinds {
		w.mgr.Active[w.b.Project()+"/"+k] = false
	}
	if code, out, errw := w.resume(); code != 0 {
		t.Fatalf("resume = %d\n%s\n%s", code, out, errw)
	}
	for _, k := range service.Kinds {
		if !w.mgr.Active[w.b.Project()+"/"+k] {
			t.Fatalf("%s not started", k)
		}
	}
}

// Pops are named with their command, never relaunched; an agent caller is refused.
func TestResumeNamesPopsAndRefusesAnAgent(t *testing.T) {
	w := newResumeWorld(t, "master")
	who := selfIdent("p-ui-kimi")
	who.Tier, who.Session = "pop", "s-pop"
	if _, err := w.b.Status(context.Background(), "ui-kimi", "idle", "", who); err != nil {
		t.Fatal(err)
	}
	w.suspendNow()
	w.kill("ui-kimi", "pop")
	w.env["AGENT_BUS_AGENT"] = "coder"
	if code, _, errw := w.resume(); code == 0 || !strings.Contains(errw, "person") {
		t.Fatalf("agent caller = %d %q", code, errw)
	}
	delete(w.env, "AGENT_BUS_AGENT")
	code, out, errw := w.resume()
	if code != 0 || !strings.Contains(out, "agentbus --project "+w.b.Project()+" pop ui-kimi") {
		t.Fatalf("resume = %d\n%s\n%s", code, out, errw)
	}
}

// A timed pause stays plain resume's: Bus.Resume ends it, nothing else runs.
func TestPlainResumeOfATimedPause(t *testing.T) {
	w := newResumeWorld(t, "master")
	if _, err := w.b.SetPause(context.Background(), "dana", "master", "lunch", time.Now().Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	full := 0
	d := pauseDeps{Resume: w.b.Resume, Full: func(context.Context, []string) int { full++; return 0 }}
	var out, errw bytes.Buffer
	if code := runResume(context.Background(), d, "charlie", nil, &out, &errw); code != 0 || full != 0 {
		t.Fatalf("timed resume = %d, full %d", code, full)
	}
	w.suspendNow()
	if code := runResume(context.Background(), d, "charlie", []string{"hi"}, &out, &errw); code != 0 || full != 1 {
		t.Fatalf("resume of a suspend = %d, full %d", code, full)
	}
}

// The record's Services decides, with no snapshot at hand: a service off
// before the suspend stays off (reviewer-codex's restart intent).
func TestResumeServicesFromTheRecordAlone(t *testing.T) {
	w := newResumeWorld(t, "master")
	w.mgr.Active[w.b.Project()+"/missions"] = false
	w.suspendNow()
	if err := os.Remove(filepath.Join(w.state, "suspend.json")); err != nil {
		t.Fatal(err)
	}
	if code, out, errw := w.resume(); code != 0 {
		t.Fatalf("resume = %d\n%s\n%s", code, out, errw)
	}
	if !w.mgr.Active[w.b.Project()+"/dispatch"] || w.mgr.Active[w.b.Project()+"/missions"] {
		t.Fatalf("services = %v: want dispatch only, as the record says", w.mgr.Active)
	}
}

// The template cannot be read: nothing is done and the suspend is kept, so
// an unreadable template never stands for "no agent to wait for"
// (reviewer-codex P1).
func TestResumeKeepsTheSuspendWhenTheTemplateCannotBeRead(t *testing.T) {
	w := newResumeWorld(t, "master")
	w.suspendNow()
	w.kill("master")
	w.mgr.Active[w.b.Project()+"/dispatch"] = false
	w.bootErr = errors.New("no such file")
	code, _, errw := w.resume("--partial")
	if code != 1 || !strings.Contains(errw, "template") {
		t.Fatalf("resume with no template = %d %q", code, errw)
	}
	if p := w.pause(); p == nil || !p.Suspended() {
		t.Fatalf("pause = %+v, want the suspend kept", p)
	}
	if w.mgr.Active[w.b.Project()+"/dispatch"] || len(w.upArgs) != 0 {
		t.Fatalf("something was done: services %v, up %v", w.mgr.Active, w.upArgs)
	}
}

// A boot agent the snapshot knows but the template does not is waited for
// too: the template alone does not name every agent (reviewer-codex P1).
func TestResumeWaitsForTheSnapshotsBootAgents(t *testing.T) {
	w := newResumeWorld(t, "master")
	w.agent("helper", "idle") // started by hand, not in the template
	w.suspendNow()
	w.kill("helper")
	code, _, errw := w.resume()
	if code != 1 || !strings.Contains(errw, "helper") {
		t.Fatalf("resume with helper missing = %d %q", code, errw)
	}
	if p := w.pause(); p == nil || !p.Suspended() {
		t.Fatalf("pause = %+v, want the suspend kept", p)
	}
	// With no snapshot, the live bus names it.
	if err := os.Remove(filepath.Join(w.state, "suspend.json")); err != nil {
		t.Fatal(err)
	}
	if code, _, errw := w.resume(); code != 1 || !strings.Contains(errw, "helper") {
		t.Fatalf("resume without a snapshot = %d %q", code, errw)
	}
}

// A service the record wants that cannot be read or started keeps the
// suspend and fails, even with every agent alive and --partial: --partial
// overrides the agents' proof, not a dispatcher that is not running
// (reviewer-codex P1). A retry once it starts lifts it.
func TestResumeKeepsTheSuspendWhenAServiceDoesNotStart(t *testing.T) {
	for _, tc := range []struct {
		name string
		set  func(*fakeManager, bool)
	}{
		{"state", func(f *fakeManager, on bool) { f.FailState = on }},
		{"start", func(f *fakeManager, on bool) { f.FailStart = on }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			w := newResumeWorld(t, "master")
			w.suspendNow()
			w.mgr.Active[w.b.Project()+"/dispatch"] = false
			tc.set(w.mgr, true)
			code, _, errw := w.resume("--partial")
			if code != 1 || !strings.Contains(errw, "dispatch") || !strings.Contains(errw, "stays suspended") {
				t.Fatalf("resume with dispatch failing = %d %q", code, errw)
			}
			if p := w.pause(); p == nil || !p.Suspended() || p.Services == nil || !p.Services["dispatch"] {
				t.Fatalf("pause = %+v, want the suspend and its restart intent kept", p)
			}
			if _, err := os.Stat(filepath.Join(w.state, "suspend.json")); err != nil {
				t.Fatalf("the snapshot was set aside: %v", err)
			}
			tc.set(w.mgr, false)
			if code, out, errw := w.resume(); code != 0 {
				t.Fatalf("retry = %d\n%s\n%s", code, out, errw)
			}
			if p := w.pause(); p != nil || !w.mgr.Active[w.b.Project()+"/dispatch"] {
				t.Fatalf("after the retry: pause %+v, services %v", p, w.mgr.Active)
			}
		})
	}
}

// One resume or suspend of a project at a time: resume holds the project's
// lock from its first read to its last write, and a held lock refuses it
// before anything is done (reviewer-codex P1).
func TestResumeHoldsTheProjectLock(t *testing.T) {
	w := newResumeWorld(t, "master")
	w.suspendNow()
	w.kill("master")
	w.mgr.Active[w.b.Project()+"/dispatch"] = false
	dir := t.TempDir()
	unlock, err := upLock(dir)(w.b.Project(), false) // a suspend (or another resume) holds it
	if err != nil {
		t.Fatal(err)
	}
	w.lock = func(p string) (func(), error) { return upLock(dir)(p, false) }
	code, _, errw := w.resume("--partial")
	if code != 1 || !strings.Contains(errw, "nothing done") {
		t.Fatalf("resume under a held lock = %d %q", code, errw)
	}
	if p := w.pause(); p == nil || !p.Suspended() || w.mgr.Active[w.b.Project()+"/dispatch"] || len(w.upArgs) != 0 {
		t.Fatalf("something was done: pause %+v, services %v, up %v", p, w.mgr.Active, w.upArgs)
	}
	unlock()
	// Held for the whole run: up is called while the lock is held, so the
	// nested up must not take it again.
	w.onUp = func() {
		if u, err := upLock(dir)(w.b.Project(), false); err == nil {
			u()
			t.Error("the lock was free while up ran")
		}
		w.agent("master", "idle")
	}
	if code, out, errw := w.resume(); code != 0 {
		t.Fatalf("resume = %d\n%s\n%s", code, out, errw)
	}
	if u, err := upLock(dir)(w.b.Project(), false); err != nil {
		t.Fatalf("the lock was not released: %v", err)
	} else {
		u()
	}
}

// up failed: nobody can come back, so resume does not wait (foureyes).
func TestResumeWhenUpFailsDoesNotWait(t *testing.T) {
	w := newResumeWorld(t, "master")
	w.suspendNow()
	w.kill("master")
	w.upCode = 1
	w.proof = 5 * time.Second
	start := time.Now()
	if code, _, _ := w.resume(); code != 1 {
		t.Fatalf("resume = %d", code)
	}
	if d := time.Since(start); d > 2*time.Second {
		t.Fatalf("resume waited %v for agents that cannot come back", d)
	}
}

// --yes is the person's confirmation busmon passes: taken, never in the message.
func TestResumeArgs(t *testing.T) {
	o := parseResumeArgs([]string{"--yes", "back", "--partial", "to", "work"})
	if !o.partial || o.message != "back to work" {
		t.Fatalf("options = %+v", o)
	}
}

// From a terminal with no AGENT_BUS_AGENT (the person's own pane after a
// reboot), the resume of a suspended project runs: the identity guard would
// refuse it, and its advice (export AGENT_BUS_AGENT) would then make resume
// refuse the caller as an agent (foureyes). A timed pause keeps the guard.
func TestSuspendedResumeRunsFromATerminal(t *testing.T) {
	env := map[string]string{"AGENTBUS_TERM_ID": "p-x"}
	getenv := func(k string) string { return env[k] }
	full := 0
	run := func(context.Context, []string) int { full++; return 0 }
	suspended := func(context.Context) (*bus.PauseRecord, error) {
		return &bus.PauseRecord{Kind: bus.PauseKindSuspend}, nil
	}
	if identityGuard(getenv, "resume", nil) == nil {
		t.Fatal("the guard no longer refuses resume from a pane: this route is moot")
	}
	if ok, code := suspendedResumeFirst(context.Background(), getenv, []string{"resume", "hi"}, suspended, run); !ok || code != 0 || full != 1 {
		t.Fatalf("suspended from a pane: handled %v code %d full %d", ok, code, full)
	}
	timed := func(context.Context) (*bus.PauseRecord, error) { return &bus.PauseRecord{Reason: "lunch"}, nil }
	if ok, _ := suspendedResumeFirst(context.Background(), getenv, []string{"resume"}, timed, run); ok || full != 1 {
		t.Fatalf("a timed pause was routed: %v", ok)
	}
	failing := func(context.Context) (*bus.PauseRecord, error) { return nil, errors.New("down") }
	if ok, _ := suspendedResumeFirst(context.Background(), getenv, []string{"resume"}, failing, run); ok {
		t.Fatal("an unreadable pause was routed")
	}
	if ok, _ := suspendedResumeFirst(context.Background(), getenv, []string{"pause", "--for", "1h"}, suspended, run); ok {
		t.Fatal("another command was routed")
	}
}

// reboot-resume §3.4: the person's resume empties the unplanned-restart
// counter (the stop it lifts may be the limit's); a resume that keeps the
// suspend leaves it.
func TestResumeResetsTheUnplannedCounter(t *testing.T) {
	w := newResumeWorld(t, "master", "coder")
	entries := []lifecycle.Entry{{Boot: "Ba", At: 1}, {Boot: "Bb", At: 2}}
	if err := lifecycle.WriteCounter(w.state, entries); err != nil {
		t.Fatal(err)
	}
	w.suspendNow()
	w.kill("coder")
	if code, _, _ := w.resume(); code != 1 {
		t.Fatal("resumed with coder missing")
	}
	if es, err := lifecycle.ReadCounter(w.state); err != nil || len(es) != 2 {
		t.Fatalf("a kept suspend reset the counter: %+v %v", es, err)
	}
	w.onUp = func() { w.agent("coder", "idle") }
	if code, out, errw := w.resume(); code != 0 {
		t.Fatalf("resume = %d\n%s\n%s", code, out, errw)
	}
	if es, err := lifecycle.ReadCounter(w.state); err != nil || len(es) != 0 {
		t.Fatalf("counter after the resume %+v %v", es, err)
	}
}

// project-admin §2.3: a resume refused by the life here lifts no pause and
// starts nothing, whichever pause it is.
func TestResumeIsRefusedByAnotherLife(t *testing.T) {
	w := newResumeWorld(t, "master")
	refuse := func(context.Context) error { return errors.New("another life's files") }
	if _, err := w.b.SetPause(context.Background(), "charlie", "master", "lunch", time.Now().Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	var out, errw bytes.Buffer
	pd := pauseDeps{Resume: w.b.Resume, Life: refuse}
	if code := runResume(context.Background(), pd, "charlie", nil, &out, &errw); code != 1 || w.pause() == nil || !strings.Contains(errw.String(), "another life's files") {
		t.Fatalf("a plain pause: exit %d, %q, pause %+v", code, errw.String(), w.pause())
	}
	w.suspendNow("--reason", "reboot")
	d := w.resumeDeps()
	d.Life = func(ctx context.Context, _ string) error { return refuse(ctx) }
	errw.Reset()
	if code := runSuspendedResume(context.Background(), w.b.Project(), resumeOptions{}, d, &out, &errw); code != 1 || !w.pause().Suspended() || !strings.Contains(errw.String(), "another life's files") {
		t.Fatalf("a suspend: exit %d, %q, pause %+v", code, errw.String(), w.pause())
	}
	if w.mgr.Active[w.b.Project()+"/dispatch"] || len(w.upArgs) != 0 {
		t.Errorf("a refused resume started services %v, up %q", w.mgr.Active, w.upArgs)
	}
}

// --url names one call's broker: the up a resume runs connects to the
// environment's, so the agents would come back without the sessions this
// broker records, and the other one would be written (cli-c1). Refused, the
// project left suspended; without --url the same resume goes through.
func TestResumeOfASuspendedProjectRefusesAURL(t *testing.T) {
	w := newResumeWorld(t, "master", "coder")
	w.suspendNow("--reason", "reboot")
	w.kill("coder")
	w.onUp = func() { w.agent("coder", "idle") }
	before := len(mustRecent(t, w.b))
	d := w.resumeDeps()
	d.URLGiven = true
	d.Life = func(context.Context, string) error {
		t.Error("the refused resume looked at the life: it may mark this machine for the broker of --url (project-admin §2.3)")
		return nil
	}
	var out, errw bytes.Buffer
	code := runSuspendedResume(context.Background(), w.b.Project(), resumeOptions{}, d, &out, &errw)
	if code != 2 || out.Len() != 0 || !strings.Contains(errw.String(), "--url") || !strings.Contains(errw.String(), "REDIS_URL") {
		t.Fatalf("resume = %d %q %q", code, out.String(), errw.String())
	}
	if p := w.pause(); p == nil || !p.Suspended() {
		t.Fatalf("the refused resume lifted the suspend: %+v", p)
	}
	if n := len(mustRecent(t, w.b)); len(w.upArgs) != 0 || w.mgr.Active[w.b.Project()+"/dispatch"] || n != before {
		t.Fatalf("the refused resume acted: up %q, services %v, %d entries for %d", w.upArgs, w.mgr.Active, n, before)
	}
	if code, out, errw := w.resume(); code != 0 || len(w.upArgs) != 1 || w.pause() != nil {
		t.Fatalf("resume without --url = %d, up %q\n%s\n%s", code, w.upArgs, out, errw)
	}
}

// A project that is not suspended has nothing started: --url is no error.
func TestResumeOfARunningProjectTakesAURL(t *testing.T) {
	w := newResumeWorld(t, "master")
	d := w.resumeDeps()
	d.URLGiven = true
	var out, errw bytes.Buffer
	if code := runSuspendedResume(context.Background(), w.b.Project(), resumeOptions{}, d, &out, &errw); code != 0 || !strings.Contains(out.String(), "not suspended") {
		t.Fatalf("resume = %d %q %q", code, out.String(), errw.String())
	}
}

// Every caller builds its deps here, the relay's included: the URL in host is
// what says --url was given, so none can leave it out.
func TestResumeDepsKnowAURL(t *testing.T) {
	for host, want := range map[string]bool{"": false, "10.0.0.7": false, "redis://10.0.0.7:6380": true, "unix:///run/r.sock": true} {
		if got := realResumeDeps(host).URLGiven; got != want {
			t.Errorf("host %q: URLGiven %v, want %v", host, got, want)
		}
	}
}
