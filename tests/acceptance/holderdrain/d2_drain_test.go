package holderdrain

import (
	"context"
	"fmt"
	"os"
	"regexp"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/netbja/agent-bus-monitor/bus"
)

// Step D2 (spec §D.3 to §D.8): agentbus holder drain is one action the person
// starts. It makes sure that the new holder and the dispatcher are ready, moves
// each agent when it is free, tries a failed start once more, and never leaves
// two clients of one role, nor an agent stopped with no word of how to bring it
// back.
//
// Not here, each a unit test of D2's own: the 5 minutes it waits for an
// operation, the approved drain (--approved: its yes is the updater's), a
// program that ends before its proof on macOS, and what a List costs during a
// Check.

// The whole move, as after an update: every agent runs once, on the new build,
// in its own conversation, on the profile it had. The output is lines a person
// reads, with no escape when it is not a terminal.
func TestD2MovesEveryAgentWithItsSession(t *testing.T) {
	w := NewWorld(t, "drD2")
	w.Team()
	sessions, models := w.Sessions(team...), map[string]string{}
	for _, role := range team {
		models[role] = w.Model(role)
	}
	if models["docs"] == models["coder"] {
		t.Fatalf("setup: docs runs on its role's own profile: %v", models)
	}
	r := w.Drain().Ends(0)
	w.Moved(sessions)
	for _, role := range team {
		if n := len(w.Starts(role)); n != 2 {
			t.Errorf("%s was started %d times, want 2", role, n)
		}
		if m := w.Model(role); m != models[role] {
			t.Errorf("%s ran on the model %s, and now on %s: a move keeps the profile", role, models[role], m)
		}
		w.has(r, says(role, "moved"))
	}
	w.NoIntent(team...)
	if strings.Contains(r.Out, "\x1b") {
		t.Errorf("an escape in piped output: %q", r.Out)
	}
	b, err := os.ReadFile(w.ndjson())
	if err != nil {
		t.Fatal(err)
	}
	if st, _ := os.Stat(w.ndjson()); st.Mode().Perm() != 0o600 {
		t.Errorf("drain.ndjson has mode %v, want 0600", st.Mode().Perm())
	}
	for _, role := range team {
		if !strings.Contains(string(b), `"`+role+`"`) {
			t.Errorf("%s is not in drain.ndjson:\n%s", role, b)
		}
	}
}

func (w *World) ndjson() string { return w.path("state/agentbus/" + w.Project + "/drain.ndjson") }

// A working agent, and one with a subagent at work, are waited for: each moves
// once it is free, with the command run once. --once is the single pass.
func TestD2WaitsForAgentsAtWork(t *testing.T) {
	w := NewWorld(t, "drD2")
	w.Team()
	sessions := w.Sessions(team...)
	w.Declare("coder", "working")
	w.Busy("docs")
	still := w.Still("coder", "docs")
	d := w.Drain("--once")
	d.Ends(3)
	w.Untouched(still)
	w.Moved(map[string]string{"master": sessions["master"]})

	d = w.Drain()
	d.Says(says("coder", "waiting: .*working"))
	d.Says(says("docs", "waiting: .*background work"))
	w.Declare("coder", "idle")
	d.Says(says("coder", "moved"))
	w.Untouched(Still{"docs": still["docs"]})
	if d.Ended() {
		t.Fatalf("the drain ended while docs worked:\n%s", d.Text())
	}
	w.Free("docs")
	d.Ends(0)
	w.Moved(sessions)
}

// On a terminal its lines are drawn again in place: each erases the end of its
// line, the last what is below.
func TestD2ErasesWhatItRedrawsOnATerminal(t *testing.T) {
	w := NewWorld(t, "drD2")
	w.Team()
	sessions := w.Sessions(team...)
	r := w.DrainTTY().Ends(0)
	for _, esc := range []string{"\x1b[K", "\x1b[J"} {
		if !strings.Contains(r.Out, esc) {
			t.Errorf("%q is not in what a terminal gets: %q", esc, r.Out)
		}
	}
	w.Moved(sessions)
}

// G1: the update installed a build whose holder runs nowhere. The drain starts
// it, then moves the agents. When it cannot, nothing is closed.
func TestD2StartsTheNewHolderFirst(t *testing.T) {
	w := NewWorld(t, "drD2")
	w.OldTeam(false)
	sessions, still := w.Sessions(team...), w.Still(team...)
	builds := w.path("home/.local/share/agentbus/holder") // where a holder's own copy of its build goes
	if err := os.Chmod(builds, 0o500); err != nil {
		t.Fatal(err)
	}
	r := w.Drain().Ends(1)
	w.Untouched(still)
	w.has(r, `holder`)
	w.hasNot(r, `\bpop \w+`)
	if err := os.Chmod(builds, 0o700); err != nil {
		t.Fatal(err)
	}
	w.Drain().Ends(0)
	w.Moved(sessions)
}

// G2: the dispatcher still runs the old build. It is restarted before any
// agent is touched, so that a role it starts next is on the new holder.
func TestD2RestartsAnOldDispatcherFirst(t *testing.T) {
	w := NewWorld(t, "drD2")
	w.OldTeam(true)
	sessions, old := w.Sessions(team...), w.Dispatcher()
	d := w.Drain()
	for !d.Ended() {
		started := 0
		for _, r := range team {
			started += len(w.Starts(r))
		}
		// Read after: an agent already moved while this is still the old one
		// moved too early.
		if now := w.Dispatcher(); started > len(team) && (now.PID == old.PID || !strings.HasPrefix(now.Build, newBuild)) {
			t.Fatalf("an agent was moved beside the old build's dispatcher (%+v):\n%s", now, d.Text())
		}
		time.Sleep(50 * time.Millisecond)
	}
	d.Ends(0)
	w.Moved(sessions)
	w.Until(20*time.Second, "the new dispatcher is ready", func() bool { return w.Dispatcher().State == "ready" })
	w.Must(w.RunAs("master", "retire", "docs", "--now"))
	w.Until(20*time.Second, "the request is sent", func() bool { return w.request("t1", "docs").Code == 0 })
	w.Online("docs")
	if on := w.Term("docs"); !strings.HasPrefix(on, newBuild) {
		t.Errorf("the dispatcher started docs on %s, not on the new build", on)
	}
	w.NeverTwo()
}

// The restart stops the old dispatcher and cannot start the new one: nothing is
// closed, and the person reads that it is down and how to start it.
func TestD2ADispatcherThatCannotRestartClosesNothing(t *testing.T) {
	w := NewWorld(t, "drD2")
	w.OldTeam(true)
	sessions, still := w.Sessions(team...), w.Still(team...)
	log := w.path("state/agentbus/logs/" + w.Project + "-dispatch.log") // its supervisor opens it to start
	if err := os.Rename(log, log+".was"); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(log, 0o700); err != nil {
		t.Fatal(err)
	}
	r := w.Drain().Ends(1)
	w.Untouched(still)
	w.has(r, `dispatcher.*\bdown\b`)
	if err := os.Remove(log); err != nil {
		t.Fatal(err)
	}
	if cmd, ran := w.Printed(r, `service start dispatch`); ran.Code != 0 {
		t.Errorf("`%s`, as printed: %s", cmd, ran)
	}
	w.Until(30*time.Second, "the dispatcher is ready on the new build", func() bool {
		now := w.Dispatcher()
		return now.State == "ready" && strings.HasPrefix(now.Build, newBuild)
	})
	current := w.Dispatcher().PID
	w.Drain().Ends(0)
	w.Moved(sessions)
	if now := w.Dispatcher().PID; now != current {
		t.Errorf("the dispatcher ran this build already (pid %d), and was restarted (pid %d)", current, now)
	}
}

// An agent that ends while the dispatcher is replaced is named, with the
// command that brings it back.
func TestD2AnAgentLostAtTheDispatchersRestartIsNamed(t *testing.T) {
	w := NewWorld(t, "drD2")
	w.OldTeam(true)
	sessions, still, old := w.Sessions(team...), w.Still("coder", "master"), w.Dispatcher().PID
	docs := w.OnlyClient("docs")
	d := w.Drain()
	w.Until(drainTime, "the old dispatcher ends", func() bool { return argvOf(old) == "" })
	if err := syscall.Kill(docs, syscall.SIGKILL); err != nil {
		t.Fatal(err)
	}
	r := d.Ends(1)
	w.Untouched(still)
	cmd, ran := w.Printed(r, `pop docs`)
	if ran.Code != 0 {
		t.Errorf("`%s`, as printed: %s", cmd, ran)
	}
	w.Moved(map[string]string{"docs": sessions["docs"]})
}

// A dispatcher the person stopped stays stopped.
func TestD2LeavesAStoppedDispatcherStopped(t *testing.T) {
	w := NewWorld(t, "drD2")
	w.OldTeam(true)
	sessions := w.Sessions(team...)
	w.Must(w.Run("service", "stop", "dispatch"))
	w.Drain().Ends(0)
	w.Moved(sessions)
	w.Never(3*time.Second, "the drain started a dispatcher the person had stopped", func() bool {
		alive, err := w.Bus.DispatchAlive(context.Background())
		return err != nil || alive
	})
}

// A dispatcher outside this host's services holds the lease: its build cannot
// be known, so nothing is closed.
func TestD2AForeignDispatcherClosesNothing(t *testing.T) {
	w := NewWorld(t, "drD2")
	w.Team()
	still := w.Still(team...)
	if ok, err := w.Bus.AcquireDispatch(context.Background(), "someone", time.Hour); err != nil || !ok {
		t.Fatalf("setup: the lease: %v %v", ok, err)
	}
	r := w.Drain().Ends(1)
	w.Untouched(still)
	w.has(r, `dispatcher.*outside`)
}

// Security's S2: a relayed reload is under way in the old dispatcher's own
// process. It is not cut: the drain waits, says so, and restarts it after.
func TestD2WaitsForAReplacementUnderWay(t *testing.T) {
	w := NewWorld(t, "drD2")
	w.OldTeam(true, "sentinel") // the one agent master may reload
	all := append([]string{"sentinel"}, team...)
	sessions, old := w.Sessions(all...), w.Dispatcher()
	// The reload tells the old client to end, and waits 15 s for it. A stopped one
	// ends once it goes on.
	client := w.OnlyClient("sentinel")
	if err := syscall.Kill(client, syscall.SIGSTOP); err != nil {
		t.Fatal(err)
	}
	defer syscall.Kill(client, syscall.SIGCONT)
	reloading := func() bool {
		on, err := w.Bus.Swapping(context.Background(), "sentinel")
		return err == nil && on
	}
	w.Must(w.Relay("master", "reload", "sentinel"))
	w.Until(5*time.Second, "the reload is under way", reloading)
	still := w.Still(team...)
	d := w.Drain()
	d.Says(`waiting: .*sentinel`)
	w.Never(5*time.Second, "the dispatcher was stopped in the middle of a reload", func() bool { return argvOf(old.PID) == "" })
	w.Untouched(still)
	if !reloading() {
		t.Fatal("setup: the reload gave up before its client went on")
	}
	if err := syscall.Kill(client, syscall.SIGCONT); err != nil {
		t.Fatal(err)
	}
	w.Until(20*time.Second, "the reload has started sentinel's new client", func() bool { return len(w.Starts("sentinel")) >= 2 })
	w.Online("sentinel")
	w.Free("sentinel")
	d.Ends(0)
	w.Moved(sessions)
	if n := len(w.Starts("sentinel")); n != 3 {
		t.Errorf("sentinel was started %d times, want 3: at first, by the reload, by the drain", n)
	}
}

// The person stops a drain that waits: it ends at once, says what is left, and
// has touched nothing.
func TestD2AStopWhileItWaits(t *testing.T) {
	w := NewWorld(t, "drD2")
	w.Team()
	still := w.Still(team...)
	for _, r := range team {
		w.Declare(r, "working")
	}
	d := w.Drain()
	d.Says(says("coder", "waiting: .*working"))
	d.Signal(syscall.SIGINT)
	r := d.Ends(3)
	w.has(r, `stopped: 0 moved, 3 keep their old terminal`)
	w.Untouched(still)
	w.NoIntent(team...)
}

// Two drains of one project: the second is refused, and names the first.
func TestD2RunsOncePerProject(t *testing.T) {
	w := NewWorld(t, "drD2")
	w.Team()
	w.Declare("coder", "working")
	d := w.Drain()
	d.Says(says("coder", "waiting"))
	second := w.Drain().Ends(2)
	w.has(second, fmt.Sprintf(`\b%d\b`, d.cmd.Process.Pid))
	w.Declare("coder", "idle")
	d.Ends(0)
	w.NeverTwo()
}

// An old holder that gives no answer hides its agents: the drain never says
// that it is done.
func TestD2ASilentOldHolderIsNoEmptyOne(t *testing.T) {
	w := NewWorld(t, "drD2")
	w.Team()
	still := w.Still(team...)
	w.OldHolder().Silence()
	r := w.Drain().Ends(1)
	w.Untouched(still)
	w.hasNot(r, `nothing left`)
}

// G7: an agent with no session to resume would lose its conversation. It is
// left where it is, and said.
func TestD2LeavesAnAgentWithNoSession(t *testing.T) {
	w := NewWorld(t, "drD2")
	w.Team()
	sessions, still, coder := w.Sessions("docs", "master"), w.Still("coder"), w.Term("coder")
	w.LoseSession("coder")
	r := w.Drain().Ends(3)
	w.Untouched(still)
	w.Moved(sessions)
	w.has(r, says("coder", "left: .*(session|conversation)"), `--new-conversation \S*\bcoder=`+regexp.QuoteMeta(coder))
	w.hasNot(r, `y/N`, `--unknown-background`)
	if cmd, ran := w.Printed(r, `--new-conversation`); ran.Code != 0 {
		t.Errorf("`%s`, as printed: %s", cmd, ran)
	}
	w.Moved(map[string]string{"coder": ""})
}

// A yes to one obstacle is no yes to the other (§Q4): an agent with both is
// moved by both flags only, so none loses its conversation unsaid.
func TestD2AYesCoversWhatItNames(t *testing.T) {
	w := NewWorld(t, "drD2")
	w.Updated(team, noDispatch)
	w.Free("coder", "master") // docs reports nothing
	w.LoseSession("docs")
	still, docs := w.Still("docs"), w.Term("docs")
	both := `--unknown-background docs=` + docs + ` --new-conversation docs=` + docs
	r := w.Drain().Ends(3)
	w.has(r, both)
	for _, flag := range []string{"--unknown-background", "--new-conversation"} {
		w.has(w.Drain(flag, "docs="+docs).Ends(3), both)
		w.Untouched(still)
	}
	if cmd, ran := w.Printed(r, `--unknown-background`); ran.Code != 0 {
		t.Errorf("`%s`, as printed: %s", cmd, ran)
	}
	w.Moved(map[string]string{"docs": ""})
}

// The yes to a new conversation is for the terminal it was said of: the agent
// started since in another one has a conversation that nobody agreed to lose.
func TestD2AYesToANewConversationIsForOneTerminal(t *testing.T) {
	w := NewWorld(t, "drD2")
	w.Updated(team, noDispatch)
	w.Free(team...)
	w.LoseSession("docs")
	docs := w.Term("docs")
	r := w.Drain().Ends(3)
	w.has(r, `--new-conversation \S*\bdocs=`+regexp.QuoteMeta(docs))

	w.Install(oldBuild)
	w.Must(w.RunAs("master", "retire", "docs", "--now"))
	w.Must(w.Run("pop", "docs"))
	w.Online("docs")
	w.Free("docs")
	w.LoseSession("docs")
	w.Install(newBuild)
	replaced := w.Still("docs")
	cmd, ran := w.Printed(r, `--new-conversation`)
	if ran.Code != 3 {
		t.Errorf("`%s`, as printed, with docs replaced since: want exit 3: %s", cmd, ran)
	}
	w.Untouched(replaced)
	if cmd, ran = w.Printed(ran, `--new-conversation`); ran.Code != 0 {
		t.Errorf("`%s`, as printed: %s", cmd, ran)
	}
	w.Moved(map[string]string{"docs": ""})
}

// Refused or unanswered, the new holder's check of a launch closes nothing and
// ends the drain. The launcher that cannot run is found by it, not by a close.
func TestD2ACheckThatFailsClosesNothing(t *testing.T) {
	t.Run("refused", func(t *testing.T) {
		w := NewWorld(t, "drD2")
		w.Team()
		sessions, still := w.Sessions(team...), w.Still(team...)
		launcher := w.path("checkout/scripts/agent-launch")
		if err := os.Chmod(launcher, 0o600); err != nil {
			t.Fatal(err)
		}
		r := w.Drain().Ends(1)
		w.Untouched(still)
		w.hasNot(r, `\bpop \w+`)
		w.NoIntent(team...)
		if err := os.Chmod(launcher, 0o700); err != nil {
			t.Fatal(err)
		}
		w.Drain().Ends(0)
		w.Moved(sessions)
	})
	t.Run("unanswered", func(t *testing.T) {
		w := NewWorld(t, "drD2")
		w.Team()
		still := w.Still(team...)
		checks := 0
		w.Tap(newBuild, func(f Frame) []byte {
			if f.Op == "check" {
				checks++
				return nil
			}
			return f.Pass()
		})
		w.Drain().Ends(1)
		w.Untouched(still)
		if checks == 0 {
			t.Error("the drain asked the new holder for no check")
		}
		w.NoIntent(team...)
	})
}

// A holder that takes the check and then hangs: the drain gives up by itself.
func TestD2ACheckThatHangsClosesNothing(t *testing.T) {
	w := NewWorld(t, "drD2")
	w.Team()
	still := w.Still(team...)
	var tp *Tap
	tp = w.Tap(newBuild, func(f Frame) []byte {
		if f.Op == "check" {
			tp.Silence()
			return nil
		}
		return f.Pass()
	})
	w.Drain().Ends(1)
	w.Untouched(still)
	w.NoIntent(team...)
}

// An agent that begins to work while the new holder checks its launch is not
// closed at work: it is looked at again after the check, and waited for.
func TestD2AnAgentThatStartsToWorkKeepsItsTerminal(t *testing.T) {
	for _, c := range []struct {
		name, waits string
		begin, end  func(w *World)
	}{
		{"a turn", "working", func(w *World) { w.Declare("coder", "working") }, func(w *World) { w.Declare("coder", "idle") }},
		{"a background task", "background work", func(w *World) { w.Busy("coder") }, func(w *World) { w.Free("coder") }},
	} {
		t.Run(c.name, func(t *testing.T) {
			w := NewWorld(t, "drD2")
			w.Team()
			sessions, still := w.Sessions(team...), w.Still("coder")
			begun := false
			w.Tap(newBuild, func(f Frame) []byte {
				if f.Op == "check" && f.Role == "coder" && !begun {
					begun = true
					c.begin(w)
				}
				return f.Pass()
			})
			d := w.Drain()
			d.Says(says("coder", "waiting: .*"+c.waits))
			w.Untouched(still)
			w.Until(5*time.Second, "the drain lets go of coder", func() bool { // else nothing wakes it, and pop is refused
				_, held, err := w.Bus.SwapIntentOf(context.Background(), "coder")
				return err == nil && !held
			})
			c.end(w)
			d.Ends(0)
			w.Moved(sessions)
			if n := len(w.Starts("coder")); n != 2 {
				t.Errorf("coder was started %d times, want 2", n)
			}
		})
	}
}

// A start that fails is tried once more. When both fail, the drain stops, the
// other agents keep their terminals, and the command it prints brings the agent
// back in its conversation.
func TestD2TriesAFailedStartOnceMore(t *testing.T) {
	t.Run("the second works", func(t *testing.T) {
		w := NewWorld(t, "drD2")
		w.Team()
		sessions := w.Sessions(team...)
		w.Fails("coder", 1)
		r := w.Drain().Ends(0)
		w.has(r, says("coder", "moved on the second try"))
		w.Moved(sessions)
		if n := len(w.Starts("coder")); n != 3 {
			t.Errorf("coder was started %d times, want 3", n)
		}
	})
	t.Run("both fail", func(t *testing.T) {
		w := NewWorld(t, "drD2")
		w.Team()
		sessions, still := w.Sessions("coder"), w.Still("docs", "master")
		w.Fails("coder", 2)
		r := w.Drain().Ends(1)
		w.Untouched(still)
		if n := len(w.Starts("coder")); n != 3 {
			t.Errorf("coder was started %d times, want 3: at first, and two tries", n)
		}
		w.NoIntent("coder") // pop, which the command is, needs it
		cmd, ran := w.Printed(r, `pop coder`)
		if ran.Code != 0 {
			t.Errorf("`%s`, as printed: %s", cmd, ran)
		}
		w.Moved(sessions)
	})
}

// The old terminal does not close, or no answer says that it did: nothing is
// started, or two clients of the role would run.
func TestD2ACloseThatFailsStartsNothing(t *testing.T) {
	for _, c := range []struct {
		name string
		on   func(tp *Tap, f Frame) []byte
	}{
		{"unanswered", func(_ *Tap, f Frame) []byte { return nil }},
		{"the holder hangs", func(tp *Tap, f Frame) []byte { tp.Silence(); return nil }},
	} {
		t.Run(c.name, func(t *testing.T) {
			w := NewWorld(t, "drD2")
			w.Team()
			still := w.Still(team...)
			var tp *Tap
			tp = w.Tap(oldBuild, func(f Frame) []byte {
				if f.Op == "close" {
					return c.on(tp, f)
				}
				return f.Pass()
			})
			r := w.Drain().Ends(1)
			w.Untouched(still)
			w.hasNot(r, `\bpop coder`) // its client is alive
			w.NoIntent(team...)
			w.NeverTwo()
		})
	}
}

// The answer to a start is lost after the program started. The drain looks
// before it starts anything again.
func TestD2ALostAnswerStartsNoSecondClient(t *testing.T) {
	t.Run("it finds the client", func(t *testing.T) {
		w := NewWorld(t, "drD2")
		w.Team()
		sessions, starts := w.Sessions(team...), 0
		w.Tap(newBuild, func(f Frame) []byte {
			reply := f.Pass()
			if f.Op == "start" && f.Role == "coder" {
				if starts++; starts == 1 {
					return nil
				}
			}
			return reply
		})
		w.Drain().Ends(0)
		w.Moved(sessions)
		if n := len(w.Starts("coder")); n != 2 {
			t.Errorf("coder was started %d times, want 2", n)
		}
		if starts != 1 { // a second one is refused, so the clients alone do not show it
			t.Errorf("%d starts of coder were sent, want 1: it was seen alive", starts)
		}
	})
	t.Run("the first one comes late", func(t *testing.T) {
		// The start was still in the socket when the drain looked and saw none.
		// It runs just before the second one, which the holder must refuse.
		w := NewWorld(t, "drD2")
		w.Team()
		sessions := w.Sessions(team...)
		var first Frame
		var tp *Tap
		tp = w.Tap(newBuild, func(f Frame) []byte {
			if f.Op == "start" && f.Role == "coder" {
				if first.Op == "" {
					first = f
					return nil
				}
				if err := tp.Late(first); err != nil {
					t.Errorf("setup: the late start: %v", err)
				}
			}
			return f.Pass()
		})
		w.Drain().Ends(0)
		w.Moved(sessions)
		if n := len(w.Starts("coder")); n != 2 {
			t.Errorf("coder was started %d times, want 2", n)
		}
	})
	t.Run("then the holder is silent", func(t *testing.T) {
		w := NewWorld(t, "drD2")
		w.Team()
		still := w.Still("docs", "master")
		var tp *Tap
		tp = w.Tap(newBuild, func(f Frame) []byte {
			reply := f.Pass()
			if f.Op == "start" {
				tp.Silence()
			}
			return reply
		})
		r := w.Drain().Ends(1)
		w.Untouched(still)
		w.hasNot(r, `\bpop coder`)             // it would start a second one
		if n := len(w.Live("coder")); n != 1 { // it cannot prove its terminal to a silent holder
			t.Errorf("%d clients of coder live, want the one started", n)
		}
		w.NeverTwo()
	})
	t.Run("the holder is silent for the look alone", func(t *testing.T) {
		w := NewWorld(t, "drD2")
		w.Team()
		still, starts := w.Still("docs", "master"), 0
		var tp *Tap
		tp = w.Tap(newBuild, func(f Frame) []byte {
			reply := f.Pass()
			if f.Op == "start" {
				if starts++; starts == 1 {
					tp.SilentForALook()
				}
			}
			return reply
		})
		w.Drain().Ends(1)
		if starts != 1 {
			t.Errorf("%d starts were sent, want 1: what ran was unknown", starts)
		}
		w.Untouched(still)
		w.NeverTwo()
	})
}

// G4: the new client is alive and proves nothing (it waits at a login). It is
// neither closed nor started again; the intent is held as long as the drain
// waits, longer than its three minutes; the person reads how to look at it.
func TestD2AClientThatProvesNothingIsLeftAlive(t *testing.T) {
	w := NewWorld(t, "drD2")
	w.Team()
	still := w.Still("docs", "master")
	w.Hold("coder")
	// The drain counts from the holder's answer to its start: the time is taken as
	// that answer passes here. The client's own trace may come seconds before or later.
	started := make(chan time.Time, 1)
	w.Tap(newBuild, func(f Frame) []byte {
		reply := f.Pass()
		if f.Op == "start" && f.Role == "coder" {
			select {
			case started <- time.Now():
			default: // a second start is caught below
			}
		}
		return reply
	})
	d := w.Drain()
	w.Until(drainTime, "coder's new client starts", func() bool { return len(w.Starts("coder")) == 2 })
	var begin time.Time
	select {
	case begin = <-started:
	case <-time.After(drainTime): // the client may leave its trace before the holder answers
		t.Fatal("coder's new client runs, and no start of it passed by the new holder")
	}
	in, held, err := w.Bus.SwapIntentOf(context.Background(), "coder")
	if err != nil || !held {
		t.Fatalf("the drain holds no intent on coder during its move: %v", err)
	}
	for !d.Ended() && time.Since(begin) < 5*time.Minute {
		now, held, err := w.Bus.SwapIntentOf(context.Background(), "coder")
		if (err != nil || !held || now.Nonce != in.Nonce) && !d.Ended() {
			time.Sleep(time.Second) // it ends its intent, prints, and exits
			if !d.Ended() {
				t.Fatalf("after %v the drain waits and its intent is gone: %+v (%v)", time.Since(begin), now, err)
			}
		}
		time.Sleep(200 * time.Millisecond)
	}
	r := d.Ends(1)
	if waited := time.Since(begin); waited < bus.SwapTTL {
		t.Errorf("it waited %v for a proof, want 3 min", waited)
	}
	w.has(r, `attach coder`)
	w.hasNot(r, `\bpop coder`)
	w.Untouched(still)
	if live := w.Live("coder"); len(live) != 1 || len(w.Starts("coder")) != 2 {
		t.Errorf("coder: live %v of %v, want its one new client", live, w.Starts("coder"))
	}
	w.NoIntent("coder")
	w.NeverTwo()
}

// G5: the drain acts only while the intent is its own, and never ends another
// operation's. At each step, a lost intent means what §D.5 says.
func TestD2AnIntentThatIsLost(t *testing.T) {
	t.Run("before the close: nothing is closed", func(t *testing.T) {
		w := NewWorld(t, "drD2")
		w.Team()
		still := w.Still(team...)
		w.Tap(newBuild, func(f Frame) []byte {
			if f.Op == "check" {
				w.Steal(f.Role)
			}
			return f.Pass()
		})
		w.Drain().Ends(1)
		w.Untouched(still)
		w.StillStolen("coder")
	})
	t.Run("before the start: nothing is started", func(t *testing.T) {
		w := NewWorld(t, "drD2")
		w.Team()
		still := w.Still("docs", "master")
		w.Tap(oldBuild, func(f Frame) []byte {
			reply := f.Pass()
			if f.Op == "close" {
				w.Steal("coder")
			}
			return reply
		})
		r := w.Drain().Ends(1)
		w.Untouched(still)
		if n := len(w.Starts("coder")); n != 1 {
			t.Errorf("coder was started %d times, want 1: another operation holds it", n)
		}
		w.has(r, `agentbus .*pop coder\b.*--resume`)
		w.StillStolen("coder")
	})
	t.Run("during the proof: no second start", func(t *testing.T) {
		w := NewWorld(t, "drD2")
		w.Team()
		still := w.Still("docs", "master")
		w.Hold("coder")
		d := w.Drain()
		w.Until(drainTime, "coder's new client starts", func() bool { return len(w.Starts("coder")) == 2 })
		w.Steal("coder")
		r := d.Ends(1)
		w.has(r, `attach coder`)
		w.hasNot(r, `\bpop coder`)
		if n := len(w.Starts("coder")); n != 2 {
			t.Errorf("coder was started %d times, want 2", n)
		}
		w.Untouched(still)
		w.StillStolen("coder")
		w.NeverTwo()
	})
}

// The intent is lost between the two tries: the second start is not made.
func TestD2AnIntentLostBetweenTheTries(t *testing.T) {
	w := NewWorld(t, "drD2")
	w.Team()
	still, starts := w.Still("docs", "master"), 0
	w.Fails("coder", 1)
	w.Tap(newBuild, func(f Frame) []byte {
		reply := f.Pass()
		if f.Op == "start" && f.Role == "coder" {
			if starts++; starts == 1 {
				w.Steal("coder")
			}
		}
		return reply
	})
	r := w.Drain().Ends(1)
	if n := len(w.Starts("coder")); n != 2 {
		t.Errorf("coder was started %d times, want 2: another operation holds it", n)
	}
	w.has(r, `agentbus .*pop coder\b.*--resume`)
	w.Untouched(still)
	w.StillStolen("coder")
	w.NeverTwo()
}

// pop, by hand, in the middle of a move and of an agent already moved: refused.
func TestD2PopDuringAMoveIsRefused(t *testing.T) {
	w := NewWorld(t, "drD2")
	w.Team()
	sessions := w.Sessions(team...)
	var during Result
	w.Tap(newBuild, func(f Frame) []byte {
		if f.Op == "start" && f.Role == "docs" { // docs' old terminal is closed, its new one not started
			during = w.Run("pop", "docs")
		}
		return f.Pass()
	})
	w.Drain().Ends(0)
	if during.Code <= 0 {
		t.Errorf("pop during docs' move was not refused: %s", during)
	}
	w.Moved(sessions)
	if n := len(w.Starts("docs")); n != 2 {
		t.Errorf("docs was started %d times, want 2", n)
	}
}

// G8: stopped between the close and the start, the drain finishes that move,
// then ends and says what is left.
func TestD2AStopFinishesTheMove(t *testing.T) {
	for _, sig := range []syscall.Signal{syscall.SIGINT, syscall.SIGTERM, syscall.SIGHUP} {
		t.Run(sig.String(), func(t *testing.T) {
			w := NewWorld(t, "drD2")
			w.Team()
			sessions, still := w.Sessions("coder"), w.Still("docs", "master")
			drain := make(chan *Drain, 1)
			w.Tap(newBuild, func(f Frame) []byte {
				if f.Op == "start" {
					d := <-drain
					d.Signal(sig)
					time.Sleep(500 * time.Millisecond)
				}
				return f.Pass()
			})
			d := w.Drain()
			drain <- d
			r := d.Ends(3)
			w.has(r, `stopped: 1 moved, 2 keep their old terminal`)
			w.Moved(sessions)
			w.Untouched(still)
			w.NoIntent(team...)
		})
	}
}

// A drain killed outright after the close leaves its agent stopped. The next
// one prints how to bring it back, and trusts nothing else the file says: any
// agent can write it.
func TestD2TheLastRunsFileIsNotTrusted(t *testing.T) {
	w := NewWorld(t, "drD2")
	w.Team()
	sessions := w.Sessions(team...)
	w.Declare("docs", "working") // so only coder is in the middle of its move
	w.Declare("master", "working")
	drain := make(chan *Drain, 1)
	var killed sync.Once
	w.Tap(newBuild, func(f Frame) (reply []byte) {
		pass := true
		if f.Op == "start" && f.Role == "coder" {
			killed.Do(func() { (<-drain).Signal(syscall.SIGKILL); pass = false })
		}
		if pass {
			return f.Pass()
		}
		return nil
	})
	d := w.Drain()
	drain <- d
	d.End()
	if n := len(w.Live("coder")); n != 0 {
		t.Fatalf("setup: coder has %d clients, want none: its drain was killed after the close", n)
	}
	// Each line again, once for each of its texts, that text forged.
	const mark = "PWNED"
	b, err := os.ReadFile(w.ndjson())
	if err != nil {
		t.Fatal(err)
	}
	forged := string(b)
	text := regexp.MustCompile(`:\s*"[^"]*"`)
	for _, l := range strings.Split(strings.TrimSpace(string(b)), "\n") {
		for _, at := range text.FindAllStringIndex(l, -1) {
			for _, evil := range []string{`coder; touch ` + mark, `\u001b]0;` + mark + `\u0007`, `--` + mark, mark} {
				forged += l[:at[0]] + `:"` + evil + `"` + l[at[1]:] + "\n"
			}
		}
	}
	w.write("state/agentbus/"+w.Project+"/drain.ndjson", forged+"{\n", 0o600)
	w.Declare("master", "idle") // docs still works: the drain goes on while its first lines are read
	next := w.Drain()
	next.Says(`agentbus .*pop coder\b.*--resume ` + sessions["coder"])
	w.Declare("docs", "idle")
	r := next.End()
	if strings.Contains(r.Out, mark) || strings.Contains(r.Out, "\x1b") {
		t.Errorf("a forged line of drain.ndjson is printed: %q", r.Out)
	}
	if cmd, ran := w.Printed(r, `pop coder`); ran.Code != 0 {
		t.Errorf("`%s`, as printed: %s", cmd, ran)
	}
	w.Moved(sessions)
}

// Only background work that cannot be read is left: one question, where Enter,
// Ctrl-C and the end of input mean no.
func TestD2TheLastQuestion(t *testing.T) {
	const question = `(?s)coder: its background work cannot be read.*docs: its background work cannot be read.*y/N`
	unread := func(t *testing.T) (*World, Still) {
		w := NewWorld(t, "drD2")
		w.Updated(team, noDispatch)
		w.Free("master") // coder and docs report nothing
		return w, w.Still("coder", "docs")
	}
	for name, key := range map[string]string{"Enter": "\r", "Ctrl-C": "\x03", "the end of input": "\x04"} {
		t.Run(name+" is no", func(t *testing.T) {
			w, still := unread(t)
			d := w.DrainTTY()
			d.Says(question)
			d.Type(key)
			r := d.End()
			if r.Code == 0 {
				t.Errorf("two agents are left on the old build, and the drain says it is done: %s", r)
			}
			w.Untouched(still)
			w.NoIntent(team...)
		})
	}
	t.Run("y moves the ones listed, not one that works", func(t *testing.T) {
		w, still := unread(t)
		sessions := w.Sessions(team...)
		d := w.DrainTTY()
		d.Says(question)
		w.Busy("docs") // it started to work while the question was on screen
		d.Type("y\r")
		d.Says(says("coder", "moved"))
		d.Says(says("docs", "waiting: .*background work"))
		w.Untouched(Still{"docs": still["docs"]})
		w.Free("docs")
		d.Ends(0)
		w.Moved(sessions)
	})
	t.Run("y starts a new conversation where the question said so", func(t *testing.T) {
		w := NewWorld(t, "drD2")
		w.Updated(team, noDispatch)
		w.Free("master", "docs") // coder reports nothing
		sessions := w.Sessions(team...)
		w.LoseSession("docs")
		sessions["docs"] = ""
		d := w.DrainTTY()
		d.Says(`(?s)coder: its background work cannot be read.*docs: its conversation cannot be resumed: it starts a new one.*y/N`)
		d.Type("y\r")
		d.Ends(0)
		w.Moved(sessions)
	})
}

// With no terminal nothing is asked. The command it prints moves exactly the
// terminals it lists: not one replaced since, nor, from a forged id, another.
func TestD2TheLastQuestionWithNoTerminal(t *testing.T) {
	w := NewWorld(t, "drD2")
	w.Updated(team, noDispatch)
	sessions := w.Sessions(team...)
	w.Free("master")
	w.Busy("coder")
	still := w.Still("coder", "docs")
	coder, docs := w.Term("coder"), w.Term("docs")

	// Security's N2: an id is a build key and a terminal's number, nothing else.
	for _, id := range []string{docs + ",coder", docs + "=" + coder, "t3", docs + "/..", "nosuch/t3x", ""} {
		for _, flag := range []string{"--unknown-background", "--new-conversation"} {
			if r := w.Drain(flag, "docs="+id).End(); r.Code != 2 {
				t.Errorf("%s: the id %q was not refused: %s", flag, id, r)
			}
		}
	}
	for _, with := range [][]string{{"--ask"}, {"--approved", "1-0"}} {
		for _, flag := range []string{"--unknown-background", "--new-conversation"} {
			if r := w.Drain(append(with[:len(with):len(with)], flag, "docs="+docs)...).End(); r.Code != 2 {
				t.Errorf("%s with %s was not refused: %s", flag, with[0], r)
			}
		}
	}
	w.Untouched(still)

	if err := w.Bus.DropBgTasks(context.Background(), "coder", w.proc("coder")); err != nil {
		t.Fatal(err)
	}
	r := w.Drain().Ends(3)
	w.Untouched(still)
	w.hasNot(r, `y/N`)
	w.has(r, `--unknown-background \S*\bdocs=`+regexp.QuoteMeta(docs), `--unknown-background \S*\bcoder=`+regexp.QuoteMeta(coder))

	// docs' terminal is replaced, still on the old build: what was said of the
	// old one says nothing of this one.
	w.Install(oldBuild)
	w.Must(w.RunAs("master", "retire", "docs", "--now"))
	w.Must(w.Run("pop", "docs", "--resume", sessions["docs"]))
	w.Online("docs")
	w.Install(newBuild)
	replaced := w.Still("docs")
	cmd, ran := w.Printed(r, `--unknown-background`)
	if ran.Code != 3 {
		t.Errorf("`%s`, as printed, with docs replaced since: want exit 3: %s", cmd, ran)
	}
	w.Untouched(replaced)
	w.Moved(map[string]string{"coder": sessions["coder"], "master": sessions["master"]})
	if cmd, ran = w.Printed(ran, `--unknown-background`); ran.Code != 0 {
		t.Errorf("`%s`, as printed: %s", cmd, ran)
	}
	w.Moved(sessions)
}

// G9: it is the person's command. An agent that hides who it is stays under its
// holder, and is refused: from its terminal, detached from it, just popped with
// no word yet to the bus, and under a holder that gives no answer (security's
// N4).
func TestD2AnAgentCannotRunIt(t *testing.T) {
	// what runs in the agent's terminal: the drain, with nothing of the agent
	// left in its environment, once the file go is there.
	inside := func(w *World, how string) {
		w.write("inside/docs", `#!/bin/sh
W=`+w.Root+`
run() {
  while [ ! -e $W/go ]; do sleep 0.05; done
  unset AGENT_BUS_AGENT AGENTBUS_TERM_ID AGENTBUS_HOST
  AGENT_BUS_HUMAN=`+person+` REDIS_URL='`+w.url+`' $W/checkout/agentbus holder drain `+w.Project+` > $W/drained.tmp 2>&1
  echo "exit $?" >> $W/drained.tmp
  mv $W/drained.tmp $W/drained
}
`+how+"\n", 0o700)
	}
	refused := func(w *World) {
		w.t.Helper()
		w.Until(60*time.Second, "the agent's drain ends", func() bool { _, err := os.Stat(w.path("drained")); return err == nil })
		b, _ := os.ReadFile(w.path("drained"))
		w.has(Result{Args: "the agent's drain", Out: string(b)}, `^exit 2$`, `refused|person's`)
	}
	for _, c := range []struct {
		name, how string
		silent    bool
	}{
		{name: "from its terminal", how: `run &`},
		{name: "detached from it", how: `[ -n "$1" ] && { run; exit; }; setsid -f "$0" detached </dev/null >/dev/null 2>&1`},
		{name: "under a silent holder", how: `run &`, silent: true},
	} {
		t.Run(c.name, func(t *testing.T) {
			w := NewWorld(t, "drD2")
			inside(w, c.how)
			w.Team()
			still := w.Still(team...)
			if c.silent {
				// The bus no longer knows it: only its holder tells what it is.
				if err := w.R.HDel(context.Background(), w.Project+":agents", "docs").Err(); err != nil {
					t.Fatal(err)
				}
				w.OldHolder().Silence()
			}
			w.write("go", "", 0o600)
			refused(w)
			w.Untouched(still)
		})
	}
	t.Run("just popped", func(t *testing.T) {
		w := NewWorld(t, "drD2")
		w.Updated([]string{"master", "coder"}, noDispatch)
		w.Free("master", "coder")
		still := w.Still("master", "coder")
		inside(w, `run`) // before its client starts, so before its first status
		w.write("go", "", 0o600)
		w.Must(w.Run("pop", "docs"))
		refused(w)
		w.Untouched(still)
	})
}
