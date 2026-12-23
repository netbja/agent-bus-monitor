package main

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/creack/pty"
	"github.com/netbja/agent-bus-monitor/bus"
	"github.com/netbja/agent-bus-monitor/holder"
	"github.com/netbja/agent-bus-monitor/holderdrain"
	"github.com/netbja/agent-bus-monitor/internal/testredis"
	"github.com/netbja/agent-bus-monitor/relaunch"
	"github.com/netbja/agent-bus-monitor/rolecfg"
	"github.com/netbja/agent-bus-monitor/service"
	"github.com/netbja/agent-bus-monitor/termhost"
)

// readyWorld is a project's holder and dispatcher, of the new build and ready.
type readyWorld struct {
	noManager bool
	unit      service.State
	unitErr   error
	rec       bus.ServiceRecord
	lease     bool
	ops       []bus.HostOp
	intents   map[string]bus.SwapIntent
	agents    map[string]bus.AgentSnapshot
	resumes   map[string]*bus.ResumeRecord
	terms     []termhost.Term
	silent    []termhost.SilentHolder
	answers   bool
	onStart   func() error // the holder's start
	onRestart func() int
	onSleep   func()
	onLook    func()
	stopped   bool
	acts      []string
	said      []string
	clock     time.Time
}

func newReadyWorld() *readyWorld {
	return &readyWorld{
		unit: service.State{Installed: true, Active: true, PID: 10}, lease: true, answers: true,
		rec:     bus.ServiceRecord{State: "ready", PID: 10, Host: "h1", Build: "new"},
		agents:  map[string]bus.AgentSnapshot{"coder": {Client: "claude-code"}, "docs": {Client: "claude-code"}},
		resumes: map[string]*bus.ResumeRecord{"coder": {Session: "s-coder"}, "docs": {Session: "s-docs", Profile: "claude-fable"}},
		terms:   []termhost.Term{{ID: "old/t1", Name: "coder", Alive: true}, {ID: "old/t2", Name: "docs", Alive: true}, {ID: "old/t3", Name: "gone"}},
	}
}

func (w *readyWorld) ServiceStates(context.Context) (*bus.ServicesInstall, map[string]bus.ServiceRecord, error) {
	return nil, map[string]bus.ServiceRecord{service.Dispatch: w.rec}, nil
}
func (w *readyWorld) DispatchAlive(context.Context) (bool, error)             { return w.lease, nil }
func (w *readyWorld) UnfinishedHostOps(context.Context) ([]bus.HostOp, error) { return w.ops, nil }
func (w *readyWorld) SwapIntents(context.Context) (map[string]bus.SwapIntent, error) {
	return w.intents, nil
}
func (w *readyWorld) Agents(context.Context) (map[string]bus.AgentSnapshot, error) {
	return w.agents, nil
}
func (w *readyWorld) ResumeOf(_ context.Context, a string) (*bus.ResumeRecord, error) {
	return w.resumes[a], nil
}

type readyManager struct {
	service.Manager
	w *readyWorld
}

func (m readyManager) State(project, kind string) (service.State, error) {
	return m.w.unit, m.w.unitErr
}

func (w *readyWorld) run(remedy bool) error {
	var m service.Manager = readyManager{w: w}
	if w.noManager {
		m = nil
	}
	return drainReady{
		Project: "p", Build: "new", Host: "h1", Remedy: remedy, Bus: w, Manager: m, Why: "no user session",
		Answers: func() bool { return w.answers },
		StartHolder: func(service.Manager) error {
			w.acts = append(w.acts, "start holder")
			return w.onStart()
		},
		Restart: func() int {
			w.acts = append(w.acts, "restart")
			return w.onRestart()
		},
		IsUnit: func(pid, unit int) bool { return pid == unit },
		Look: func(context.Context) (termhost.Look, error) {
			if w.onLook != nil {
				w.onLook()
			}
			return termhost.Look{Terms: w.terms, Silent: w.silent}, nil
		},
		Resumes:   func(termhost.Term) bool { return true },
		ProfileOf: func(string, bus.AgentSnapshot) (string, error) { return "", nil },
		Say:       func(s string) { w.said = append(w.said, s) },
		Stopping:  func() bool { return w.stopped },
		Sleep: func(d time.Duration) {
			w.clock = w.clock.Add(d)
			if w.onSleep != nil {
				w.onSleep()
			}
		},
		Now: func() time.Time { return w.clock },
	}.run(context.Background())
}

func (w *readyWorld) old() { w.rec.Build = "old" }

// restarts makes the restart give a ready dispatcher of the new build.
func (w *readyWorld) restarts() {
	w.onRestart = func() int {
		w.unit.PID, w.rec = 11, bus.ServiceRecord{State: "ready", PID: 11, Host: "h1", Build: "new"}
		return 0
	}
}

// dev-review D.3 steps 3 and 4: what a drain makes sure of, or ends on with
// nothing closed. The approved drain (no remedy) gets the checks alone.
func TestDrainReady(t *testing.T) {
	for name, c := range map[string]struct {
		set  func(w *readyWorld)
		acts string // with its remedies
		err  string // the reason it ends on, "" ready
		bare string // the same without remedies
	}{
		"both of this build": {func(w *readyWorld) {}, "", "", ""},
		"no holder, and it starts": {func(w *readyWorld) {
			w.answers = false
			w.onStart = func() error { w.answers = true; return nil }
		}, "start holder", "", "does not answer: agentbus up p starts it"},
		"it answers, and an older one could not be removed": {func(w *readyWorld) {
			w.answers = false
			w.onStart = func() error { w.answers = true; return errors.New("gc") }
		}, "start holder", "", "does not answer: agentbus up p starts it"},
		"it cannot start": {func(w *readyWorld) {
			w.answers = false
			w.onStart = func() error { return errors.New("disk full") }
		}, "start holder", "did not start (disk full)", "does not answer: agentbus up p starts it"},
		"started, not answering": {func(w *readyWorld) {
			w.answers = false
			w.onStart = func() error { return nil }
		}, "start holder", "was started and does not answer", "does not answer: agentbus up p starts it"},
		"a dispatcher the person stopped": {func(w *readyWorld) { w.old(); w.unit.Active, w.lease = false, false }, "", "", ""},
		"one outside the services": {func(w *readyWorld) { w.unit.Active = false }, "",
			`outside this host's services (last seen on "h1", pid 10)`, "outside this host's services"},
		"one on another host": {func(w *readyWorld) { w.rec.Host = "h2" }, "",
			`outside this host's services (last seen on "h2", pid 10)`, "outside this host's services"},
		"another host's old record, no lease": {func(w *readyWorld) { w.rec.Host, w.rec.Build, w.lease = "h2", "old", false; w.restarts() },
			"restart", "", "runs another build (old)"},
		"its unit cannot be read": {func(w *readyWorld) { w.unitErr = errors.New("no bus") }, "", "cannot be read (no bus)", "cannot be read (no bus)"},
		"the old build":           {func(w *readyWorld) { w.old(); w.restarts() }, "restart", "", "runs another build (old): agentbus --project p service restart dispatch"},
		"a record of another process": {func(w *readyWorld) { w.rec.PID = 9; w.restarts() }, "restart", "",
			"runs another build (unknown)"},
		"it does not start again": {func(w *readyWorld) {
			w.old()
			w.onRestart = func() int { w.unit.Active = false; return 1 }
		}, "restart", "the dispatcher is down, and was not started again: agentbus --project p service start dispatch", "runs another build"},
		"it does not stop": {func(w *readyWorld) {
			w.old()
			w.onRestart = func() int { return 1 }
		}, "restart", "was not restarted: agentbus --project p service status dispatch", "runs another build"},
		"it dies after its start": {func(w *readyWorld) {
			w.old()
			w.onRestart = func() int { w.unit.PID, w.rec.Build = 11, ""; return 0 }
			w.onSleep = func() { w.unit.Active = false }
		}, "restart", "the dispatcher is down", "runs another build"},
		"it never holds the lease": {func(w *readyWorld) {
			w.old()
			w.onRestart = func() int {
				w.unit.PID, w.rec = 11, bus.ServiceRecord{State: "waiting", PID: 11, Host: "h1", Build: "new"}
				return 0
			}
		}, "restart", "is not ready after 1m0s: agentbus --project p service logs dispatch", "runs another build"},
		"no service manager answers, no lease": {func(w *readyWorld) { w.noManager, w.lease = true, false }, "",
			"whether the dispatcher runs cannot be read (no user session)", "cannot be read (no user session)"},
		"its unit starts, and has no process yet": {func(w *readyWorld) {
			w.old()
			w.onRestart = func() int {
				w.unit.PID, w.rec = 0, bus.ServiceRecord{State: "ready", PID: 9, Host: "h1", Build: "new"}
				return 0
			}
		}, "restart", "is not ready after 1m0s", "runs another build"},
		"it is starting, beside a ready record": {func(w *readyWorld) { w.unit.PID = 0; w.restarts() }, "restart", "", "runs another build (unknown)"},
		"its unit starts another binary": {func(w *readyWorld) {
			w.old()
			w.onRestart = func() int { w.unit.PID, w.rec.PID = 11, 11; return 0 }
		}, "restart", "still runs another build (old): agentbus up p installs this one", "runs another build"},
		"a holder silent at the restart": {func(w *readyWorld) { w.old(); w.silent = []termhost.SilentHolder{{Socket: "/run/h-1.sock", Why: "x"}} },
			"", "/run/h-1.sock", "runs another build"},
	} {
		t.Run(name, func(t *testing.T) {
			w := newReadyWorld()
			c.set(w)
			err := w.run(true)
			if got := strings.Join(w.acts, ","); got != c.acts {
				t.Errorf("acts %q, want %q", got, c.acts)
			}
			if (err == nil) != (c.err == "") || err != nil && (!strings.Contains(err.Error(), c.err) || !strings.HasSuffix(err.Error(), "; nothing was closed")) {
				t.Errorf("ends on %v, want %q", err, c.err)
			}
			w = newReadyWorld()
			c.set(w)
			err = w.run(false)
			if len(w.acts) != 0 || (err == nil) != (c.bare == "") || err != nil && !strings.Contains(err.Error(), c.bare) {
				t.Errorf("without remedies: acts %v, ends on %v, want %q", w.acts, err, c.bare)
			}
		})
	}
}

// D.3 step 4: the dispatcher is never stopped in the middle of a replacement it
// runs in its own process. It is waited for, 5 minutes at most, whatever holds
// the role: an operation relayed to it, or an intent alone.
func TestDrainReadyWaitsForAReplacement(t *testing.T) {
	for name, hold := range map[string]func(w *readyWorld, on bool){
		"a relayed operation": func(w *readyWorld, on bool) {
			w.ops = nil
			if on {
				w.ops = []bus.HostOp{{Op: bus.HostReload, Agent: "sentinel"}}
			}
		},
		"an intent": func(w *readyWorld, on bool) {
			w.intents = nil
			if on {
				w.intents = map[string]bus.SwapIntent{"sentinel": {By: "dispatcher"}}
			}
		},
	} {
		w := newReadyWorld()
		w.old()
		w.restarts()
		hold(w, true)
		began := w.clock
		w.onSleep = func() {
			if len(w.acts) != 0 {
				t.Fatalf("%s: restarted at %v", name, w.clock.Sub(began))
			}
			hold(w, w.clock.Sub(began) < 4*time.Minute)
		}
		if err := w.run(true); err != nil || len(w.acts) != 1 || w.said[0] != "waiting: the dispatcher is replacing sentinel" || w.said[1][:14] != "the dispatcher" {
			t.Fatalf("%s: %v, acts %v, said %q", name, err, w.acts, w.said)
		}

		w = newReadyWorld()
		w.old()
		hold(w, true)
		began = w.clock
		err := w.run(true)
		if d := w.clock.Sub(began); err == nil || !strings.Contains(err.Error(), "still replacing sentinel after 5m0s") || len(w.acts) != 0 || d != 5*time.Minute {
			t.Fatalf("%s, for ever: %v after %v, acts %v", name, err, d, w.acts)
		}

		// The person stops the drain meanwhile: nothing is restarted.
		w = newReadyWorld()
		w.old()
		hold(w, true)
		w.onSleep = func() { w.stopped = true }
		if err := w.run(true); err != nil || len(w.acts) != 0 {
			t.Fatalf("%s, stopped: %v, acts %v", name, err, w.acts)
		}
	}
}

// One that begins while the drain notes who runs is waited for too: what the
// dispatcher does is looked at right before it is stopped, and who runs noted
// again after, the replaced agent as it is now.
func TestDrainReadyLooksRightBeforeTheRestart(t *testing.T) {
	w := newReadyWorld()
	w.old()
	w.restarts()
	restart, looks := w.onRestart, 0
	w.onLook = func() {
		if looks++; looks == 1 {
			w.intents = map[string]bus.SwapIntent{"docs": {By: "dispatcher"}}
		}
	}
	w.onSleep = func() {
		if len(w.acts) != 0 {
			t.Fatal("restarted in the middle of a replacement")
		}
		w.intents = nil
		w.resumes["docs"] = &bus.ResumeRecord{Session: "s-since"}
	}
	w.onRestart = func() int { w.terms = w.terms[:1]; return restart() }
	err := w.run(true)
	var not drainNotReady
	if !errors.As(err, &not) || len(not.Lost) != 1 || not.Lost[0].Command != "agentbus --project p pop docs --resume s-since" || len(w.acts) != 1 {
		t.Fatalf("%v, acts %v, %+v", err, w.acts, not.Lost)
	}
}

// An agent that ends while the dispatcher restarts is named, with the command
// that brings it back on the profile it ran on: its record's, else the one its
// proved identity fits.
func TestDrainReadyNamesALostAgent(t *testing.T) {
	w := newReadyWorld()
	w.old()
	w.restarts()
	restart := w.onRestart
	w.onRestart = func() int { w.terms = w.terms[:1]; return restart() }
	err := w.run(true)
	var not drainNotReady
	want := "agentbus --project p pop docs --profile claude-fable --resume s-docs"
	if !errors.As(err, &not) || len(not.Lost) != 1 || not.Lost[0].Agent != "docs" || not.Lost[0].Command != want || not.Lost[0].Outcome != "failed" {
		t.Fatalf("%v, %+v", err, not.Lost)
	}
	if last := w.said[len(w.said)-1]; last != "docs: its terminal ended while the dispatcher restarted: run "+want {
		t.Fatalf("said %q", last)
	}
	// Whether one was lost cannot be known: no command for a guess.
	w = newReadyWorld()
	w.old()
	w.restarts()
	restart = w.onRestart
	w.onRestart = func() int { w.silent = []termhost.SilentHolder{{Socket: "/s", Why: "x"}}; return restart() }
	var un *termhost.HoldersUnknownError
	if err := w.run(true); !errors.As(err, &un) || strings.Contains(strings.Join(w.said, "\n"), " pop ") {
		t.Fatalf("%v, said %q", err, w.said)
	}
}

const profilesTOML = `schema_version = 2
[profiles.opus]
client = "claude-code"
provider = "anthropic"
model = "opus"
[profiles.opus.options]
permission = "auto"
[profiles.fable]
client = "claude-code"
provider = "anthropic"
model = "fable"
[profiles.fable.options]
permission = "auto"
[profiles.astra]
client = "codex"
provider = "openai"
model = "gpt-6.3-astra"
[profiles.luna]
client = "codex"
provider = "openai"
model = "gpt-6-luna"
[profiles.k3]
client = "kimi-cli"
provider = "openai"
model = "gpt-6-luna"
[roles.architect]
profile = "opus"
tier = "pop"
skills = []
alt_profiles = ["fable"]
fallback_profiles = ["k3", "astra", "luna"]
`

// foureyes' 1797973529079-0: an agent with no record keeps the profile it runs
// on, which its proved identity tells: the command printed for it, run, gives
// the same model. Two that fit are no answer, never a guess.
func TestRunningProfile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "roles.toml")
	if err := os.WriteFile(path, []byte(profilesTOML), 0o600); err != nil {
		t.Fatal(err)
	}
	m, err := rolecfg.Load(path)
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		client, provider, model, profile string
		unknown                          bool
	}{
		{"claude-code", "anthropic", "opus", "", false},
		{"claude-code", "anthropic", "fable", "fable", false},
		{"codex", "openai", "gpt-6-luna", "luna", false},
		{"kimi-cli", "openai", "gpt-6-luna", "k3", false}, // the same model, on another client
		{"kimi-cli", "openai", "gpt-4", "k3", false},      // its one profile there, edited since
		{"codex", "openai", "gpt-5", "", true},            // two there, neither its model
		{"claude-code", "anthropic", "", "", true},
		{"grok", "xai", "grok-4.6", "", true}, // no profile of the role's
		{"", "", "", "", true},
	} {
		got, err := runningProfile(m, "architect", "", bus.AgentSnapshot{Client: c.client, Provider: c.provider, Model: c.model})
		if got != c.profile || (err != nil) != c.unknown {
			t.Errorf("%+v: %q %v", c, got, err)
			continue
		}
		if c.unknown || c.model == "gpt-4" {
			continue
		}
		cmd := strings.Fields(relaunch.RecoveryCommand("p", "architect", got, ""))
		named := ""
		if i := slices.Index(cmd, "--profile"); i >= 0 {
			named = cmd[i+1]
		}
		if p, err := m.ResolveWith("architect", named); err != nil || p.Model != c.model || p.Client != c.client {
			t.Errorf("%+v: `%s` runs %s on %s (%v)", c, strings.Join(cmd, " "), p.Model, p.Client, err)
		}
	}
}

// One drain of a project at a time on this host: the second learns the first
// one's pid; the lock goes with its holder.
func TestLockDrain(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "p")
	unlock, err := lockDrain(dir)
	if err != nil {
		t.Fatal(err)
	}
	var held drainHeldError
	if _, err := lockDrain(dir); !errors.As(err, &held) || held.pid != os.Getpid() || !strings.Contains(err.Error(), strconv.Itoa(os.Getpid())) {
		t.Fatalf("second: %v", err)
	}
	unlock()
	if unlock, err = lockDrain(dir); err != nil {
		t.Fatalf("after its end: %v", err)
	}
	unlock()
	if b, _ := os.ReadFile(filepath.Join(dir, "drain.lock")); len(b) != 0 {
		t.Fatalf("the lock still names %q", b)
	}
}

// A lock that cannot name its holder is not taken.
func TestLockDrainThatCannotBeWritten(t *testing.T) {
	if _, err := os.Stat("/dev/full"); err != nil {
		t.Skip(err)
	}
	dir := t.TempDir()
	if err := os.Symlink("/dev/full", filepath.Join(dir, "drain.lock")); err != nil {
		t.Fatal(err)
	}
	if unlock, err := lockDrain(dir); err == nil {
		unlock()
		t.Fatal("locked")
	}
	if unlock, err := lockDrain(dir); err == nil || errors.As(err, new(drainHeldError)) {
		if err == nil {
			unlock()
		}
		t.Fatalf("the failed one kept it: %v", err)
	}
}

// What a drain's failed readiness records names no command.
func TestDrainNotReadyRecordsNoCommand(t *testing.T) {
	w := newReadyWorld()
	w.unit.Active = true
	w.old()
	err := w.run(false)
	var not drainNotReady
	if !errors.As(err, &not) || !strings.Contains(err.Error(), "agentbus ") || strings.Contains(not.what, "agentbus ") || !strings.HasPrefix(not.what, "the dispatcher runs another build (old)") {
		t.Fatalf("%v / %q", err, not.what)
	}
}

// What was typed before the question is dropped from the terminal.
func TestFlushInput(t *testing.T) {
	master, tty, err := pty.Open()
	if err != nil {
		t.Skip(err)
	}
	defer master.Close()
	defer tty.Close()
	read := make(chan string, 1)
	if _, err := master.WriteString("y\n"); err != nil {
		t.Fatal(err)
	}
	time.Sleep(50 * time.Millisecond) // through the line discipline
	flushInput(int(tty.Fd()))
	go func() { s, _ := bufio.NewReader(tty).ReadString('\n'); read <- s }()
	time.Sleep(50 * time.Millisecond)
	if _, err := master.WriteString("n\n"); err != nil {
		t.Fatal(err)
	}
	if got := <-read; got != "n\n" {
		t.Fatalf("read %q", got)
	}
}

// D.5: under the lock no drain runs, so an intent one wrote is a killed one's:
// ended, so that the recovery command it printed is not refused. Any other is
// left alone.
func TestEndDrainIntents(t *testing.T) {
	w := newDrainCmdWorld(t)
	ctx := context.Background()
	mine := bus.SwapIntent{Kind: bus.SwapKindReload, By: holderdrain.By, Nonce: bus.NewIntentNonce()}
	theirs := bus.SwapIntent{Kind: bus.SwapKindReload, By: "master", Nonce: bus.NewIntentNonce()}
	for role, in := range map[string]bus.SwapIntent{"coder": mine, "docs": theirs} {
		if _, err := w.b.Status(ctx, role, "idle", "", bus.AgentIdent{}); err != nil {
			t.Fatal(err)
		}
		if err := w.b.BeginSwap(ctx, role, in, bus.SwapEvent{Kind: in.Kind, By: in.By}); err != nil {
			t.Fatal(err)
		}
	}
	if err := endDrainIntents(ctx, w.b); err != nil {
		t.Fatal(err)
	}
	left, err := w.b.SwapIntents(ctx)
	if err != nil || len(left) != 1 || left["docs"].By != "master" {
		t.Fatalf("left %+v %v", left, err)
	}
}

// D.8: a process with no agent's variable, that descends from no agent the bus
// knows, is still an agent's when a holder is above it: one just popped. This
// test is the holder, by its socket; the process it starts asks.
func TestDrainCallerUnderAHolder(t *testing.T) {
	if os.Getenv("DRAIN_CALLER_CHILD") != "" {
		fmt.Printf("refused: %q\n", drainCaller(func(k string) string {
			if strings.HasPrefix(k, "AGENT") {
				return ""
			}
			return os.Getenv(k)
		})(context.Background(), "agentbus holder drain p"))
		return
	}
	testredis.Configure(t)
	root, err := os.MkdirTemp("/tmp", "dc") // short: a socket's path is bounded
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(root)
	getenv := func(k string) string { return map[string]string{"XDG_RUNTIME_DIR": root}[k] }
	dir, err := holder.ProjectDir(getenv, "other")
	if err != nil {
		t.Fatal(err)
	}
	ask := func() string {
		cmd := exec.Command(os.Args[0], "-test.run=^TestDrainCallerUnderAHolder$")
		cmd.Env = append(os.Environ(), "DRAIN_CALLER_CHILD=1", "XDG_RUNTIME_DIR="+root)
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("%v: %s", err, out)
		}
		return string(out)
	}
	if out := ask(); !strings.Contains(out, `refused: ""`) {
		t.Fatalf("no holder above it: %s", out)
	}
	l, err := net.Listen("unix", filepath.Join(dir, "h-0011223344556677.sock"))
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	if out := ask(); !strings.Contains(out, fmt.Sprintf("under the holder (pid %d)", os.Getpid())) {
		t.Fatalf("under a holder: %s", out)
	}
}

// Each line erases what the screen held to its right, the last what is below.
func TestRedraw(t *testing.T) {
	var out bytes.Buffer
	n, err := redraw{&out}.Write([]byte("a\nb\n"))
	if n != 4 || err != nil || out.String() != "a\x1b[K\nb\x1b[K\n\x1b[J" {
		t.Fatalf("%d %v %q", n, err, out.String())
	}
}
