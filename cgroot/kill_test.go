package cgroot

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

// A whole cgroup's kill (code-intel §5, resource-limits §6), on fake trees.
// Moved from codeintel with KillAll (resource-limits step 4c).

func sleeper(t *testing.T) int {
	t.Helper()
	c := exec.Command("sleep", "1000")
	c.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	if err := c.Start(); err != nil {
		t.Fatal(err)
	}
	go c.Wait()
	t.Cleanup(func() { c.Process.Kill() })
	return c.Process.Pid
}

// fakeCgroup is a cgroup directory as a fake tree: the given files, procs
// listing pids. A fake kernel acts on nothing written, so a pid listed is
// killed only by a signal to it.
func fakeCgroup(t *testing.T, files map[string]string, pids ...int) string {
	t.Helper()
	dir := t.TempDir()
	for f, v := range files {
		os.WriteFile(filepath.Join(dir, f), []byte(v), 0o644)
	}
	var l []string
	for _, p := range pids {
		l = append(l, strconv.Itoa(p))
	}
	os.WriteFile(filepath.Join(dir, "cgroup.procs"), []byte(strings.Join(l, "\n")), 0o644)
	return dir
}

func deadWithin(pids []int, d time.Duration) bool {
	for deadline := time.Now().Add(d); time.Now().Before(deadline); time.Sleep(20 * time.Millisecond) {
		all := true
		for _, p := range pids {
			if ProcAlive(p) {
				all = false
			}
		}
		if all {
			return true
		}
	}
	return false
}

func shortWaits(t *testing.T) {
	fw, ew := FreezeWait, EmptyWait
	FreezeWait, EmptyWait = 100*time.Millisecond, 200*time.Millisecond
	t.Cleanup(func() { FreezeWait, EmptyWait = fw, ew })
}

// KillAll on fake trees, its method returned only once nothing listed
// is alive (reviewer-codex):
//   - cgroup.kill written, the cgroup empty: KillCgroup;
//   - cgroup.kill written, a listed process still alive (the kernel did not
//     act): freeze-and-kill takes over and kills it;
//   - cgroup.kill not writable: freeze-and-kill;
//   - freeze never confirmed (frozen 0, or cgroup.events unreadable):
//     nothing signalled, an error, thawed;
//   - neither file: KillNone, an error.
func TestKillAll(t *testing.T) {
	shortWaits(t)
	frozen := map[string]string{"cgroup.freeze": "0", "cgroup.events": "populated 1\nfrozen 1\n"}
	with := func(m map[string]string, k, v string) map[string]string {
		out := map[string]string{k: v}
		for a, b := range m {
			out[a] = b
		}
		return out
	}

	empty := fakeCgroup(t, map[string]string{"cgroup.kill": ""})
	if m, err := KillAll(empty); err != nil || m != KillCgroup {
		t.Fatalf("empty after cgroup.kill: %s %v", m, err)
	}
	if b, _ := os.ReadFile(filepath.Join(empty, "cgroup.kill")); string(b) != "1" {
		t.Fatalf("cgroup.kill: %q", b)
	}

	p := sleeper(t)
	ignored := fakeCgroup(t, with(frozen, "cgroup.kill", ""), p)
	if m, err := KillAll(ignored); err != nil || m != KillFreeze || ProcAlive(p) {
		t.Fatalf("cgroup.kill not acted on: %s %v alive=%v", m, err, ProcAlive(p))
	}

	p = sleeper(t)
	ro := fakeCgroup(t, frozen, p)
	os.Mkdir(filepath.Join(ro, "cgroup.kill"), 0o755) // exists, cannot be written
	if m, err := KillAll(ro); err != nil || m != KillFreeze || ProcAlive(p) {
		t.Fatalf("cgroup.kill not writable: %s %v", m, err)
	}

	p, q := sleeper(t), sleeper(t)
	fz := fakeCgroup(t, frozen, p, q)
	if m, err := KillAll(fz); err != nil || m != KillFreeze || !deadWithin([]int{p, q}, time.Second) {
		t.Fatalf("freeze-and-kill: %s %v", m, err)
	}
	if b, _ := os.ReadFile(filepath.Join(fz, "cgroup.freeze")); string(b) != "0" {
		t.Fatalf("not thawed: %q", b)
	}

	for name, files := range map[string]map[string]string{
		"frozen 0":          {"cgroup.freeze": "0", "cgroup.events": "populated 1\nfrozen 0\n"},
		"events unreadable": {"cgroup.freeze": "0"},
	} {
		p := sleeper(t)
		dir := fakeCgroup(t, files, p)
		m, err := KillAll(dir)
		if err == nil || m != KillFreeze || !strings.Contains(err.Error(), "not frozen") {
			t.Errorf("%s: %s %v", name, m, err)
		}
		if !ProcAlive(p) {
			t.Errorf("%s: a pid signalled before the freeze was confirmed", name)
		}
		if b, _ := os.ReadFile(filepath.Join(dir, "cgroup.freeze")); string(b) != "0" {
			t.Errorf("%s: not thawed: %q", name, b)
		}
	}

	p = sleeper(t)
	stuck := fakeCgroup(t, map[string]string{"cgroup.kill": ""}, p)
	if m, err := KillAll(stuck); err == nil || m != KillCgroup || !strings.Contains(err.Error(), "still alive") {
		t.Fatalf("cgroup.kill only, not acted on: %s %v", m, err)
	}

	if m, err := KillAll(t.TempDir()); err == nil || m != KillNone {
		t.Fatalf("neither file: %s %v", m, err)
	}
}

// A nested cgroup that vanishes mid-walk is empty, never a failed wait; the
// whole cgroup gone is empty too (the follow-up of step 4c).
func TestWaitAcrossAVanishingCgroup(t *testing.T) {
	gone := fmt.Errorf("lstat: %w", os.ErrNotExist)
	if err := walkGone("/cg/a/cmd-1", "/cg/a", gone); err != filepath.SkipDir {
		t.Fatalf("a nested cgroup gone: %v", err)
	}
	if err := walkGone("/cg/a", "/cg/a", gone); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("the root gone: %v", err)
	}
	other := errors.New("permission denied")
	if err := walkGone("/cg/a/cmd-1", "/cg/a", other); err != other {
		t.Fatalf("another error: %v", err)
	}
	if err := waitEmpty(filepath.Join(t.TempDir(), "gone")); err != nil {
		t.Fatalf("waiting on a cgroup already gone: %v", err)
	}
}
