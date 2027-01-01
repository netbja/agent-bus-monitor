package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/netbja/agent-bus-monitor/cgroot"
	"github.com/netbja/agent-bus-monitor/config"
	"github.com/netbja/agent-bus-monitor/internal/caprun"
	"github.com/netbja/agent-bus-monitor/internal/hostsize"
	"github.com/netbja/agent-bus-monitor/internal/runslot"
	"github.com/netbja/agent-bus-monitor/notify"
)

const capUsage = "usage: agentbus run --cap [--mem <size>] [--time <dur>] [--cpu <pct>] [--test-broker] [--on <node>|local] -- <command> [args...]"

// isCapRun: agentbus run --cap, as the first two words of the raw argv. main
// asks it before any parser reads a word: the command's own flags (-p,
// --help) are not agentbus's.
func isCapRun(args []string) bool {
	return len(args) >= 2 && args[0] == "run" && args[1] == "--cap"
}

// runCap is agentbus run --cap (agent-resource-limits §6): no project, no
// broker.
func runCap(args []string, getenv func(string) string, stdin io.Reader, stdout, stderr io.Writer) int {
	args, withBroker := takeTestBroker(args)
	args, node, remote := takeOn(args)
	l, argv, err := capLimits(args, getenv)
	if err != nil {
		fmt.Fprintln(stderr, "agentbus run:", err)
		return 2
	}
	far := remoteRun{args: args, argv: argv, limits: l, testBroker: withBroker, getenv: getenv, stdout: stdout, stderr: stderr}
	if remote && node != config.LocalNode { // another machine, its caps and its slots (remote-nodes §4)
		return far.on(node)
	}
	here := cappedRun{limits: l, argv: argv, testBroker: withBroker, getenv: getenv,
		cgroup: ownCgroup, stdin: stdin, stdout: stdout, stderr: stderr}
	placed := false
	if !remote {
		var code int
		var done bool
		if code, placed, done = far.place(&here); done {
			return code
		}
	}
	code, waited, why := runCapped(context.Background(), here)
	if why != "" {
		fmt.Fprintln(stderr, "agentbus run: "+why)
	} else if placed {
		fmt.Fprintf(stderr, "agentbus run: on this machine (%s/%s), waited %s\n", runtime.GOOS, runtime.GOARCH, waited.Round(time.Second))
	}
	return code
}

// cappedRun is one command under its caps, here or as a node's.
type cappedRun struct {
	limits         caprun.Limits
	argv           []string
	testBroker     bool
	getenv         func(string) string
	cgroup         func() string
	signals        <-chan os.Signal // beside this process's own
	stdin          io.Reader
	stdout, stderr io.Writer
	slotSay        io.Writer // for the wait for a slot, nil: stderr
	slots          int       // how many at once, 0: limits.command_slots
	noWait         bool      // no free slot: not run, at once
	slot           *heldSlot // taken already
}

// runCapped takes a slot, then runs the command. why is set when the command
// did not run; waited is the time the slot took.
func runCapped(ctx context.Context, c cappedRun) (code int, waited time.Duration, why string) {
	// The slot first: the time cap, and the test broker, start once it is held.
	start := time.Now()
	say := c.slotSay
	if say == nil {
		say = c.stderr
	}
	wait, held := stopWait(ctx, c.signals)
	most := config.Machine(c.getenv).Duration("limits.command_wait")
	if c.noWait {
		most = 0
	}
	var slot heldSlot
	var err error
	if c.slot != nil {
		slot = *c.slot
	} else {
		slot, err = takeSlotOf(wait, c.getenv, c.slots, most, say)
	}
	if sig := held(); sig != 0 {
		slot.release()
		return 128 + int(sig), 0, "not run: stopped before it started"
	}
	if err != nil {
		return exitNoSlot, 0, "not run: " + err.Error()
	}
	defer slot.release()
	waited = time.Since(start)
	if c.testBroker { // a disposable Redis for this command only (verdict-inconclusive §7.4)
		d := realTestBrokerDeps(c.stderr)
		d.Getenv = c.getenv
		tb, err := startTestBroker(d)
		if err != nil {
			return 2, 0, "--test-broker: " + err.Error()
		}
		defer tb.Stop() // however the command ends: caprun.Run catches INT, TERM and HUP and returns
		for k, v := range tb.env {
			os.Setenv(k, v) // the command inherits this process's environment
		}
	}
	self, err := os.Executable()
	if err != nil {
		return 2, 0, "cannot find this agentbus: " + err.Error()
	}
	// In an agent's cgroup (cap B, a scope or holder/agents/<…>), the command
	// gets cmd-<pid> beside the client leaf (§6 first row, §12.7).
	root := func() cgroot.Root { r, _ := cgroot.Self(); return r }
	return caprun.Run(ctx, c.limits, c.argv, caprun.Deps{Self: self, Cgroup: c.cgroup, Root: root, Hold: slot.file(), Signals: c.signals,
		Stdin: c.stdin, Stdout: c.stdout, Stderr: c.stderr}), waited, ""
}

// stopWait ends the wait for a slot at the first signal, and gives that
// signal (0 for none) once the wait is over: later ones are the command's.
// This process's own signals need no such thing, they end it.
func stopWait(ctx context.Context, signals <-chan os.Signal) (context.Context, func() syscall.Signal) {
	if signals == nil {
		return ctx, func() syscall.Signal { return 0 }
	}
	ctx, cancel := context.WithCancel(ctx)
	got := make(chan syscall.Signal, 1)
	go func() {
		defer cancel()
		select {
		case s := <-signals:
			got <- s.(syscall.Signal)
		case <-ctx.Done():
			got <- 0
		}
	}()
	return ctx, func() syscall.Signal { cancel(); return <-got }
}

// ownCgroup is /proc/self/cgroup's text, "" without one.
func ownCgroup() string {
	b, _ := os.ReadFile("/proc/self/cgroup")
	return string(b)
}

// exitNoSlot is EX_TEMPFAIL: the command did not run, which is no failure of
// the command.
const exitNoSlot = 75

// autoSize is what auto gives on this machine (a variable: tests give one).
var autoSize = func(r config.Resolver) (hostsize.Auto, hostsize.Size) {
	s := hostsize.Read()
	return hostsize.Compute(s, hostsize.LimitsOf(r)), s
}

// heldSlot is a run's slot, nil where none is needed or none can be had.
type heldSlot struct{ s *runslot.Slot }

func (h heldSlot) file() *os.File {
	if h.s == nil {
		return nil
	}
	return h.s.File()
}

func (h heldSlot) release() {
	if h.s != nil {
		h.s.Release()
	}
}

// takeRunSlot takes one of the machine's run slots (remote-nodes §3), and
// marks this process's environment, which the command inherits. A run inside
// a run takes none. A slot folder that cannot be used (a sandbox, no home)
// never refuses a run: it goes on unlimited, as before the slots, and says so.
func takeRunSlot(ctx context.Context, getenv func(string) string, wait time.Duration, stderr io.Writer) (heldSlot, error) {
	return takeSlotOf(ctx, getenv, 0, wait, stderr)
}

// slotsOf is how many runs go at once on this machine, 0 for no limit. asked
// is a host's number for this node (0: none): it stands in for a computed
// one, and only lowers one that this machine's person set.
func slotsOf(r config.Resolver, asked int) int {
	key := r.String("limits.command_slots")
	if n, err := strconv.Atoi(key); err == nil {
		if asked > 0 {
			return min(n, asked)
		}
		return n
	}
	if asked > 0 || key == "off" {
		return asked
	}
	a, _ := autoSize(r)
	return a.Slots
}

func takeSlotOf(ctx context.Context, getenv func(string) string, asked int, wait time.Duration, stderr io.Writer) (heldSlot, error) {
	n := slotsOf(config.Machine(getenv), asked)
	if n == 0 || getenv(runslot.Env) != "" {
		return heldSlot{}, nil
	}
	dir := notify.StateDir(getenv)
	if dir == "" {
		fmt.Fprintln(stderr, "agentbus run: no limit of runs at once: no state folder (XDG_STATE_HOME or HOME)")
		return heldSlot{}, nil
	}
	s, err := runslot.Take(ctx, filepath.Join(dir, "slots"), n, wait, func() {
		fmt.Fprintf(stderr, "agentbus run: %d going, the most at once on this machine: waiting for a slot (at most %s)\n", n, wait)
	})
	if errors.Is(err, runslot.ErrBusy) {
		return heldSlot{}, fmt.Errorf("%d going, the most at once on this machine (limits.command_slots), and none ended within %s (limits.command_wait)", n, wait)
	}
	if err != nil {
		fmt.Fprintf(stderr, "agentbus run: no limit of runs at once: %v\n", err)
		return heldSlot{}, nil
	}
	os.Setenv(runslot.Env, "1")
	return heldSlot{s}, nil
}

// softFloor is the least RLIMIT_AS auto gives: the default before auto.
const softFloor = 8 << 30

// capLimits reads the flags before "--" and the person's limits.command_*
// keys: a flag may only narrow a key's cap (an agent cannot raise its own),
// and "--mem off" is taken only where the key is off. Above an automatic
// value, --mem is lowered to it instead of refused: the skills give one
// number for every machine (remote-nodes §3.1).
func capLimits(args []string, getenv func(string) string) (caprun.Limits, []string, error) {
	return capLimitsFor(args, getenv, 0)
}

// autoFor is autoSize for a host's number of slots (slotsOf's asked), which
// the memory is then shared by.
func autoFor(r config.Resolver, asked int) hostsize.Auto {
	a, size := autoSize(r)
	if asked > 0 {
		l := hostsize.LimitsOf(r)
		l.Slots = slotsOf(r, asked)
		a = hostsize.Compute(size, l)
	}
	return a
}

func capLimitsFor(args []string, getenv func(string) string, asked int) (caprun.Limits, []string, error) {
	r := config.Machine(getenv)
	keyMem, keyTime, keyCPU := r.String("limits.command_memory"), r.Duration("limits.command_time"), r.Int("limits.command_cpu")
	var l caprun.Limits
	auto := keyMem == config.Auto
	if auto {
		a := autoFor(r, asked)
		if a.Mem == 0 { // the machine's memory is unknown
			a.Mem = softFloor
		}
		l.Mem, l.MemText, l.Soft = a.Mem, caprun.SizeText(a.Mem), max(a.Mem, softFloor)
	} else if keyMem != "off" {
		n, err := config.ParseSize(keyMem)
		if err != nil {
			return l, nil, fmt.Errorf("limits.command_memory %q: %v", keyMem, err)
		}
		l.Mem, l.MemText = n, keyMem
	}
	l.Time, l.CPU = keyTime, keyCPU
	usage := errors.New(capUsage)
	i := 0
	for ; i < len(args) && args[i] != "--"; i += 2 {
		if i+1 >= len(args) || args[i+1] == "--" {
			return l, nil, usage
		}
		v := args[i+1]
		switch args[i] {
		case "--mem":
			if v == "off" {
				if keyMem != "off" {
					return l, nil, fmt.Errorf("--mem off: only where the person set limits.command_memory to off (it is %s)", keyMem)
				}
				l.Mem, l.MemText = 0, "" // never under auto: refused above
				continue
			}
			n, err := config.ParseSize(v)
			if err != nil {
				return l, nil, fmt.Errorf("--mem %s: %v", v, err)
			}
			if auto {
				if n > l.Mem {
					l.Asked, l.AskedText = n, v
				} else {
					l.Mem, l.MemText = n, v
				}
				l.Soft = min(l.Soft, n)
				continue
			}
			if keyMem != "off" && n > l.Mem {
				return l, nil, fmt.Errorf("--mem %s is above limits.command_memory (%s): a flag only narrows the person's cap", v, keyMem)
			}
			l.Mem, l.MemText = n, v
		case "--time":
			d, err := time.ParseDuration(v)
			if err != nil || d <= 0 {
				return l, nil, fmt.Errorf("--time %s: want a duration above 0, such as \"5m\"", v)
			}
			if keyTime > 0 && d > keyTime {
				return l, nil, fmt.Errorf("--time %s is above limits.command_time (%s): a flag only narrows the person's cap", v, keyTime)
			}
			l.Time = d
		case "--cpu":
			n, err := strconv.Atoi(strings.TrimSuffix(v, "%"))
			if err != nil || n <= 0 {
				return l, nil, fmt.Errorf("--cpu %s: want a percentage above 0, such as 200", v)
			}
			if keyCPU > 0 && n > keyCPU {
				return l, nil, fmt.Errorf("--cpu %s is above limits.command_cpu (%d): a flag only narrows the person's cap", v, keyCPU)
			}
			l.CPU = n
		default:
			return l, nil, usage
		}
	}
	if i >= len(args) || i+1 >= len(args) {
		return l, nil, usage
	}
	if l.CPU == 0 {
		// A quota set above agentbus reaches the command's own cgroup, the one
		// place where Go looks for it (remote-nodes §3.1).
		if _, size := autoSize(r); size.Quota > 0 {
			l.CPU = int(math.Ceil(size.Quota * 100))
		}
	}
	return l, args[i+1:], nil
}

// takeTestBroker removes --test-broker from the flags before "--" (the
// command's own words after it are never read).
func takeTestBroker(args []string) ([]string, bool) {
	out, found := make([]string, 0, len(args)), false
	for i, a := range args {
		if a == "--" {
			return append(out, args[i:]...), found
		}
		if a == "--test-broker" {
			found = true
			continue
		}
		out = append(out, a)
	}
	return out, found
}
