package holderdrain

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/charmbracelet/x/ansi"
	"github.com/creack/pty"

	"github.com/netbja/agent-bus-monitor/bus"
	"github.com/netbja/agent-bus-monitor/holder"
)

// What the drain's tests (D2) add to a world: agents that can move, a drain
// that runs while the test acts, and a tap on a holder's socket.

// drainTime bounds one drain that moves a team: each look at the background
// work takes 11 s, a repeated one 10 s more, on a loaded machine.
const drainTime = 150 * time.Second

var team = []string{"coder", "docs", "master"}

// proc is role's proved process.
func (w *World) proc(role string) bus.ProcID {
	w.t.Helper()
	snaps, err := w.Bus.Agents(context.Background())
	if err != nil || snaps[role].PID == 0 {
		w.t.Fatalf("setup: %s has no proved process: %+v (%v)", role, snaps[role], err)
	}
	return bus.ProcID{PID: snaps[role].PID, Start: snaps[role].PIDStart}
}

// background writes what role's client reports of its background work, as its
// Stop hook does. Without such a report, that work cannot be read.
func (w *World) background(role string, tasks ...bus.BgTask) {
	w.t.Helper()
	if err := w.Bus.WriteBgTasks(context.Background(), role, w.proc(role), bus.BgTasks{Event: "Stop", Tasks: tasks}); err != nil {
		w.t.Fatal(err)
	}
}

// Free says that role has no background work: it can move.
func (w *World) Free(roles ...string) {
	w.t.Helper()
	// The last hook of a client that starts clears its report: write it until it
	// stays.
	for end := time.Now().Add(20 * time.Second); ; {
		procs := map[string]bus.ProcID{}
		for _, r := range roles {
			w.background(r)
			procs[r] = w.proc(r)
		}
		time.Sleep(500 * time.Millisecond)
		kept, err := w.Bus.BgTasksOf(context.Background(), procs)
		if err == nil && len(kept) == len(roles) {
			return
		}
		if time.Now().After(end) {
			w.t.Fatalf("setup: the background report of %v does not stay: %v (%v)", roles, kept, err)
		}
	}
}

// Busy says that role's client has a subagent at work.
func (w *World) Busy(role string) {
	w.t.Helper()
	w.background(role, bus.BgTask{IDHash: bus.BgIDHash(role), Type: "subagent", Status: "running"})
}

// Declare publishes state as role's own agentbus status does.
func (w *World) Declare(role, state string) {
	w.t.Helper()
	ctx := context.Background()
	snaps, err := w.Bus.Agents(ctx)
	if err != nil {
		w.t.Fatal(err)
	}
	s := snaps[role]
	if _, err := w.Bus.Status(ctx, role, state, "", bus.AgentIdent{Pane: s.Pane, PID: s.PID, PIDStart: s.PIDStart}); err != nil {
		w.t.Fatal(err)
	}
}

// Term is the terminal id role's client published ("<build key>/t<n>").
func (w *World) Term(role string) string {
	w.t.Helper()
	snaps, err := w.Bus.Agents(context.Background())
	if err != nil {
		w.t.Fatal(err)
	}
	return snaps[role].Pane
}

// Session is the conversation role would resume.
func (w *World) Session(role string) string {
	w.t.Helper()
	rec, err := w.Bus.ResumeOf(context.Background(), role)
	if err != nil || rec == nil || rec.Session == "" {
		w.t.Fatalf("setup: %s has no session to resume: %+v (%v)", role, rec, err)
	}
	return rec.Session
}

// LoseSession leaves role running with no conversation to resume.
func (w *World) LoseSession(role string) {
	w.t.Helper()
	if err := w.R.HDel(context.Background(), w.Project+":resume", role).Err(); err != nil {
		w.t.Fatal(err)
	}
	if rec, err := w.Bus.ResumeOf(context.Background(), role); err != nil || rec != nil {
		w.t.Fatalf("setup: %s still has a session: %+v (%v)", role, rec, err)
	}
}

// Team is what an update leaves, ready to drain: master, coder and docs idle on
// the old build's holder with no background work, the new build installed, its
// holder up, no dispatcher.
func (w *World) Team() {
	w.t.Helper()
	w.Updated(team, noDispatch)
	w.Free(team...)
}

// OldTeam is Team as the update of 2026-12-22 left it: nothing of the new build
// runs. The dispatcher, when there is one, and the holder are the old build's.
// others are roles started beside it.
func (w *World) OldTeam(dispatch bool, others ...string) {
	w.t.Helper()
	more := []string{noDispatch}
	if dispatch {
		more = nil
	}
	// A dispatcher wakes a sentinel once a day; today's is done (bus/health.go,
	// FencedHealthDailyWake).
	day := strconv.FormatInt(time.Now().UnixMilli()/86400000, 10)
	if err := w.R.Set(context.Background(), bus.HealthDailyKey(w.Project), day, time.Hour).Err(); err != nil {
		w.t.Fatal(err)
	}
	w.Must(w.Up(more...))
	w.Online("master", "coder")
	for _, r := range append([]string{"docs"}, others...) {
		w.Must(w.Run("pop", r))
		w.Online(r)
		w.Free(r)
	}
	w.Free("coder", "master")
	if dispatch {
		w.Until(30*time.Second, "the old dispatcher is ready", func() bool { return w.Dispatcher().State == "ready" })
	}
	w.Install(newBuild)
}

// Relay runs args as agent does in its own terminal: the host command goes to
// the dispatcher, which runs it in its own process.
func (w *World) Relay(agent string, args ...string) Result {
	w.t.Helper()
	argv := append([]string{"env", "AGENTBUS_TERM_ID=" + w.Term(agent), w.path("checkout/agentbus"), "--project", w.Project}, args...)
	return w.exec("AGENT_BUS_AGENT="+agent, argv...)
}

// Dispatcher is the dispatcher's own record.
func (w *World) Dispatcher() bus.ServiceRecord {
	_, recs, _ := w.Bus.ServiceStates(context.Background())
	return recs["dispatch"]
}

// Still are the roles whose client is not the one it was: none, unless a drain
// touched them.
type Still map[string]int

func (w *World) Still(roles ...string) Still {
	w.t.Helper()
	s := Still{}
	for _, r := range roles {
		s[r] = w.OnlyClient(r)
	}
	return s
}

// Untouched fails the test unless each of s runs the client it ran.
func (w *World) Untouched(s Still) {
	w.t.Helper()
	for r, before := range s {
		if live := w.Live(r); len(live) != 1 || live[0] != before {
			w.t.Errorf("%s ran as %d and now has %v: it was not to be touched", r, before, live)
		}
	}
}

// Moved fails the test unless each role runs once, on the new build's holder,
// in the session it had; "" is a new conversation.
func (w *World) Moved(sessions map[string]string) {
	w.t.Helper()
	for r, session := range sessions {
		w.Until(20*time.Second, r+" is proved on the new build's holder", func() bool {
			live := w.Live(r)
			return len(live) == 1 && strings.HasPrefix(w.Term(r), newBuild) && w.proc(r).PID == live[0]
		})
		argv := argvOf(w.OnlyClient(r))
		if session == "" && strings.Contains(argv, "--resume") {
			w.t.Errorf("%s has no conversation to resume, and resumes one:\n%s", r, argv)
		}
		if session != "" && !strings.Contains(argv, "--resume "+session) {
			w.t.Errorf("%s does not run its session %s:\n%s", r, session, argv)
		}
	}
	w.NeverTwo()
}

// Sessions are the roles' conversations, for Moved.
func (w *World) Sessions(roles ...string) map[string]string {
	w.t.Helper()
	out := map[string]string{}
	for _, r := range roles {
		out[r] = w.Session(r)
	}
	return out
}

// NoIntent fails the test when an operation still holds one of roles.
func (w *World) NoIntent(roles ...string) {
	w.t.Helper()
	for _, r := range roles {
		if in, held, err := w.Bus.SwapIntentOf(context.Background(), r); err != nil || held {
			w.t.Errorf("%s is still held: %+v (%v)", r, in, err)
		}
	}
}

// Steal gives role's intent to another operation, whatever holds it.
func (w *World) Steal(role string) {
	if err := w.R.Set(context.Background(), bus.SwapKey(w.Project, role), stolen.Encode(), time.Hour).Err(); err != nil {
		w.t.Error(err)
	}
}

var stolen = bus.SwapIntent{Kind: bus.SwapKindReload, By: "bob", Nonce: "another"}

// StillStolen fails the test unless Steal's intent is there, unchanged.
func (w *World) StillStolen(role string) {
	w.t.Helper()
	if in, held, err := w.Bus.SwapIntentOf(context.Background(), role); err != nil || !held || in.Nonce != stolen.Nonce {
		w.t.Errorf("the other operation's intent on %s is now %+v (held %v, %v)", role, in, held, err)
	}
}

// Drain is one agentbus holder drain, running.
type Drain struct {
	w    *World
	cmd  *exec.Cmd
	tty  *os.File // nil: its output is a pipe
	mu   sync.Mutex
	out  bytes.Buffer
	done chan struct{}
	args string
}

func (d *Drain) Write(b []byte) (int, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.out.Write(b)
}

// Text is what it printed so far.
func (d *Drain) Text() string {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.out.String()
}

// start runs argv as the person, in the background; tty gives it a terminal.
func (w *World) start(tty bool, argv ...string) *Drain {
	w.t.Helper()
	d := &Drain{w: w, done: make(chan struct{}), args: strings.Join(argv, " ")}
	d.cmd = exec.Command(argv[0], argv[1:]...)
	d.cmd.Dir, d.cmd.Env = w.path("work"), w.env("AGENT_BUS_HUMAN="+person)
	read := make(chan struct{})
	var err error
	if tty {
		if d.tty, err = pty.StartWithSize(d.cmd, &pty.Winsize{Cols: 160, Rows: 50}); err == nil {
			w.t.Cleanup(func() { d.tty.Close() })
			go func() { _, _ = io.Copy(d, d.tty); close(read) }()
		}
	} else {
		d.cmd.Stdout, d.cmd.Stderr, d.cmd.WaitDelay = d, d, time.Second
		err = d.cmd.Start()
		close(read)
	}
	if err != nil {
		w.t.Fatal(err)
	}
	go func() { _ = d.cmd.Wait(); <-read; close(d.done) }()
	return d
}

func (w *World) drain(tty bool, args ...string) *Drain {
	w.t.Helper()
	return w.start(tty, append([]string{w.path("checkout/agentbus"), "holder", "drain", w.Project}, args...)...)
}

// Drain starts the person's drain, its output piped; DrainTTY on a terminal.
func (w *World) Drain(args ...string) *Drain    { w.t.Helper(); return w.drain(false, args...) }
func (w *World) DrainTTY(args ...string) *Drain { w.t.Helper(); return w.drain(true, args...) }

// Ended reports whether it has ended.
func (d *Drain) Ended() bool {
	select {
	case <-d.done:
		return true
	default:
		return false
	}
}

// End waits for its end.
func (d *Drain) End() Result {
	d.w.t.Helper()
	select {
	case <-d.done:
	case <-time.After(drainTime):
		d.w.t.Fatalf("%s: no end within %v:\n%s", d.args, drainTime, d.Text())
	}
	return Result{Args: d.args, Code: d.cmd.ProcessState.ExitCode(), Out: d.Text()}
}

// Ends is End, and fails the test unless it exited with code.
func (d *Drain) Ends(code int) Result {
	d.w.t.Helper()
	r := d.End()
	if r.Code != code {
		d.w.t.Errorf("want exit %d: %s", code, r)
	}
	return r
}

// Says waits until its output, as a person reads it, matches re (per line),
// while it runs.
func (d *Drain) Says(re string) {
	d.w.t.Helper()
	m := regexp.MustCompile(`(?m)` + re)
	for end := time.Now().Add(drainTime); !m.MatchString(ansi.Strip(d.Text())); time.Sleep(50 * time.Millisecond) {
		if d.Ended() && !m.MatchString(ansi.Strip(d.Text())) {
			d.w.t.Fatalf("%s ended and never said %q:\n%s", d.args, re, d.Text())
		}
		if time.Now().After(end) {
			d.w.t.Fatalf("%s: %q not said within %v:\n%s", d.args, re, drainTime, d.Text())
		}
	}
}

// Type types s in its terminal.
func (d *Drain) Type(s string) {
	d.w.t.Helper()
	if _, err := d.tty.WriteString(s); err != nil {
		d.w.t.Fatal(err)
	}
}

func (d *Drain) Signal(s syscall.Signal) {
	if err := d.cmd.Process.Signal(s); err != nil {
		d.w.t.Errorf("signal %v: %v", s, err)
	}
}

// has fails the test unless r's output matches each of res, line by line.
func (w *World) has(r Result, res ...string) {
	w.t.Helper()
	for _, re := range res {
		if !regexp.MustCompile(`(?m)` + re).MatchString(ansi.Strip(r.Out)) {
			w.t.Errorf("%q is not in the output of %s", re, r)
		}
	}
}

// hasNot is has, for what must not be there.
func (w *World) hasNot(r Result, res ...string) {
	w.t.Helper()
	for _, re := range res {
		if m := regexp.MustCompile(`(?m)` + re).FindString(ansi.Strip(r.Out)); m != "" {
			w.t.Errorf("%q (%q) is in the output of %s", m, re, r)
		}
	}
}

// says is the regexp of a role's line in the drain's output: the role, then its
// state in the spec's words (§D.7).
func says(role, state string) string { return `\b` + role + `\b.*\b` + state }

// Printed is the agentbus command of r's output whose words after agentbus
// match re, and what running it exactly as printed gives.
func (w *World) Printed(r Result, re string) (string, Result) {
	w.t.Helper()
	cmd := regexp.MustCompile(`agentbus [a-z0-9 =,./_:-]*` + re + `[A-Za-z0-9 =,./_:-]*`).FindString(ansi.Strip(r.Out))
	if cmd == "" {
		w.t.Fatalf("no command %q in the output of %s", re, r)
	}
	if err := os.Symlink(w.path("checkout/agentbus"), w.path("bin/agentbus")); err != nil && !errors.Is(err, os.ErrExist) {
		w.t.Fatal(err)
	}
	cmd = strings.TrimRight(cmd, " .,:")
	return cmd, w.start(false, "sh", "-c", cmd).End()
}

// Tap stands at a holder's socket: every frame a client sends goes through it to
// the holder, and a start, check or close stops at On first. A test so acts at
// one exact step of a move, or loses one answer.
type Tap struct {
	w      *World
	real   string
	ln     *net.UnixListener
	on     func(f Frame) (reply []byte)
	silent atomic.Bool
	look   atomic.Bool // silent until the drain's next connection gave up
}

// Frame is one start, check or close on its way to the holder.
type Frame struct {
	Op, Role string
	// Pass sends it to the holder and returns the holder's reply. Returning that
	// reply answers the client; returning nil hangs up on it.
	Pass func() []byte
	raw  []byte
}

// Tap puts one at the socket of build's holder, which must be up.
func (w *World) Tap(build string, on func(f Frame) []byte) *Tap {
	w.t.Helper()
	var sock string
	keys, _ := filepath.Glob(w.path("run/agentbus/" + w.Project + "/*.key"))
	for _, k := range keys {
		if b, _ := os.ReadFile(k); strings.HasPrefix(string(b), build) {
			sock = strings.TrimSuffix(k, ".key") + ".sock"
		}
	}
	if sock == "" {
		w.t.Fatalf("setup: %s has no holder to tap", build)
	}
	tp := &Tap{w: w, real: strings.TrimSuffix(sock, ".sock") + ".real", on: on}
	if err := os.Rename(sock, tp.real); err != nil {
		w.t.Fatal(err)
	}
	ln := w.listen(sock)
	tp.ln = ln
	w.t.Cleanup(func() { ln.Close() })
	go func() {
		for {
			c, err := ln.AcceptUnix()
			if err != nil {
				return
			}
			go tp.serve(c)
		}
	}()
	return tp
}

// listenerEnv makes this test binary listen on the socket it was given, for
// listen, and end with its input.
const listenerEnv = "HOLDERDRAIN_LISTENER"

func listener() int {
	if err := syscall.Listen(3, 128); err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	fmt.Println("listening")
	_, _ = io.Copy(io.Discard, os.Stdin)
	return 0
}

// listen is a listener at sock whose process, to the kernel, is one of its own.
// A holder's process is its socket's peer (§D.8), and this one would else be the
// test's, which every command it runs comes from.
func (w *World) listen(sock string) *net.UnixListener {
	w.t.Helper()
	syscall.ForkLock.RLock() // macOS has no SOCK_CLOEXEC, and this package must build there
	fd, err := syscall.Socket(syscall.AF_UNIX, syscall.SOCK_STREAM, 0)
	if err == nil {
		syscall.CloseOnExec(fd)
	}
	syscall.ForkLock.RUnlock()
	if err != nil {
		w.t.Fatal(err)
	}
	f := os.NewFile(uintptr(fd), sock)
	defer f.Close()
	if err := syscall.Bind(fd, &syscall.SockaddrUnix{Name: sock}); err != nil {
		w.t.Fatal(err)
	}
	if err := os.Chmod(sock, 0o600); err != nil {
		w.t.Fatal(err)
	}
	c := exec.Command(os.Args[0])
	c.Env, c.ExtraFiles, c.Stderr = append(os.Environ(), listenerEnv+"=1"), []*os.File{f}, os.Stderr
	in, err := c.StdinPipe()
	if err != nil {
		w.t.Fatal(err)
	}
	out, err := c.StdoutPipe()
	if err != nil {
		w.t.Fatal(err)
	}
	if err := c.Start(); err != nil {
		w.t.Fatal(err)
	}
	w.t.Cleanup(func() { in.Close(); _ = c.Wait() })
	if l, err := bufio.NewReader(out).ReadString('\n'); err != nil {
		w.t.Fatalf("setup: the listener said %q: %v", l, err)
	}
	ln, err := net.FileListener(f)
	if err != nil {
		w.t.Fatal(err)
	}
	return ln.(*net.UnixListener)
}

// Silence makes the holder answer nothing from here on: a connection is taken,
// and hangs.
func (tp *Tap) Silence() { tp.silent.Store(true) }

// SilentForALook is Silence until the drain's next connection has given up. A
// client says hello before it asks anything, so a holder that stays silent never
// shows what a drain would have asked it next; this one does.
func (tp *Tap) SilentForALook() { tp.look.Store(true); tp.silent.Store(true) }

func (tp *Tap) serve(c *net.UnixConn) {
	defer c.Close()
	if tp.silent.Load() {
		p, err := holder.PeerOf(c)
		drain := err == nil && strings.Contains(argvOf(p.PID), " holder drain ")
		_, _ = io.Copy(io.Discard, c) // until the client gives up
		if drain && tp.look.CompareAndSwap(true, false) {
			tp.silent.Store(false)
		}
		return
	}
	h, err := net.Dial("unix", tp.real)
	if err != nil {
		return
	}
	defer h.Close()
	// The holder's frames go to the client, but for the answer Pass waits for.
	var mu sync.Mutex
	var waiting chan []byte
	go func() {
		defer c.Close()
		for {
			typ, b, err := holder.ReadFrame(h)
			mu.Lock()
			to := waiting
			waiting = nil
			mu.Unlock()
			switch {
			case err != nil:
				if to != nil {
					close(to)
				}
				return
			case to != nil:
				to <- b
			case !tp.silent.Load():
				if holder.WriteFrame(c, typ, b) != nil {
					return
				}
			}
		}
	}()
	for {
		typ, b, err := holder.ReadFrame(c)
		if err != nil {
			return
		}
		var f struct{ Op, Role string }
		if typ != holder.FrameControl || json.Unmarshal(b, &f) != nil || f.Op != "start" && f.Op != "check" && f.Op != "close" {
			if holder.WriteFrame(h, typ, b) != nil {
				return
			}
			continue
		}
		reply := tp.on(Frame{Op: f.Op, Role: f.Role, raw: b, Pass: func() []byte {
			got := make(chan []byte, 1)
			mu.Lock()
			waiting = got
			mu.Unlock()
			if holder.WriteFrame(h, typ, b) != nil {
				return nil
			}
			return <-got
		}})
		if tp.silent.Load() {
			_, _ = io.Copy(io.Discard, c)
			return
		}
		if reply == nil || holder.WriteFrame(c, holder.FrameControl, reply) != nil {
			return
		}
	}
}

// Late sends f to the holder on a connection of its own, as a start that was
// still in the socket when its client gave up, and waits for the answer.
func (tp *Tap) Late(f Frame) error {
	h, err := net.Dial("unix", tp.real)
	if err != nil {
		return err
	}
	defer h.Close()
	hello, err := holder.EncodeControl(holder.Hello{Proto: holder.Proto, Build: newBuild})
	if err != nil {
		return err
	}
	for _, b := range [][]byte{hello, f.raw} {
		if err := holder.WriteFrame(h, holder.FrameControl, b); err != nil {
			return err
		}
		if _, _, err := holder.ReadFrame(h); err != nil {
			return err
		}
	}
	return nil
}

// Fails makes role's next n clients end at once.
func (w *World) Fails(role string, n int) {
	w.t.Helper()
	w.write("fail/"+role, strconv.Itoa(n), 0o600)
}

// Hold keeps role's next clients alive with no proof; Release lets them go on.
func (w *World) Hold(role string)    { w.t.Helper(); w.write("hold/"+role, "", 0o600) }
func (w *World) Release(role string) { _ = os.Remove(w.path("hold/" + role)) }
