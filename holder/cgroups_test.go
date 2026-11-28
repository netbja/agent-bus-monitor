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
	uncapped  string          // every agent's Uncapped
	limitsWhy string          // Limits' why
}

func (f *fakeTree) Agent(name, mem, swap string) (cgroot.AgentCgroup, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.asked = append(f.asked, name+" "+mem+" "+swap)
	if f.fail[name] {
		return cgroot.AgentCgroup{FD: -1}, errors.New("mkdir: permission denied")
	}
	dir := filepath.Join(f.dir, name)
	if err := os.MkdirAll(filepath.Join(dir, "client"), 0o755); err != nil {
		return cgroot.AgentCgroup{FD: -1}, err
	}
	fd, err := syscall.Open(filepath.Join(dir, "client"), syscall.O_RDONLY|syscall.O_DIRECTORY|syscall.O_CLOEXEC, 0)
	if err != nil {
		return cgroot.AgentCgroup{FD: -1}, err
	}
	return cgroot.AgentCgroup{FD: fd, Dir: dir, Uncapped: f.uncapped}, nil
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

// A cgroup that cannot be made refuses the start: the pane would be born
// in holder/self otherwise (§12.6, r4). The number is not taken.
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
	if r.Term != nil || !strings.Contains(msg, "never in holder/self") || !strings.Contains(msg, "permission denied") {
		t.Fatalf("reply %+v %v", r, err)
	}
	if len(*fds) != 0 {
		t.Fatalf("a clone tried: %v", *fds)
	}
	if lr, _ := cl.Call(List{}); len(lr.Terms) != 0 {
		t.Fatalf("terminals %+v", lr.Terms)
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
	// A limit that could not be worked out: said too.
	f.mu.Lock()
	f.uncapped, f.limitsWhy = "", "limits.agent_memory_max 30%: the RAM is unknown"
	f.mu.Unlock()
	e2 := startRole(t, cl, "echoer")
	waitScreen(t, cl, e2.ID, "hello "+e2.ID)
	f.mu.Lock()
	text = log.String()
	f.mu.Unlock()
	if !strings.Contains(text, "terminal "+e2.ID+": no cap B: limits.agent_memory_max 30%: the RAM is unknown") {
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
