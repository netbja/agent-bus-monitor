package codeintel

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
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

// fakeMCP is a fake MCP backend: it answers initialize and tools/call,
// each call's tool appended to CI_CALLS, its answer saying its pid, the
// tool, the arguments, GOTOOLCHAIN and its directory. Tool "die" exits;
// tool "ask" sends a request of its own, a stray line and an answer to
// another id first; tool "hang" never answers. CI_MCP_SILENT never answers
// at all. CI_PIDS, when set, gets its pid at start.
func fakeMCP() {
	if f := os.Getenv("CI_PIDS"); f != "" {
		os.WriteFile(f+".tmp", []byte(fmt.Sprint(os.Getpid())), 0o644)
		os.Rename(f+".tmp", f)
	}
	br := bufio.NewReader(os.Stdin)
	out := json.NewEncoder(os.Stdout)
	for {
		line, err := br.ReadBytes('\n')
		if err != nil {
			if os.Getenv("CI_MCP_STAY") != "" { // deaf to its stdin's end: only a signal ends it
				select {}
			}
			os.Exit(0)
		}
		var q struct {
			ID     json.RawMessage `json:"id"`
			Method string          `json:"method"`
			Params struct {
				Name      string         `json:"name"`
				Arguments map[string]any `json:"arguments"`
			} `json:"params"`
		}
		if json.Unmarshal(line, &q) != nil || len(q.ID) == 0 || os.Getenv("CI_MCP_SILENT") != "" {
			continue
		}
		switch q.Method {
		case "initialize":
			out.Encode(map[string]any{"jsonrpc": "2.0", "id": q.ID, "result": map[string]any{"protocolVersion": "2025-06-18", "capabilities": map[string]any{"tools": map[string]any{}}, "serverInfo": map[string]any{"name": "fake", "version": "1"}}})
		case "tools/call":
			f, _ := os.OpenFile(os.Getenv("CI_CALLS"), os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
			fmt.Fprintln(f, q.Params.Name)
			f.Close()
			if q.Params.Name == "die" {
				os.Exit(0)
			}
			if q.Params.Name == "ask" {
				out.Encode(map[string]any{"jsonrpc": "2.0", "id": "s1", "method": "roots/list"})
				fmt.Fprintln(os.Stdout, "not json")
				out.Encode(map[string]any{"jsonrpc": "2.0", "method": "notifications/message", "params": map[string]any{}})
				if l, err := br.ReadBytes('\n'); err != nil || !strings.Contains(string(l), `"id":"s1"`) || !strings.Contains(string(l), "-32601") {
					os.Exit(5) // its request not answered "method not found"
				}
				out.Encode(map[string]any{"jsonrpc": "2.0", "id": 999, "result": map[string]any{"content": []any{map[string]any{"type": "text", "text": "stray"}}}})
			}
			if q.Params.Name == "hang" {
				continue
			}
			wd, _ := os.Getwd()
			text, _ := json.Marshal(map[string]any{"pid": os.Getpid(), "tool": q.Params.Name, "args": q.Params.Arguments, "toolchain": os.Getenv("GOTOOLCHAIN"), "dir": wd})
			out.Encode(map[string]any{"jsonrpc": "2.0", "id": q.ID, "result": map[string]any{
				"content":           []any{map[string]any{"type": "text", "text": string(text)}, map[string]any{"type": "image", "data": "eA==", "mimeType": "image/png"}},
				"structuredContent": map[string]any{"pid": os.Getpid()},
			}})
			n, _ := strconv.Atoi(os.Getenv("CI_MCP_FLOOD")) // unsolicited, while the relay is idle
			for i := 0; i < n; i++ {
				m := map[string]any{"jsonrpc": "2.0", "method": "notifications/message", "params": map[string]any{"i": i}}
				if os.Getenv("CI_MCP_FLOOD_REQUESTS") != "" {
					m["id"] = fmt.Sprint("r", i)
				}
				out.Encode(m)
			}
			if n > 0 {
				os.WriteFile(os.Getenv("CI_CALLS")+".flooded", nil, 0o644)
			}
		default:
			out.Encode(map[string]any{"jsonrpc": "2.0", "id": q.ID, "error": map[string]any{"code": -32601, "message": "no"}})
		}
	}
}

// fakePool runs the fake MCP backend under the real watchdog, the test
// process as the relay; calls is the file the backend logs its calls to.
func fakePool(t *testing.T, env ...string) (*Pool, string) {
	t.Helper()
	calls := filepath.Join(t.TempDir(), "calls")
	start, err := dispatch.ProcStart(os.Getpid())
	if err != nil {
		t.Fatal(err)
	}
	p := &Pool{
		Servers: []Server{{Name: "fake", Kind: "fake", Markers: []string{"go.mod"}, Argv: []string{os.Args[0], "-test.run=^$"}}},
		Env:     []string{"PATH=" + os.Getenv("PATH")},
		Memory:  &Memory{Root: &fakeRoot{mode: cgroot.ModeSoft}, SoftOK: true, Cap: 1 << 50, Client: os.Getpid()},
		Command: func(s Server, w Worktree, benv []string, cgroup string) (*exec.Cmd, error) {
			spec, _ := json.Marshal(map[string]any{"Parent": os.Getpid(), "ParentStart": start, "Argv": s.Argv})
			c := exec.Command(os.Args[0], "-test.run=^$")
			c.Env = append(slices.Clone(benv), "CI_HELPER=watchdog", "CI_HELPER_CHILD=mcp", "CI_WATCH="+string(spec), "CI_CALLS="+calls)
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

type answer struct {
	PID       int            `json:"pid"`
	Tool      string         `json:"tool"`
	Args      map[string]any `json:"args"`
	Toolchain string         `json:"toolchain"`
	Dir       string         `json:"dir"`
}

func answered(t *testing.T, res result) answer {
	t.Helper()
	if res.IsError || len(res.Content) == 0 {
		t.Fatalf("refused: %+v", res)
	}
	var a answer
	if err := json.Unmarshal([]byte(res.Content[0].Text), &a); err != nil {
		t.Fatalf("answer %q: %v", res.Content[0].Text, err)
	}
	return a
}

func callsOf(t *testing.T, file string) []string {
	t.Helper()
	b, _ := os.ReadFile(file)
	return strings.Fields(string(b))
}

var refsTools = map[string]string{"references": "find_refs", "symbols": "find_symbols", "definition": "die", "callers": "ask", "implementations": "hang"}

// The fake kind, compiled in for the tests only: each of refsTools by
// position, its arguments path, line and column; symbols by query.
func init() {
	k := kind{Tools: map[string]mapping{}}
	for rt, bt := range refsTools {
		k.Tools[rt] = mapping{Tool: bt, Form: FormPosition, Args: func(c Call) map[string]any {
			return map[string]any{"path": c.File, "line": *c.Line, "column": *c.Column}
		}}
	}
	k.Tools["symbols"] = mapping{Tool: "find_symbols", Form: FormQuery, Args: func(c Call) map[string]any { return map[string]any{"query": *c.Query} }}
	kinds["fake"] = k
}

// at is a call by position on path.
func at(path string) Call {
	one := 1
	return Call{File: path, Line: &one, Column: &one}
}

func str(s string) *string { return &s }

// A mapped tool is forwarded, as its backend tool, with the call's
// arguments, in the worktree, GOTOOLCHAIN=local; only text comes back. A
// tool the server does not map is refused and never sent.
func TestPoolForwardsOnlyMappedTools(t *testing.T) {
	p, calls := fakePool(t)
	w := goTree(t)
	ctx := context.Background()
	three, four := 3, 4
	a := answered(t, p.Call(ctx, w, "references", Call{File: w.Path + "/x.go", Line: &three, Column: &four}))
	if a.Tool != "find_refs" || a.Args["path"] != w.Path+"/x.go" || a.Args["line"] != 3.0 || a.Args["column"] != 4.0 {
		t.Errorf("forwarded %+v", a)
	}
	if a.Toolchain != "local" || a.Dir != w.Path {
		t.Errorf("toolchain %q dir %q", a.Toolchain, a.Dir)
	}
	res := p.Call(ctx, w, "references", at(w.Path))
	if len(res.Content) != 1 || res.Structured == nil {
		t.Errorf("text only, structured kept: %+v", res)
	}
	if res := p.Call(ctx, w, "rename", at(w.Path)); !res.IsError || !strings.Contains(res.Content[0].Text, "the fake backend has no rename") {
		t.Errorf("unmapped: %+v", res)
	}
	if got := callsOf(t, calls); !slices.Equal(got, []string{"find_refs", "find_refs"}) {
		t.Errorf("backend calls %v", got)
	}
	// The backend's own requests and its stray lines are skipped.
	if a := answered(t, p.Call(ctx, w, "callers", at(w.Path))); a.Tool != "ask" {
		t.Errorf("ask %+v", a)
	}
}

func TestPoolNoMarker(t *testing.T) {
	p, calls := fakePool(t)
	dir := resolve(t, t.TempDir())
	mkdir(t, filepath.Join(dir, "go.mod")) // a directory is no marker
	res := p.Call(context.Background(), Worktree{Path: dir}, "references", at(dir))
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
	first := answered(t, p.Call(ctx, w, "references", at(w.Path))).PID
	if again := answered(t, p.Call(ctx, w, "symbols", Call{File: w.Path, Query: str("q")})).PID; again != first {
		t.Errorf("a second backend: %d then %d", first, again)
	}
	if res := p.Call(ctx, w, "definition", at(w.Path)); !res.IsError || !strings.Contains(res.Content[0].Text, "failed") {
		t.Errorf("a backend that died: %+v", res)
	}
	if !deadWithin([]int{first}, 2*time.Second) {
		t.Fatal("still alive")
	}
	if next := answered(t, p.Call(ctx, w, "references", at(w.Path))).PID; next == first {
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
	pa := answered(t, p.Call(ctx, a, "references", at(a.Path))).PID
	pb := answered(t, p.Call(ctx, b, "references", at(b.Path))).PID
	answered(t, p.Call(ctx, a, "references", at(a.Path))) // a used last: b goes
	pc := answered(t, p.Call(ctx, c, "references", at(c.Path))).PID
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
	pa := answered(t, p.Call(ctx, a, "references", at(a.Path))).PID
	pb := answered(t, p.Call(ctx, b, "references", at(b.Path))).PID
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
	p, calls := fakePool(t, "CI_MCP_STAY=1")
	a, b := goTree(t), goTree(t)
	ctx := context.Background()
	pids := []int{
		answered(t, p.Call(ctx, a, "references", at(a.Path))).PID,
		answered(t, p.Call(ctx, b, "references", at(b.Path))).PID,
	}
	p.Close()
	if !deadWithin(pids, 2*time.Second) {
		t.Fatal("a backend outlived Close")
	}
	if res := p.Call(ctx, a, "references", at(a.Path)); !res.IsError || !strings.Contains(res.Content[0].Text, "did not start") {
		t.Errorf("after Close: %+v", res)
	}
	if n := len(callsOf(t, calls)); n != 2 {
		t.Errorf("%d calls", n)
	}
}

// pidIn waits for the pid the fake MCP backend wrote.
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
	p, _ := fakePool(t, "CI_MCP_SILENT=1", "CI_PIDS="+pids)
	w := goTree(t)
	res := p.Call(context.Background(), w, "references", at(w.Path))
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
	pid := answered(t, p.Call(ctx, w, "references", at(w.Path))).PID
	res := p.Call(ctx, w, "implementations", at(w.Path))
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
	p.Servers = append(p.Servers, Server{Name: "other", Kind: "fake", Markers: []string{"Cargo.toml"}, Argv: p.Servers[0].Argv})
	w := goTree(t)
	ctx := context.Background()
	first := answered(t, p.Call(ctx, w, "references", at(w.Path))).PID
	os.Remove(filepath.Join(w.Path, "go.mod"))
	touch(t, filepath.Join(w.Path, "Cargo.toml"))
	if next := answered(t, p.Call(ctx, w, "references", at(w.Path))).PID; next == first {
		t.Fatal("the old server's backend answered")
	}
	if !deadWithin([]int{first}, 2*time.Second) {
		t.Error("the old server's backend still runs")
	}
}

func TestWatchArgv(t *testing.T) {
	got := watchArgv([]string{"/bin/agentbus", "code-intel", "watch"}, 42, 99, "", []string{"gopls", "mcp"})
	want := []string{"/bin/agentbus", "code-intel", "watch", "--parent", "42:99", "--", "gopls", "mcp"}
	if !slices.Equal(got, want) {
		t.Errorf("%q", got)
	}
	got = watchArgv([]string{"/bin/agentbus", "code-intel", "watch"}, 42, 99, "/sys/fs/cgroup/a/ci-1", []string{"gopls", "mcp"})
	want = []string{"/bin/agentbus", "code-intel", "watch", "--parent", "42:99", "--cgroup", "/sys/fs/cgroup/a/ci-1", "--", "gopls", "mcp"}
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
		rep := c.call(id, "tools/call", `{"name":"references","arguments":{"path":"`+w.Path+`/go.mod","line":7,"column":9}}`)
		text, isErr := callText(t, rep)
		if isErr || !strings.Contains(text, `"tool":"find_refs"`) || !strings.Contains(text, `"column":9,"line":7`) || !strings.Contains(text, "read "+w.Path+" at ") {
			t.Fatalf("answer %q", text)
		}
		if rev := callRevision(t, rep); rev == nil || rev.Worktree != w.Path {
			t.Fatalf("revision %+v", rev)
		}
		if !strings.Contains(string(rep.Result), `"result":{"pid":`) {
			t.Fatalf("the backend's structured result dropped: %s", rep.Result)
		}
		var a answer
		json.Unmarshal([]byte(text[:strings.Index(text, "\n")]), &a)
		return a.PID
	}
	pa, pb := pid(1, a), pid(2, b)
	if text, _ := callText(t, c.call(3, "tools/call", `{"name":"symbols","arguments":{"path":"`+b.Path+`","query":"Q"}}`)); !strings.Contains(text, `"tool":"find_symbols"`) || !strings.Contains(text, `"query":"Q"`) {
		t.Errorf("symbols %q", text)
	}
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
	text, _ := callText(t, c.call(1, "tools/call", `{"name":"references","arguments":{"path":"`+a.Path+`","line":1,"column":1}}`))
	var got answer
	json.Unmarshal([]byte(text[:strings.Index(text, "\n")]), &got)
	mu.Lock()
	trees.List = []Worktree{b}
	mu.Unlock()
	c.call(2, "tools/call", `{"name":"references","arguments":{"path":"`+b.Path+`","line":1,"column":1}}`)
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
	t.Run("notifications", func(t *testing.T) { flood(t, "CI_MCP_FLOOD=5000") })
	t.Run("requests", func(t *testing.T) { flood(t, "CI_MCP_FLOOD=40", "CI_MCP_FLOOD_REQUESTS=1") })
}

func flood(t *testing.T, env ...string) {
	p, calls := fakePool(t, env...)
	w := goTree(t)
	ctx := context.Background()
	pid := answered(t, p.Call(ctx, w, "references", at(w.Path))).PID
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
	first := answered(t, p.Call(ctx, w, "references", at(w.Path))).PID
	p.mu.Lock()
	b := p.running[w.Path]
	p.mu.Unlock()
	syscall.Kill(first, syscall.SIGKILL)
	select { // its watchdog sees the backend's exit and ends
	case <-b.done:
	case <-time.After(5 * time.Second):
		t.Fatal("the watchdog did not end")
	}
	if next := answered(t, p.Call(ctx, w, "references", at(w.Path))).PID; next == first {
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
	pa := answered(t, p.Call(ctx, a, "references", at(a.Path))).PID
	answered(t, p.Call(ctx, b, "references", at(b.Path)))
	if !deadWithin([]int{pa}, 2*time.Second) || len(p.Running()) != 1 {
		t.Fatalf("max_backends 1: running %v", p.Running())
	}
	mu.Lock()
	l.Max = 2
	mu.Unlock()
	answered(t, p.Call(ctx, a, "references", at(a.Path)))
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
	if res := p.Call(ctx, a, "references", at(a.Path)); !res.IsError || len(res.Content) == 0 || !strings.Contains(res.Content[0].Text, "code_intel.soft_memory_ok") {
		t.Fatalf("soft_memory_ok off: %+v", res)
	}
}
