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
	"testing"
	"time"
)

// code-intel-finish §1, G2: the bench drives a relay over its MCP stdio, as
// an agent would, and reports M1-M6 per worktree. The backend is the fake
// language server; the report's fields are checked against its answers.

// benchWorld is a repository with three commits (the last changing b.go), a
// relay over the fake server listing the worktree and, once made, its
// scratch copy, and the bench's hooks recording what they were asked.
type benchWorld struct {
	t       *testing.T
	g       repo
	w       Worktree
	answers string
	mu      sync.Mutex
	trees   Trees
	relay   *Relay
	// What the hooks saw.
	scratch, removed, checkedOut, rev string
	memPIDs                           []int
}

func newBenchWorld(t *testing.T) *benchWorld {
	t.Helper()
	g := newRepo(t)
	os.WriteFile(filepath.Join(g.dir, "go.mod"), []byte("module a\n"), 0o644)
	os.WriteFile(filepath.Join(g.dir, "a.go"), []byte(fooGo), 0o644)
	os.WriteFile(filepath.Join(g.dir, "b.go"), []byte("package a\n\ntype Thing struct{}\n\nfunc (Thing) Run() {}\n\nfunc lower() {}\n"), 0o644)
	os.WriteFile(filepath.Join(g.dir, "b_test.go"), []byte("package a\n\nfunc TestNot() {}\n"), 0o644)
	g.git("add", ".")
	g.git("commit", "-qm", "two")
	os.WriteFile(filepath.Join(g.dir, "b.go"), []byte("package a\n\ntype Thing struct{}\n\nfunc (Thing) Run() {}\n\nfunc lower() {}\n\n// three\n"), 0o644)
	g.git("commit", "-qam", "three")
	dir := resolve(t, g.dir)
	answers := filepath.Join(t.TempDir(), "answers.json")
	os.WriteFile(answers, []byte("{}"), 0o644)
	p, _ := fakePool(t, "LSPTEST_ANSWERS="+answers)
	p.GitEnv = g.env
	b := &benchWorld{t: t, g: g, answers: answers,
		w: Worktree{Path: dir, Branch: "dev", Head: strings.TrimSpace(g.git("rev-parse", "HEAD"))}}
	b.trees = Trees{Project: "demo", List: []Worktree{b.w}}
	b.relay = &Relay{Project: "demo", Role: "coder", Pool: p,
		Trees: func(context.Context) (Trees, error) { b.mu.Lock(); defer b.mu.Unlock(); return b.trees, nil },
		Stamp: func(ctx context.Context, w Worktree) (Revision, error) { return Stamp(ctx, w, g.env) }}
	return b
}

// locs is n locations in path, one per line from 0.
func locs(path string, n int) string {
	var l []string
	for i := range n {
		l = append(l, lspLoc(path, i%3, 0))
	}
	return "[" + strings.Join(l, ",") + "]"
}

func (b *benchWorld) answer(m map[string]string) {
	b.t.Helper()
	raw := map[string]json.RawMessage{}
	for k, v := range m {
		raw[k] = json.RawMessage(v)
	}
	data, _ := json.Marshal(raw)
	if err := os.WriteFile(b.answers, data, 0o644); err != nil {
		b.t.Fatal(err)
	}
}

func (b *benchWorld) config(calls int) BenchConfig {
	a := filepath.Join(b.w.Path, "a.go")
	b.answer(map[string]string{
		"textDocument/definition":           lspLoc(a, 2, 5),
		"textDocument/references":           locs(a, 205), // past the 200 cap: more
		"textDocument/prepareCallHierarchy": `[{"name":"Foo","kind":12,"uri":"` + fileURI(a) + `","range":` + lspRange(2, 5, 2, 8) + `,"selectionRange":` + lspRange(2, 5, 2, 8) + `}]`,
		"callHierarchy/incomingCalls":       `[]`,
		"textDocument/implementation":       `[]`,
	})
	return BenchConfig{Relay: b.relay, Worktrees: []string{b.w.Path}, Calls: calls, Seed: 7,
		Scratch: func(ctx context.Context, tree string) (string, func() error, error) {
			path := filepath.Join(resolve(b.t, b.t.TempDir()), "scratch")
			b.g.git("worktree", "add", "-q", "--detach", path, "HEAD")
			s := Worktree{Path: path, Head: strings.TrimSpace(b.g.git("rev-parse", "HEAD"))}
			b.mu.Lock()
			b.scratch, b.trees.List = path, append(b.trees.List, s)
			b.mu.Unlock()
			sa, sb := filepath.Join(path, "a.go"), filepath.Join(path, "b.go")
			b.answer(map[string]string{
				"textDocument/definition":    lspLoc(sa, 2, 5),
				"textDocument/prepareRename": lspRange(2, 5, 2, 8),
				"textDocument/rename":        `{"changes":{"` + fileURI(sa) + `":[` + fooEdit + `],"` + fileURI(sb) + `":[]}}`,
			})
			return path, func() error { b.removed = path; b.g.git("worktree", "remove", "--force", path); return nil }, nil
		},
		Checkout: func(ctx context.Context, path, rev string) error {
			b.checkedOut, b.rev = path, rev
			c := b.g
			c.dir = path
			c.git("checkout", "-q", "--detach", rev)
			return nil
		},
		Memory: func(pid int) (BenchMemory, error) {
			b.memPIDs = append(b.memPIDs, pid)
			return BenchMemory{RSS: 100 << 20, Peak: 150 << 20, Source: "test"}, nil
		},
	}
}

// One run on one worktree: M1 a cold symbols call; M2 the memory read on
// the worktree's backend, after the load and at the end; M3 the five tools,
// Calls each, with p50 <= p95; M4 205 locations per references call, the
// 200 shown and every call with more; M5 the rename applied in the scratch
// copy only, its two files; M6 a call after HEAD~1 is checked out in the
// scratch copy; the copy removed. The person's worktree is unchanged.
func TestBenchReport(t *testing.T) {
	b := newBenchWorld(t)
	before := b.g.git("status", "--porcelain")
	rep, err := Bench(context.Background(), b.config(4))
	if err != nil {
		t.Fatal(err)
	}
	if rep.V != 1 || len(rep.Worktrees) != 1 {
		t.Fatalf("report %+v", rep)
	}
	w := rep.Worktrees[0]
	if w.Worktree != b.w.Path || w.Error != "" {
		t.Fatalf("worktree %q error %q", w.Worktree, w.Error)
	}
	if w.ColdStart.MS < 0 || w.ColdStart.Refused {
		t.Errorf("M1 %+v", w.ColdStart)
	}
	if w.Memory.AfterLoad.RSS != 100<<20 || w.Memory.End.Peak != 150<<20 || w.Memory.AfterLoad.Source != "test" || len(b.memPIDs) != 2 || b.memPIDs[0] <= 0 {
		t.Errorf("M2 %+v, pids %v", w.Memory, b.memPIDs)
	}
	tools := []string{"definition", "references", "callers", "implementations", "symbols"}
	for _, tool := range tools {
		s, ok := w.Latency[tool]
		if !ok || s.Calls != 4 || s.P50 > s.P95 || s.Refused != 0 {
			t.Errorf("M3 %s: %+v (refusals: %v)", tool, s, w.Refusals)
		}
	}
	if len(w.Latency) != len(tools) {
		t.Errorf("M3 tools %v", w.Latency)
	}
	if r := w.References; r.Calls != 4 || r.Locations != 4*200 || r.MoreShare != 1 {
		t.Errorf("M4 %+v", r)
	}
	if w.Rename.Refused || w.Rename.Files != 2 || w.Rename.MS < 0 {
		t.Errorf("M5 %+v", w.Rename)
	}
	if got, _ := os.ReadFile(filepath.Join(b.w.Path, "a.go")); string(got) != fooGo {
		t.Errorf("the rename touched the person's worktree: %q", got)
	}
	if b.checkedOut != b.scratch || b.rev != "HEAD~1" || w.AfterCheckout.MS < 0 || w.AfterCheckout.Refused {
		t.Errorf("M6 checkout %q at %q (scratch %q): %+v", b.checkedOut, b.rev, b.scratch, w.AfterCheckout)
	}
	if b.removed != b.scratch || b.scratch == "" {
		t.Errorf("scratch %q removed %q", b.scratch, b.removed)
	}
	if after := b.g.git("status", "--porcelain"); after != before {
		t.Errorf("the person's worktree changed: %q -> %q", before, after)
	}
	if _, err := json.Marshal(rep); err != nil {
		t.Fatal(err)
	}
}

// The symbols drawn are the worktree's exported top-level names, never a
// test file's nor an unexported one, the same for the same seed.
func TestBenchSymbolsDraw(t *testing.T) {
	b := newBenchWorld(t)
	syms, err := exportedSymbols(b.w.Path)
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, s := range syms {
		names = append(names, s.Name+"@"+filepath.Base(s.File))
	}
	slices.Sort(names)
	if want := []string{"Foo@a.go", "Run@b.go", "Thing@b.go"}; !slices.Equal(names, want) {
		t.Fatalf("symbols %v, want %v", names, want)
	}
	for _, s := range syms {
		if s.Name == "Foo" && (s.Line != 3 || s.Column != 6) {
			t.Errorf("Foo at %d:%d, want 3:6", s.Line, s.Column)
		}
	}
	a, c := drawSymbols(syms, 10, 3), drawSymbols(syms, 10, 3)
	if len(a) != 10 || !slices.Equal(a, c) {
		t.Fatalf("draw %v then %v", a, c)
	}
}

// A worktree the relay does not list, or a folder inside a listed one, is
// refused before any call: the bench names whole worktrees.
func TestBenchRefusesAnUnlistedWorktree(t *testing.T) {
	b := newBenchWorld(t)
	sub := filepath.Join(b.w.Path, "sub")
	os.MkdirAll(sub, 0o755)
	for _, path := range []string{resolve(t, t.TempDir()), sub} {
		cfg := b.config(1)
		cfg.Worktrees = []string{path}
		if _, err := Bench(context.Background(), cfg); err == nil || !strings.Contains(err.Error(), "not a worktree") {
			t.Fatalf("%s: err %v", path, err)
		}
	}
	if running := b.relay.Pool.Running(); len(running) != 0 {
		t.Fatalf("a backend started: %v", running)
	}
}

// M2's reader: in a hard mode, the backend's cgroup memory.current and
// memory.peak: its server's cgroup, read from /proc/<pid>/cgroup, never the
// watchdog's (which stays in the client's); in soft mode the
// sum of VmRSS and of VmHWM over the watchdog and its descendants, never a
// process outside the tree.
func TestBenchBackendMemory(t *testing.T) {
	proc, cg := t.TempDir(), t.TempDir()
	put := func(path, s string) {
		os.MkdirAll(filepath.Dir(path), 0o755)
		if err := os.WriteFile(path, []byte(s), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	ps := func(pid, ppid, rssKB, hwmKB int) {
		dir := filepath.Join(proc, itoa(pid))
		put(filepath.Join(dir, "stat"), itoa(pid)+" (a b) S "+itoa(ppid)+" 1 1")
		put(filepath.Join(dir, "status"), "Name:\tx\nVmHWM:\t"+itoa(hwmKB)+" kB\nVmRSS:\t"+itoa(rssKB)+" kB\n")
	}
	ps(10, 1, 1, 2)                                                           // the watchdog
	ps(11, 10, 100, 300)                                                      // gopls
	ps(12, 11, 10, 20)                                                        // its child
	ps(13, 1, 999, 999)                                                       // another process
	put(filepath.Join(proc, "10", "cgroup"), "0::/user.slice/agent/client\n") // the watchdog stays in the client's
	put(filepath.Join(proc, "11", "cgroup"), "0::/user.slice/agent/ci-backend-1\n")
	put(filepath.Join(proc, "12", "cgroup"), "0::/user.slice/agent/ci-backend-1\n")
	put(filepath.Join(cg, "user.slice/agent/client/memory.current"), "1\n")
	put(filepath.Join(cg, "user.slice/agent/client/memory.peak"), "1\n")
	put(filepath.Join(cg, "user.slice/agent/ci-backend-1/memory.current"), "5000\n")
	put(filepath.Join(cg, "user.slice/agent/ci-backend-1/memory.peak"), "9000\n")

	m, err := backendMemory(proc, cg, 10, true)
	if err != nil || m.RSS != 5000 || m.Peak != 9000 || !strings.Contains(m.Source, "ci-backend-1") {
		t.Fatalf("hard: %+v %v", m, err)
	}
	m, err = backendMemory(proc, cg, 10, false)
	if err != nil || m.RSS != 111*1024 || m.Peak != 322*1024 {
		t.Fatalf("soft: %+v %v", m, err)
	}
	if _, err := backendMemory(proc, cg, 99, false); err == nil {
		t.Fatal("an unlisted process was read")
	}
}

// daemonWorld is two worktrees served by one relay over the fake server,
// standing for two forwarders, and a stand-in daemon: a process the test
// starts, found by the hook and placed in the first backend's cgroup.
type daemonWorld struct {
	cfg    DaemonConfig
	daemon *exec.Cmd
	// firstAlive is the pool's running worktrees when the daemon's
	// liveness is first read (the survival check).
	firstAlive *[]string
	second     string
}

func newDaemonWorld(t *testing.T) *daemonWorld {
	t.Helper()
	a, b := newBenchWorld(t), newBenchWorld(t)
	b.relay.Pool = a.relay.Pool // one pool, two worktrees
	trees := Trees{Project: "demo", List: []Worktree{a.w, b.w}}
	a.relay.Trees = func(context.Context) (Trees, error) { return trees, nil }
	a.config(1) // the fake server's answers
	d := &daemonWorld{daemon: exec.Command("sleep", "60"), second: b.w.Path}
	if err := d.daemon.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { d.daemon.Process.Kill(); d.daemon.Wait() })
	reaped := make(chan struct{})
	go func() { d.daemon.Wait(); close(reaped) }()
	cgroupOfTree := func(tree string) string { return "/cg/" + filepath.Base(filepath.Dir(tree)) }
	d.cfg = DaemonConfig{Relay: a.relay, Worktrees: [2]string{a.w.Path, b.w.Path}, Calls: 2, Seed: 1,
		ID: "bench-1", Runtime: t.TempDir(),
		Find: func(id string) (DaemonProc, bool, error) {
			if id != "bench-1" {
				t.Errorf("looked for daemon %q", id)
			}
			return DaemonProc{PID: d.daemon.Process.Pid, PPID: os.Getpid(), Cgroup: cgroupOfTree(a.w.Path)}, true, nil
		},
		Alive: func(pid int) bool {
			if d.firstAlive == nil { // the survival read: the first forwarder already stopped
				running := a.relay.Pool.Running()
				d.firstAlive = &running
			}
			select {
			case <-reaped:
				return false
			default:
				return pid == d.daemon.Process.Pid
			}
		},
		Kill: func(pid int) error { return d.daemon.Process.Kill() },
		Memory: func(pid int) (BenchMemory, error) {
			p := a.relay.Pool
			p.mu.Lock()
			st := p.state()
			p.mu.Unlock()
			for _, be := range st.Backends {
				if be.PID == pid {
					return BenchMemory{RSS: 10, Peak: 20, Source: "test", Cgroup: cgroupOfTree(be.Worktree)}, nil
				}
			}
			return BenchMemory{}, errors.New("no such backend")
		},
		ProcMemory: func(pid int) (BenchMemory, error) { return BenchMemory{RSS: 500, Peak: 700, Source: "proc"}, nil },
		Settle:     10 * time.Millisecond,
	}
	return d
}

// M7: both worktrees served through their forwarders, the daemon found by
// the run's id, its parent and cgroup reported, in the first forwarder's
// cgroup; the first forwarder stopped, the daemon still alive is reported
// as surviving; the daemon killed at the end. Latency covers both trees.
func TestBenchDaemon(t *testing.T) {
	d := newDaemonWorld(t)
	rep, err := BenchDaemon(context.Background(), d.cfg)
	if err != nil {
		t.Fatal(err)
	}
	if rep.Error != "" || len(rep.Forwarders) != 2 || rep.Forwarders[0].RSS != 10 {
		t.Fatalf("report %+v", rep)
	}
	dm := rep.Daemon
	if dm.PID != d.daemon.Process.Pid || dm.Parent != os.Getpid() || dm.Memory.RSS != 500 || !dm.InFirstForwarderCgroup {
		t.Errorf("daemon %+v", dm)
	}
	if !dm.SurvivedFirstStop || !dm.Killed {
		t.Errorf("survived %v killed %v", dm.SurvivedFirstStop, dm.Killed)
	}
	if d.firstAlive == nil || len(*d.firstAlive) != 1 || (*d.firstAlive)[0] != d.second {
		t.Errorf("at the survival read the pool ran %v, want the second forwarder alone", d.firstAlive)
	}
	if running := d.cfg.Relay.Pool.Running(); len(running) != 0 {
		t.Errorf("backends left running: %v", running)
	}
	for _, tool := range benchTools {
		if s := rep.Latency[tool]; s.Calls != 4 {
			t.Errorf("%s: %+v, want 2 calls on each tree", tool, s)
		}
	}
	if rep.Total.RSS != 10+10 { // the daemon is in the first forwarder's cgroup: in its reading already
		t.Errorf("total %+v", rep.Total)
	}
	d = newDaemonWorld(t) // a daemon outside the forwarders' cgroups: counted once, apart
	find := d.cfg.Find
	d.cfg.Find = func(id string) (DaemonProc, bool, error) {
		p, ok, err := find(id)
		p.Cgroup = "/elsewhere"
		return p, ok, err
	}
	if rep, err = BenchDaemon(context.Background(), d.cfg); err != nil || rep.Daemon.InFirstForwarderCgroup || rep.Total.RSS != 10+10+500 || rep.Total.Peak != 20+20+700 {
		t.Errorf("outside: %+v %v", rep, err)
	}
}

// A daemon socket for the run's id already in the runtime folder refuses
// the run before any call: the dialer would remove it. No daemon found is
// said in the report, with nothing killed.
func TestBenchDaemonRefusesAndReports(t *testing.T) {
	d := newDaemonWorld(t)
	os.WriteFile(filepath.Join(d.cfg.Runtime, "gopls-0a1b2c3d-daemon.someone-bench-1"), nil, 0o600)
	if _, err := BenchDaemon(context.Background(), d.cfg); err == nil || !strings.Contains(err.Error(), "exists") {
		t.Fatalf("err %v", err)
	}
	if running := d.cfg.Relay.Pool.Running(); len(running) != 0 {
		t.Fatalf("a backend started: %v", running)
	}
	d = newDaemonWorld(t)
	killed := false
	d.cfg.Find = func(string) (DaemonProc, bool, error) { return DaemonProc{}, false, nil }
	d.cfg.Kill = func(int) error { killed = true; return nil }
	rep, err := BenchDaemon(context.Background(), d.cfg)
	if err != nil || !strings.Contains(rep.Error, "no daemon") || killed {
		t.Fatalf("rep %+v err %v killed %v", rep, err, killed)
	}
}

// The daemon is the gopls whose argv is serve -listen <address ending in
// -<id>>: never the forwarder that names the id with -remote, nor another
// run's daemon; its parent and cgroup are read with it.
func TestFindDaemon(t *testing.T) {
	proc, cg := t.TempDir(), t.TempDir()
	ps := func(pid, ppid int, argv ...string) {
		dir := filepath.Join(proc, itoa(pid))
		os.MkdirAll(dir, 0o755)
		os.WriteFile(filepath.Join(dir, "cmdline"), []byte(strings.Join(argv, "\x00")+"\x00"), 0o644)
		os.WriteFile(filepath.Join(dir, "stat"), []byte(itoa(pid)+" (gopls) S "+itoa(ppid)+" 1"), 0o644)
		os.WriteFile(filepath.Join(dir, "cgroup"), []byte("0::/agents/a/ci-"+itoa(pid)+"\n"), 0o644)
	}
	gopls := "/home/u/.local/share/agentbus/code-intel/1/bin/gopls"
	ps(19, 1, "/bin/sh", "-c", "x", "-listen", "unix;/run/x/y-bench-1")                                        // not gopls
	ps(20, 1, gopls, "-remote=auto;bench-1")                                                                   // the forwarder
	ps(21, 1, gopls, "serve", "-listen", "unix;/run/x/gopls-ab-daemon.me-bench-2", "-listen.timeout", "1m0s")  // another run's
	ps(22, 20, gopls, "serve", "-listen", "unix;/run/x/gopls-ab-daemon.me-bench-1", "-listen.timeout", "1m0s") // ours
	d, ok, err := findDaemon(proc, cg, "bench-1")
	if err != nil || !ok || d.PID != 22 || d.PPID != 20 || d.Cgroup != filepath.Join(cg, "agents/a/ci-22") {
		t.Fatalf("%+v %v %v", d, ok, err)
	}
	if _, ok, _ := findDaemon(proc, cg, "bench-9"); ok {
		t.Fatal("found a daemon of another id")
	}
	if !isDaemonOf([]string{gopls, "serve", "-listen=unix;/r/gopls-ab-daemon.me-bench-1"}, "bench-1") {
		t.Error("-listen=<addr> not read")
	}
}

// M7's liveness: a process is alive while /proc lists it in any state but
// zombie or dead. A daemon whose forwarder was killed is reparented and may
// stay unreaped: kill(pid, 0) still succeeds on a zombie.
func TestProcAlive(t *testing.T) {
	proc := t.TempDir()
	st := func(pid int, state string) {
		os.MkdirAll(filepath.Join(proc, itoa(pid)), 0o755)
		os.WriteFile(filepath.Join(proc, itoa(pid), "stat"), []byte(itoa(pid)+" (go pls) "+state+" 1 1"), 0o644)
	}
	st(30, "S")
	st(31, "Z")
	st(32, "X")
	st(33, "R")
	for pid, want := range map[int]bool{30: true, 31: false, 32: false, 33: true, 34: false} {
		if got := procAlive(proc, pid); got != want {
			t.Errorf("pid %d: alive %v, want %v", pid, got, want)
		}
	}
}
