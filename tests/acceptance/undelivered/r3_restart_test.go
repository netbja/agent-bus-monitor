package undelivered

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/netbja/agent-bus-monitor/bus"
	"github.com/netbja/agent-bus-monitor/mission"
	"github.com/netbja/agent-bus-monitor/service"
	"github.com/netbja/agent-bus-monitor/update"
)

// Rule R3: a service that an install left on the old build is restarted by the
// updater's step, agentbus update --services, once its project is quiet; until
// then health says why.

// services runs the step as the updater does, and returns what it printed.
func (w *World) services() string {
	w.t.Helper()
	return w.Must(w.Run("update", "--services")).Out
}

// service is kind's published record.
func (w *World) service(kind string) (r bus.ServiceRecord) {
	raw := w.R.HGet(context.Background(), bus.ServicesKey(w.Project), kind).Val()
	_ = json.Unmarshal([]byte(raw), &r)
	return r
}

// On says that kind runs build and is at work.
func (w *World) On(kind, build string) bool {
	r := w.service(kind)
	return strings.HasPrefix(r.Build, build) && argvOf(r.PID) != "" && slices.Contains([]string{"ready", "idle", "busy"}, r.State)
}

// Moved says that kind runs build after a step, which waits for no more than the
// recorded build.
func (w *World) Moved(kind, build, why string) {
	w.t.Helper()
	if r := w.service(kind); !strings.HasPrefix(r.Build, build) {
		w.t.Fatalf("%s is %+v after the step, want build %s: %s", kind, r, build, why)
	}
	w.Until(20*time.Second, kind+" is at work on "+build, func() bool { return w.On(kind, build) })
}

// Serving is a project at work on the old build: master and coder, each of
// kinds running.
func (w *World) Serving(kinds ...string) {
	w.t.Helper()
	more := []string{}
	if !slices.Contains(kinds, service.Missions) {
		more = append(more, noMissions)
	}
	if !slices.Contains(kinds, service.Dispatch) {
		more = append(more, noDispatch)
	}
	w.Must(w.Up(more...))
	w.Online("master", "coder")
	for _, k := range kinds {
		w.Until(30*time.Second, k+" runs", func() bool { return w.On(k, oldBuild) })
	}
	w.Synced()
}

// Synced writes that the broker has the rules that the installed build wants, as
// the admin's own commands do: the world's are those of these two builds.
func (w *World) Synced() {
	w.t.Helper()
	sum := sha256.Sum256([]byte(w.Must(w.Run("acl", "want", "--json")).Out))
	w.write("state/agentbus/acl-synced", hex.EncodeToString(sum[:])+"\n", 0o600)
}

// Status makes role's last status state, changed age ago.
func (w *World) Status(role, state string, age time.Duration) {
	w.t.Helper()
	ctx := context.Background()
	raw, err := w.R.HGet(ctx, w.Project+":agents", role).Result()
	if err != nil {
		w.t.Fatal(err)
	}
	var a map[string]any
	d := json.NewDecoder(strings.NewReader(raw))
	d.UseNumber()
	if err := d.Decode(&a); err != nil {
		w.t.Fatal(err)
	}
	ms, _ := strconv.ParseInt(w.ago(age), 10, 64)
	a["state"], a["ts"] = state, ms
	b, _ := json.Marshal(a)
	if err := w.R.HSet(ctx, w.Project+":agents", role, b).Err(); err != nil {
		w.t.Fatal(err)
	}
}

// Quiet makes the whole team idle for longer than the update asks.
func (w *World) Quiet() {
	w.Status("master", "idle", 11*time.Minute)
	w.Status("coder", "idle", 11*time.Minute)
}

// Stays runs the step and fails the test unless kind keeps its process and the
// step says why.
func (w *World) Stays(kind, why string) {
	w.t.Helper()
	pid := w.service(kind).PID
	w.has(w.services(), regexp.QuoteMeta(w.Project)+` `+kind+`: `+why)
	if argvOf(pid) == "" || w.service(kind).PID != pid {
		w.t.Errorf("%s was restarted, want it kept: %s", kind, why)
	}
}

// Both services of a quiet project move, and nothing else: no holder, no agent.
// Going back to the older build is the same. updates.auto is not install here.
func TestR3TheServicesOfAQuietProjectMove(t *testing.T) {
	w := NewWorld(t, "urR3")
	w.repo("true")
	w.Serving(service.Dispatch, service.Missions)
	keep := []int{w.OnlyClient("master"), w.OnlyClient("coder")}
	for _, pid := range w.procs() {
		if strings.Contains(argvOf(pid), " holder --env ") {
			keep = append(keep, pid)
		}
	}
	if len(keep) < 3 {
		t.Fatalf("the holder is not among %v", keep)
	}
	for _, build := range []string{newBuild, oldBuild} {
		w.Install(build)
		w.Quiet()
		w.services()
		var pids []int
		for _, k := range []string{service.Dispatch, service.Missions} {
			w.Moved(k, build, "the project is quiet")
			pids = append(pids, w.service(k).PID)
		}
		w.Quiet()
		w.services()
		if now := []int{w.service(service.Dispatch).PID, w.service(service.Missions).PID}; !slices.Equal(now, pids) {
			t.Errorf("a second step restarted services that run the installed build: %v, were %v", now, pids)
		}
	}
	for _, pid := range keep {
		if argvOf(pid) == "" {
			t.Errorf("process %d, a holder's or an agent's, ended", pid)
		}
	}
}

// The updater runs the step by itself, also on a build with no releases to follow.
func TestR3TheUpdaterRunsTheStep(t *testing.T) {
	w := NewWorld(t, "urR3")
	w.Serving(service.Dispatch)
	w.Install(newBuild)
	w.Quiet()
	c := exec.Command(w.path("checkout/agentbus"), "service", "run", "updater")
	c.Dir, c.Env = w.path("work"), w.env("AGENT_BUS_HUMAN="+person)
	if err := c.Start(); err != nil {
		t.Fatal(err)
	}
	ended := make(chan struct{})
	go func() { _ = c.Wait(); close(ended) }()
	w.Until(60*time.Second, "dispatch moves", func() bool { return w.On(service.Dispatch, newBuild) })
	select {
	case <-ended:
		t.Error("the updater ended, want it to wait for its next step")
	case <-time.After(5 * time.Second):
		_ = c.Process.Signal(syscall.SIGTERM)
		<-ended
	}
}

// A project in work is postponed, and moves at the first step that finds it quiet.
// The step is not an agent's to run.
func TestR3AProjectInWorkIsPostponed(t *testing.T) {
	w := NewWorld(t, "urR3")
	w.Serving(service.Dispatch)
	w.Install(newBuild)
	w.Quiet()
	w.Status("coder", "working", time.Hour)
	w.Stays(service.Dispatch, `postponed: agent coder is working`)
	w.Status("coder", "idle", 9*time.Minute)
	w.Stays(service.Dispatch, `postponed: agent coder changed its status`)
	w.Quiet()
	w.R.HSet(context.Background(), w.Project+":autopop", "rec:docs", `{"state":"started","at":"`+w.ago(100*time.Second)+`","waiting":1}`)
	w.Stays(service.Dispatch, `postponed: the dispatcher is starting docs`)
	w.R.HSet(context.Background(), w.Project+":autopop", "rec:docs", `{"state":"started","at":"`+w.ago(130*time.Second)+`","waiting":1}`)
	unlock, err := update.Lock(update.Dir(w.path("state")))
	if err != nil {
		t.Fatal(err)
	}
	pid := w.service(service.Dispatch).PID
	w.services()
	if w.service(service.Dispatch).PID != pid {
		t.Error("dispatch was restarted while an update runs")
	}
	unlock()
	if r := w.RunAs("coder", "update", "--services"); r.Code == 0 || w.service(service.Dispatch).PID != pid {
		t.Errorf("an agent may run the step: %s", r)
	}
	w.services()
	w.Moved(service.Dispatch, newBuild, "once the project is quiet")
}

// A project in work holds no other project of the host.
func TestR3AnotherProjectIsNotHeld(t *testing.T) {
	w := NewWorld(t, "urR3")
	w.Serving(service.Dispatch)
	first := w.Project
	w.Other()
	w.Serving(service.Dispatch)
	w.Install(newBuild)
	w.Quiet()
	second := w.Project
	w.As(first)
	w.Quiet()
	w.Status("coder", "working", time.Hour)
	w.Stays(service.Dispatch, `postponed: agent coder is working`)
	w.As(second)
	w.Moved(service.Dispatch, newBuild, "its own project is quiet")
}

// A change's merge and its test suite are not cut: missions moves after them, and
// a mission that waits for its agent does not hold it.
func TestR3AChangeIsIntegrating(t *testing.T) {
	w := NewWorld(t, "urR3")
	commit := w.repo("echo run >> @W@/suite; while [ -e @W@/hold/suite ]; do sleep 0.1; done")
	w.write("hold/suite", "", 0o600)
	w.Serving(service.Missions)
	w.Must(w.Run("mission", "load", "docs/changes/chg/missions.json@"+commit, "--wait", "20s"))
	w.deliver("a")
	w.Until(60*time.Second, "a is integrating", func() bool { return w.mission("a").State == mission.Integrating && w.read("suite") != "" })
	w.Install(newBuild)
	w.Quiet()
	w.Stays(service.Missions, `postponed: mission chg/a is integrating`)
	w.remove("hold/suite")
	w.Until(30*time.Second, "a is integrated", func() bool { return w.mission("a").State == mission.Integrated })
	w.Until(30*time.Second, "b is requested", func() bool { return w.mission("b").State == mission.Requested })
	w.Quiet()
	w.services()
	w.Moved(service.Missions, newBuild, "once the change is integrated")
	if runs := w.read("suite"); runs != "run\n" {
		t.Errorf("a's suite ran %q, want once", runs)
	}
}

// A new build on old broker rules is refused by the broker: it waits for them.
func TestR3TheBrokersRulesComeFirst(t *testing.T) {
	w := NewWorld(t, "urR3")
	w.Serving(service.Dispatch)
	w.Wrap(newBuild, `*"acl want --json") echo '{"users":["another"]}'; exit 0;;`)
	w.Quiet()
	w.Stays(service.Dispatch, `postponed: .*agentbus acl check`)
	w.remove("state/agentbus/acl-synced")
	w.Stays(service.Dispatch, `postponed: .*agentbus acl check`)
	w.Synced()
	w.services()
	w.Moved(service.Dispatch, newBuild, "once the rules are the new build's")
}

// A restart that does not bring the installed build is said by health, and not
// tried again for this build: a service that ends at once, then one that runs and
// never says its build.
func TestR3AFailedRestart(t *testing.T) {
	t.Parallel()
	for name, does := range map[string]string{"it ends": "exit 1", "it says nothing": "exec sleep 1000"} {
		t.Run(name, func(t *testing.T) {
			w := NewWorld(t, "urR3")
			w.repo("true")
			w.Serving(service.Dispatch, service.Missions)
			w.Wrap(newBuild, `*"service run missions"*) `+does+`;;
*"service restart missions"*) echo restart >> `+w.path("restarts")+`;;`)
			w.Quiet()
			r := w.Run("update", "--services")
			w.has(r.Out, regexp.QuoteMeta(w.Project)+` missions: failed: `)
			if r.Code == 0 {
				t.Error("a failed restart exits 0")
			}
			w.Moved(service.Dispatch, newBuild, "whatever missions does")
			w.Warns("service-build", `\bmissions\b`, regexp.QuoteMeta(newBuild), `failed: `, `agentbus --project `+w.Project+` service restart missions`)
			w.Quiet()
			if r := w.Run("update", "--services"); strings.Contains(r.Out, "postponed") {
				t.Fatalf("the project is not quiet, so this shows nothing: %s", r)
			}
			if n := w.read("restarts"); n != "restart\n" { // the step's own: a supervisor's tries are not counted
				t.Errorf("missions was restarted %d times for one build, want once", strings.Count(n, "restart"))
			}
			at := time.Now().Add(-61 * time.Minute) // the install's time
			if err := os.Chtimes(w.path("checkout/agentbus"), at, at); err != nil {
				t.Fatal(err)
			}
			w.Until(pass, "master is woken after an hour", func() bool { return len(w.aboutBuild()) == 1 })
			w.has(w.aboutBuild()[0], `\bmissions\b`, `failed: `)
		})
	}
}

// Health warns while the builds differ, and wakes master after an hour, once; the
// person never.
func TestR3HealthSaysWhy(t *testing.T) {
	w := NewWorld(t, "urR3")
	w.Serving(service.Dispatch)
	w.Until(pass, "service-build is ok on one build", func() bool { return w.Health("service-build").Status == "ok" })
	w.install(newBuild, 55*time.Minute)
	w.Warns("service-build", `\bdispatch\b`, `the updater has not tried yet`)
	w.Status("coder", "working", time.Hour)
	w.Stays(service.Dispatch, `postponed: `)
	text := []string{`\bdispatch\b`, regexp.QuoteMeta(oldBuild), regexp.QuoteMeta(newBuild), `postponed: agent coder is working`,
		`agentbus --project ` + w.Project + ` service restart dispatch`}
	w.Warns("service-build", text...)
	if told := w.aboutBuild(); len(told) > 0 {
		t.Errorf("master is woken before an hour: %v", told)
	}
	w.install(newBuild, 61*time.Minute)
	w.Until(pass, "master is woken", func() bool { return len(w.aboutBuild()) == 1 })
	w.Passes("service-build", 1)
	told := w.aboutBuild()
	if len(told) != 1 {
		t.Fatalf("master is woken %d times, want once: %v", len(told), told)
	}
	w.has(told[0], text...)
	if n := w.R.XLen(context.Background(), w.Project+":notify").Val(); n != 0 {
		t.Errorf("%d notices for the person, want none", n)
	}
}

// aboutBuild are the dispatcher's wakes of master about a service's build.
func (w *World) aboutBuild() (out []string) {
	for _, m := range w.R.XRange(context.Background(), w.Project+":cmd", "-", "+").Val() {
		text, _ := m.Values["command"].(string)
		if m.Values["from"] == "dispatch" && m.Values["target"] == "master" && m.Values["wake"] != "no" && strings.Contains(text, "service restart") {
			out = append(out, text)
		}
	}
	return out
}

// repo makes the world's work directory a repository with a change of two
// missions, a then b, whose suite is suite; and returns its commit.
func (w *World) repo(suite string) (commit string) {
	w.t.Helper()
	w.write("work/docs/changes/chg/plan.md", "# plan\n", 0o600)
	file, _ := json.Marshal(map[string]any{"change": "chg", "reviewer": "master", "test": strings.ReplaceAll(suite, "@W@", w.Root), "missions": []map[string]any{
		{"id": "a", "title": "A", "agent": "coder", "allowed_paths": []string{"src/a/**"}, "test": "true", "brief": "plan.md#a"},
		{"id": "b", "title": "B", "agent": "coder", "depends_on": []string{"a"}, "allowed_paths": []string{"src/b/**"}, "test": "true", "brief": "plan.md#b"}}})
	w.write("work/docs/changes/chg/missions.json", string(file), 0o600)
	w.write("home/.gitconfig", "[user]\n\tname = t\n\temail = t@t\n[init]\n\tdefaultBranch = main\n", 0o600)
	w.git("init", "-q")
	w.git("add", ".")
	w.git("commit", "-q", "-m", "the change")
	return w.git("rev-parse", "HEAD")
}

func (w *World) git(args ...string) string {
	w.t.Helper()
	c := exec.Command("git", args...)
	c.Dir, c.Env = w.path("work"), w.env("LC_ALL=C")
	out, err := c.CombinedOutput()
	if err != nil {
		w.t.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

func (w *World) mission(id string) (m mission.MissionRecord) {
	ms, err := mission.Store{B: w.Bus}.Missions(context.Background(), "chg")
	if err != nil {
		w.t.Fatal(err)
	}
	for _, r := range ms {
		if r.ID == id {
			m = r
		}
	}
	return m
}

// deliver plays mission id's agent, then its reviewer.
func (w *World) deliver(id string) {
	w.t.Helper()
	ctx := context.Background()
	w.Until(30*time.Second, id+" is requested", func() bool { return w.mission(id).State == mission.Requested })
	m := w.mission(id)
	task, branch := m.Current.Task, "mission/"+m.Current.Task
	if err := w.Bus.AcceptRequest(ctx, task, m.Current.Agent); err != nil {
		w.t.Fatal(err)
	}
	w.git("worktree", "add", "-q", "-b", branch, w.path("tree-"+id), m.Current.Base)
	w.write(filepath.Join("tree-"+id, "src", id, "work.go"), "package "+id+"\n", 0o600)
	w.git("-C", w.path("tree-"+id), "add", ".")
	w.git("-C", w.path("tree-"+id), "commit", "-q", "-m", "mission "+id)
	if _, err := w.Bus.CompleteRequestAt(ctx, task, m.Current.Agent, "done", w.git("rev-parse", branch), branch); err != nil {
		w.t.Fatal(err)
	}
	w.Until(60*time.Second, id+" is in review", func() bool { m = w.mission(id); return m.State == mission.InReview && m.Subject != "" })
	if _, err := w.Bus.AppendVerdict(ctx, bus.Verdict{Subject: m.Subject, Author: m.Current.Agent, Reviewer: m.Reviewer, Decision: "approve", Ref: m.ReviewRef}); err != nil {
		w.t.Fatal(err)
	}
}
