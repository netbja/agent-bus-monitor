package holder

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/netbja/agent-bus-monitor/cgroot"
)

// resource-limits §12.6, step 4d-1 (spec
// docs/superpowers/specs/2026-11-25-agent-resource-limits-design.md): a
// delegated holder starts each pane in its own holder/agents/<name> cgroup,
// cap B, by CLONE_INTO_CGROUP; never in holder/self; a cgroup it cannot
// make refuses the start; at the terminal's end what is left in it is
// killed and its cgroups removed. A holder whose tree cannot be set up
// runs as before (scopes).

// fakeTree stands for the holder's tree: each agent a real temp dir (an fd
// to open), with what was asked recorded.
type fakeTree struct {
	mu        sync.Mutex
	dir       string
	asked     []string // name mem swap
	removed   []string
	killed    []string
	fail      map[string]bool // name: the cgroup cannot be made
	failCap   map[string]bool // name: the cgroup cannot be made with a cap, uncapped it can
	slowKill  time.Duration   // each Kill takes this long
	uncapped  string          // every agent's Uncapped
	limitsWhy string          // Limits' why
	note      string          // every agent's Note
}

func (f *fakeTree) Agent(name, mem, swap string) (cgroot.AgentCgroup, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.asked = append(f.asked, name+" "+mem+" "+swap)
	if f.fail[name] {
		return cgroot.AgentCgroup{FD: -1}, errors.New("mkdir: permission denied")
	}
	if f.failCap[name] && (mem != "" || swap != "") {
		return cgroot.AgentCgroup{FD: -1}, errors.New("memory.max: device or resource busy")
	}
	dir := filepath.Join(f.dir, name)
	if err := os.MkdirAll(filepath.Join(dir, "client"), 0o755); err != nil {
		return cgroot.AgentCgroup{FD: -1}, err
	}
	fd, err := syscall.Open(filepath.Join(dir, "client"), syscall.O_RDONLY|syscall.O_DIRECTORY|syscall.O_CLOEXEC, 0)
	if err != nil {
		return cgroot.AgentCgroup{FD: -1}, err
	}
	return cgroot.AgentCgroup{FD: fd, Dir: dir, Uncapped: f.uncapped, Note: f.note}, nil
}

func (f *fakeTree) Remove(dir string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.removed = append(f.removed, dir)
	return nil
}

func (f *fakeTree) snapshot() (asked, removed, killed []string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.asked), slices.Clone(f.removed), slices.Clone(f.killed)
}

// withCgroups is a holder config with the fake tree; the clone into the
// cgroup is recorded (a temp dir is no cgroup), the pane started as without.
func withCgroups(t *testing.T, f *fakeTree, log *bytes.Buffer, setupErr error) (func(*Config), *[]int) {
	t.Helper()
	f.dir = t.TempDir()
	var mu sync.Mutex
	fds := &[]int{}
	old := cgroupAttr
	cgroupAttr = func(fd int) *syscall.SysProcAttr {
		mu.Lock()
		*fds = append(*fds, fd)
		mu.Unlock()
		return &syscall.SysProcAttr{Setsid: true, Setctty: true}
	}
	t.Cleanup(func() { cgroupAttr = old })
	return func(c *Config) {
		c.Cgroups = &Cgroups{
			Setup: func() (CgroupTree, error) {
				if setupErr != nil {
					return nil, setupErr
				}
				return f, nil
			},
			Limits: func() (string, string, string) { return "1073741824", "0", f.limitsWhy },
			Kill: func(dir string) error {
				time.Sleep(f.slowKill)
				f.mu.Lock()
				defer f.mu.Unlock()
				f.killed = append(f.killed, dir)
				return nil
			},
			Log: &lockedWriter{mu: &f.mu, w: log},
		}
	}, fds
}

func cgroupOf(s *Server, id string) string {
	t, ok := s.term(id)
	if !ok {
		return "?"
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.cgroup
}

// Each pane in its own agent cgroup, cap B from the limits, cloned into its
// client leaf; the scope launch is not used, even when scopes are set.
func TestDelegatedLaunch(t *testing.T) {
	f, sc := &fakeTree{}, &fakeScopes{}
	var log bytes.Buffer
	set, fds := withCgroups(t, f, &log, nil)
	s, sock := newTestHolderWith(t, func(c *Config) { set(c); c.Scopes = sc.scopes(t) })
	cl := dial(t, sock)
	e := startRole(t, cl, "echoer")
	waitScreen(t, cl, e.ID, "hello "+e.ID)
	asked, _, _ := f.snapshot()
	if !slices.Equal(asked, []string{"demo.echoer." + e.ID + " 1073741824 0"}) {
		t.Fatalf("asked %q", asked)
	}
	if got := cgroupOf(s, e.ID); got != filepath.Join(f.dir, "demo.echoer."+e.ID) {
		t.Fatalf("the terminal's cgroup %q", got)
	}
	if len(*fds) != 1 || (*fds)[0] < 0 {
		t.Fatalf("the clone's cgroup fds %v", *fds)
	}
	if b, _ := os.ReadFile(sc.rec); len(b) != 0 {
		t.Fatalf("a scope launch in a delegated holder: %q", b)
	}
	if got := scopeOf(s, e.ID); got != "" {
		t.Fatalf("a scope %q in a delegated holder", got)
	}
}

// Its cgroup with cap B cannot be made: its own named cgroup again,
// uncapped (§12.6; reviewer-codex on 4d-1), said, and killed and removed at
// its end like any other.
func TestDelegatedLaunchUncappedRetry(t *testing.T) {
	f := &fakeTree{failCap: map[string]bool{"demo.exiter.t1": true}}
	var log bytes.Buffer
	set, fds := withCgroups(t, f, &log, nil)
	s, sock := newTestHolderWith(t, set)
	cl := dial(t, sock)
	e := startRole(t, cl, "exiter")
	dir := filepath.Join(f.dir, "demo.exiter."+e.ID)
	if len(*fds) != 1 || (*fds)[0] < 0 {
		t.Fatalf("clones %v", *fds)
	}
	asked, _, _ := f.snapshot()
	if !slices.Equal(asked, []string{"demo.exiter.t1 1073741824 0", "demo.exiter.t1  "}) {
		t.Fatalf("asked %q", asked)
	}
	f.mu.Lock()
	text := log.String()
	f.mu.Unlock()
	if !strings.Contains(text, "terminal "+e.ID+": no cap B: its cgroup with cap B (memory.max: device or resource busy): uncapped") {
		t.Fatalf("log %q", text)
	}
	s.Shutdown() // the exiter's end is waited for
	if _, removed, killed := f.snapshot(); !slices.Equal(removed, []string{dir}) || !slices.Equal(killed, []string{dir}) {
		t.Fatalf("the uncapped cgroup not ended as its own: killed %q removed %q", killed, removed)
	}
}

// No cgroup of its own, capped or not: the start is refused, never in
// holder/self; the number is not taken.
func TestDelegatedLaunchRefusedWithoutACgroup(t *testing.T) {
	f := &fakeTree{fail: map[string]bool{"demo.echoer.t1": true}}
	var log bytes.Buffer
	set, fds := withCgroups(t, f, &log, nil)
	_, sock := newTestHolderWith(t, set)
	cl := dial(t, sock)
	r, err := cl.Call(Start{Role: "echoer", Cols: 100, Rows: 30})
	msg := r.Error
	if err != nil {
		msg = err.Error()
	}
	if r.Term != nil || !strings.Contains(msg, "never in holder/self") || !strings.Contains(msg, "uncapped: mkdir: permission denied") {
		t.Fatalf("reply %+v %v", r, err)
	}
	if asked, _, _ := f.snapshot(); len(asked) != 2 || len(*fds) != 0 {
		t.Fatalf("asked %q, clones %v", asked, *fds)
	}
	if lr, _ := cl.Call(List{}); len(lr.Terms) != 0 {
		t.Fatalf("terminals %+v", lr.Terms)
	}
}

// Shutdown waits for every cgroup end, with no scopes set (reviewer-codex
// on 4d-1).
func TestDelegatedShutdownWaitsForTheEnds(t *testing.T) {
	f := &fakeTree{slowKill: 300 * time.Millisecond}
	var log bytes.Buffer
	set, _ := withCgroups(t, f, &log, nil)
	s, sock := newTestHolderWith(t, set)
	cl := dial(t, sock)
	e := startRole(t, cl, "echoer")
	waitScreen(t, cl, e.ID, "hello "+e.ID)
	s.Shutdown()
	if _, removed, _ := f.snapshot(); !slices.Equal(removed, []string{filepath.Join(f.dir, "demo.echoer."+e.ID)}) {
		t.Fatalf("Shutdown returned before the end: removed %q", removed)
	}
}

// Cap B not set (the tree says why): the pane starts in its own uncapped
// leaf, and the holder says it.
func TestDelegatedLaunchUncapped(t *testing.T) {
	f := &fakeTree{uncapped: "memory.max: invalid argument"}
	var log bytes.Buffer
	set, _ := withCgroups(t, f, &log, nil)
	_, sock := newTestHolderWith(t, set)
	cl := dial(t, sock)
	e := startRole(t, cl, "echoer")
	waitScreen(t, cl, e.ID, "hello "+e.ID)
	f.mu.Lock()
	text := log.String()
	f.mu.Unlock()
	if !strings.Contains(text, "terminal "+e.ID+": no cap B: memory.max: invalid argument") {
		t.Fatalf("log %q", text)
	}
	// A limit that could not be worked out, and a note of the tree: said too.
	f.mu.Lock()
	f.uncapped, f.limitsWhy, f.note = "", "limits.agent_memory_max 30%: the RAM is unknown", "its children's controllers: permission denied"
	f.mu.Unlock()
	e2 := startRole(t, cl, "echoer")
	waitScreen(t, cl, e2.ID, "hello "+e2.ID)
	f.mu.Lock()
	text = log.String()
	f.mu.Unlock()
	if !strings.Contains(text, "terminal "+e2.ID+": no cap B: limits.agent_memory_max 30%: the RAM is unknown") ||
		!strings.Contains(text, "terminal "+e2.ID+": its children's controllers: permission denied") {
		t.Fatalf("log %q", text)
	}
}

// At a terminal's end what is left in its cgroup is killed, then the
// cgroups go.
func TestDelegatedTerminalEnd(t *testing.T) {
	f := &fakeTree{}
	var log bytes.Buffer
	set, _ := withCgroups(t, f, &log, nil)
	_, sock := newTestHolderWith(t, set)
	cl := dial(t, sock)
	e := startRole(t, cl, "exiter")
	dir := filepath.Join(f.dir, "demo.exiter."+e.ID)
	for deadline := time.Now().Add(10 * time.Second); time.Now().Before(deadline); time.Sleep(20 * time.Millisecond) {
		if _, removed, killed := f.snapshot(); slices.Contains(removed, dir) {
			if !slices.Equal(killed, []string{dir}) {
				t.Fatalf("removed without its kill first: killed %q", killed)
			}
			return
		}
	}
	_, removed, killed := f.snapshot()
	t.Fatalf("never removed: removed %q killed %q", removed, killed)
}

// A tree that cannot be set up (not delegated): the holder runs as before,
// through its scopes, and says why once.
func TestDelegatedSetupFailsFallsBackToScopes(t *testing.T) {
	f, sc := &fakeTree{}, &fakeScopes{}
	var log bytes.Buffer
	set, fds := withCgroups(t, f, &log, errors.New("memory not delegated"))
	s, sock := newTestHolderWith(t, func(c *Config) { set(c); c.Scopes = sc.scopes(t) })
	cl := dial(t, sock)
	e := startRole(t, cl, "echoer")
	waitScreen(t, cl, e.ID, "hello "+e.ID)
	if got := scopeOf(s, e.ID); got != unitOf("echoer", e.ID) {
		t.Fatalf("no scope after a failed setup: %q", got)
	}
	if asked, _, _ := f.snapshot(); len(asked) != 0 || len(*fds) != 0 {
		t.Fatalf("the tree used after a failed setup: %q %v", asked, *fds)
	}
	f.mu.Lock()
	text := log.String()
	f.mu.Unlock()
	if !strings.Contains(text, "not a delegated holder (memory not delegated)") {
		t.Fatalf("log %q", text)
	}
}
