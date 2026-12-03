package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/netbja/agent-bus-monitor/bus"
	"github.com/netbja/agent-bus-monitor/codeintel"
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
	helperErr error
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
			return f.helperErr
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
	// No role is offered rename until one is built (spec r12, Q8).
	if strings.Join(f.asked, ",") != "demo/coder" || !strings.Contains(f.out.String(), `"symbols"`) || strings.Contains(f.out.String(), `"rename"`) || f.err.Len() != 0 {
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
	if out := f.out.String(); !strings.Contains(out, "no code-intel backend for this worktree") || !strings.Contains(out, `"branch":"dev"`) ||
		!strings.Contains(out, `"dirty":true`) {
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

// codeIntelFakeMCP is a fake MCP backend: it answers initialize, and each
// tools/call with its tool, arguments, directory and GOTOOLCHAIN, after
// appending the tool to AGENTBUS_FAKE_CALLS.
func codeIntelFakeMCP() {
	sc := bufio.NewScanner(os.Stdin)
	out := json.NewEncoder(os.Stdout)
	for sc.Scan() {
		var q struct {
			ID     json.RawMessage `json:"id"`
			Method string          `json:"method"`
			Params struct {
				Name      string         `json:"name"`
				Arguments map[string]any `json:"arguments"`
			} `json:"params"`
		}
		if json.Unmarshal(sc.Bytes(), &q) != nil || len(q.ID) == 0 {
			continue
		}
		switch q.Method {
		case "initialize":
			out.Encode(map[string]any{"jsonrpc": "2.0", "id": q.ID, "result": map[string]any{"protocolVersion": "2025-06-18", "capabilities": map[string]any{"tools": map[string]any{}}, "serverInfo": map[string]any{"name": "fake", "version": "1"}}})
		case "tools/call":
			f, _ := os.OpenFile(os.Getenv("AGENTBUS_FAKE_CALLS"), os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
			fmt.Fprintln(f, q.Params.Name)
			f.Close()
			wd, _ := os.Getwd()
			text, _ := json.Marshal(map[string]any{"tool": q.Params.Name, "args": q.Params.Arguments, "dir": wd, "toolchain": os.Getenv("GOTOOLCHAIN")})
			out.Encode(map[string]any{"jsonrpc": "2.0", "id": q.ID, "result": map[string]any{"content": []any{map[string]any{"type": "text", "text": string(text)}}}})
		default:
			out.Encode(map[string]any{"jsonrpc": "2.0", "id": q.ID, "error": map[string]any{"code": -32601, "message": "no"}})
		}
	}
}

// The command's relay starts a backend from §3's server table (go.mod: the
// gopls entry, its mapping compiled in), here the fake MCP backend in its
// place: a Go worktree's symbols call reaches it as go_search{query}, in the
// worktree, GOTOOLCHAIN=local; a path outside the project's worktrees is
// refused and starts nothing (code-intel step 1h).
func TestRunCodeIntelMCPRelayStartsBackend(t *testing.T) {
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
	call := func(id int, path string) string {
		return `{"jsonrpc":"2.0","id":` + fmt.Sprint(id) + `,"method":"tools/call","params":{"name":"symbols","arguments":{"path":"` + path + `","query":"Foo"}}}` + "\n"
	}
	f := verifiedRelay(call(1, outside) + call(2, file))
	f.repo = repo
	d := f.deps()
	d.Pool = func() (*codeintel.Pool, error) {
		return &codeintel.Pool{Servers: codeintel.DefaultServers, Env: []string{"PATH=" + os.Getenv("PATH")},
			Memory: &codeintel.Memory{SoftOK: true, Cap: 1 << 50, Client: os.Getpid()},
			Command: func(s codeintel.Server, w codeintel.Worktree, env []string, cgroup string) (*exec.Cmd, error) {
				started = append(started, s.Name+" "+strings.Join(s.Argv, " ")+" in "+w.Path)
				c := exec.Command(os.Args[0], "-test.run=^$")
				c.Env = append(env, "AGENTBUS_E2E_FAKE=mcp", "AGENTBUS_FAKE_CALLS="+calls)
				return c, nil
			}}, nil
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
	var a struct {
		Tool      string         `json:"tool"`
		Args      map[string]any `json:"args"`
		Dir       string         `json:"dir"`
		Toolchain string         `json:"toolchain"`
	}
	if err := json.Unmarshal([]byte(rep.Result.Content[0].Text), &a); err != nil {
		t.Fatalf("backend answer %q: %v", rep.Result.Content[0].Text, err)
	}
	if a.Tool != "go_search" || len(a.Args) != 1 || a.Args["query"] != "Foo" || a.Dir != repo || a.Toolchain != "local" {
		t.Errorf("backend got %+v", a)
	}
	if !slices.Equal(started, []string{"gopls gopls mcp in " + repo}) {
		t.Errorf("started %q", started)
	}
	if b, _ := os.ReadFile(calls); string(b) != "go_search\n" {
		t.Errorf("backend calls %q", b)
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
	if b, _ := os.ReadFile(calls); string(b) != "go_search\n" {
		t.Errorf("backend calls after: %q", b)
	}
}

// The real pool: §3's table under this binary's watchdog, the backend's
// environment git's and Go's module settings, never GOTOOLCHAIN or GIT_*.
func TestRelayBackendRealPool(t *testing.T) {
	p, err := realPool()
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(p.Servers, codeintel.DefaultServers) || p.Memory == nil || p.Memory.Client != os.Getppid() || p.Memory.SoftOK {
		t.Fatalf("pool %+v memory %+v", p, p.Memory)
	}
	exe, _ := os.Executable()
	c, err := p.Command(codeintel.DefaultServers[0], codeintel.Worktree{Path: "/w"}, nil, "")
	if err != nil {
		t.Fatal(err)
	}
	if got := strings.Join(c.Args, " "); !strings.HasPrefix(got, exe+" code-intel watch --parent ") || !strings.HasSuffix(got, " -- gopls mcp") {
		t.Errorf("argv %q", got)
	}
	env := backendEnv([]string{"PATH=/bin", "HOME=/h", "GOPATH=/g", "GOFLAGS=-mod=mod", "GOTOOLCHAIN=auto", "GIT_DIR=/x", "AGENT_BUS_AGENT=master"})
	if strings.Join(env, " ") != "PATH=/bin HOME=/h GOPATH=/g GOFLAGS=-mod=mod" {
		t.Errorf("env %q", env)
	}
}
