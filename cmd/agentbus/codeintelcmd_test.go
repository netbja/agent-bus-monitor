package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/netbja/agent-bus-monitor/bus"
	"github.com/netbja/agent-bus-monitor/codeintel"
	"github.com/netbja/agent-bus-monitor/config"
	"github.com/netbja/agent-bus-monitor/dispatch"
)

// code-intel watch's words: the backend's argv after -- is never read as
// flags; a usage error is 2; a relay not alive starts nothing (1); the
// backend's exit code comes back.
func TestRunCodeIntelWatch(t *testing.T) {
	for _, args := range [][]string{
		nil, {"lsp"}, {"watch"}, {"watch", "--parent"}, {"watch", "--parent", "1:2"},
		{"watch", "--parent", "1:2", "--"}, {"watch", "--parent", "x", "--", "true"},
		{"watch", "--bogus", "1", "--", "true"}, {"watch", "--", "true"},
	} {
		var e bytes.Buffer
		if code := runCodeIntel(args, &e); code != 2 || !strings.Contains(e.String(), "usage: agentbus code-intel watch") {
			t.Errorf("%q: %d %q", args, code, e.String())
		}
	}
	self, err := dispatch.ProcStart(os.Getpid())
	if err != nil {
		t.Fatal(err)
	}
	parent := strconv.Itoa(os.Getpid()) + ":" + strconv.FormatUint(self, 10)
	var e bytes.Buffer
	if code := runCodeIntel([]string{"watch", "--parent", parent, "--", "sh", "-c", "exit 5", "--parent", "x"}, &e); code != 5 {
		t.Fatalf("backend exit: %d %q", code, e.String())
	}
	stale := strconv.Itoa(os.Getpid()) + ":" + strconv.FormatUint(self+1, 10)
	e.Reset()
	if code := runCodeIntel([]string{"watch", "--parent", stale, "--", "true"}, &e); code != 1 || !strings.Contains(e.String(), "the relay is gone") {
		t.Fatalf("relay gone: %d %q", code, e.String())
	}
}

// code-intel mcp (step 1d): the relay's launch from argv alone, checked
// against the agent's verified snapshot, its parent and the roles file, then
// served over stdin and stdout.
type fakeRelay struct {
	asked     []string // agents whose snapshot was read
	pid       int
	start     uint64
	found     bool
	parentPID int
	parentAt  uint64
	roles     []string
	repo      string
	repoErr   error
	in        string
	out, err  bytes.Buffer
	board     map[string]bus.BoardEntry
	helpers   []string // each {p}:helpers write: agent state error
	recs      []bus.HelperRecord
	helperErr error
	counts    []string // each count: project agent tool outcome
	countErr  error
}

func (f *fakeRelay) deps() relayDeps {
	return relayDeps{
		Snapshot: func(_ context.Context, project, agent string) (int, uint64, bool, error) {
			f.asked = append(f.asked, project+"/"+agent)
			return f.pid, f.start, f.found, nil
		},
		Parent: func() (int, uint64, error) { return f.parentPID, f.parentAt, nil },
		Roles:  func() ([]string, error) { return f.roles, nil },
		Repo:   func(string) (string, error) { return f.repo, f.repoErr },
		Board:  func(context.Context, string) (map[string]bus.BoardEntry, error) { return f.board, nil },
		Helper: func(_ context.Context, project, agent string, rec bus.HelperRecord) error {
			f.helpers = append(f.helpers, project+"/"+agent+" "+rec.State+" "+rec.Error)
			f.recs = append(f.recs, rec)
			return f.helperErr
		},
		Count: func(_ context.Context, project string, c bus.CIUseCall) error {
			f.counts = append(f.counts, project+" "+c.Agent+" "+c.Tool+" "+c.Outcome)
			return f.countErr
		},
		Env:   os.Environ(),
		Stdin: strings.NewReader(f.in), Stdout: &f.out, Stderr: &f.err,
	}
}

func verifiedRelay(in string) *fakeRelay {
	return &fakeRelay{pid: 4242, start: 9, found: true, parentPID: 4242, parentAt: 9,
		roles: []string{"master", "coder", "foureyes"}, in: in}
}

const listTools = `{"jsonrpc":"2.0","id":1,"method":"tools/list"}` + "\n"

func TestRunCodeIntelMCPUsage(t *testing.T) {
	// runCodeIntel routes mcp to the relay: its own usage, before any read.
	var e bytes.Buffer
	if code := runCodeIntel([]string{"mcp", "--agent", "coder"}, &e); code != 2 || !strings.Contains(e.String(), "usage: agentbus code-intel mcp") {
		t.Fatalf("code-intel mcp without its flags: %d %q", code, e.String())
	}
	for _, args := range [][]string{
		{"mcp"}, {"mcp", "--project", "demo", "--agent", "coder"}, {"mcp", "--project", "demo", "--role", "coder"},
		{"mcp", "--agent", "coder", "--role", "coder"}, {"mcp", "--project", "Demo!", "--agent", "coder", "--role", "coder"},
		{"mcp", "--project", "demo", "--agent", "coder", "--role", "coder", "--bogus", "x"},
		{"mcp", "--project", "demo", "--agent", "coder", "--role"},
		{"mcp", "--project", "demo", "--agent", "coder", "--agent", "master", "--role", "coder"},
	} {
		f := verifiedRelay(listTools)
		if code := runCodeIntelMCP(context.Background(), args[1:], f.deps()); code != 2 || !strings.Contains(f.err.String(), "usage: agentbus code-intel mcp") || f.out.Len() != 0 {
			t.Errorf("%q: %d %q", args, code, f.err.String())
		}
	}
}

func TestRunCodeIntelMCPLaunch(t *testing.T) {
	t.Setenv("AGENT_BUS_AGENT", "master") // never read (§7, the person Q3)
	t.Setenv("AGENT_BUS_PROJECT", "other")
	argv := []string{"--project", "demo", "--agent", "coder", "--role", "coder"}
	f := verifiedRelay(listTools)
	if code := runCodeIntelMCP(context.Background(), argv, f.deps()); code != 0 {
		t.Fatalf("exit %d %q", code, f.err.String())
	}
	// The coder is offered rename, which the relay applies itself (step 1i, Q8 A).
	if strings.Join(f.asked, ",") != "demo/coder" || !strings.Contains(f.out.String(), `"symbols"`) || !strings.Contains(f.out.String(), `"rename"`) || f.err.Len() != 0 {
		t.Fatalf("asked %v, out %q, err %q", f.asked, f.out.String(), f.err.String())
	}
	// A parent that is not the agent's verified client: served, with no tool,
	// and the reason on stderr.
	f = verifiedRelay(listTools)
	f.parentPID = 1
	if code := runCodeIntelMCP(context.Background(), argv, f.deps()); code != 0 || !strings.Contains(f.out.String(), `"tools":[]`) ||
		!strings.Contains(f.err.String(), "launch identity not verified") {
		t.Fatalf("another parent: %d %q %q", code, f.out.String(), f.err.String())
	}
	// A read failure is a refusal too.
	f = verifiedRelay(listTools)
	d := f.deps()
	d.Snapshot = func(context.Context, string, string) (int, uint64, bool, error) {
		return 0, 0, false, errors.New("broker down")
	}
	if code := runCodeIntelMCP(context.Background(), argv, d); code != 0 || !strings.Contains(f.out.String(), `"tools":[]`) ||
		!strings.Contains(f.err.String(), "broker down") {
		t.Fatalf("snapshot unreadable: %d %q %q", code, f.out.String(), f.err.String())
	}
	f = verifiedRelay(listTools)
	d = f.deps()
	d.Roles = func() ([]string, error) { return nil, errors.New("no roles.toml") }
	if runCodeIntelMCP(context.Background(), argv, d); !strings.Contains(f.out.String(), `"tools":[]`) || !strings.Contains(f.err.String(), "no roles.toml") {
		t.Fatalf("roles unreadable: %q %q", f.out.String(), f.err.String())
	}
	// A reviewer is offered no rename.
	f = verifiedRelay(listTools)
	if runCodeIntelMCP(context.Background(), []string{"--project", "demo", "--agent", "foureyes", "--role", "foureyes"}, f.deps()); strings.Contains(f.out.String(), `"rename"`) ||
		!strings.Contains(f.out.String(), `"symbols"`) {
		t.Fatalf("foureyes: %q", f.out.String())
	}
}

// A call reads the project's real worktrees (its template's working_dir) and
// answers with the revision; an unknown repository refuses every call.
func TestRunCodeIntelMCPCall(t *testing.T) {
	repo := t.TempDir()
	for _, a := range [][]string{{"init", "-q", "-b", "dev"}, {"-c", "user.email=t@t", "-c", "user.name=t", "commit", "-q", "--allow-empty", "-m", "x"}} {
		if out, err := exec.Command("git", append([]string{"-C", repo}, a...)...).CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v %s", a, err, out)
		}
	}
	file := filepath.Join(repo, "a.go")
	if err := os.WriteFile(file, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	call := `{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"symbols","arguments":{"path":"` + file + `"}}}` + "\n"
	argv := []string{"--project", "demo", "--agent", "coder", "--role", "coder"}
	f := verifiedRelay(call)
	f.repo = repo
	if code := runCodeIntelMCP(context.Background(), argv, f.deps()); code != 0 {
		t.Fatalf("exit %d %q", code, f.err.String())
	}
	if out := f.out.String(); !strings.Contains(out, "no code-intel backend for this worktree") || !strings.Contains(out, `"text":"read `) ||
		!strings.Contains(out, " (dev), with uncommitted changes") || strings.Contains(out, "structuredContent") {
		t.Fatalf("call: %q", out)
	}
	f = verifiedRelay(call)
	f.repoErr = errors.New("demo has no working_dir in its template")
	runCodeIntelMCP(context.Background(), argv, f.deps())
	if out := f.out.String(); !strings.Contains(out, "worktrees of demo unreadable") || !strings.Contains(out, "no working_dir") {
		t.Fatalf("no repo: %q", out)
	}
}

// git runs for the relay without the caller's GIT_* variables: a GIT_DIR
// would read another repository.
func TestRelayGitEnv(t *testing.T) {
	env := relayGitEnv([]string{"PATH=/bin", "HOME=/h", "GIT_DIR=/x", "GIT_WORK_TREE=/y", "AGENT_BUS_AGENT=master", "LANG=C"})
	if strings.Join(env, " ") != "PATH=/bin HOME=/h LANG=C" {
		t.Fatalf("%q", env)
	}
}

// §8: the relay records its state in {p}:helpers: on (or refused, with the
// reason) at start, off when its client ends; a failed write is said on
// stderr and never stops the relay.
func TestRunCodeIntelMCPHelpers(t *testing.T) {
	argv := []string{"--project", "demo", "--agent", "coder", "--role", "coder"}
	f := verifiedRelay(listTools)
	if code := runCodeIntelMCP(context.Background(), argv, f.deps()); code != 0 {
		t.Fatalf("exit %d", code)
	}
	if strings.Join(f.helpers, "|") != "demo/coder on |demo/coder off " {
		t.Fatalf("writes %q", f.helpers)
	}
	f = verifiedRelay(listTools)
	f.parentPID = 1
	runCodeIntelMCP(context.Background(), argv, f.deps())
	if len(f.helpers) != 2 || !strings.HasPrefix(f.helpers[0], "demo/coder refused code-intel: launch identity not verified") || f.helpers[1] != "demo/coder off " {
		t.Fatalf("refused: %q", f.helpers)
	}
	f = verifiedRelay(listTools)
	f.helperErr = errors.New("NOPERM")
	if code := runCodeIntelMCP(context.Background(), argv, f.deps()); code != 0 || !strings.Contains(f.out.String(), `"symbols"`) ||
		!strings.Contains(f.err.String(), "NOPERM") {
		t.Fatalf("a failed write: %d %q %q", code, f.out.String(), f.err.String())
	}
	// A usage error starts no relay: nothing recorded.
	f = verifiedRelay(listTools)
	runCodeIntelMCP(context.Background(), argv[:4], f.deps())
	if len(f.helpers) != 0 {
		t.Fatalf("usage error recorded %q", f.helpers)
	}
}

// §7 through the command: the board read at the rename, for this agent.
func TestRunCodeIntelMCPRenameOwnership(t *testing.T) {
	repo := t.TempDir()
	for _, a := range [][]string{{"init", "-q", "-b", "coder/t1"}, {"-c", "user.email=t@t", "-c", "user.name=t", "commit", "-q", "--allow-empty", "-m", "x"}} {
		if out, err := exec.Command("git", append([]string{"-C", repo}, a...)...).CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v %s", a, err, out)
		}
	}
	file := filepath.Join(repo, "a.go")
	if err := os.WriteFile(file, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	call := `{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"rename","arguments":{"path":"` + file + `","line":1,"column":1,"new_name":"x"}}}` + "\n"
	argv := []string{"--project", "demo", "--agent", "coder", "--role", "coder"}
	for name, c := range map[string]struct {
		board map[string]bus.BoardEntry
		want  string
	}{
		"mine":      {map[string]bus.BoardEntry{"t1": {State: "accepted", Request: &bus.RequestInfo{Target: "coder", WorkBranch: "coder/t1"}}}, "no code-intel backend"},
		"another's": {map[string]bus.BoardEntry{"t1": {State: "accepted", Request: &bus.RequestInfo{Target: "coder2", WorkBranch: "coder/t1"}}}, "rename refused"},
		"none":      {nil, "rename refused"},
	} {
		f := verifiedRelay(call)
		f.repo, f.board = repo, c.board
		runCodeIntelMCP(context.Background(), argv, f.deps())
		if !strings.Contains(f.out.String(), c.want) {
			t.Errorf("%s: %q", name, f.out.String())
		}
	}
}

// A refusal kept in {p}:helpers is one line within its bound.
func TestHelperError(t *testing.T) {
	if got := helperError("a\n  b\tc"); got != "a b c" {
		t.Errorf("%q", got)
	}
	long := strings.Repeat("é", bus.HelperErrorMax+10)
	if got := helperError(long); len([]rune(got)) != bus.HelperErrorMax || !strings.HasSuffix(got, "…") {
		t.Errorf("cut to %d runes: %q", len([]rune(got)), got)
	}
	if got := helperError(strings.Repeat("x", bus.HelperErrorMax+1)); len([]rune(got)) != bus.HelperErrorMax {
		t.Errorf("one over the bound: %d runes", len([]rune(got)))
	}
	if exact := strings.Repeat("x", bus.HelperErrorMax); helperError(exact) != exact {
		t.Error("an error at the bound was cut")
	}
}

// The command's relay starts a backend from §3's server table (go.mod: the
// gopls entry, LSP on its stdio), here the fake language server in its
// place: a Go worktree's symbols call reaches it as workspace/symbol{query},
// in the worktree, GOTOOLCHAIN=local, after the handshake; a path outside
// the project's worktrees is refused and starts nothing (code-intel step 1i).
func TestLSPCommandRelayStartsBackend(t *testing.T) {
	repo := t.TempDir()
	for _, a := range [][]string{{"init", "-q", "-b", "dev"}, {"-c", "user.email=t@t", "-c", "user.name=t", "commit", "-q", "--allow-empty", "-m", "x"}} {
		if out, err := exec.Command("git", append([]string{"-C", repo}, a...)...).CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v %s", a, err, out)
		}
	}
	repo, _ = filepath.EvalSymlinks(repo)
	file := filepath.Join(repo, "a.go")
	for _, f := range []string{file, filepath.Join(repo, "go.mod")} {
		if err := os.WriteFile(f, nil, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	outside := filepath.Join(t.TempDir(), "b.go")
	if err := os.WriteFile(outside, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	calls := filepath.Join(t.TempDir(), "calls")
	var started []string
	var pool *codeintel.Pool
	call := func(id int, path string) string {
		return `{"jsonrpc":"2.0","id":` + fmt.Sprint(id) + `,"method":"tools/call","params":{"name":"symbols","arguments":{"path":"` + path + `","query":"Foo"}}}` + "\n"
	}
	f := verifiedRelay(call(1, outside) + call(2, file))
	f.repo = repo
	d := f.deps()
	d.Pool = func() (*codeintel.Pool, error) {
		pool = &codeintel.Pool{Servers: codeintel.DefaultServers, Env: []string{"PATH=" + os.Getenv("PATH")},
			Memory: &codeintel.Memory{SoftOK: true, Cap: 1 << 50, Client: os.Getpid()},
			Command: func(s codeintel.Server, w codeintel.Worktree, env []string, cgroup string) (*exec.Cmd, error) {
				started = append(started, s.Name+" "+strings.Join(s.Argv, " ")+" in "+w.Path)
				c := exec.Command(os.Args[0], "-test.run=^$")
				c.Env = append(env, "AGENTBUS_E2E_FAKE=lsp", "LSPTEST_LOG="+calls)
				return c, nil
			}}
		return pool, nil
	}
	if code := runCodeIntelMCP(context.Background(), []string{"--project", "demo", "--agent", "coder", "--role", "coder"}, d); code != 0 {
		t.Fatalf("exit %d %q", code, f.err.String())
	}
	lines := strings.Split(strings.TrimSpace(f.out.String()), "\n")
	if len(lines) != 2 || !strings.Contains(lines[0], "not a worktree of demo: "+outside) {
		t.Fatalf("outside: %q", f.out.String())
	}
	var rep struct {
		Result struct {
			Content []struct{ Text string } `json:"content"`
			IsError bool                    `json:"isError"`
		} `json:"result"`
	}
	if err := json.Unmarshal([]byte(lines[1]), &rep); err != nil || rep.Result.IsError || len(rep.Result.Content) == 0 {
		t.Fatalf("answer %q: %v", lines[1], err)
	}
	if text := rep.Result.Content[0].Text; !strings.Contains(text, ",toolchain=local,dir="+repo+"  ") && !strings.HasSuffix(strings.SplitN(text, "\n", 2)[0], ",toolchain=local,dir="+repo) {
		t.Errorf("backend answer %q", text)
	}
	if !slices.Equal(started, []string{"gopls gopls in " + repo}) {
		t.Errorf("started %q", started)
	}
	// §8, step 4: the backend's start is recorded, with the memory bound:
	// soft at the relay's start (no cgroup root), then the backend.
	var withBackend *bus.HelperRecord
	for i, rec := range f.recs {
		if len(rec.Backends) > 0 {
			withBackend = &f.recs[i]
		}
	}
	if len(f.recs) < 3 || f.recs[0].Memory != bus.HelperMemorySoft || withBackend == nil {
		t.Fatalf("records %+v", f.recs)
	}
	if be := withBackend.Backends[0]; be.Worktree != repo || be.Branch != "dev" || len(be.Head) != 40 || be.Server != "gopls" || be.PID <= 0 || be.Started <= 0 || withBackend.State != bus.HelperOn {
		t.Errorf("backend record %+v", be)
	}
	if be := withBackend.Backends[0]; be.Phase != "ready" { // the last record of the backend: initialized, no work (dev-review §E1)
		t.Errorf("the backend's phase %+v", be)
	}
	if last := f.recs[len(f.recs)-1]; last.State != bus.HelperOff {
		t.Errorf("last record %+v", last)
	}
	// What the pool tells once the relay has ended is not written: off stays last.
	n := len(f.recs)
	pool.OnChange(codeintel.PoolState{Memory: "soft"})
	if len(f.recs) != n {
		t.Errorf("a record after off: %+v", f.recs[n:])
	}
	if got := lspMethods(t, calls); strings.Join(got, " ") != "initialize initialized workspace/symbol shutdown exit" {
		t.Errorf("backend calls %q", got)
	}
	// An unverified launch never builds the pool; a pool that cannot be
	// built leaves every call answered with no backend.
	built := 0
	f = verifiedRelay(call(1, file))
	f.repo, f.parentPID = repo, 1
	d = f.deps()
	d.Pool = func() (*codeintel.Pool, error) { built++; return nil, errors.New("no binary path") }
	runCodeIntelMCP(context.Background(), []string{"--project", "demo", "--agent", "coder", "--role", "coder"}, d)
	if built != 0 || !strings.Contains(f.out.String(), "launch identity not verified") {
		t.Errorf("unverified: built %d, %q", built, f.out.String())
	}
	f = verifiedRelay(call(1, file))
	f.repo = repo
	d = f.deps()
	d.Pool = func() (*codeintel.Pool, error) { built++; return nil, errors.New("no binary path") }
	runCodeIntelMCP(context.Background(), []string{"--project", "demo", "--agent", "coder", "--role", "coder"}, d)
	if built != 1 || !strings.Contains(f.out.String(), "no code-intel backend for this worktree yet") || !strings.Contains(f.err.String(), "no backend: no binary path") {
		t.Errorf("pool error: built %d, %q %q", built, f.out.String(), f.err.String())
	}
	if got := lspMethods(t, calls); strings.Join(got, " ") != "initialize initialized workspace/symbol shutdown exit" {
		t.Errorf("backend calls after: %q", got)
	}
}

// The real pool: §3's table under this binary's watchdog, the backend's
// environment git's and Go's module settings, never GOTOOLCHAIN or GIT_*.
func TestRelayBackendRealPool(t *testing.T) {
	p, err := realPool()
	if err != nil {
		t.Fatal(err)
	}
	pins, _ := codeintel.LoadPins()
	if !reflect.DeepEqual(p.Servers, codeintel.ServersAt(codeintel.DefaultServers, pins.BinDir(os.Getenv), pins, runtime.GOOS+"/"+runtime.GOARCH)) || !reflect.DeepEqual(p.GitEnv, relayGitEnv(os.Environ())) || p.Memory == nil || p.Memory.Client != os.Getppid() || p.Memory.SoftOK {
		t.Fatalf("pool %+v memory %+v", p, p.Memory)
	}
	exe, _ := os.Executable()
	c, err := p.Command(p.Servers[0], codeintel.Worktree{Path: "/w"}, nil, "")
	if err != nil {
		t.Fatal(err)
	}
	if got := strings.Join(c.Args, " "); !strings.HasPrefix(got, exe+" code-intel watch --parent ") || !strings.HasSuffix(got, " -- "+p.Servers[0].Argv[0]) || !filepath.IsAbs(p.Servers[0].Argv[0]) {
		t.Errorf("argv %q", got)
	}
	env := backendEnv([]string{"PATH=/bin", "HOME=/h", "GOPATH=/g", "GOFLAGS=-mod=mod", "GOTOOLCHAIN=auto", "GIT_DIR=/x", "AGENT_BUS_AGENT=master"})
	if strings.Join(env, " ") != "PATH=/bin HOME=/h GOPATH=/g GOFLAGS=-mod=mod" {
		t.Errorf("env %q", env)
	}
}

// lspMethods is each method the fake language server logged, in order.
func lspMethods(t *testing.T, log string) []string {
	t.Helper()
	b, _ := os.ReadFile(log)
	var out []string
	for _, l := range strings.Split(strings.TrimSpace(string(b)), "\n") {
		var m struct {
			Method string `json:"method"`
		}
		if l != "" && json.Unmarshal([]byte(l), &m) == nil && m.Method != "" {
			out = append(out, m.Method)
		}
	}
	return out
}

// A rename through the command (step 1i): the coder's own task worktree, by
// the board, gets the server's edit applied by the relay; an edit with one
// file outside the worktree writes nothing at all.
func TestRenameEditThroughTheCommand(t *testing.T) {
	repo := t.TempDir()
	foo := "package a\n\nfunc Foo() {}\n"
	for _, f := range []string{"go.mod", "a.go", "b.go"} {
		body := foo
		if f == "go.mod" {
			body = "module a\n"
		}
		if err := os.WriteFile(filepath.Join(repo, f), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	for _, a := range [][]string{{"init", "-q", "-b", "coder/t1"}, {"add", "."}, {"-c", "user.email=t@t", "-c", "user.name=t", "commit", "-q", "-m", "x"}} {
		if out, err := exec.Command("git", append([]string{"-C", repo}, a...)...).CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v %s", a, err, out)
		}
	}
	repo, _ = filepath.EvalSymlinks(repo)
	outside := filepath.Join(t.TempDir(), "o.go")
	os.WriteFile(outside, []byte(foo), 0o644)
	uri := func(p string) string { return (&url.URL{Scheme: "file", Path: p}).String() }
	edit := func(paths ...string) string {
		var es []string
		for _, p := range paths {
			es = append(es, `"`+uri(p)+`":[{"range":{"start":{"line":2,"character":5},"end":{"line":2,"character":8}},"newText":"Bar"}]`)
		}
		return `{"textDocument/prepareRename":{"start":{"line":2,"character":5},"end":{"line":2,"character":8}},"textDocument/rename":{"changes":{` + strings.Join(es, ",") + `}}}`
	}
	answers := filepath.Join(t.TempDir(), "answers.json")
	call := `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"rename","arguments":{"path":"` + filepath.Join(repo, "a.go") + `","line":3,"column":6,"new_name":"Bar"}}}` + "\n"
	run := func() string {
		f := verifiedRelay(call)
		f.repo = repo
		f.board = map[string]bus.BoardEntry{"t1": {State: "accepted", Request: &bus.RequestInfo{Target: "coder", WorkBranch: "coder/t1"}}}
		d := f.deps()
		d.Pool = func() (*codeintel.Pool, error) {
			return &codeintel.Pool{Servers: codeintel.DefaultServers, Env: []string{"PATH=" + os.Getenv("PATH"), "HOME=" + t.TempDir()},
				Memory: &codeintel.Memory{SoftOK: true, Cap: 1 << 50, Client: os.Getpid()},
				Command: func(s codeintel.Server, w codeintel.Worktree, env []string, cgroup string) (*exec.Cmd, error) {
					c := exec.Command(os.Args[0], "-test.run=^$")
					c.Env = append(env, "AGENTBUS_E2E_FAKE=lsp", "LSPTEST_ANSWERS="+answers)
					return c, nil
				}}, nil
		}
		if code := runCodeIntelMCP(context.Background(), []string{"--project", "demo", "--agent", "coder", "--role", "coder"}, d); code != 0 {
			t.Fatalf("exit %d %q", code, f.err.String())
		}
		return f.out.String()
	}
	os.WriteFile(answers, []byte(edit(filepath.Join(repo, "a.go"), outside)), 0o644)
	if out := run(); !strings.Contains(out, "rename refused: ") || !strings.Contains(out, "is outside your task worktree") || !strings.Contains(out, "nothing applied") {
		t.Errorf("outside: %q", out)
	}
	for _, p := range []string{filepath.Join(repo, "a.go"), filepath.Join(repo, "b.go"), outside} {
		if b, _ := os.ReadFile(p); string(b) != foo {
			t.Errorf("an edit outside the worktree wrote %s: %q", p, b)
		}
	}
	os.WriteFile(answers, []byte(edit(filepath.Join(repo, "a.go"), filepath.Join(repo, "b.go"))), 0o644)
	if out := run(); !strings.Contains(out, `renamed to Bar in 2 files:\na.go: 1 edit\nb.go: 1 edit\ngit diff is the preview`) {
		t.Errorf("own worktree: %q", out)
	}
	if diff, _ := exec.Command("git", "-C", repo, "diff", "--stat").Output(); !strings.Contains(string(diff), "2 files changed") {
		t.Errorf("git diff %q", diff)
	}
}

// §8, step 4: a refused launch says why (identity); a live relay writes its
// record again every beat, so busmon never reads it stale; the pool's state
// becomes the record, a backend the record cannot hold left out, a reason
// with no error dropped.
func TestRunCodeIntelMCPHelperState(t *testing.T) {
	argv := []string{"--project", "demo", "--agent", "coder", "--role", "coder"}
	f := verifiedRelay(listTools)
	f.parentPID = 1
	runCodeIntelMCP(context.Background(), argv, f.deps())
	if len(f.recs) != 2 || f.recs[0].Reason != bus.HelperReasonIdentity || f.recs[0].State != bus.HelperRefused {
		t.Fatalf("refused: %+v", f.recs)
	}
	f = verifiedRelay("")
	pr, pw := io.Pipe()
	d := f.deps()
	d.Stdin, d.Beat = pr, 5*time.Millisecond
	done := make(chan int)
	go func() { done <- runCodeIntelMCP(context.Background(), argv, d) }()
	time.Sleep(80 * time.Millisecond)
	pw.Close()
	<-done
	on := 0
	for _, rec := range f.recs {
		if rec.State == bus.HelperOn {
			on++
		}
	}
	if on < 3 || f.recs[len(f.recs)-1].State != bus.HelperOff {
		t.Fatalf("beats: %d on, records %+v", on, f.recs)
	}
	n := len(f.recs)
	time.Sleep(30 * time.Millisecond)
	if len(f.recs) != n {
		t.Fatal("a beat after the relay ended")
	}
	head := strings.Repeat("a", 40)
	rec := helperOf(codeintel.PoolState{Memory: "hard", Reason: "cap", Error: "memory cap  reached\n(1G)", Backends: []codeintel.BackendState{
		{Worktree: "/w/a", Branch: "dev", Head: head, Server: "gopls", PID: 7, Started: time.UnixMilli(5), Phase: codeintel.PhaseIndexing},
		{Worktree: "/w/b", Head: "HEAD", Server: "gopls", PID: 8, Started: time.UnixMilli(6)},
	}})
	if rec.State != bus.HelperOn || rec.Memory != "hard" || rec.Reason != "cap" || rec.Error != "memory cap reached (1G)" || len(rec.Backends) != 1 || rec.Backends[0].Worktree != "/w/a" || rec.Backends[0].Started != 5 || rec.Backends[0].Phase != "indexing" {
		t.Errorf("helperOf %+v", rec)
	}
	if rec := helperOf(codeintel.PoolState{Reason: "cap"}); rec.Reason != "" {
		t.Errorf("a reason with no error kept: %+v", rec)
	}
}

// reviewer-codex r1, foureyes' nit 1: the beat writes the record current
// when it writes, and the relay stops the beat before it writes off. The
// barrier: the beat's hook (inside its write) ends the relay and gives it
// time to write off; off must still come last, after the beat, and no
// write may follow it.
func TestRunCodeIntelMCPBeatBeforeOff(t *testing.T) {
	argv := []string{"--project", "demo", "--agent", "coder", "--role", "coder"}
	f := verifiedRelay("")
	pr, pw := io.Pipe()
	d := f.deps()
	ticks := make(chan time.Time)
	d.Stdin, d.Ticks = pr, ticks
	hooked := make(chan struct{})
	d.BeatHook = func() {
		pw.Close()                        // the client ends while the beat is writing
		time.Sleep(50 * time.Millisecond) // room for an unjoined relay to write off first
		close(hooked)
	}
	done := make(chan int)
	go func() { done <- runCodeIntelMCP(context.Background(), argv, d) }()
	ticks <- time.Now()
	<-hooked
	<-done
	got := strings.Join(f.helpers, "|")
	if got != "demo/coder on |demo/coder on |demo/coder off " {
		t.Fatalf("writes %q: off must come last, after the beat", got)
	}
}

// code-intel-finish G3: the relay counts each call as the agent of its
// argv, never of the environment, in the argv's project; an unverified
// launch's calls count as refused:identity; a failed count is said once and
// never fails the call; no Count, nothing counted.
func TestRunCodeIntelMCPCounts(t *testing.T) {
	t.Setenv("AGENT_BUS_AGENT", "master")
	t.Setenv("AGENT_BUS_PROJECT", "other")
	file := filepath.Join(t.TempDir(), "a.go")
	call := func(id int) string {
		return `{"jsonrpc":"2.0","id":` + fmt.Sprint(id) + `,"method":"tools/call","params":{"name":"symbols","arguments":{"path":"` + file + `"}}}` + "\n"
	}
	argv := []string{"--project", "demo", "--agent", "coder", "--role", "coder"}
	f := verifiedRelay(listTools + call(2))
	f.repoErr = errors.New("no working_dir")
	if code := runCodeIntelMCP(context.Background(), argv, f.deps()); code != 0 {
		t.Fatalf("exit %d %q", code, f.err.String())
	}
	if strings.Join(f.counts, ",") != "demo coder symbols refused:worktree" {
		t.Errorf("counts %q", f.counts)
	}
	f = verifiedRelay(call(2))
	f.parentPID = 1
	runCodeIntelMCP(context.Background(), argv, f.deps())
	if strings.Join(f.counts, ",") != "demo coder symbols refused:identity" {
		t.Errorf("unverified: %q", f.counts)
	}
	f = verifiedRelay(call(2) + call(3))
	f.repoErr = errors.New("no working_dir")
	f.countErr = errors.New("NOPERM")
	runCodeIntelMCP(context.Background(), argv, f.deps())
	if len(f.counts) != 2 || strings.Count(f.err.String(), "not counted") != 1 || strings.Count(f.out.String(), `"id":3`) != 1 {
		t.Errorf("a failed count: %q %q %q", f.counts, f.err.String(), f.out.String())
	}
	f = verifiedRelay(call(2))
	f.repoErr = errors.New("no working_dir")
	d := f.deps()
	d.Count = nil
	if code := runCodeIntelMCP(context.Background(), argv, d); code != 0 || !strings.Contains(f.out.String(), `"id":2`) {
		t.Errorf("no Count: %d %q", code, f.out.String())
	}
}

// agentbus code-intel usage reads the day keys, prints one line per agent
// and tool, or the JSON with --json; --days is 1 to 45, 7 by default.
func TestRunCodeIntelUsage(t *testing.T) {
	u := bus.CIUseUsage{To: "2026-12-21", Days: 7, Other: 2, Rows: []bus.CIUseRow{
		{Agent: "coder", Tool: "definition", Calls: 10, MS: 3700, P50: "<100ms", P95: "≥2s",
			Outcomes: map[string]int64{"answered": 8, "no-symbol": 1, "refused:backend": 1}},
	}}
	var asked []string
	read := func(_ context.Context, project string, days int) (bus.CIUseUsage, error) {
		asked = append(asked, fmt.Sprint(project, " ", days))
		return u, nil
	}
	var out, errb bytes.Buffer
	if code := runCodeIntelUsage(context.Background(), []string{"--project", "demo"}, read, &out, &errb); code != 0 {
		t.Fatalf("exit %d %q", code, errb.String())
	}
	text := out.String()
	for _, want := range []string{"coder", "definition", "10", "8", "<100ms", "≥2s", "refused:backend 1", "no-symbol 1", "370", "other: 2"} {
		if !strings.Contains(text, want) {
			t.Errorf("table lacks %q:\n%s", want, text)
		}
	}
	out.Reset()
	if code := runCodeIntelUsage(context.Background(), []string{"--project", "demo", "--json", "--days", "45"}, read, &out, &errb); code != 0 {
		t.Fatalf("json exit %d %q", code, errb.String())
	}
	var back bus.CIUseUsage
	if err := json.Unmarshal(out.Bytes(), &back); err != nil || back.Rows[0].Calls != 10 || back.Other != 2 {
		t.Errorf("json %q %v", out.String(), err)
	}
	if strings.Join(asked, ",") != "demo 7,demo 45" {
		t.Errorf("asked %q", asked)
	}
	for _, args := range [][]string{{}, {"--project", "Demo!"}, {"--project", "demo", "--days", "0"}, {"--project", "demo", "--days", "46"},
		{"--project", "demo", "--days", "x"}, {"--project", "demo", "--days"}, {"--project", "demo", "--bogus"}, {"--project", "demo", "extra"}} {
		errb.Reset()
		if code := runCodeIntelUsage(context.Background(), args, read, &out, &errb); code != 2 || !strings.Contains(errb.String(), "usage: agentbus code-intel usage") {
			t.Errorf("%q: %d %q", args, code, errb.String())
		}
	}
	errb.Reset()
	fail := func(context.Context, string, int) (bus.CIUseUsage, error) {
		return bus.CIUseUsage{}, errors.New("broker down")
	}
	if code := runCodeIntelUsage(context.Background(), []string{"--project", "demo"}, fail, &out, &errb); code != 1 || !strings.Contains(errb.String(), "broker down") {
		t.Errorf("a read error: %d %q", code, errb.String())
	}
	// runCodeIntel routes usage: its own usage line on a bad flag.
	errb.Reset()
	if code := runCodeIntel([]string{"usage", "--days", "0"}, &errb); code != 2 || !strings.Contains(errb.String(), "usage: agentbus code-intel usage") {
		t.Errorf("routed: %d %q", code, errb.String())
	}
}

// The real count is bounded whole, the broker's dial and PING included
// (foureyes r1 F1): against a broker that accepts and never answers it
// returns within its timeout, and the next call pays no more.
func TestCICounterBoundedBySilentBroker(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	var held []net.Conn
	var mu sync.Mutex
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			mu.Lock()
			held = append(held, c) // accepted, never answered
			mu.Unlock()
		}
	}()
	t.Cleanup(func() {
		mu.Lock()
		defer mu.Unlock()
		for _, c := range held {
			c.Close()
		}
	})
	t.Setenv("XDG_DATA_HOME", t.TempDir()) // demo is on this silent Redis, not on a native broker
	t.Setenv("REDIS_URL", "redis://"+ln.Addr().String())
	t.Setenv(config.EnvName("broker.acl"), "off")
	const limit = 300 * time.Millisecond
	c := newCICounter(limit)
	defer c.Close()
	call := bus.CIUseCall{Agent: "coder", Tool: "symbols", Outcome: bus.CIUseAnswered}
	for i := 0; i < 2; i++ {
		began := time.Now()
		err := c.Count(context.Background(), "demo", call)
		if took := time.Since(began); err == nil || took > limit+250*time.Millisecond {
			t.Fatalf("count %d: %v after %v, want an error within %v", i, err, took, limit)
		}
	}
}
