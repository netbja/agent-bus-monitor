package codeintel

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/netbja/agent-bus-monitor/cgroot"
	"github.com/netbja/agent-bus-monitor/dispatch"
)

// fakePool runs the fake language server (internal/lsptest) under the real
// watchdog, the test process as the relay; calls is the file the server
// logs every message it receives to.
func fakePool(t *testing.T, env ...string) (*Pool, string) {
	t.Helper()
	calls := filepath.Join(t.TempDir(), "calls")
	start, err := dispatch.ProcStart(os.Getpid())
	if err != nil {
		t.Fatal(err)
	}
	p := &Pool{
		Servers: []Server{{Name: "fake", Protocol: ProtocolLSP, Markers: []string{"go.mod"}, Argv: []string{os.Args[0], "-test.run=^$"}}},
		Env:     []string{"PATH=" + os.Getenv("PATH")},
		Memory:  &Memory{Root: &fakeRoot{mode: cgroot.ModeSoft}, SoftOK: true, Cap: 1 << 50, Client: os.Getpid()},
		Command: func(s Server, w Worktree, benv []string, cgroup string) (*exec.Cmd, error) {
			spec, _ := json.Marshal(map[string]any{"Parent": os.Getpid(), "ParentStart": start, "Argv": s.Argv})
			c := exec.Command(os.Args[0], "-test.run=^$")
			c.Env = append(slices.Clone(benv), "CI_HELPER=watchdog", "CI_HELPER_CHILD=lsp", "CI_WATCH="+string(spec), "LSPTEST_LOG="+calls)
			c.Env = append(c.Env, env...)
			c.Stderr = os.Stderr
			return c, nil
		},
	}
	t.Cleanup(p.Close)
	return p, calls
}

// goTree is a worktree directory with go.mod at its root.
func goTree(t *testing.T) Worktree {
	t.Helper()
	dir := resolve(t, t.TempDir())
	touch(t, filepath.Join(dir, "go.mod"))
	return Worktree{Path: dir, Branch: "dev", Head: strings.Repeat("a", 40)}
}

// answer is what the fake server's default workspace/symbol answer says of
// it.
type answer struct {
	PID       int
	Toolchain string
	Dir       string
}

var answerRE = regexp.MustCompile(`pid=(\d+),toolchain=([^,]*),dir=(\S+)`)

func answered(t *testing.T, res result) answer {
	t.Helper()
	if res.IsError || len(res.Content) == 0 {
		t.Fatalf("refused: %+v", res)
	}
	m := answerRE.FindStringSubmatch(res.Content[0].Text)
	if m == nil {
		t.Fatalf("answer %q", res.Content[0].Text)
	}
	pid, _ := strconv.Atoi(m[1])
	return answer{pid, m[2], m[3]}
}

// logged is one message the fake server received.
type logged struct {
	Method  string          `json:"method"`
	Params  json.RawMessage `json:"params"`
	Reply   json.RawMessage `json:"reply"`
	Request string          `json:"request"`
	Result  json.RawMessage `json:"result"`
	Error   json.RawMessage `json:"error"`
}

func logOf(t *testing.T, file string) []logged {
	t.Helper()
	b, _ := os.ReadFile(file)
	whole := string(b[:bytes.LastIndexByte(b, '\n')+1]) // a line still being written waits for the next look
	var out []logged
	for _, l := range strings.Split(whole, "\n") {
		if l == "" {
			continue
		}
		var m logged
		if err := json.Unmarshal([]byte(l), &m); err != nil {
			t.Fatalf("log line %q: %v", l, err)
		}
		out = append(out, m)
	}
	return out
}

// lifecycle is the methods every backend gets whatever the tool.
var lifecycle = []string{"initialize", "initialized", "shutdown", "exit"}

// callsOf is the tool methods the fake server received, in order: the
// lifecycle left out.
func callsOf(t *testing.T, file string) []string {
	t.Helper()
	var out []string
	for _, m := range logOf(t, file) {
		if m.Method != "" && !slices.Contains(lifecycle, m.Method) {
			out = append(out, m.Method)
		}
	}
	return out
}

// at is a call by position on path, line 1 column 1.
func at(path string) Call {
	one := 1
	return Call{File: path, Line: &one, Column: &one}
}

func str(s string) *string { return &s }

// q is a symbols call by query on w.
func q(w Worktree, query string) Call { return Call{File: w.Path, Query: str(query)} }

// A call reaches the server in the worktree, GOTOOLCHAIN=local, as its
// method; the server's own requests and stray messages are answered or
// skipped, never acted on (TestLSPServerRequests has the answers).
func TestPoolCallsTheServer(t *testing.T) {
	p, calls := fakePool(t)
	w := goTree(t)
	ctx := context.Background()
	a := answered(t, p.Call(ctx, w, "symbols", q(w, "Foo")))
	if a.Toolchain != "local" || a.Dir != w.Path {
		t.Errorf("toolchain %q dir %q", a.Toolchain, a.Dir)
	}
	if a := answered(t, p.Call(ctx, w, "symbols", q(w, "ask"))); a.PID == 0 {
		t.Errorf("ask %+v", a)
	}
	if got := callsOf(t, calls); !slices.Equal(got, []string{"workspace/symbol", "workspace/symbol"}) {
		t.Errorf("server calls %v", got)
	}
}

func TestPoolNoMarker(t *testing.T) {
	p, calls := fakePool(t)
	dir := resolve(t, t.TempDir())
	mkdir(t, filepath.Join(dir, "go.mod")) // a directory is no marker
	res := p.Call(context.Background(), Worktree{Path: dir}, "symbols", Call{File: dir, Query: str("Foo")})
	if !res.IsError || !strings.Contains(res.Content[0].Text, "no code-intel backend for this worktree (markers: go.mod)") {
		t.Errorf("%+v", res)
	}
	if len(p.Running()) != 0 || len(callsOf(t, calls)) != 0 {
		t.Error("a backend started")
	}
}

// One backend per worktree, reused; a backend that ended is started again.
func TestPoolReuseAndRestart(t *testing.T) {
	p, _ := fakePool(t)
	w := goTree(t)
	ctx := context.Background()
	first := answered(t, p.Call(ctx, w, "symbols", q(w, "a"))).PID
	if again := answered(t, p.Call(ctx, w, "symbols", q(w, "b"))).PID; again != first {
		t.Errorf("a second backend: %d then %d", first, again)
	}
	if res := p.Call(ctx, w, "symbols", q(w, "die")); !res.IsError || !strings.Contains(res.Content[0].Text, "failed") {
		t.Errorf("a backend that died: %+v", res)
	}
	if !deadWithin([]int{first}, 2*time.Second) {
		t.Fatal("still alive")
	}
	if next := answered(t, p.Call(ctx, w, "symbols", q(w, "Foo"))).PID; next == first {
		t.Error("not restarted")
	}
}

// max_backends: one more stops the least recently used first.
func TestPoolLeastRecentlyUsed(t *testing.T) {
	p, _ := fakePool(t)
	clock := time.Unix(1000, 0)
	p.Now = func() time.Time { clock = clock.Add(time.Second); return clock }
	a, b, c := goTree(t), goTree(t), goTree(t)
	ctx := context.Background()
	pa := answered(t, p.Call(ctx, a, "symbols", q(a, "Foo"))).PID
	pb := answered(t, p.Call(ctx, b, "symbols", q(b, "Foo"))).PID
	answered(t, p.Call(ctx, a, "symbols", q(a, "Foo"))) // a used last: b goes
	pc := answered(t, p.Call(ctx, c, "symbols", q(c, "Foo"))).PID
	if !deadWithin([]int{pb}, 2*time.Second) {
		t.Error("the least recently used still runs")
	}
	if !cgroot.ProcAlive(pa) || !cgroot.ProcAlive(pc) {
		t.Error("a recent backend stopped")
	}
	if got := p.Running(); !slices.Equal(got, sorted(a.Path, c.Path)) {
		t.Errorf("running %v", got)
	}
}

func sorted(s ...string) []string { slices.Sort(s); return s }

// The sweep: a worktree no longer listed, or a backend idle past
// idle_stop, is stopped; unreadable trees stop none for their worktree.
func TestPoolSweep(t *testing.T) {
	p, _ := fakePool(t)
	var mu sync.Mutex
	clock := time.Unix(1000, 0)
	p.Now = func() time.Time { mu.Lock(); defer mu.Unlock(); return clock }
	p.IdleStop = time.Minute
	a, b := goTree(t), goTree(t)
	ctx := context.Background()
	pa := answered(t, p.Call(ctx, a, "symbols", q(a, "Foo"))).PID
	pb := answered(t, p.Call(ctx, b, "symbols", q(b, "Foo"))).PID
	p.Sweep(nil)
	p.Sweep(&Trees{List: []Worktree{a, b}})
	if len(p.Running()) != 2 {
		t.Fatal("a listed, recent backend stopped")
	}
	p.Sweep(&Trees{List: []Worktree{b}})
	if !deadWithin([]int{pa}, 2*time.Second) || !cgroot.ProcAlive(pb) {
		t.Fatal("removed worktree: its backend alive, or the other stopped")
	}
	mu.Lock()
	clock = clock.Add(time.Minute) // exactly idle_stop: kept
	mu.Unlock()
	p.Sweep(nil)
	if !cgroot.ProcAlive(pb) {
		t.Fatal("stopped at idle_stop exactly")
	}
	mu.Lock()
	clock = clock.Add(time.Second)
	mu.Unlock()
	p.Sweep(nil)
	if !deadWithin([]int{pb}, 2*time.Second) || len(p.Running()) != 0 {
		t.Fatal("idle backend alive")
	}
}

// Close stops every backend, and none starts after; a backend deaf to its
// stdin's end too (its watchdog terminated).
func TestPoolClose(t *testing.T) {
	p, calls := fakePool(t, "LSPTEST_STAY=1")
	a, b := goTree(t), goTree(t)
	ctx := context.Background()
	pids := []int{
		answered(t, p.Call(ctx, a, "symbols", q(a, "Foo"))).PID,
		answered(t, p.Call(ctx, b, "symbols", q(b, "Foo"))).PID,
	}
	p.Close()
	if !deadWithin(pids, 2*time.Second) {
		t.Fatal("a backend outlived Close")
	}
	if res := p.Call(ctx, a, "symbols", q(a, "Foo")); !res.IsError || !strings.Contains(res.Content[0].Text, "did not start") {
		t.Errorf("after Close: %+v", res)
	}
	if n := len(callsOf(t, calls)); n != 2 {
		t.Errorf("%d calls", n)
	}
}

// pidIn waits for the pid the fake server wrote.
func pidIn(t *testing.T, file string) int {
	t.Helper()
	for end := time.Now().Add(5 * time.Second); time.Now().Before(end); time.Sleep(10 * time.Millisecond) {
		if b, err := os.ReadFile(file); err == nil {
			var pid int
			fmt.Sscan(string(b), &pid)
			return pid
		}
	}
	t.Fatal("no pid")
	return 0
}

// A backend that never completes initialize is stopped, nothing kept.
func TestPoolStartTimeout(t *testing.T) {
	old := startTimeout
	startTimeout = 300 * time.Millisecond
	t.Cleanup(func() { startTimeout = old })
	pids := filepath.Join(t.TempDir(), "pid")
	p, _ := fakePool(t, "LSPTEST_SILENT=1", "LSPTEST_PIDS="+pids)
	w := goTree(t)
	res := p.Call(context.Background(), w, "symbols", q(w, "Foo"))
	if !res.IsError || !strings.Contains(res.Content[0].Text, "initialize") {
		t.Errorf("%+v", res)
	}
	if len(p.Running()) != 0 {
		t.Error("kept")
	}
	if !deadWithin([]int{pidIn(t, pids)}, 2*time.Second) {
		t.Error("the silent backend still runs")
	}
}

// A call with no answer in time stops its backend.
func TestPoolCallTimeout(t *testing.T) {
	old := callTimeout
	callTimeout = 300 * time.Millisecond
	t.Cleanup(func() { callTimeout = old })
	p, _ := fakePool(t)
	w := goTree(t)
	ctx := context.Background()
	pid := answered(t, p.Call(ctx, w, "symbols", q(w, "Foo"))).PID
	res := p.Call(ctx, w, "symbols", q(w, "hang"))
	if !res.IsError || !strings.Contains(res.Content[0].Text, "no answer") {
		t.Errorf("%+v", res)
	}
	if !deadWithin([]int{pid}, 2*time.Second) || len(p.Running()) != 0 {
		t.Error("the hung backend still runs")
	}
}

// A worktree whose marker now selects another server: the old backend
// stops before the new one starts.
func TestPoolServerChanges(t *testing.T) {
	p, _ := fakePool(t)
	p.Servers = append(p.Servers, Server{Name: "other", Protocol: ProtocolLSP, Markers: []string{"Cargo.toml"}, Argv: p.Servers[0].Argv})
	w := goTree(t)
	ctx := context.Background()
	first := answered(t, p.Call(ctx, w, "symbols", q(w, "Foo"))).PID
	os.Remove(filepath.Join(w.Path, "go.mod"))
	touch(t, filepath.Join(w.Path, "Cargo.toml"))
	if next := answered(t, p.Call(ctx, w, "symbols", q(w, "Foo"))).PID; next == first {
		t.Fatal("the old server's backend answered")
	}
	if !deadWithin([]int{first}, 2*time.Second) {
		t.Error("the old server's backend still runs")
	}
}

func TestWatchArgv(t *testing.T) {
	got := watchArgv([]string{"/bin/agentbus", "code-intel", "watch"}, 42, 99, "", []string{"gopls"})
	want := []string{"/bin/agentbus", "code-intel", "watch", "--parent", "42:99", "--", "gopls"}
	if !slices.Equal(got, want) {
		t.Errorf("%q", got)
	}
	got = watchArgv([]string{"/bin/agentbus", "code-intel", "watch"}, 42, 99, "/sys/fs/cgroup/a/ci-1", []string{"gopls"})
	want = []string{"/bin/agentbus", "code-intel", "watch", "--parent", "42:99", "--cgroup", "/sys/fs/cgroup/a/ci-1", "--", "gopls"}
	if !slices.Equal(got, want) {
		t.Errorf("%q", got)
	}
}

// Through the relay: the answer is the backend's with the revision; the
// client's end (stdin closed) stops every backend; the 30 s sweep stops a
// removed worktree's backend with no call.
func TestRelayWithBackends(t *testing.T) {
	p, _ := fakePool(t)
	a, b := goTree(t), goTree(t)
	var mu sync.Mutex
	trees := Trees{Project: "demo", List: []Worktree{a, b}}
	r := relayFor("coder", nil, trees)
	r.Trees = func(context.Context) (Trees, error) { mu.Lock(); defer mu.Unlock(); return trees, nil }
	r.Pool, r.SweepEvery = p, 50*time.Millisecond
	c := serve(t, r)
	pid := func(id int, w Worktree) int {
		t.Helper()
		rep := c.call(id, "tools/call", `{"name":"symbols","arguments":{"path":"`+w.Path+`/go.mod","query":"Foo"}}`)
		text, isErr := callText(t, rep)
		if isErr || !strings.Contains(text, "go.mod:1:1  function pid in pid=") || !strings.Contains(text, "read "+w.Path+" at ") {
			t.Fatalf("answer %q", text)
		}
		if rev := callRevision(t, rep); rev == nil || rev.Worktree != w.Path {
			t.Fatalf("revision %+v", rev)
		}
		return answered(t, result{Content: []content{{"text", text}}}).PID
	}
	pa, pb := pid(1, a), pid(2, b)
	mu.Lock()
	trees.List = []Worktree{b}
	mu.Unlock()
	if !deadWithin([]int{pa}, 2*time.Second) {
		t.Fatal("the sweep left a removed worktree's backend")
	}
	c.in.Close()
	select {
	case <-c.end:
	case <-time.After(5 * time.Second):
		t.Fatal("Serve did not return")
	}
	if !deadWithin([]int{pb}, 2*time.Second) {
		t.Fatal("a backend outlived the client")
	}
}

// Every call checks each backend's worktree is still listed (§5), the
// 30 s sweep aside.
func TestRelayCallSweeps(t *testing.T) {
	p, _ := fakePool(t)
	a, b := goTree(t), goTree(t)
	var mu sync.Mutex
	trees := Trees{Project: "demo", List: []Worktree{a, b}}
	r := relayFor("coder", nil, trees)
	r.Trees = func(context.Context) (Trees, error) { mu.Lock(); defer mu.Unlock(); return trees, nil }
	r.Pool, r.SweepEvery = p, time.Hour
	c := serve(t, r)
	text, _ := callText(t, c.call(1, "tools/call", `{"name":"symbols","arguments":{"path":"`+a.Path+`","query":"Foo"}}`))
	got := answered(t, result{Content: []content{{"text", text}}})
	mu.Lock()
	trees.List = []Worktree{b}
	mu.Unlock()
	c.call(2, "tools/call", `{"name":"symbols","arguments":{"path":"`+b.Path+`","query":"Foo"}}`)
	if got.PID == 0 || !deadWithin([]int{got.PID}, 2*time.Second) {
		t.Fatal("a call left a removed worktree's backend")
	}
}

// A backend flooding the relay after its answer, the relay idle, blocks
// nothing (reviewer-codex): notifications are dropped as read, so 5000 of
// them (past the pipe's buffer) never stall the backend; requests, kept for
// the next call, stop blocking the reader at Close. Close reaps the
// watchdog either way.
func TestPoolNotificationFlood(t *testing.T) {
	t.Run("notifications", func(t *testing.T) { flood(t, "LSPTEST_FLOOD=5000") })
	t.Run("requests", func(t *testing.T) { flood(t, "LSPTEST_FLOOD=40", "LSPTEST_FLOOD_REQUESTS=1") })
}

func flood(t *testing.T, env ...string) {
	p, calls := fakePool(t, env...)
	w := goTree(t)
	ctx := context.Background()
	pid := answered(t, p.Call(ctx, w, "symbols", q(w, "Foo"))).PID
	for end := time.Now().Add(5 * time.Second); ; time.Sleep(10 * time.Millisecond) {
		if _, err := os.Stat(calls + ".flooded"); err == nil {
			break
		}
		if time.Now().After(end) {
			t.Fatal("never flooded")
		}
	}
	time.Sleep(100 * time.Millisecond) // the flood read, the relay idle
	p.mu.Lock()
	b := p.running[w.Path]
	p.mu.Unlock()
	p.Close()
	select {
	case <-b.done:
	case <-time.After(5 * time.Second):
		t.Fatal("the watchdog never reaped: the reader blocked")
	}
	if !deadWithin([]int{pid}, 2*time.Second) {
		t.Fatal("the backend outlived Close")
	}
}

// A backend that died while idle is started again by the next call, never
// reused (foureyes r1).
func TestPoolRestartsAnIdleDeath(t *testing.T) {
	p, _ := fakePool(t)
	w := goTree(t)
	ctx := context.Background()
	first := answered(t, p.Call(ctx, w, "symbols", q(w, "Foo"))).PID
	p.mu.Lock()
	b := p.running[w.Path]
	p.mu.Unlock()
	syscall.Kill(first, syscall.SIGKILL)
	select { // its watchdog sees the backend's exit and ends
	case <-b.done:
	case <-time.After(5 * time.Second):
		t.Fatal("the watchdog did not end")
	}
	if next := answered(t, p.Call(ctx, w, "symbols", q(w, "Foo"))).PID; next == first {
		t.Error("the dead backend answered")
	}
}

// code-intel §9 (step 2): idle_stop, max_backends, backend_memory and
// soft_memory_ok are the person's settings, read live: each backend start
// and each sweep takes Limits' values, a running backend keeping the
// budget it started with.
func TestPoolLimitsLive(t *testing.T) {
	p, _ := fakePool(t)
	var mu sync.Mutex
	clock := time.Unix(1000, 0)
	p.Now = func() time.Time { mu.Lock(); defer mu.Unlock(); clock = clock.Add(time.Second); return clock }
	l := Limits{IdleStop: time.Hour, Max: 1, Budget: 1 << 20, SoftOK: true}
	p.Limits = func() Limits { mu.Lock(); defer mu.Unlock(); return l }
	a, b := goTree(t), goTree(t)
	ctx := context.Background()
	pa := answered(t, p.Call(ctx, a, "symbols", q(a, "Foo"))).PID
	answered(t, p.Call(ctx, b, "symbols", q(b, "Foo")))
	if !deadWithin([]int{pa}, 2*time.Second) || len(p.Running()) != 1 {
		t.Fatalf("max_backends 1: running %v", p.Running())
	}
	mu.Lock()
	l.Max = 2
	mu.Unlock()
	answered(t, p.Call(ctx, a, "symbols", q(a, "Foo")))
	if len(p.Running()) != 2 {
		t.Fatalf("max_backends 2: running %v", p.Running())
	}
	p.mu.Lock()
	budget := p.running[a.Path].budget
	p.mu.Unlock()
	if budget != 1<<20 {
		t.Fatalf("budget %d, want backend_memory's", budget)
	}
	// idle_stop lowered: the next sweep stops both.
	mu.Lock()
	l.IdleStop = time.Second
	clock = clock.Add(time.Minute)
	mu.Unlock()
	p.Sweep(nil)
	if len(p.Running()) != 0 {
		t.Fatalf("idle_stop 1s: running %v", p.Running())
	}
	// soft_memory_ok off: no backend starts here (mode soft), the key named.
	mu.Lock()
	l.SoftOK = false
	mu.Unlock()
	if res := p.Call(ctx, a, "symbols", q(a, "Foo")); !res.IsError || len(res.Content) == 0 || !strings.Contains(res.Content[0].Text, "code_intel.soft_memory_ok") {
		t.Fatalf("soft_memory_ok off: %+v", res)
	}
}

// The fake server appends each log line in one write, but a reader can see
// that write half done (reviewer-codex on code-intel-1i: TestLSPMethodsPerTool
// read `{"meth` and failed): logOf reads only whole lines, those ended by a
// newline, and the rest is read at the next look.
func TestLSPLogOfReadsWholeLinesOnly(t *testing.T) {
	f := filepath.Join(t.TempDir(), "log")
	if err := os.WriteFile(f, []byte(`{"method":"initialize"}`+"\n"+`{"meth`), 0o644); err != nil {
		t.Fatal(err)
	}
	if got := logOf(t, f); len(got) != 1 || got[0].Method != "initialize" {
		t.Fatalf("logOf %+v, want the one whole line", got)
	}
	if err := os.WriteFile(f, []byte(`{"method":"initialize"}`+"\n"+`{"method":"exit"}`+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if got := logOf(t, f); len(got) != 2 || got[1].Method != "exit" {
		t.Fatalf("logOf %+v, want both lines", got)
	}
}
