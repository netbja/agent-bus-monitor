// Package caprun runs one command under cap C (spec
// docs/superpowers/specs/2026-11-25-agent-resource-limits-design.md §6): its
// own process group, a time cap that kills the whole group, oom_score_adj +500
// so the command is the kernel's preferred victim at a wider cap, and a memory
// cap whose mechanism depends on where it runs.
package caprun

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/netbja/agent-bus-monitor/cgroot"
)

// HelperArg is the hidden subcommand agentbus re-executes itself with to set
// the command's limits before it execs it: Go runs no code between fork and
// exec, and agentbus run itself stays unlimited, so it can always report.
const HelperArg = "__capexec"

// lowNice is a capped command's niceness where no cgroup gives it a weight
// (macOS, a plain shell).
const lowNice = 10

// Where is where agentbus run runs, read from its own cgroup.
type Where int

const (
	Outside     Where = iota // no cgroup, or one outside a user manager
	UserManager              // the person's user manager, no holder: systemd-run
	InHolder                 // a holder unit, its terminal cgroup included
)

func (w Where) String() string {
	return [...]string{"outside", "user manager", "holder"}[w]
}

// Classify reads /proc/self/cgroup's text: the unified (0::) line under a
// holder unit (agentbus-holder.*.service, any depth below it), under a user
// manager (user@<uid>.service), or neither. A holder, and an agent's scope
// (agentbus-*.scope, §12.5), is never escaped with systemd-run: caps A and B
// must keep covering the command.
func Classify(cgroup string) Where {
	for line := range strings.SplitSeq(cgroup, "\n") {
		path, ok := strings.CutPrefix(line, "0::")
		if !ok {
			continue
		}
		where := Outside
		for el := range strings.SplitSeq(path, "/") {
			switch {
			case strings.HasPrefix(el, "agentbus-holder.") && strings.HasSuffix(el, ".service"),
				strings.HasPrefix(el, "agentbus-") && strings.HasSuffix(el, ".scope"): // an agent's scope (§12.5)
				return InHolder
			case strings.HasPrefix(el, "user@") && strings.HasSuffix(el, ".service"):
				where = UserManager
			}
		}
		return where
	}
	return Outside
}

// Limits are one run's caps; zero is none.
type Limits struct {
	Mem     int64  // bytes
	MemText string // as given ("8G"), for systemd-run and the lines
	Time    time.Duration
	CPU     int // percent of one core; not applied under RLIMIT_AS
	// Soft is the memory cap where RLIMIT_AS is the only one, in bytes; 0 is
	// Mem. It counts address space, not memory used, so a value computed for a
	// small machine would stop any Go build (remote-nodes §3.1).
	Soft int64
	// Asked is a --mem above the automatic value, lowered to it: said once the
	// cap in force is known. 0 is none.
	Asked     int64
	AskedText string
}

// Deps are the process's surroundings.
type Deps struct {
	Self   string        // the executable that answers HelperArg
	Cgroup func() string // /proc/self/cgroup's text, "" without one
	// Root is this process's agent cgroup (cgroot.Self); nil, or a soft
	// one, is no cap B: RLIMIT_AS or systemd-run, by Cgroup.
	Root func() cgroot.Root
	// Hold is an open file the command inherits (its run slot's lock), nil
	// for none.
	Hold *os.File
	// Signals are passed on to the command as this process's own are: a
	// node's run gets its host's. nil for none.
	Signals        <-chan os.Signal
	Stdin          io.Reader
	Stdout, Stderr io.Writer
}

// Run runs argv under l and returns its exit status: the command's own, or
// 137 with one line on stderr when it was killed.
func Run(ctx context.Context, l Limits, argv []string, d Deps) int {
	if len(argv) == 0 {
		fmt.Fprintln(d.Stderr, "agentbus run: no command")
		return 2
	}
	rlimit := l.Mem
	if l.Soft > 0 {
		rlimit = l.Soft
	}
	cg, cgFD := "", -1 // the command's own cgroup (§6 first row), "" none
	if d.Root != nil && !nested(d.Cgroup()) {
		if root := d.Root(); root != nil && root.Delegated() {
			mem, swap := "", ""
			if l.Mem > 0 {
				mem, swap = strconv.FormatInt(l.Mem, 10), "0"
			}
			name := "cmd-" + strconv.Itoa(os.Getpid())
			fd, path, err := root.Child(name, mem, "", swap)
			if errors.Is(err, os.ErrExist) && removeDir(filepath.Join(root.Path(), name)) == nil {
				fd, path, err = root.Child(name, mem, "", swap) // an empty one left by a reused pid, removed
			}
			if err != nil {
				fmt.Fprintf(d.Stderr, "agentbus run: no cgroup for the command (%v): its memory cap is RLIMIT_AS\n", err)
			} else {
				cg, cgFD, rlimit = path, fd, 0
				// Behind its client when the CPU is short. A host without the
				// cpu controller has no such file: advisory, so nothing is said.
				_ = os.WriteFile(filepath.Join(path, "cpu.weight"), []byte(cgroot.LowCPUWeight), 0o644)
				if l.CPU > 0 {
					if err := os.WriteFile(filepath.Join(path, "cpu.max"), []byte(cpuMax(l.CPU)), 0o644); err != nil {
						fmt.Fprintf(d.Stderr, "agentbus run: no CPU cap (%v)\n", err)
					}
				}
			}
		}
	}
	where := Classify(d.Cgroup())
	cmdArgv := argv
	if where == UserManager { // never with cg: an agent's scope or holder is InHolder
		if sr, err := exec.LookPath("systemd-run"); err == nil {
			cmdArgv, rlimit = append(scopeArgv(sr, l), argv...), 0
		} else {
			where = Outside
		}
	}
	if applied := rlimit; l.Asked > 0 { // the cap in force, not the one computed
		if applied == 0 {
			applied = l.Mem
		}
		if applied < l.Asked {
			fmt.Fprintf(d.Stderr, "agentbus run: --mem %s lowered to %s (auto on this machine)\n", l.AskedText, SizeText(applied))
		}
	}
	nice := 0
	if cg == "" && where != UserManager && !nested(d.Cgroup()) { // no weight is its own or its outer run's
		nice = lowNice
	}
	helper := append([]string{HelperArg, strconv.FormatInt(rlimit, 10), strconv.Itoa(nice), "--"}, cmdArgv...)
	cmd := exec.Command(d.Self, helper...)
	cmd.Stdin, cmd.Stdout, cmd.Stderr = d.Stdin, d.Stdout, d.Stderr
	if d.Hold != nil {
		cmd.ExtraFiles = []*os.File{d.Hold} // its fd 3: no lock of its own, the same open file
	}
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	if cg != "" {
		cmd.SysProcAttr = cgroupAttr(cgFD) // born in it: no allocation outside the cap
	}
	err := cmd.Start()
	if cgFD >= 0 {
		_ = syscall.Close(cgFD)
	}
	if err != nil {
		fmt.Fprintln(d.Stderr, "agentbus run:", err)
		if cg != "" {
			_ = endCgroup(cg)
		}
		return 127
	}
	pgid := cmd.Process.Pid
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	// The group is not the terminal's foreground group: an interrupt or a
	// stop of agentbus run is passed on to it.
	sigs := make(chan os.Signal, 4)
	signal.Notify(sigs, syscall.SIGINT, syscall.SIGTERM, syscall.SIGHUP)
	defer signal.Stop(sigs)
	var deadline <-chan time.Time
	if l.Time > 0 {
		t := time.NewTimer(l.Time)
		defer t.Stop()
		deadline = t.C
	}
	timedOut := false
	var werr error
wait:
	for {
		select {
		case werr = <-done:
			break wait
		case <-deadline:
			timedOut = true
			_ = syscall.Kill(-pgid, syscall.SIGKILL)
		case s := <-sigs:
			_ = syscall.Kill(-pgid, s.(syscall.Signal))
		case s := <-d.Signals:
			_ = syscall.Kill(-pgid, s.(syscall.Signal))
		case <-ctx.Done():
			_ = syscall.Kill(-pgid, syscall.SIGKILL)
		}
	}
	// The leader is gone; what it left in its group goes with it, so nothing
	// outlives the run or its time cap (reviewer-codex). Its status is kept.
	_ = syscall.Kill(-pgid, syscall.SIGKILL)
	if cg == "" {
		return exitOf(werr, timedOut, false, l, d.Stderr)
	}
	// Its cgroup: what left the group (setsid) is ended by the kernel's
	// method, and a cgroup left behind is never a clean end.
	code := exitOf(werr, timedOut, oomKilled(cg), l, d.Stderr)
	if err := endCgroup(cg); err != nil {
		fmt.Fprintln(d.Stderr, "agentbus run:", err)
		if code == 0 {
			code = 1
		}
	}
	return code
}

// SizeText is n bytes as systemd and --mem write a size: whole GiB, else MiB.
func SizeText(n int64) string {
	if n%(1<<30) == 0 {
		return strconv.FormatInt(n>>30, 10) + "G"
	}
	return strconv.FormatInt(n>>20, 10) + "M"
}

// scopeArgv is systemd-run's transient scope for a shell no holder runs (§6,
// third row): a property for each limit given, swap always off with a memory
// cap. The scope execs the command in place, so the process group and
// oom_score_adj still hold.
func scopeArgv(systemdRun string, l Limits) []string {
	a := []string{systemdRun, "--user", "--scope", "--quiet", "--collect", "-p", "CPUWeight=" + cgroot.LowCPUWeight}
	if l.Mem > 0 {
		a = append(a, "-p", "MemoryMax="+l.MemText, "-p", "MemorySwapMax=0")
	}
	if l.Time > 0 {
		a = append(a, "-p", "RuntimeMaxSec="+strconv.FormatInt(int64((l.Time+time.Second-1)/time.Second), 10))
	}
	if l.CPU > 0 {
		a = append(a, "-p", "CPUQuota="+strconv.Itoa(l.CPU)+"%")
	}
	return append(a, "--")
}

// exitOf is the status and the line, by what is known (§6, Exit): the time
// cap fired, the command's cgroup counted an OOM kill, a SIGKILL nobody here sent (the memory cap is not proven: the
// kernel names no victim), or the command's own status with no line. Under
// RLIMIT_AS an allocation fails instead of a kill, and nothing tells that
// failure from any other: a failing go test is not called a memory problem
// (foureyes).
func exitOf(werr error, timedOut, oom bool, l Limits, errw io.Writer) int {
	var ee *exec.ExitError
	if werr != nil && !errors.As(werr, &ee) {
		fmt.Fprintln(errw, "agentbus run:", werr)
		return 127
	}
	if timedOut {
		fmt.Fprintf(errw, "agentbus run: killed at time cap %s\n", l.Time)
		return 137
	}
	if oom { // the command's own cgroup counted an OOM kill: exact (§6, Exit)
		fmt.Fprintf(errw, "agentbus run: killed at memory cap %s\n", l.MemText)
		return 137
	}
	if ee == nil {
		return 0
	}
	if ws, ok := ee.Sys().(syscall.WaitStatus); ok && ws.Signaled() {
		sig := ws.Signal()
		if sig == syscall.SIGKILL {
			fmt.Fprintln(errw, "agentbus run: killed by signal 9 (memory cap not proven)")
		} else {
			fmt.Fprintf(errw, "agentbus run: killed by signal %d\n", int(sig))
		}
		return 128 + int(sig)
	}
	return ee.ExitCode()
}
