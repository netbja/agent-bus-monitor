package holderdrain

import (
	"context"
	"fmt"
	"os"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/netbja/agent-bus-monitor/bus"
)

// Step D1 (spec §D.6): no start gives a role a second client while one is live
// in a terminal of the project. Each test drives the starters a person or the
// dispatcher uses (pop, up, auto-pop, the drain) and reads the clients
// themselves: how many ever started, and whether two were ever alive together.
//
// Not here: the Check frame has no command before D2; the starts of init and of
// self-repair, and an intent lost in mid-start, are D1's unit tests. Nor can two
// commands prove the holder's own refusal (sole): the window it closes, between
// a starter's look and its start, is under a millisecond. That proof is D1's
// test at the holder, two starts through its socket.

// atOnce runs each f at the same moment and waits for all.
func atOnce(fs ...func()) {
	var wg sync.WaitGroup
	gate := make(chan struct{})
	for _, f := range fs {
		wg.Go(func() { <-gate; f() })
	}
	close(gate)
	wg.Wait()
}

// volley pops role n times, 40 ms apart, none waiting for another: some land
// before, some during and some after whatever runs beside it.
func (w *World) volley(role string, n int) []Result {
	out := make([]Result, n)
	fs := make([]func(), n)
	for i := range fs {
		fs[i] = func() {
			time.Sleep(time.Duration(i) * 40 * time.Millisecond)
			out[i] = w.Run("pop", role)
		}
	}
	atOnce(fs...)
	return out
}

func succeeded(rs []Result) (n int) {
	for _, r := range rs {
		if r.Code == 0 {
			n++
		}
	}
	return n
}

func TestD1PopsAtOnceStartOneClient(t *testing.T) {
	w := NewWorld(t, "drD1")
	w.Must(w.Up(noDispatch))
	rs := make([]Result, 4)
	pop := func(i int) func() { return func() { rs[i] = w.Run("pop", "docs") } }
	atOnce(pop(0), pop(1), pop(2), pop(3))
	if n := succeeded(rs); n != 1 {
		t.Errorf("%d of 4 pops at once say they started docs, want 1:\n%v", n, rs)
	}
	w.Online("docs")
	if n := len(w.Starts("docs")); n != 1 {
		t.Errorf("%d clients started, want 1", n)
	}
	w.NeverTwo()
}

// A role that runs is refused, whichever build's holder it runs on; the answer
// names its terminal and the command that shows it.
func TestD1PopRefusesARoleThatRuns(t *testing.T) {
	w := NewWorld(t, "drD1")
	w.Updated([]string{"docs"})
	before := w.OnlyClient("docs")
	snaps, err := w.Bus.Agents(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	refused := func(where string) {
		t.Helper()
		r := w.Run("pop", "docs")
		if r.Code == 0 {
			t.Errorf("%s: docs runs, and pop started it: %s", where, r)
		}
		for _, want := range []string{snaps["docs"].Pane, "attach docs"} {
			if !strings.Contains(r.Out, want) {
				t.Errorf("%s: the refusal does not name %q: %s", where, want, r)
			}
		}
	}
	refused("on the old build's holder, popped from the new one")
	w.Install(oldBuild)
	refused("on the same holder")
	if now := w.OnlyClient("docs"); now != before {
		t.Errorf("docs' client was %d and is %d", before, now)
	}
	w.NeverTwo()
}

// While another operation holds the role (a swap here), pop starts nothing
// and leaves that operation's intent as it is.
func TestD1PopRefusesARoleAnotherOperationHolds(t *testing.T) {
	w := NewWorld(t, "drD1")
	w.Must(w.Up(noDispatch))
	ctx := context.Background()
	if err := w.Bus.BeginSwap(ctx, "docs", bus.SwapIntent{By: "bob", Nonce: "another"}); err != nil {
		t.Fatal(err)
	}
	if r := w.Run("pop", "docs"); r.Code == 0 {
		t.Errorf("docs is being swapped, and pop started it: %s", r)
	}
	if n := len(w.Starts("docs")); n != 0 {
		t.Errorf("%d clients started during another operation", n)
	}
	in, held, err := w.Bus.SwapIntentOf(ctx, "docs")
	if err != nil || !held || in.Nonce != "another" {
		t.Errorf("the other operation's intent is now %+v (held %v, %v)", in, held, err)
	}
}

// pop ends its own intent, whatever the holder answered: a role is not blocked
// for the intent's three minutes after a pop that failed, was refused, or ended.
func TestD1PopLeavesNoIntentBehind(t *testing.T) {
	w := NewWorld(t, "drD1")
	w.Must(w.Up(noDispatch))
	free := func(after string) {
		t.Helper()
		if in, held, err := w.Bus.SwapIntentOf(context.Background(), "docs"); err != nil || held {
			t.Fatalf("after %s: docs is still held: %+v (%v)", after, in, err)
		}
	}
	if r := w.Run("pop", "docs", "--profile", "nosuch"); r.Code == 0 {
		t.Fatalf("setup: a profile docs does not have: %s", r)
	}
	free("a pop the holder refused")
	w.Must(w.Run("pop", "docs"))
	free("a pop")
	w.Online("docs")
	if r := w.Run("pop", "docs"); r.Code == 0 {
		t.Errorf("docs runs, and pop started it: %s", r)
	}
	free("a pop of a role that runs")
	w.Must(w.RunAs("master", "retire", "docs", "--now"))
	w.Must(w.Run("pop", "docs"))
	w.Online("docs")
	w.NeverTwo()
}

// Each round's pops start nearer to the moment up reaches coder, and go on past it.
func TestD1PopBesideUpStartsOneClient(t *testing.T) {
	w := NewWorld(t, "drD1")
	w.Must(w.Up(noDispatch))
	begin := time.Now()
	w.Must(w.Up(noDispatch))
	reaches := time.Since(begin)
	for round, early := range []time.Duration{120, 80, 40, 0} {
		w.Online("coder")
		w.Must(w.RunAs("master", "retire", "coder", "--now"))
		var up Result
		var pops []Result
		atOnce(func() { up = w.Up(noDispatch) }, func() {
			time.Sleep(reaches - early*time.Millisecond)
			pops = w.volley("coder", 6)
		})
		w.Online("coder")
		if n := len(w.Starts("coder")); n != round+2 {
			t.Fatalf("round %d: %d clients of coder started so far, want %d\n%s\n%v", round, n, round+2, up, pops)
		}
	}
	w.NeverTwo()
}

func TestD1PopBesideAutoPopStartsOneClient(t *testing.T) {
	w := NewWorld(t, "drD1")
	w.Must(w.Up())
	w.Must(w.Run("pop", "docs"))
	w.Online("docs")
	w.Must(w.RunAs("master", "retire", "docs", "--now"))
	atOnce(func() {
		// Refused while a pop holds docs ("retry"): its sender tries again.
		w.Until(10*time.Second, "the request is sent", func() bool { return w.request("t1", "docs").Code == 0 })
	}, func() { w.volley("docs", 25) })
	w.Online("docs")
	if n := len(w.Starts("docs")); n != 2 {
		t.Errorf("%d clients started after docs was retired, want 1", n-1)
	}
	w.NeverTwo()
}

// request sends a tracked request from master: with docs not running, the
// dispatcher starts it.
func (w *World) request(task, target string) Result {
	return w.RunAs("master", "request", "send", task, target, "--own", "an acceptance test", "do it")
}

// up leaves alone a role that runs on the old build's holder, and says so.
func TestD1UpLeavesARoleOfTheOldBuildAlone(t *testing.T) {
	w := NewWorld(t, "drD1")
	w.Must(w.Up(noDispatch))
	w.Online("master", "coder")
	w.Install(newBuild)
	r := w.Must(w.Up(noDispatch))
	if !regexp.MustCompile(`(?m)^coder: running`).MatchString(r.Out) {
		t.Errorf("up does not say coder runs: %s", r)
	}
	if n := len(w.Starts("coder")); n != 1 {
		t.Errorf("%d clients of coder started, want 1", n)
	}
	w.NeverTwo()
}

// Security's N3: a role whose intent cannot be read may be in the middle of
// another operation, so up starts the others and not that one.
func TestD1UpSkipsARoleWhoseIntentCannotBeRead(t *testing.T) {
	w := NewWorld(t, "drD1")
	ctx, key := context.Background(), bus.SwapKey(w.Project, "coder")
	if err := w.R.HSet(ctx, key, "not", "an intent").Err(); err != nil {
		t.Fatal(err)
	}
	r := w.Up(noDispatch)
	w.Online("master")
	if n := len(w.Starts("coder")); n != 0 {
		t.Errorf("coder was started although its intent cannot be read: %s", r)
	}
	if !regexp.MustCompile(`(?m)^coder: .*intent`).MatchString(r.Out) {
		t.Errorf("up does not say why coder is not started: %s", r)
	}
	if err := w.R.Del(ctx, key).Err(); err != nil {
		t.Fatal(err)
	}
	w.Must(w.Up(noDispatch))
	w.Online("coder")
	w.NeverTwo()
}

// startsNothing checks every starter against a holder whose terminals cannot
// be known, with docs and coder alive in it: pop, up, and the dispatcher's
// auto-pop start no client, and pop and up name the socket.
func (w *World) startsNothing(h Holder) (pop Result) {
	w.t.Helper()
	w.Must(w.request("t1", "docs"))
	var up Result
	atOnce(func() { pop = w.Run("pop", "docs") }, func() { up = w.Up() })
	for _, r := range []Result{pop, up} {
		if r.Code <= 0 { // -1: it never ended
			w.t.Errorf("what runs in %s is unknown, and this did not refuse: %s", h.Socket, r)
		}
		if !strings.Contains(r.Out, h.Socket) {
			w.t.Errorf("the holder in the way is not named (%s): %s", h.Socket, r)
		}
	}
	w.Never(5*time.Second, "a second client was started beside the live one", func() bool {
		return len(w.Starts("docs")) > 1 || len(w.Starts("coder")) > 1
	})
	w.NeverTwo()
	return pop
}

// A holder that gives no answer blocks every start: what runs in it is
// unknown. The refusal says how to end it: its process, who was last seen
// there, and a command that works.
func TestD1ASilentHolderBlocksEveryStart(t *testing.T) {
	w := NewWorld(t, "drD1")
	w.Updated([]string{"coder", "docs"})
	h := w.OldHolder()
	h.Silence()
	pop := w.startsNothing(h)
	for _, role := range []string{"docs", "coder"} {
		if !regexp.MustCompile(`last seen.*\b` + role + `\b`).MatchString(pop.Out) {
			t.Errorf("%s, last seen in that holder, is not listed: %s", role, pop)
		}
	}
	if !regexp.MustCompile(fmt.Sprintf(`\bpid (%d|%d)\b`, h.Supervisor, h.PID)).MatchString(pop.Out) {
		t.Errorf("neither its supervisor's process, %d, nor its own, %d, is named: %s", h.Supervisor, h.PID, pop)
	}
	// The command, on a line of its own, run as printed: it must end a holder
	// that hangs, not only one that still handles a signal.
	cmd := regexp.MustCompile(`(?m)^\s+((?:kill|systemctl|launchctl) .*)$`).FindStringSubmatch(pop.Out)
	if cmd == nil {
		t.Fatalf("no command that ends it: %s", pop)
	}
	// Never a process outside this world: the code under test chose the number.
	m := regexp.MustCompile(`^kill(?: -(?:9|KILL|TERM))? (\d+)$`).FindStringSubmatch(cmd[1])
	if m == nil {
		t.Fatalf("not one kill of one process, not run: %q", cmd[1])
	}
	if pid, _ := strconv.Atoi(m[1]); !slices.Contains(w.procs(), pid) {
		t.Fatalf("`%s` names a process that is not this world's, not run", cmd[1])
	}
	w.Must(w.exec("AGENT_BUS_HUMAN="+person, "sh", "-c", cmd[1]))
	w.Until(30*time.Second, "`"+cmd[1]+"` ends the holder and its agents", func() bool {
		return argvOf(h.PID) == "" && len(w.Live("coder")) == 0
	})
	w.Must(w.Up())
	w.Online("coder")
	w.NeverTwo()
}

// Security's N1: a live holder whose key file is gone is unknown, not absent.
// The drain, too, must not say that nothing is left on an older build.
func TestD1AHolderWithNoKeyFileBlocksEveryStart(t *testing.T) {
	w := NewWorld(t, "drD1")
	w.Updated([]string{"coder", "docs"})
	h := w.OldHolder()
	coder, docs := w.OnlyClient("coder"), w.OnlyClient("docs")
	h.LoseKey()
	w.startsNothing(h)
	w.Until(10*time.Second, "the dispatcher tried to start docs, and declined", func() bool {
		st, err := w.Bus.AutoPop(context.Background(), "docs")
		return err == nil && st.Record.State == "declined"
	})
	if r := w.Run("holder", "drain", w.Project); r.Code <= 0 || !strings.Contains(r.Out, h.Socket) {
		t.Errorf("the drain does not say that %s is in the way: %s", h.Socket, r)
	}
	if c, d := w.OnlyClient("coder"), w.OnlyClient("docs"); c != coder || d != docs {
		t.Errorf("coder was %d and is %d; docs was %d and is %d", coder, c, docs, d)
	}
	w.NeverTwo()
}

// A crashed holder leaves its socket file: nobody listens there, so it blocks
// nothing.
func TestD1ACrashedHoldersSocketBlocksNothing(t *testing.T) {
	w := NewWorld(t, "drD1")
	w.Updated([]string{"coder", "docs"})
	h := w.OldHolder()
	h.Crash()
	w.Until(10*time.Second, "its agents end with their terminals", func() bool {
		return len(w.Live("coder"))+len(w.Live("docs")) == 0
	})
	if _, err := os.Stat(h.Socket); err != nil {
		t.Fatalf("setup: the crashed holder's socket: %v", err)
	}
	w.Must(w.Run("pop", "docs"))
	w.Must(w.Up(noDispatch))
	w.Online("docs", "coder")
	w.NeverTwo()
}
