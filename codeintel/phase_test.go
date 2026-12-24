package codeintel

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"
)

// Dev-review §E1: the pool says where each server stands, starting, indexing
// or ready, through the same report as its starts and stops (OnChange).

// phaseWorld is a fake server's pool whose reports are kept: the test holds
// the server's initialize and makes it send messages.
type phaseWorld struct {
	t       *testing.T
	p       *Pool
	calls   string // what the server received
	log     *stateLog
	w       Worktree
	hold    string // the server answers initialize once it exists
	dir     string // the messages the server sends
	n       int
	lastPID int
}

func newPhaseWorld(t *testing.T, env ...string) *phaseWorld {
	t.Helper()
	d := t.TempDir()
	x := &phaseWorld{t: t, log: &stateLog{}, w: goTree(t), hold: filepath.Join(d, "go"), dir: filepath.Join(d, "send")}
	mkdir(t, x.dir)
	x.p, x.calls = fakePool(t, append(env, "LSPTEST_HOLD="+x.hold, "LSPTEST_SEND="+x.dir, "LSPTEST_PIDS="+filepath.Join(d, "pid"))...)
	x.p.OnChange = x.log.add
	return x
}

func (x *phaseWorld) answerInitialize() { x.t.Helper(); touch(x.t, x.hold) }

// send makes the server send msg.
func (x *phaseWorld) send(msg string) {
	x.t.Helper()
	x.n++
	f := filepath.Join(x.dir, fmt.Sprintf("%05d", x.n))
	if err := os.WriteFile(f, []byte(msg), 0o644); err != nil {
		x.t.Fatal(err)
	}
	if err := os.Rename(f, f+".json"); err != nil {
		x.t.Fatal(err)
	}
}

func (x *phaseWorld) progress(token, value string) {
	x.t.Helper()
	x.send(`{"jsonrpc":"2.0","method":"$/progress","params":{"token":` + token + `,"value":` + value + `}}`)
}

// sent waits until the server has sent every message, then until the relay
// has read them: it answers a request sent after them.
func (x *phaseWorld) sent() {
	x.t.Helper()
	id := fmt.Sprintf("sync%d", x.n)
	x.send(`{"jsonrpc":"2.0","id":"` + id + `","method":"client/registerCapability","params":{}}`)
	x.replied(id)
}

// replied waits for the relay's answer to the server's request id.
func (x *phaseWorld) replied(id string) {
	x.t.Helper()
	for end := time.Now().Add(5 * time.Second); ; time.Sleep(5 * time.Millisecond) {
		b, _ := os.ReadFile(x.calls)
		if strings.Contains(string(b), `"reply":"`+id+`"`) {
			return
		}
		if time.Now().After(end) {
			x.t.Fatalf("the server's request %s is not answered", id)
		}
	}
}

func phasesOf(s PoolState) []string {
	out := []string{}
	for _, b := range s.Backends {
		out = append(out, b.Phase)
	}
	return out
}

// reported waits for a last report whose backends are in want's phases.
func (x *phaseWorld) reported(why string, want ...string) PoolState {
	x.t.Helper()
	for end := time.Now().Add(5 * time.Second); ; time.Sleep(5 * time.Millisecond) {
		x.log.mu.Lock()
		n := len(x.log.all)
		var last PoolState
		if n > 0 {
			last = x.log.all[n-1]
		}
		x.log.mu.Unlock()
		if n > 0 && slices.Equal(phasesOf(last), want) {
			return last
		}
		if time.Now().After(end) {
			x.t.Fatalf("%s: the last of %d reports says %q, want %q", why, n, phasesOf(last), want)
		}
	}
}

// call is one tool call, in the background: its result once done.
func (x *phaseWorld) call() <-chan result {
	out := make(chan result, 1)
	go func() { out <- x.p.Call(context.Background(), x.w, "symbols", q(x.w, "Foo")) }()
	return out
}

// started is the pool with its server initialized and the call answered.
func (x *phaseWorld) started() {
	x.t.Helper()
	x.answerInitialize()
	x.lastPID = answered(x.t, <-x.call()).PID
	x.reported("initialized, no work", "ready")
}

const workBegins, workEnds = `{"kind":"begin","title":"Loading packages"}`, `{"kind":"end"}`

// The backend is reported from its process's start, whole, while the
// handshake still holds the pool; work begun before the server is
// initialized does not show until it is.
func TestPoolReportsAStartingBackend(t *testing.T) {
	x := newPhaseWorld(t)
	res := x.call()
	be := x.reported("the server has not answered initialize", "starting").Backends[0]
	if be.Worktree != x.w.Path || be.Branch != x.w.Branch || be.Head != x.w.Head || be.Server != "fake" || be.PID <= 0 || be.Started.IsZero() {
		t.Errorf("the starting backend %+v", be)
	}
	x.progress(`"early"`, workBegins)
	for f := []string{""}; len(f) > 0; time.Sleep(5 * time.Millisecond) { // sent
		f, _ = filepath.Glob(filepath.Join(x.dir, "*"))
	}
	time.Sleep(50 * time.Millisecond)
	x.reported("work before initialized", "starting")
	x.answerInitialize()
	answered(t, <-res)
	after := x.reported("initialized, work open", "indexing").Backends[0]
	if after.PID != be.PID || !after.Started.Equal(be.Started) {
		t.Errorf("the backend reported %+v, then %+v", be, after)
	}
	x.progress(`"early"`, workEnds)
	x.reported("that work ended", "ready")
}

// A refused start is said until the next one's process starts, not until its
// server is up (foureyes r1): the record would show an error over a server
// that is starting. A start that fails says its own.
func TestPoolStartClearsTheRefusal(t *testing.T) {
	x := newPhaseWorld(t)
	x.p.Memory.SoftOK = false
	refused(t, <-x.call(), "no hard memory bound")
	if st := x.log.last(t); st.Reason != ReasonSoft || st.Error == "" {
		t.Fatalf("fixture: the refusal %+v", st)
	}
	x.p.Memory.SoftOK = true
	res := x.call()
	if st := x.reported("starting after a refusal", "starting"); st.Reason != "" || st.Error != "" {
		t.Errorf("starting with the old refusal: %+v", st)
	}
	syscall.Kill(pidIn(t, filepath.Join(filepath.Dir(x.hold), "pid")), syscall.SIGKILL)
	refused(t, <-res, "did not start")
	if st := x.reported("it died starting"); st.Reason != ReasonStart || st.Error == "" {
		t.Errorf("a failed start: %+v", st)
	}
}

// indexing while any token is open: a text and a number that read the same
// are two; the end of one never begun, a report, and what is no work's
// progress change nothing.
func TestPoolPhaseFollowsProgress(t *testing.T) {
	x := newPhaseWorld(t)
	x.started()
	quiet := func(why string) {
		t.Helper()
		n, last := x.log.n(), phasesOf(x.log.last(t))
		x.sent()
		time.Sleep(30 * time.Millisecond)
		if x.log.n() != n {
			t.Errorf("%s: reported %q after %q", why, phasesOf(x.log.last(t)), last)
		}
	}
	x.progress(`"a"`, workEnds)
	x.progress(`"a"`, `{"kind":"report","percentage":3}`)
	quiet("the end and a report of work never begun")
	for _, v := range []string{`null`, `[]`, `{}`, `"begin"`, `{"kind":"start"}`, `{"kind":7}`, `[{"kind":"begin"}]`} {
		x.progress(`"p"`, v)
	}
	for _, tok := range []string{`null`, `{}`, `["a"]`, `true`} {
		x.progress(tok, workBegins)
	}
	x.send(`{"jsonrpc":"2.0","method":"$/progress"}`)
	x.send(`{"jsonrpc":"2.0","method":"$/other","params":{"token":"a","value":` + workBegins + `}}`)
	quiet("no work's progress")

	x.progress(`"7"`, workBegins)
	x.reported("work begun", "indexing")
	x.progress(`7`, workBegins)
	x.progress(`"7"`, workBegins) // begun twice, one piece of work
	x.progress(`"7"`, `{"kind":"report"}`)
	x.progress(`"7"`, workEnds)
	quiet("the number 7 is still open")
	x.progress(`7`, workEnds)
	x.reported("all ended", "ready")
}

// Every report of the pool names the phase as it is: a call to a second
// worktree, its start, leaves the first one's.
func TestPoolPhasePerBackend(t *testing.T) {
	x := newPhaseWorld(t)
	x.started()
	x.progress(`"a"`, workBegins)
	x.reported("the first works", "indexing")
	b := goTree(t)
	answered(t, x.p.Call(context.Background(), b, "symbols", q(b, "Foo")))
	st := x.log.last(t)
	if len(st.Backends) != 2 {
		t.Fatalf("two backends: %+v", st)
	}
	for _, be := range st.Backends {
		if want := map[string]string{x.w.Path: "indexing", b.Path: "ready"}[be.Worktree]; be.Phase != want {
			t.Errorf("%s is %q, want %q", be.Worktree, be.Phase, want)
		}
	}
}

// A server that ends by itself, idle, working or not initialized yet, leaves
// the report at once, no call or sweep needed; the next one starts from
// nothing.
func TestPoolReportsADeath(t *testing.T) {
	x := newPhaseWorld(t)
	x.started()
	x.progress(`"a"`, workBegins)
	x.reported("it works", "indexing")
	syscall.Kill(x.lastPID, syscall.SIGKILL)
	x.reported("it died working")
	os.Remove(x.hold)
	res := x.call()
	x.reported("a new one", "starting")
	x.answerInitialize()
	answered(t, <-res)
	x.reported("a new one works on nothing", "ready")

	y := newPhaseWorld(t)
	res = y.call()
	y.reported("starting", "starting")
	syscall.Kill(pidIn(t, filepath.Join(filepath.Dir(y.hold), "pid")), syscall.SIGKILL)
	if r := <-res; !r.IsError {
		t.Fatalf("a server that died starting answered %+v", r)
	}
	if st := y.reported("it died starting"); st.Reason != ReasonStart || !strings.Contains(st.Error, "did not start") {
		t.Errorf("%+v", st)
	}
}

// The server's own requests are answered with no call in flight: a server
// that reports progress waits for window/workDoneProgress/create's answer
// before it works, and more of them than the relay keeps for a call never
// hide what follows.
func TestPoolAnswersTheServerIdle(t *testing.T) {
	x := newPhaseWorld(t)
	x.started()
	for i := range 40 {
		x.send(fmt.Sprintf(`{"jsonrpc":"2.0","id":"c%d","method":"window/workDoneProgress/create","params":{"token":%d}}`, i, i))
	}
	x.replied("c39")
	x.progress(`39`, workBegins)
	x.reported("work after the requests", "indexing")
}

// A server deaf to its stdin, which its requests' answers fill, never holds
// the relay: Close still ends it, and a call to it fails in time.
func TestPoolDeafServer(t *testing.T) {
	old := callTimeout
	t.Cleanup(func() { callTimeout = old })
	for name, act := range map[string]func(*phaseWorld){
		"close": func(x *phaseWorld) { x.p.Close() },
		"call": func(x *phaseWorld) {
			if r := <-x.call(); !r.IsError || !strings.Contains(text0(r), "failed") {
				x.t.Errorf("a call to a deaf server: %+v", r)
			}
		},
	} {
		t.Run(name, func(t *testing.T) {
			callTimeout = old
			if name == "call" {
				callTimeout = time.Second
			}
			x := newPhaseWorld(t, "LSPTEST_FLOOD=20000", "LSPTEST_FLOOD_REQUESTS=1")
			x.answerInitialize()
			pid := answered(t, <-x.call()).PID
			time.Sleep(300 * time.Millisecond) // both pipes full
			if _, err := os.Stat(x.calls + ".flooded"); err == nil {
				t.Fatal("fixture: the flood ended, the pipes never filled")
			}
			done := make(chan struct{})
			go func() { act(x); close(done) }()
			select {
			case <-done:
			case <-time.After(10 * time.Second):
				t.Fatal("the relay waits for a server that does not read")
			}
			if !deadWithin([]int{pid}, stopBudget) {
				t.Fatal("the server is still there")
			}
		})
	}
}

// A long message to a server that is itself sending, requests among what it
// sends (fewer than the relay queues), goes through: their answers wait for
// it, the reader does not.
func TestPoolBothSendAtOnce(t *testing.T) {
	x := newPhaseWorld(t, "LSPTEST_FLOOD=100000", "LSPTEST_FLOOD_REQUESTS=10000")
	big := filepath.Join(x.w.Path, "big.go")
	if err := os.WriteFile(big, []byte("package a\n"+strings.Repeat("// a long file\n", 100000)), 0o644); err != nil {
		t.Fatal(err)
	}
	x.answerInitialize()
	answered(t, <-x.call())
	if _, err := os.Stat(x.calls + ".flooded"); err == nil {
		t.Fatal("fixture: the flood is over before the long message")
	}
	out := make(chan result, 1)
	go func() { out <- x.p.Call(context.Background(), x.w, "symbols", Call{File: big}) }()
	select {
	case r := <-out:
		if strings.Contains(text0(r), "failed") {
			t.Errorf("%+v", r)
		}
	case <-time.After(20 * time.Second):
		t.Fatal("the relay and its server wait for each other")
	}
}

// A backend whose stop gave up (its output is still held open) is out of the
// report all the same: the pool no longer has it.
func TestPoolReportsAGivenUpStop(t *testing.T) {
	old := stopWait
	stopWait = 50 * time.Millisecond
	t.Cleanup(func() { stopWait = old })
	x := newPhaseWorld(t)
	real := x.p.Command
	x.p.Command = func(s Server, w Worktree, env []string, cgroup string) (*exec.Cmd, error) {
		c, err := real(s, w, env, cgroup)
		if err == nil {
			c.Args = append([]string{"sh", "-c", `sleep 4 & exec "$@"`, "sh"}, c.Args...)
			c.Path = "/bin/sh"
		}
		return c, err
	}
	x.started()
	x.p.mu.Lock()
	b := x.p.running[x.w.Path]
	x.p.mu.Unlock()
	x.p.Sweep(&Trees{})
	if !b.alive() {
		t.Fatal("fixture: the stop did not give up")
	}
	if st := x.log.last(t); len(st.Backends) != 0 {
		t.Errorf("stopped, its output open: %+v", st)
	}
}

// kept is how many backends the pool's state holds, nothing pruned by the
// reading.
func kept(p *Pool) int { p.smu.Lock(); defer p.smu.Unlock(); return len(p.shown) }

// A backend that ended is forgotten whether or not anything reads the pool's
// state (reviewer-codex r1: with no OnChange every one was kept, its disk
// snapshot with it), however it ended.
func TestPoolForgetsAnEndedBackend(t *testing.T) {
	ctx := context.Background()
	start := func(t *testing.T, p *Pool) (Worktree, *backend, int) {
		t.Helper()
		w := goTree(t)
		pid := answered(t, p.Call(ctx, w, "symbols", refsArgs)).PID
		p.mu.Lock()
		defer p.mu.Unlock()
		return w, p.running[w.Path], pid
	}
	for name, end := range map[string]func(*testing.T, *Pool) int{ // the backends left
		"evicted": func(t *testing.T, p *Pool) int {
			p.Max = 1
			for range 4 {
				start(t, p)
			}
			return 1
		},
		"never started": func(t *testing.T, p *Pool) int {
			real := p.Command
			p.Command = func(s Server, w Worktree, env []string, cgroup string) (*exec.Cmd, error) {
				c, err := real(s, w, env, cgroup)
				if err == nil {
					c.Path, c.Args = "/bin/sh", []string{"sh", "-c", "exit 0"}
				}
				return c, err
			}
			for range 2 {
				refused(t, p.Call(ctx, goTree(t), "symbols", refsArgs), "did not start")
			}
			return 0
		},
		"dead by itself": func(t *testing.T, p *Pool) int {
			_, b, pid := start(t, p)
			syscall.Kill(pid, syscall.SIGKILL)
			select {
			case <-b.done:
			case <-time.After(5 * time.Second):
				t.Fatal("never reaped")
			}
			return 0
		},
		"swept": func(t *testing.T, p *Pool) int {
			start(t, p)
			p.Sweep(&Trees{})
			return 0
		},
		"closed": func(t *testing.T, p *Pool) int {
			start(t, p)
			start(t, p)
			p.Close()
			return 0
		},
	} {
		t.Run(name, func(t *testing.T) {
			p, _ := fakePool(t)
			if want, n := end(t, p), kept(p); n != want {
				t.Errorf("%d backends kept, want %d", n, want)
			}
		})
	}
}

// The relay's end reports nothing, its own record says it: no report begins
// once Close returned, whatever was on its way.
func TestPoolCloseReportsNothing(t *testing.T) {
	silent := func(t *testing.T, x *phaseWorld, n int, why string) {
		t.Helper()
		time.Sleep(100 * time.Millisecond)
		if x.log.n() != n {
			t.Errorf("%s: reported %+v", why, x.log.last(t))
		}
	}
	t.Run("idle", func(t *testing.T) {
		x := newPhaseWorld(t)
		x.started()
		n := x.log.n()
		x.p.Close()
		silent(t, x, n, "Close")
		if r := <-x.call(); !r.IsError {
			t.Fatalf("a closed pool answered %+v", r)
		}
		silent(t, x, n, "a call refused after Close")
	})
	// reviewer-codex r1: a change waits for a slow report as Close comes.
	t.Run("a change waiting", func(t *testing.T) {
		x := newPhaseWorld(t)
		slow, release := make(chan struct{}), make(chan struct{})
		var once sync.Once
		x.p.OnChange = func(s PoolState) {
			x.log.add(s)
			if s.Reason == ReasonSoft {
				once.Do(func() { close(slow); <-release })
			}
		}
		x.started()
		x.p.Memory.SoftOK = false
		other, told := goTree(t), make(chan struct{})
		go func() { defer close(told); x.p.Call(context.Background(), other, "symbols", refsArgs) }()
		<-slow
		x.progress(`"a"`, workBegins)
		x.sent()
		for end := time.Now().Add(5 * time.Second); ; time.Sleep(time.Millisecond) {
			x.p.smu.Lock()
			taken := x.p.reporting && !x.p.dirty
			x.p.smu.Unlock()
			if taken {
				break
			}
			if time.Now().After(end) {
				t.Fatal("the change is not on its way")
			}
		}
		time.Sleep(50 * time.Millisecond) // it waits for the slow report
		n := x.log.n()
		x.p.Close()
		close(release)
		<-told
		silent(t, x, n, "the change that waited")
	})
	t.Run("a call in flight", func(t *testing.T) {
		x := newPhaseWorld(t)
		x.started()
		x.p.mu.Lock()
		b := x.p.running[x.w.Path]
		x.p.mu.Unlock()
		syscall.Kill(x.lastPID, syscall.SIGSTOP) // it answers nothing
		res := x.call()
		for end := time.Now().Add(5 * time.Second); b.call.TryLock(); time.Sleep(time.Millisecond) {
			b.call.Unlock()
			if time.Now().After(end) {
				t.Fatal("the call never began")
			}
		}
		n := x.log.n()
		x.p.Close()
		refused(t, <-res, "failed")
		silent(t, x, n, "the call Close ended")
	})
}
