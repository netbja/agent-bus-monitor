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
	attr, closeFD, err := backendAttr(o.Cgroup)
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
	end(pid, o.Cgroup)
	err = cmd.Wait()
	var ee *exec.ExitError
	if errors.As(err, &ee) {
		return ee.ExitCode(), nil
	}
	return 0, err
}

// end kills the backend's cgroup (a hard mode) and its process group. The
// backend is not reaped yet, so its group's number names no other group.
func end(pid int, cgroup string) {
	if cgroup != "" {
		_, _ = KillCgroup(cgroup)
	}
	_ = syscall.Kill(-pid, syscall.SIGKILL)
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

// KillCgroup ends every process in dir (code-intel §5): cgroup.kill when
// the kernel has it (Linux 5.14+); else cgroup.freeze (Linux 5.2+): frozen,
// no process can fork, so the listed pids are all of them; each gets
// SIGKILL, then the cgroup is thawed. With neither it fails (KillNone), and
// the caller's process-group kill is all there is.
func KillCgroup(dir string) (cgroot.KillMethod, error) {
	if _, err := os.Stat(filepath.Join(dir, "cgroup.kill")); err == nil {
		return cgroot.KillCgroup, os.WriteFile(filepath.Join(dir, "cgroup.kill"), []byte("1"), 0o644)
	}
	freeze := filepath.Join(dir, "cgroup.freeze")
	if _, err := os.Stat(freeze); err != nil {
		return cgroot.KillNone, fmt.Errorf("no cgroup.kill or cgroup.freeze in %s", dir)
	}
	if err := os.WriteFile(freeze, []byte("1"), 0o644); err != nil {
		return cgroot.KillFreeze, err
	}
	defer os.WriteFile(freeze, []byte("0"), 0o644)
	for deadline := time.Now().Add(time.Second); time.Now().Before(deadline); time.Sleep(10 * time.Millisecond) {
		if b, err := os.ReadFile(filepath.Join(dir, "cgroup.events")); err == nil && hasLine(string(b), "frozen 1") {
			break
		}
	}
	b, err := os.ReadFile(filepath.Join(dir, "cgroup.procs"))
	if err != nil {
		return cgroot.KillFreeze, err
	}
	for _, f := range strings.Fields(string(b)) {
		if pid, err := strconv.Atoi(f); err == nil && pid > 0 {
			_ = syscall.Kill(pid, syscall.SIGKILL)
		}
	}
	return cgroot.KillFreeze, nil
}

func hasLine(s, want string) bool {
	for _, l := range strings.Split(s, "\n") {
		if strings.TrimSpace(l) == want {
			return true
		}
	}
	return false
}
