package codeintel

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/netbja/agent-bus-monitor/cgroot"
)

const gib = int64(1) << 30

// fakeRoot is an agent's cgroup root in a temporary directory: Child makes
// the directory and records the limits cgroot writes there (kept aside, so
// the directory empties as a real cgroup's does).
type fakeRoot struct {
	mode cgroot.Mode
	kill cgroot.KillMethod
	dir  string
	max  uint64
	why  string

	mu     sync.Mutex
	limits map[string]map[string]string // by child name
}

func (r *fakeRoot) Mode() cgroot.Mode       { return r.mode }
func (r *fakeRoot) Delegated() bool         { return r.mode != cgroot.ModeSoft }
func (r *fakeRoot) Kill() cgroot.KillMethod { return r.kill }
func (r *fakeRoot) Path() string            { return r.dir }
func (r *fakeRoot) Reason() string          { return r.why }
func (r *fakeRoot) Usage() (uint64, uint64, uint64, error) {
	return 0, r.max, 0, nil
}
func (r *fakeRoot) Child(name, mem, high, swap string) (int, string, error) {
	if r.mode == cgroot.ModeSoft {
		return -1, "", errors.New("soft")
	}
	p := filepath.Join(r.dir, name)
	if err := os.Mkdir(p, 0o755); err != nil {
		return -1, "", err
	}
	r.mu.Lock()
	if r.limits == nil {
		r.limits = map[string]map[string]string{}
	}
	r.limits[name] = map[string]string{"memory.max": mem, "memory.high": high, "memory.swap.max": swap}
	r.mu.Unlock()
	fd, err := syscall.Open(p, syscall.O_RDONLY|syscall.O_DIRECTORY|syscall.O_CLOEXEC, 0)
	return fd, p, err
}

func hardRoot(t *testing.T) *fakeRoot {
	return &fakeRoot{mode: cgroot.ModeScope, kill: cgroot.KillCgroup, dir: t.TempDir()}
}

func softRoot() *fakeRoot {
	return &fakeRoot{mode: cgroot.ModeSoft, kill: cgroot.KillNone, why: "no cgroups on darwin"}
}

// rssTable is TreeRSS by hand: the client's tree, and every backend's.
type rssTable struct {
	mu              sync.Mutex
	client, backend int64
}

func (r *rssTable) set(client, backend int64) {
	r.mu.Lock()
	r.client, r.backend = client, backend
	r.mu.Unlock()
}

func (r *rssTable) read(pid int) (int64, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if pid == os.Getpid() {
		return r.client, nil
	}
	return r.backend, nil
}

// guarded is fakePool with m as its guard (the test process the client),
// and each start's cgroup and environment recorded.
type started struct {
	mu      sync.Mutex
	cgroups []string
	envs    [][]string
}

func guarded(t *testing.T, m *Memory) (*Pool, string, *started) {
	t.Helper()
	p, calls := fakePool(t, refsTools)
	m.Client = os.Getpid()
	p.Memory, p.Max = m, 5
	cmd, st := p.Command, &started{}
	p.Command = func(s Server, w Worktree, env []string, cgroup string) (*exec.Cmd, error) {
		st.mu.Lock()
		st.cgroups, st.envs = append(st.cgroups, cgroup), append(st.envs, env)
		st.mu.Unlock()
		return cmd(s, w, env, "") // the fake root's directory is no cgroup
	}
	return p, calls, st
}

func refused(t *testing.T, res result, want string) {
	t.Helper()
	if !res.IsError || len(res.Content) == 0 || !strings.Contains(res.Content[0].Text, want) {
		t.Fatalf("want a refusal with %q, got %+v", want, res)
	}
}

var refsArgs = map[string]any{"path": "x", "line": 1, "column": 1}

// §6: no guard, no backend.
func TestMemoryNoGuard(t *testing.T) {
	p, calls := fakePool(t, refsTools)
	p.Memory = nil
	refused(t, p.Call(context.Background(), goTree(t), "references", refsArgs), "no memory guard")
	if len(callsOf(t, calls)) != 0 || len(p.Running()) != 0 {
		t.Fatal("a backend started")
	}
}

// §6 soft bound, gated: in soft mode no backend starts unless
// code_intel.soft_memory_ok; a delegated root without cgroup.kill or
// cgroup.freeze is soft too, its reason named.
func TestMemorySoftGate(t *testing.T) {
	noKill := hardRoot(t)
	noKill.kill = cgroot.KillNone
	for name, root := range map[string]*fakeRoot{"soft": softRoot(), "no kill": noKill} {
		t.Run(name, func(t *testing.T) {
			p, calls, _ := guarded(t, &Memory{Root: root, Cap: 100 * gib, TreeRSS: (&rssTable{}).read})
			res := p.Call(context.Background(), goTree(t), "references", refsArgs)
			refused(t, res, "code-intel has no hard memory bound here (mode soft): set code_intel.soft_memory_ok, or use grep")
			if len(callsOf(t, calls)) != 0 || len(p.Running()) != 0 {
				t.Fatal("a backend started")
			}
		})
	}
	if _, why := (&Memory{Root: noKill}).hard(); !strings.Contains(why, "neither cgroup.kill nor cgroup.freeze") {
		t.Errorf("reason %q", why)
	}
	p, _, st := guarded(t, &Memory{Root: softRoot(), SoftOK: true, Cap: 100 * gib, Budget: 3 * gib, TreeRSS: (&rssTable{}).read})
	answered(t, p.Call(context.Background(), goTree(t), "references", refsArgs))
	if st.cgroups[0] != "" || !slices.Contains(st.envs[0], "GOMEMLIMIT=3221225472") || !slices.Contains(st.envs[0], "NODE_OPTIONS=--max-old-space-size=3072") {
		t.Errorf("soft start: cgroup %q env %q", st.cgroups[0], st.envs[0])
	}
}

// §6: a backend starts only when usage + reserved + budget ≤ cap, each
// running backend's budget less its own use reserved; a refusal starts
// nothing and says the figures.
func TestMemoryCapReached(t *testing.T) {
	rss := &rssTable{}
	p, calls, _ := guarded(t, &Memory{Root: softRoot(), SoftOK: true, Cap: 10 * gib, Budget: 2 * gib, TreeRSS: rss.read})
	ctx := context.Background()
	a, b, c := goTree(t), goTree(t), goTree(t)
	rss.set(5*gib, 0)
	rss.set(8*gib, 0)
	answered(t, p.Call(ctx, a, "references", refsArgs)) // 8 + 0 + 2 = 10: at the cap, started
	p.Close()
	p, calls, _ = guarded(t, &Memory{Root: softRoot(), SoftOK: true, Cap: 10 * gib, Budget: 2 * gib, TreeRSS: rss.read})
	rss.set(5*gib, 0)
	answered(t, p.Call(ctx, a, "references", refsArgs)) // 5 + 0 + 2 ≤ 10
	rss.set(6*gib, 1*gib)
	answered(t, p.Call(ctx, b, "references", refsArgs)) // 6 + 1 + 2 ≤ 10
	rss.set(7*gib, 1*gib)
	res := p.Call(ctx, c, "references", refsArgs) // 7 + 2 + 2 > 10
	if want := "memory cap reached (9.0G + 2.0G > 10.0G): code-intel unavailable, use grep"; !res.IsError || len(res.Content) != 1 || res.Content[0].Text != want {
		t.Fatalf("want exactly %q, got %+v", want, res) // said as is, never wrapped
	}
	if got := p.Running(); !slices.Equal(got, sorted(a.Path, b.Path)) || len(callsOf(t, calls)) != 2 {
		t.Fatalf("running %v, calls %v", got, callsOf(t, calls))
	}
	answered(t, p.Call(ctx, a, "references", refsArgs)) // a running backend needs no room
	rss.set(9*gib, 3*gib)                               // above their budget: nothing reserved for them, never less
	refused(t, p.Call(ctx, c, "references", refsArgs), "memory cap reached (9.0G + 2.0G > 10.0G)")
	rss.set(5*gib, 3*gib)
	answered(t, p.Call(ctx, c, "references", refsArgs)) // 5 + 0 + 2 ≤ 10
	if _, err := (&Memory{Root: softRoot(), TreeRSS: func(int) (int64, error) { return 0, errors.New("no /proc") }, Cap: gib}).usage(); err == nil {
		t.Error("an unreadable usage read as 0")
	}
}

// A backend that died idle, not yet swept, reserves nothing.
func TestMemoryDeadBackendReservesNothing(t *testing.T) {
	rss := &rssTable{}
	p, _, _ := guarded(t, &Memory{Root: softRoot(), SoftOK: true, Cap: 10 * gib, Budget: 2 * gib, TreeRSS: rss.read})
	ctx := context.Background()
	a, b := goTree(t), goTree(t)
	pid := answered(t, p.Call(ctx, a, "references", refsArgs)).PID
	syscall.Kill(pid, syscall.SIGKILL)
	p.mu.Lock()
	ba := p.running[a.Path]
	p.mu.Unlock()
	select {
	case <-ba.done:
	case <-time.After(5 * time.Second):
		t.Fatal("the backend's watchdog did not end")
	}
	rss.set(7*gib, 0) // 7 + 2 ≤ 10; with a's budget, 11
	answered(t, p.Call(ctx, b, "references", refsArgs))
}

// An unreadable usage refuses the start.
func TestMemoryUsageUnreadable(t *testing.T) {
	p, calls, _ := guarded(t, &Memory{Root: softRoot(), SoftOK: true, Cap: 10 * gib, TreeRSS: func(int) (int64, error) { return 0, errors.New("no /proc") }})
	refused(t, p.Call(context.Background(), goTree(t), "references", refsArgs), "no /proc")
	if len(callsOf(t, calls)) != 0 {
		t.Fatal("a backend started")
	}
}

// The agent's cap: as given; else the hard root's memory.max (cap B);
// else 30 % of RAM.
func TestMemoryCap(t *testing.T) {
	ram := func() (int64, error) { return 100 * gib, nil }
	h := hardRoot(t)
	h.max = uint64(40 * gib)
	for name, c := range map[string]struct {
		m    Memory
		want int64
	}{
		"given":          {Memory{Root: h, Cap: 7 * gib, RAM: ram}, 7 * gib},
		"cap B":          {Memory{Root: h, RAM: ram}, 40 * gib},
		"unlimited root": {Memory{Root: hardRoot(t), RAM: ram}, 30 * gib},
		"soft":           {Memory{Root: softRoot(), RAM: ram}, 30 * gib},
	} {
		if got, err := c.m.cap(); err != nil || got != c.want {
			t.Errorf("%s: %d %v, want %d", name, got, err, c.want)
		}
	}
	if b := (&Memory{}).budget(); b != DefaultBackendMemory || DefaultBackendMemory != 2*gib {
		t.Errorf("default budget %d", b)
	}
}

// §6 hard modes: each backend in its own ci-<n> under the agent's root,
// memory.max = budget, memory.high = 90 %, no swap; an existing ci-<n> is
// never reused; the directory goes once the backend ends. No soft limits
// in the environment.
func TestMemoryHardChild(t *testing.T) {
	root := hardRoot(t)
	os.Mkdir(filepath.Join(root.dir, "ci-1"), 0o755) // a former relay's
	p, _, st := guarded(t, &Memory{Root: root, Cap: 100 * gib, Budget: 1 * gib, TreeRSS: (&rssTable{}).read})
	w := goTree(t)
	answered(t, p.Call(context.Background(), w, "references", refsArgs))
	want := filepath.Join(root.dir, "ci-2")
	if st.cgroups[0] != want {
		t.Fatalf("cgroup %q, want %q", st.cgroups[0], want)
	}
	for f, v := range map[string]string{"memory.max": "1073741824", "memory.high": "966367641", "memory.swap.max": "0"} {
		root.mu.Lock()
		got := root.limits["ci-2"][f]
		root.mu.Unlock()
		if got != v {
			t.Errorf("%s = %q, want %q", f, got, v)
		}
	}
	for _, kv := range st.envs[0] {
		if strings.HasPrefix(kv, "GOMEMLIMIT=") || strings.HasPrefix(kv, "NODE_OPTIONS=") {
			t.Errorf("hard mode set %s", kv)
		}
	}
	p.Close()
	if _, err := os.Stat(want); !os.IsNotExist(err) {
		t.Errorf("%s left: %v", want, err)
	}
	if _, err := os.Stat(filepath.Join(root.dir, "ci-1")); err != nil {
		t.Error("another relay's ci-1 removed")
	}

	// A backend that never started leaves no ci-<n>.
	fp, _, _ := guarded(t, &Memory{Root: root, Cap: 100 * gib, TreeRSS: (&rssTable{}).read})
	fp.ci = 2
	fp.Command = func(Server, Worktree, []string, string) (*exec.Cmd, error) { return nil, errors.New("no binary") }
	refused(t, fp.Call(context.Background(), w, "references", refsArgs), "no binary")
	if _, err := os.Stat(filepath.Join(root.dir, "ci-3")); !os.IsNotExist(err) {
		t.Errorf("a failed start left ci-3: %v", err)
	}
}

// §6 soft watch: a backend above its budget is killed at the next watch,
// the agent untouched; later calls to its worktree say so, other worktrees
// still work. In a hard mode the kernel holds the budget: the watch does
// nothing.
func TestMemoryWatch(t *testing.T) {
	rss := &rssTable{}
	p, _, _ := guarded(t, &Memory{Root: softRoot(), SoftOK: true, Cap: 100 * gib, Budget: 2 * gib, TreeRSS: rss.read})
	ctx := context.Background()
	a, b := goTree(t), goTree(t)
	pa := answered(t, p.Call(ctx, a, "references", refsArgs)).PID
	rss.set(gib, 2*gib) // at its budget: kept
	p.WatchMemory()
	if len(p.Running()) != 1 {
		t.Fatal("a backend at its budget killed")
	}
	rss.set(gib, 2*gib+1)
	p.WatchMemory()
	if len(p.Running()) != 0 || !deadWithin([]int{pa}, 2*time.Second) {
		t.Fatal("a backend above its budget lives")
	}
	rss.set(gib, 0)
	refused(t, p.Call(ctx, a, "references", refsArgs), "was killed above its memory budget (2.0G + 1 B, code_intel.backend_memory 2.0G)")
	answered(t, p.Call(ctx, b, "references", refsArgs))

	hp, _, _ := guarded(t, &Memory{Root: hardRoot(t), Cap: 100 * gib, Budget: 2 * gib, TreeRSS: rss.read})
	answered(t, hp.Call(ctx, a, "references", refsArgs))
	rss.set(gib, 5*gib)
	hp.WatchMemory()
	if len(hp.Running()) != 1 {
		t.Fatal("the soft watch ran in a hard mode")
	}
}

// Through the relay: Serve runs the soft watch every WatchEvery.
func TestRelayWatchesMemory(t *testing.T) {
	rss := &rssTable{}
	p, _, _ := guarded(t, &Memory{Root: softRoot(), SoftOK: true, Cap: 100 * gib, Budget: gib, TreeRSS: rss.read})
	w := goTree(t)
	r := relayFor("coder", nil, Trees{Project: "demo", List: []Worktree{w}})
	r.Pool, r.SweepEvery, r.WatchEvery = p, time.Hour, 50*time.Millisecond
	c := serve(t, r)
	text, _ := callText(t, c.call(1, "tools/call", `{"name":"references","arguments":{"path":"`+w.Path+`","line":1,"column":1}}`))
	var got answer
	if err := json.Unmarshal([]byte(text[:strings.Index(text, "\n")]), &got); err != nil || got.PID == 0 {
		t.Fatalf("answer %q", text)
	}
	rss.set(0, 2*gib)
	if !deadWithin([]int{got.PID}, 2*time.Second) {
		t.Fatal("the relay's watch left a backend above its budget")
	}
}

// The tree's RSS: the root and its descendants, each pid once, nothing
// else.
func TestTreeSum(t *testing.T) {
	rows := []procRow{{1, 0, 10}, {2, 1, 20}, {3, 2, 30}, {4, 9, 40}, {5, 3, 50}}
	if got, ok := treeSum(rows, 2); got != 100 || !ok {
		t.Errorf("tree of 2: %d %v", got, ok)
	}
	if got, _ := treeSum(append(rows, procRow{1, 5, 10}), 2); got != 110 { // pid 1 again, under 5: once
		t.Errorf("a cycle: %d", got)
	}
	if got, ok := treeSum(rows, 77); got != 0 || ok {
		t.Errorf("no such pid: %d %v", got, ok)
	}
	if got, ok := treeSum(append(rows, procRow{8, 1, 0}), 8); got != 0 || !ok { // a zombie: listed, nothing resident
		t.Errorf("a zombie: %d %v", got, ok)
	}
}

// A stat line's parent: after the last ')' of the comm, the state, then
// the parent.
func TestStatPPID(t *testing.T) {
	for line, want := range map[string]int{
		"42 (gopls) S 7 42 42 0 -1": 7,
		"42 (a b) R 9 42 42 0 -1":   9,
		"42 (a) b) S 11 42 42 0 -1": 11,
		"42 ((x)) Z 1 42 42 0 -1":   1,
		"42 (gopls S 7":             -1,
		"42 (gopls) S":              -1,
		"42 (gopls) S x 42 42":      -1,
	} {
		got, ok := statPPID(line)
		if want < 0 && ok || want >= 0 && (!ok || got != want) {
			t.Errorf("%q: %d %v, want %d", line, got, ok, want)
		}
	}
}

// ps's lines (macOS), RSS in KiB; a line not three numbers skipped.
func TestParsePS(t *testing.T) {
	got := parsePS("  1     0  100\n 22    1 2048\nPID PPID RSS\n 3 1\n\n")
	want := []procRow{{1, 0, 100 * 1024}, {22, 1, 2048 * 1024}}
	if !slices.Equal(got, want) {
		t.Errorf("%v", got)
	}
}

// The live reader: a child's memory is in its parent's tree.
func TestTreeRSSLive(t *testing.T) {
	c := exec.Command(os.Args[0], "-test.run=^$")
	c.Env = append(os.Environ(), "CI_HELPER=mcp", "CI_MCP_STAY=1")
	stdin, _ := c.StdinPipe()
	if err := c.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { stdin.Close(); c.Process.Kill(); c.Wait() })
	time.Sleep(100 * time.Millisecond)
	self, err := TreeRSS(os.Getpid())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := TreeRSS(1 << 30); err == nil { // past any pid_max
		t.Error("an unlisted pid read")
	}
	// One snapshot: the tree holds this process's own RSS and its child's
	// tree, so the child is found under its parent.
	rows, err := procTable()
	if err != nil {
		t.Fatal(err)
	}
	var own int64
	for _, r := range rows {
		if r.pid == os.Getpid() {
			own = r.rss
		}
	}
	total, _ := treeSum(rows, os.Getpid())
	kid, ok := treeSum(rows, c.Process.Pid)
	if !ok || own <= 0 || kid <= 0 || total < own+kid {
		t.Errorf("tree %d < own %d + child %d (listed %v)", total, own, kid, ok)
	}
	child, err := TreeRSS(c.Process.Pid)
	if err != nil || child <= 0 || self <= child {
		t.Errorf("self %d, child %d, %v", self, child, err)
	}
}
