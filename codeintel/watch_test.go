package codeintel

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"github.com/netbja/agent-bus-monitor/cgroot"
	"github.com/netbja/agent-bus-monitor/dispatch"
)

// The test binary is also the fake backend and the watchdog (CI_HELPER).
func TestMain(m *testing.M) {
	switch os.Getenv("CI_HELPER") {
	case "backend":
		fakeBackend()
	case "watchdog":
		var o struct {
			Parent      int
			ParentStart uint64
			Cgroup      string
			Argv        []string
			Backstop    time.Duration
		}
		if err := json.Unmarshal([]byte(os.Getenv("CI_WATCH")), &o); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(2)
		}
		var env []string // the backend's helper mode in place of the watchdog's
		for _, kv := range os.Environ() {
			if !strings.HasPrefix(kv, "CI_HELPER=") {
				env = append(env, kv)
			}
		}
		env = append(env, "CI_HELPER="+os.Getenv("CI_HELPER_CHILD"))
		code, err := Watch(WatchOpts{Parent: o.Parent, ParentStart: o.ParentStart, Cgroup: o.Cgroup, Argv: o.Argv,
			Backstop: o.Backstop, Env: env, Stdin: os.Stdin, Stdout: os.Stdout, Stderr: os.Stderr})
		if err != nil {
			fmt.Fprintln(os.Stderr, "watch:", err)
			os.Exit(3)
		}
		os.Exit(code)
	}
	os.Exit(m.Run())
}

// fakeBackend forks one child that stays in its group and one that calls
// setsid, writes "<self> <in-group> <setsid>" to CI_PIDS, then waits, or
// exits with CI_EXIT after the write.
func fakeBackend() {
	in := exec.Command("sleep", "1000")
	out := exec.Command("sleep", "1000")
	out.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	if in.Start() != nil || out.Start() != nil {
		os.Exit(4)
	}
	pids := fmt.Sprintf("%d %d %d", os.Getpid(), in.Process.Pid, out.Process.Pid)
	tmp := os.Getenv("CI_PIDS") + ".tmp"
	os.WriteFile(tmp, []byte(pids), 0o644)
	os.Rename(tmp, os.Getenv("CI_PIDS"))
	if c := os.Getenv("CI_EXIT"); c != "" {
		n, _ := strconv.Atoi(c)
		os.Exit(n)
	}
	select {}
}

type world struct {
	t     *testing.T
	pids  string
	relay *exec.Cmd
}

func newWorld(t *testing.T) *world {
	t.Helper()
	relay := exec.Command("sleep", "1000")
	if err := relay.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { relay.Process.Kill(); relay.Wait() })
	return &world{t: t, pids: filepath.Join(t.TempDir(), "pids"), relay: relay}
}

// watchdog starts the watchdog on w's relay with start (0: the relay's
// own), the fake backend as its command.
func (w *world) watchdog(start uint64, cgroup string, env ...string) *exec.Cmd {
	return w.watchdogEvery(start, cgroup, 0, env...)
}

// watchdogEvery is watchdog with its backstop interval (0: the default).
func (w *world) watchdogEvery(start uint64, cgroup string, backstop time.Duration, env ...string) *exec.Cmd {
	w.t.Helper()
	if start == 0 {
		var err error
		if start, err = dispatch.ProcStart(w.relay.Process.Pid); err != nil {
			w.t.Fatal(err)
		}
	}
	spec, _ := json.Marshal(map[string]any{"Parent": w.relay.Process.Pid, "ParentStart": start, "Cgroup": cgroup, "Argv": []string{os.Args[0], "-test.run=^$"}, "Backstop": backstop})
	c := exec.Command(os.Args[0], "-test.run=^$")
	c.Env = append(os.Environ(), "CI_HELPER=watchdog", "CI_WATCH="+string(spec), "CI_PIDS="+w.pids)
	c.Env = append(c.Env, env...)
	c.Stderr = os.Stderr
	if err := c.Start(); err != nil {
		w.t.Fatal(err)
	}
	w.t.Cleanup(func() { c.Process.Kill(); c.Wait() })
	return c
}

// backendPids waits for the fake backend's pids.
func (w *world) backendPids() []int {
	w.t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if b, err := os.ReadFile(w.pids); err == nil {
			var out []int
			for _, f := range strings.Fields(string(b)) {
				n, _ := strconv.Atoi(f)
				out = append(out, n)
			}
			for _, p := range out[1:] {
				pid := p
				w.t.Cleanup(func() { syscall.Kill(pid, syscall.SIGKILL) })
			}
			return out
		}
		time.Sleep(10 * time.Millisecond)
	}
	w.t.Fatal("the fake backend never started")
	return nil
}

func deadWithin(pids []int, d time.Duration) bool {
	deadline := time.Now().Add(d)
	for time.Now().Before(deadline) {
		all := true
		for _, p := range pids {
			if procAlive(p) {
				all = false
			}
		}
		if all {
			return true
		}
		time.Sleep(20 * time.Millisecond)
	}
	return false
}

// The relay SIGKILLed: within 2 s the backend and the child in its group
// are dead, and the watchdog exits. In soft mode the setsid child escapes,
// as §5 states (a hard mode kills it through the cgroup). The backstop is
// an hour, so the OS's exit notice alone ends it; and it does so with the
// relay reaped or left a zombie.
func TestWatchRelayKilled(t *testing.T) {
	for _, reap := range []bool{true, false} {
		t.Run(fmt.Sprintf("reaped=%v", reap), func(t *testing.T) { relayKilled(t, reap) })
	}
}

func relayKilled(t *testing.T, reap bool) {
	w := newWorld(t)
	wd := w.watchdogEvery(0, "", time.Hour, "CI_HELPER_CHILD=backend")
	p := w.backendPids()
	w.relay.Process.Signal(syscall.SIGKILL)
	if reap {
		w.relay.Wait()
	}
	if !deadWithin(p[:2], 2*time.Second) {
		t.Fatalf("backend %d or its child %d alive 2 s after the relay died", p[0], p[1])
	}
	done := make(chan error, 1)
	go func() { done <- wd.Wait() }()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("the watchdog outlived its relay")
	}
	if !procAlive(p[2]) {
		t.Fatal("the setsid child died in soft mode: the test no longer shows the stated escape")
	}
}

// The relay dead before the watchdog could pin it (its pid's start is not
// the one given, as for a recycled pid): no backend is ever started.
func TestWatchRelayAlreadyGone(t *testing.T) {
	w := newWorld(t)
	wd := w.watchdog(1, "", "CI_HELPER_CHILD=backend")
	err := wd.Wait()
	var ee *exec.ExitError
	if !errors.As(err, &ee) || ee.ExitCode() != 3 {
		t.Fatalf("watchdog: %v", err)
	}
	if _, err := os.Stat(w.pids); err == nil {
		t.Fatal("a backend started for a relay already gone")
	}
}

// The backend's own exit ends the watchdog with its code, and what it left
// in its group is killed.
func TestWatchBackendExits(t *testing.T) {
	w := newWorld(t)
	wd := w.watchdog(0, "", "CI_HELPER_CHILD=backend", "CI_EXIT=7")
	p := w.backendPids()
	err := wd.Wait()
	var ee *exec.ExitError
	if !errors.As(err, &ee) || ee.ExitCode() != 7 {
		t.Fatalf("watchdog: %v", err)
	}
	if !deadWithin(p[1:2], 2*time.Second) {
		t.Fatal("the backend's child in its group outlived it")
	}
}

// A SIGTERM to the watchdog ends the backend too.
func TestWatchTerminated(t *testing.T) {
	w := newWorld(t)
	wd := w.watchdog(0, "", "CI_HELPER_CHILD=backend")
	p := w.backendPids()
	wd.Process.Signal(syscall.SIGTERM)
	done := make(chan error, 1)
	go func() { done <- wd.Wait() }()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("the watchdog did not end on SIGTERM")
	}
	if !deadWithin(p[:2], 2*time.Second) {
		t.Fatal("the backend outlived a terminated watchdog")
	}
}

// The backstop alone finds a relay gone when its start time changes (a
// recycled pid) or its pid is listed no more, while the OS gives no exit
// notice; a read that fails otherwise proves nothing.
func TestWatchRelayBackstop(t *testing.T) {
	self, _ := dispatch.ProcStart(os.Getpid())
	for name, after := range map[string]func() (uint64, error){
		"recycled": func() (uint64, error) { return self + 1, nil },
		"unlisted": func() (uint64, error) { return 0, dispatch.ErrNoProcess },
	} {
		var reads atomic.Int32
		startOf := func(int) (uint64, error) {
			if reads.Add(1) == 1 {
				return self, nil // the pin's own read
			}
			return after()
		}
		gone, stop, err := watchRelay(os.Getpid(), self, startOf, 20*time.Millisecond)
		if err != nil {
			t.Fatal(err)
		}
		select {
		case <-gone:
		case <-time.After(2 * time.Second):
			t.Fatalf("%s: the backstop never saw it", name)
		}
		stop()
	}
	failing := func(int) (uint64, error) { return 0, errors.New("read failed") }
	if !relayAlive(os.Getpid(), self, failing) {
		t.Fatal("a failed read counted the relay gone")
	}
	if _, _, err := watchRelay(os.Getpid(), self, failing, time.Hour); err == nil {
		t.Fatal("pinned a relay whose start could not be read")
	}
	gone, stop, err := watchRelay(os.Getpid(), self, dispatch.ProcStart, 20*time.Millisecond)
	if err != nil {
		t.Fatal(err)
	}
	select {
	case <-gone:
		t.Fatal("a live relay counted gone")
	case <-time.After(200 * time.Millisecond):
	}
	stop()
	stop() // twice is harmless
}

func TestParseParent(t *testing.T) {
	if pid, start, err := ParseParent("12:345"); err != nil || pid != 12 || start != 345 {
		t.Fatalf("%d %d %v", pid, start, err)
	}
	for _, s := range []string{"", "12", "12:", ":3", "0:3", "-1:3", "a:3", "12:b", "12:0"} {
		if _, _, err := ParseParent(s); err == nil {
			t.Errorf("%q accepted", s)
		}
	}
}

// sleeper is a live process outside the test's group: only a kill by pid
// reaches it.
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

func shortWaits(t *testing.T) {
	fw, ew := freezeWait, emptyWait
	freezeWait, emptyWait = 100*time.Millisecond, 200*time.Millisecond
	t.Cleanup(func() { freezeWait, emptyWait = fw, ew })
}

// KillCgroup on fake trees, its method returned only once nothing listed
// is alive (reviewer-codex):
//   - cgroup.kill written, the cgroup empty: KillCgroup;
//   - cgroup.kill written, a listed process still alive (the kernel did not
//     act): freeze-and-kill takes over and kills it;
//   - cgroup.kill not writable: freeze-and-kill;
//   - freeze never confirmed (frozen 0, or cgroup.events unreadable):
//     nothing signalled, an error, thawed;
//   - neither file: KillNone, an error.
func TestKillCgroup(t *testing.T) {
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
	if m, err := KillCgroup(empty); err != nil || m != cgroot.KillCgroup {
		t.Fatalf("empty after cgroup.kill: %s %v", m, err)
	}
	if b, _ := os.ReadFile(filepath.Join(empty, "cgroup.kill")); string(b) != "1" {
		t.Fatalf("cgroup.kill: %q", b)
	}

	p := sleeper(t)
	ignored := fakeCgroup(t, with(frozen, "cgroup.kill", ""), p)
	if m, err := KillCgroup(ignored); err != nil || m != cgroot.KillFreeze || procAlive(p) {
		t.Fatalf("cgroup.kill not acted on: %s %v alive=%v", m, err, procAlive(p))
	}

	p = sleeper(t)
	ro := fakeCgroup(t, frozen, p)
	os.Mkdir(filepath.Join(ro, "cgroup.kill"), 0o755) // exists, cannot be written
	if m, err := KillCgroup(ro); err != nil || m != cgroot.KillFreeze || procAlive(p) {
		t.Fatalf("cgroup.kill not writable: %s %v", m, err)
	}

	p, q := sleeper(t), sleeper(t)
	fz := fakeCgroup(t, frozen, p, q)
	if m, err := KillCgroup(fz); err != nil || m != cgroot.KillFreeze || !deadWithin([]int{p, q}, time.Second) {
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
		m, err := KillCgroup(dir)
		if err == nil || m != cgroot.KillFreeze || !strings.Contains(err.Error(), "not frozen") {
			t.Errorf("%s: %s %v", name, m, err)
		}
		if !procAlive(p) {
			t.Errorf("%s: a pid signalled before the freeze was confirmed", name)
		}
		if b, _ := os.ReadFile(filepath.Join(dir, "cgroup.freeze")); string(b) != "0" {
			t.Errorf("%s: not thawed: %q", name, b)
		}
	}

	p = sleeper(t)
	stuck := fakeCgroup(t, map[string]string{"cgroup.kill": ""}, p)
	if m, err := KillCgroup(stuck); err == nil || m != cgroot.KillCgroup || !strings.Contains(err.Error(), "still alive") {
		t.Fatalf("cgroup.kill only, not acted on: %s %v", m, err)
	}

	if m, err := KillCgroup(t.TempDir()); err == nil || m != cgroot.KillNone {
		t.Fatalf("neither file: %s %v", m, err)
	}
}

// A hard mode, live: only inside a delegated agent cgroup with a
// whole-cgroup kill (the holder's scope or its delegated service); here the
// setsid child dies too.
func TestWatchRelayKilledHard(t *testing.T) {
	root, _ := cgroot.Self()
	if root == nil || root.Mode() == cgroot.ModeSoft || root.Kill() == cgroot.KillNone {
		t.Skip("not in a delegated agent cgroup with a whole-cgroup kill: step 2's live check runs it")
	}
	fd, dir, err := root.Child("ci-test-"+strconv.Itoa(os.Getpid()), "", "", "")
	if err != nil {
		t.Skip("no child cgroup here: " + err.Error())
	}
	syscall.Close(fd)
	t.Cleanup(func() { os.Remove(dir) })
	w := newWorld(t)
	w.watchdog(0, dir, "CI_HELPER_CHILD=backend")
	p := w.backendPids()
	w.relay.Process.Signal(syscall.SIGKILL)
	w.relay.Wait()
	if !deadWithin(p, 2*time.Second) {
		t.Fatal("a backend process outlived the relay in a hard mode")
	}
}

// end kills the backend's cgroup when it has one, and its process group in
// any mode.
func TestEnd(t *testing.T) {
	c := exec.Command("sleep", "1000")
	c.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	if err := c.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { c.Process.Kill(); c.Wait() })
	dir := fakeCgroup(t, map[string]string{"cgroup.kill": ""})
	if err := end(c.Process.Pid, dir); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(filepath.Join(dir, "cgroup.kill")); string(b) != "1" {
		t.Fatalf("the cgroup was not killed: %q", b)
	}
	if !deadWithin([]int{c.Process.Pid}, 2*time.Second) {
		t.Fatal("the group was not killed")
	}
}

// A cgroup that could not be emptied is end's error, never a clean end;
// the group is killed anyway; soft mode has nothing to report.
func TestEndReportsACgroupLeft(t *testing.T) {
	shortWaits(t)
	c := exec.Command("sleep", "1000")
	c.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	if err := c.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { c.Process.Kill(); c.Wait() })
	left := sleeper(t)
	dir := fakeCgroup(t, map[string]string{"cgroup.kill": ""}, left)
	err := end(c.Process.Pid, dir)
	if err == nil || !strings.Contains(err.Error(), "was not emptied") {
		t.Fatalf("end: %v", err)
	}
	if !deadWithin([]int{c.Process.Pid}, 2*time.Second) {
		t.Fatal("the group was not killed")
	}
	g := exec.Command("sleep", "1000")
	g.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	if err := g.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { g.Process.Kill(); g.Wait() })
	if err := end(g.Process.Pid, ""); err != nil {
		t.Fatalf("soft: %v", err)
	}
}

// A cgroup left with a live process makes Watch's error, never a clean end
// (reviewer-codex); the backend's own code still comes back.
func TestWatchReportsACgroupLeft(t *testing.T) {
	shortWaits(t)
	orig := spawnAttr
	spawnAttr = func(string) (*syscall.SysProcAttr, func(), error) { return orig("") } // born outside, ended through the fake
	t.Cleanup(func() { spawnAttr = orig })
	self, err := dispatch.ProcStart(os.Getpid())
	if err != nil {
		t.Fatal(err)
	}
	dir := fakeCgroup(t, map[string]string{"cgroup.kill": ""}, sleeper(t))
	code, err := Watch(WatchOpts{Parent: os.Getpid(), ParentStart: self, Cgroup: dir, Argv: []string{"sh", "-c", "exit 4"}, Env: os.Environ()})
	if err == nil || !strings.Contains(err.Error(), "was not emptied") || code != 4 {
		t.Fatalf("%d %v", code, err)
	}
	clean := fakeCgroup(t, map[string]string{"cgroup.kill": ""})
	if code, err := Watch(WatchOpts{Parent: os.Getpid(), ParentStart: self, Cgroup: clean, Argv: []string{"sh", "-c", "exit 4"}, Env: os.Environ()}); err != nil || code != 4 {
		t.Fatalf("emptied: %d %v", code, err)
	}
}

// A listed process that has exited but is not reaped (a zombie) counts as
// gone: the cgroup is empty of live processes.
func TestKillCgroupZombie(t *testing.T) {
	shortWaits(t)
	c := exec.Command("sleep", "1000")
	if err := c.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { c.Wait() })
	c.Process.Kill()
	deadWithin([]int{c.Process.Pid}, time.Second) // a zombie now: not reaped until the cleanup
	if m, err := KillCgroup(fakeCgroup(t, map[string]string{"cgroup.kill": ""}, c.Process.Pid)); err != nil || m != cgroot.KillCgroup {
		t.Fatalf("%s %v", m, err)
	}
}

// A process in a cgroup nested in the backend's (reviewer-codex): listed
// by the subtree walk, so a kill the kernel did not act on is not taken for
// an empty cgroup, and freeze-and-kill reaches it; populated 0 in
// cgroup.events counts the whole subtree empty.
func TestKillCgroupNested(t *testing.T) {
	shortWaits(t)
	nest := func(files map[string]string, pid int) string {
		dir := fakeCgroup(t, files)
		sub := filepath.Join(dir, "inner")
		os.Mkdir(sub, 0o755)
		os.WriteFile(filepath.Join(sub, "cgroup.procs"), []byte(strconv.Itoa(pid)+"\n"), 0o644)
		os.Mkdir(filepath.Join(dir, "not-a-cgroup"), 0o755) // no cgroup.procs: skipped
		return dir
	}
	p := sleeper(t)
	if m, err := KillCgroup(nest(map[string]string{"cgroup.kill": ""}, p)); err == nil || !strings.Contains(err.Error(), "still alive") {
		t.Fatalf("a nested process left: %s %v", m, err)
	}
	if !procAlive(p) {
		t.Fatal("killed without freeze-and-kill")
	}
	if m, err := KillCgroup(nest(map[string]string{"cgroup.kill": "", "cgroup.freeze": "0", "cgroup.events": "frozen 1\n"}, p)); err != nil || m != cgroot.KillFreeze || procAlive(p) {
		t.Fatalf("freeze-and-kill of a nested process: %s %v", m, err)
	}
	q := sleeper(t)
	if m, err := KillCgroup(nest(map[string]string{"cgroup.kill": "", "cgroup.events": "populated 0\nfrozen 0\n"}, q)); err != nil || m != cgroot.KillCgroup {
		t.Fatalf("populated 0: %s %v", m, err)
	}
}
