package cgroot

// A whole cgroup's kill (moved from codeintel, resource-limits step 4c):
// the code-intel watchdog's backend cgroup and agentbus run's cmd-<pid>
// end the same way, by the method Root.Kill names.

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"
)

// The waits of a cgroup kill, shortened by tests (here and in codeintel).
var (
	FreezeWait = time.Second     // for cgroup.events to say frozen 1
	EmptyWait  = 2 * time.Second // for every listed process to be gone
)

// KillAll ends every process in dir (code-intel §5; agentbus run's
// cmd-<pid>, resource-limits §6) and returns the
// method that did it, only once no process it lists is alive:
//   - cgroup.kill (Linux 5.14+): write 1;
//   - else, or when that fails, cgroup.freeze (Linux 5.2+): write 1, and
//     only once cgroup.events says frozen 1 (no process can fork any more,
//     so the list is complete) SIGKILL each listed pid; then thaw.
//
// A method that cannot be confirmed is an error, never a kill
// (reviewer-codex); with neither file it is KillNone, and the caller's
// process-group kill is all there is.
func KillAll(dir string) (KillMethod, error) {
	var errs []error
	method := KillNone
	if _, err := os.Stat(filepath.Join(dir, "cgroup.kill")); err == nil {
		method = KillCgroup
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
		method = KillFreeze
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
		return KillNone, fmt.Errorf("no cgroup.kill or cgroup.freeze in %s", dir)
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
	for deadline := time.Now().Add(FreezeWait); !frozen && time.Now().Before(deadline); {
		if b, err := os.ReadFile(filepath.Join(dir, "cgroup.events")); err == nil && hasLine(string(b), "frozen 1") {
			frozen = true
		} else {
			time.Sleep(10 * time.Millisecond)
		}
	}
	if !frozen {
		return fmt.Errorf("not frozen after %s: nothing signalled", FreezeWait)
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
	for deadline := time.Now().Add(EmptyWait); ; time.Sleep(10 * time.Millisecond) {
		if b, err := os.ReadFile(filepath.Join(dir, "cgroup.events")); err == nil && hasLine(string(b), "populated 0") {
			return nil
		}
		pids, err := listed(dir)
		if errors.Is(err, os.ErrNotExist) {
			return nil // the cgroup itself is gone: nothing is left in it
		}
		if err != nil {
			return err
		}
		left = left[:0]
		for _, p := range pids {
			if ProcAlive(p) {
				left = append(left, p)
			}
		}
		if len(left) == 0 {
			return nil
		}
		if !time.Now().Before(deadline) {
			return fmt.Errorf("still alive after %s: %v", EmptyWait, left)
		}
	}
}

// listed are the pids in the cgroup.procs of dir and of every cgroup
// nested in it.
func listed(dir string) ([]int, error) {
	var out []int
	err := filepath.WalkDir(dir, func(p string, d os.DirEntry, err error) error {
		if err != nil {
			return walkGone(p, dir, err)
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

// walkGone is listed's rule for a walk error at p: a nested cgroup that
// vanished mid-walk (its processes gone, the kernel removed it) is empty, so
// it is skipped; any other error, or dir itself gone, is returned.
func walkGone(p, dir string, err error) error {
	if errors.Is(err, os.ErrNotExist) && p != dir {
		return filepath.SkipDir
	}
	return err
}

// hasProcfs: /proc lists processes here (Linux).
var hasProcfs = func() bool { _, err := os.Stat("/proc/self/stat"); return err == nil }()

// ProcAlive: pid is a process that has not exited. A zombie (Z) has, and
// so has one in its reap (X, x: shown for an instant). With /proc, an entry
// that cannot be read is a process gone: kill(pid, 0) can still succeed for
// a pid in the middle of its reap.
func ProcAlive(pid int) bool {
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
