package codeintel

// The watchdog (code-intel §5): every backend runs under agentbus code-intel
// watch, the same binary, which ends the backend when the relay dies,
// SIGKILL included. It has no Pdeathsig (r7): it must outlive the relay to
// clean up.

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/netbja/agent-bus-monitor/cgroot"
	"github.com/netbja/agent-bus-monitor/dispatch"
)

// WatchOpts is one watchdog's launch.
type WatchOpts struct {
	Parent      int    // the relay's pid
	ParentStart uint64 // and its start time (dispatch.ProcStart): a recycled pid is not it
	// Cgroup is the backend's own cgroup directory (ci-<n>, §6) in a hard
	// mode, "" in soft mode. The backend is born in it (CLONE_INTO_CGROUP),
	// and the whole cgroup is killed at the end.
	Cgroup                string
	Argv                  []string
	Env                   []string
	Stdin, Stdout, Stderr *os.File // passed to the backend as they are: the relay speaks MCP to it
	// StartOf reads a pid's start time; nil is dispatch.ProcStart.
	StartOf func(pid int) (uint64, error)
	// Backstop is how often the relay's (pid, start) is read again besides
	// the OS's exit notice; 0 is 1 s.
	Backstop time.Duration
}

// spawnAttr is backendAttr; tests start a backend outside any cgroup while
// its end still reads a fake one.
var spawnAttr = backendAttr

// errRelayGone: the relay was not alive at start; no backend is started.
var errRelayGone = errors.New("the relay is gone")

// ParseParent reads --parent <pid>:<start>.
func ParseParent(s string) (int, uint64, error) {
	p, st, _ := strings.Cut(s, ":") // no ":": st is empty, its parse fails
	pid, err1 := strconv.Atoi(p)
	start, err2 := strconv.ParseUint(st, 10, 64)
	if err1 != nil || err2 != nil || pid <= 0 || start == 0 {
		return 0, 0, fmt.Errorf("--parent wants <pid>:<start>, got %q", s)
	}
	return pid, start, nil
}

// Watch pins the relay, starts the backend in a new process group (and in
// its cgroup when one is given), and waits for the first of: the backend's
// exit, the relay's death, a SIGTERM, SIGINT or SIGHUP. Then it kills what
// is left of the backend (its cgroup in a hard mode, its group in any) and
// returns the backend's exit code. A relay already gone, or one that cannot
// be pinned, starts nothing.
func Watch(o WatchOpts) (int, error) {
	if len(o.Argv) == 0 {
		return 0, errors.New("no backend command")
	}
	if o.StartOf == nil {
		o.StartOf = dispatch.ProcStart
	}
	if o.Backstop <= 0 {
		o.Backstop = time.Second
	}
	sigs := make(chan os.Signal, 1)
	signal.Notify(sigs, syscall.SIGTERM, syscall.SIGINT, syscall.SIGHUP)
	defer signal.Stop(sigs)
	gone, stop, err := watchRelay(o.Parent, o.ParentStart, o.StartOf, o.Backstop)
	if err != nil {
		return 0, err
	}
	defer stop()

	cmd := exec.Command(o.Argv[0], o.Argv[1:]...)
	cmd.Env, cmd.Stdin, cmd.Stdout, cmd.Stderr = o.Env, o.Stdin, o.Stdout, o.Stderr
	attr, closeFD, err := spawnAttr(o.Cgroup)
	if err != nil {
		return 0, err
	}
	cmd.SysProcAttr = attr
	err = cmd.Start()
	closeFD()
	if err != nil {
		return 0, err
	}
	pid := cmd.Process.Pid
	exited := exitNotice(pid) // seen before the reap: the group's number stays this backend's
	select {
	case <-exited:
	case <-gone:
	case <-sigs:
	}
	cleanup := end(pid, o.Cgroup)
	err = cmd.Wait()
	code := 0
	var ee *exec.ExitError
	if errors.As(err, &ee) {
		code, err = ee.ExitCode(), nil
	}
	if cleanup != nil { // never reported as a clean end (reviewer-codex)
		return code, cleanup
	}
	return code, err
}

// end kills the backend's cgroup (a hard mode) and its process group, and
// says when the cgroup could not be emptied. The backend is not reaped yet,
// so its group's number names no other group.
func end(pid int, cgroup string) error {
	var err error
	if cgroup != "" {
		if _, e := KillCgroup(cgroup); e != nil {
			err = fmt.Errorf("the backend's cgroup %s was not emptied: %w", cgroup, e)
		}
	}
	_ = syscall.Kill(-pid, syscall.SIGKILL)
	return err
}

// relayAlive is false only when the relay is provably gone: its pid listed
// no more, or held by a process with another start time. Any other read
// failure proves nothing.
func relayAlive(pid int, start uint64, startOf func(int) (uint64, error)) bool {
	s, err := startOf(pid)
	if errors.Is(err, dispatch.ErrNoProcess) {
		return false
	}
	return err != nil || s == start
}

// The waits of a cgroup kill, shortened by tests.
var (
	freezeWait = time.Second     // for cgroup.events to say frozen 1
	emptyWait  = 2 * time.Second // for every listed process to be gone
)

// KillCgroup ends every process in dir (code-intel §5) and returns the
// method that did it, only once no process it lists is alive:
//   - cgroup.kill (Linux 5.14+): write 1;
//   - else, or when that fails, cgroup.freeze (Linux 5.2+): write 1, and
//     only once cgroup.events says frozen 1 (no process can fork any more,
//     so the list is complete) SIGKILL each listed pid; then thaw.
//
// A method that cannot be confirmed is an error, never a kill
// (reviewer-codex); with neither file it is KillNone, and the caller's
// process-group kill is all there is.
func KillCgroup(dir string) (cgroot.KillMethod, error) {
	var errs []error
	method := cgroot.KillNone
	if _, err := os.Stat(filepath.Join(dir, "cgroup.kill")); err == nil {
		method = cgroot.KillCgroup
		err := os.WriteFile(filepath.Join(dir, "cgroup.kill"), []byte("1"), 0o644)
		if err == nil {
			err = waitEmpty(dir)
		}
		if err == nil {
			return method, nil
		}
		errs = append(errs, fmt.Errorf("cgroup.kill: %w", err))
	}
	if _, err := os.Stat(filepath.Join(dir, "cgroup.freeze")); err == nil {
		method = cgroot.KillFreeze
		err := freezeAndKill(dir)
		if err == nil {
			err = waitEmpty(dir)
		}
		if err == nil {
			return method, nil
		}
		errs = append(errs, fmt.Errorf("freeze-and-kill: %w", err))
	}
	if len(errs) == 0 {
		return cgroot.KillNone, fmt.Errorf("no cgroup.kill or cgroup.freeze in %s", dir)
	}
	return method, errors.Join(errs...)
}

// freezeAndKill freezes dir (its nested cgroups freeze with it), and only
// once it is frozen SIGKILLs each pid listed in its subtree; it thaws at
// the end either way.
func freezeAndKill(dir string) error {
	freeze := filepath.Join(dir, "cgroup.freeze")
	if err := os.WriteFile(freeze, []byte("1"), 0o644); err != nil {
		return err
	}
	defer os.WriteFile(freeze, []byte("0"), 0o644)
	frozen := false
	for deadline := time.Now().Add(freezeWait); !frozen && time.Now().Before(deadline); {
		if b, err := os.ReadFile(filepath.Join(dir, "cgroup.events")); err == nil && hasLine(string(b), "frozen 1") {
			frozen = true
		} else {
			time.Sleep(10 * time.Millisecond)
		}
	}
	if !frozen {
		return fmt.Errorf("not frozen after %s: nothing signalled", freezeWait)
	}
	pids, err := listed(dir)
	if err != nil {
		return err
	}
	for _, pid := range pids {
		_ = syscall.Kill(pid, syscall.SIGKILL)
	}
	return nil
}

// waitEmpty waits until dir's whole subtree is empty: cgroup.events says
// populated 0 (it counts nested cgroups), or no pid listed anywhere in the
// subtree is alive. cgroup.procs alone lists only dir's own members, and a
// backend may have made a child cgroup (reviewer-codex).
func waitEmpty(dir string) error {
	var left []int
	for deadline := time.Now().Add(emptyWait); ; time.Sleep(10 * time.Millisecond) {
		if b, err := os.ReadFile(filepath.Join(dir, "cgroup.events")); err == nil && hasLine(string(b), "populated 0") {
			return nil
		}
		pids, err := listed(dir)
		if err != nil {
			return err
		}
		left = left[:0]
		for _, p := range pids {
			if procAlive(p) {
				left = append(left, p)
			}
		}
		if len(left) == 0 {
			return nil
		}
		if !time.Now().Before(deadline) {
			return fmt.Errorf("still alive after %s: %v", emptyWait, left)
		}
	}
}

// listed are the pids in the cgroup.procs of dir and of every cgroup
// nested in it.
func listed(dir string) ([]int, error) {
	var out []int
	err := filepath.WalkDir(dir, func(p string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if !d.IsDir() {
			return nil
		}
		b, err := os.ReadFile(filepath.Join(p, "cgroup.procs"))
		if errors.Is(err, os.ErrNotExist) && p != dir {
			return nil // a directory that is no cgroup
		}
		if err != nil {
			return err
		}
		for _, f := range strings.Fields(string(b)) {
			if pid, err := strconv.Atoi(f); err == nil && pid > 0 {
				out = append(out, pid)
			}
		}
		return nil
	})
	return out, err
}

// hasProcfs: /proc lists processes here (Linux).
var hasProcfs = func() bool { _, err := os.Stat("/proc/self/stat"); return err == nil }()

// procAlive: pid is a process that has not exited. A zombie (Z) has, and
// so has one in its reap (X, x: shown for an instant). With /proc, an entry
// that cannot be read is a process gone: kill(pid, 0) can still succeed for
// a pid in the middle of its reap.
func procAlive(pid int) bool {
	b, err := os.ReadFile("/proc/" + strconv.Itoa(pid) + "/stat")
	if err != nil {
		return !hasProcfs && syscall.Kill(pid, 0) == nil // no /proc (macOS): the signal test
	}
	s := string(b)
	i := strings.LastIndexByte(s, ')')
	return i < 0 || len(s) < i+3 || !strings.ContainsRune("ZXx", rune(s[i+2]))
}

func hasLine(s, want string) bool {
	for _, l := range strings.Split(s, "\n") {
		if strings.TrimSpace(l) == want {
			return true
		}
	}
	return false
}
