package busmon

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/netbja/agent-bus-monitor/bus"
	"github.com/netbja/agent-bus-monitor/dispatch"
)

// Step E1 (2026-12-22-dev-review-design.md §E): the code-intel relay says
// where its language server stands, starting, indexing or ready, in the record
// every reader sees. The relay here is the built agentbus, started as the
// client of an agent starts it; its gopls is testdata/fakegopls, which the test
// drives. The relay runs only the binary its pin names, so this agentbus is
// built with that one's checksum in its pins, nothing else changed.

// relayBuild is the agentbus and the fake gopls it accepts.
var relayBuild struct {
	once            sync.Once
	agentbus, gopls string
	err             error
}

// buildRelay puts them in dir, a folder of their own inside busmon's build
// folder: one clean-up for both, and the agentbus beside busmon stays the one
// of this checkout.
func buildRelay(root, dir string) (agentbus, gopls string, err error) {
	run := func(args ...string) error {
		c := exec.Command("go", args...)
		c.Dir = root
		if out, err := c.CombinedOutput(); err != nil {
			return fmt.Errorf("go %s: %v\n%s", strings.Join(args, " "), err, out)
		}
		return nil
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", "", err
	}
	agentbus, gopls = filepath.Join(dir, "agentbus"), filepath.Join(dir, "gopls")
	if err := run("build", "-o", gopls, "./tests/acceptance/busmon/testdata/fakegopls"); err != nil {
		return "", "", err
	}
	bin, err := os.ReadFile(gopls)
	if err != nil {
		return "", "", err
	}
	real := filepath.Join(root, "codeintel", "pins.toml")
	pins, err := os.ReadFile(real)
	if err != nil {
		return "", "", err
	}
	// The first checksum of this platform in the file is gopls's, its first binary.
	re := regexp.MustCompile(`(?m)^("` + runtime.GOOS + "/" + runtime.GOARCH + `" = )"[0-9a-f]{64}"`)
	at := re.FindIndex(pins)
	if at == nil || !strings.Contains(string(pins[:at[0]]), `name = "gopls"`) {
		return "", "", fmt.Errorf("no pin of gopls for %s/%s in %s", runtime.GOOS, runtime.GOARCH, real)
	}
	ours := string(pins[:at[0]]) + re.ReplaceAllString(string(pins[at[0]:at[1]]), fmt.Sprintf(`$1"%x"`, sha256.Sum256(bin))) + string(pins[at[1]:])
	overlay, _ := json.Marshal(map[string]any{"Replace": map[string]string{real: filepath.Join(dir, "pins.toml")}})
	for name, body := range map[string][]byte{"pins.toml": []byte(ours), "overlay.json": overlay} {
		if err := os.WriteFile(filepath.Join(dir, name), body, 0o600); err != nil {
			return "", "", err
		}
	}
	return agentbus, gopls, run("build", "-overlay", filepath.Join(dir, "overlay.json"), "-o", agentbus, "./cmd/agentbus")
}

// Relay is one agentbus code-intel mcp of the agent coder, whose client this
// test process is.
type Relay struct {
	w    *World
	in   io.WriteCloser
	mu   sync.Mutex
	out  strings.Builder // its answers and its stderr
	next int
	seen int // files put in send/ so far
}

func (r *Relay) Write(b []byte) (int, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.out.Write(b)
}

func (r *Relay) said() string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.out.String()
}

func startRelay(t *testing.T, w *World) *Relay {
	t.Helper()
	dir := filepath.Join(filepath.Dir(binary(t)), "relay")
	relayBuild.once.Do(func() { relayBuild.agentbus, relayBuild.gopls, relayBuild.err = buildRelay(repoRoot(t), dir) })
	if relayBuild.err != nil {
		t.Fatal(relayBuild.err)
	}
	pins, err := os.ReadFile(filepath.Join(repoRoot(t), "codeintel", "pins.toml"))
	if err != nil {
		t.Fatal(err)
	}
	version := regexp.MustCompile(`(?m)^version = "([^"]+)"`).FindSubmatch(pins)
	if version == nil {
		t.Fatal("setup: the pins have no version")
	}
	bin := w.path(".local/share/agentbus/code-intel/" + string(version[1]) + "/bin")
	for _, d := range []string{bin, w.path("gopls/send"), w.path("repo")} {
		if err := os.MkdirAll(d, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	b, err := os.ReadFile(relayBuild.gopls)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(bin, "gopls"), b, 0o700); err != nil {
		t.Fatal(err)
	}
	w.write("repo/go.mod", "module demo\n\ngo 1.26\n")
	w.write("repo/a.go", "package demo\n\nfunc Foo() {}\n")
	for _, args := range [][]string{{"init", "-q", "-b", "main"}, {"add", "."},
		{"-c", "user.name=a", "-c", "user.email=a@example.invalid", "commit", "-q", "-m", "a"}} {
		c := exec.Command("git", args...)
		c.Dir = w.path("repo")
		c.Env = append(os.Environ(), "GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_SYSTEM=/dev/null")
		if out, err := c.CombinedOutput(); err != nil {
			t.Fatalf("setup: git %v: %v\n%s", args, err, out)
		}
	}
	w.write("config/agentbus/projects/"+w.Project+".toml", fmt.Sprintf("working_dir = %q\n", w.path("repo")))
	w.write("roles.toml", "schema_version = 2\n[defaults]\nprofile = \"p\"\n[profiles.p]\nclient = \"claude-code\"\nprovider = \"anthropic\"\nmodel = \"opus\"\noptions = { permission = \"manual\" }\n[roles.coder]\ntier = \"boot\"\n[roles.master]\ntier = \"boot\"\n")
	w.write("roles/coder.md", "coder\n")
	w.write("roles/master.md", "master\n")
	w.Set("code_intel.enabled", "true")
	w.Set("code_intel.soft_memory_ok", "true") // no cgroup of its own is needed here

	pid := os.Getpid()
	start, err := dispatch.ProcStart(pid)
	if err != nil {
		t.Skipf("this process's start: %v", err)
	}
	if _, err := w.Bus.Status(context.Background(), "coder", "idle", "", bus.AgentIdent{Pane: "t1", PID: pid, PIDStart: start}); err != nil {
		t.Fatal(err)
	}
	r := &Relay{w: w}
	c := exec.Command(relayBuild.agentbus, "code-intel", "mcp", "--project", w.Project, "--agent", "coder", "--role", "coder")
	c.Env = append(w.Env(), "ROLES_TOML="+w.path("roles.toml"))
	c.Dir, c.Stderr = w.path("repo"), r
	if r.in, err = c.StdinPipe(); err != nil {
		t.Fatal(err)
	}
	out, err := c.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := c.Start(); err != nil {
		t.Fatal(err)
	}
	go func() { _, _ = io.Copy(r, out) }()
	t.Cleanup(func() {
		_ = r.in.Close() // as the client's end: the relay stops its server and goes
		end := time.AfterFunc(10*time.Second, func() { _ = c.Process.Kill() })
		defer end.Stop()
		_ = c.Wait()
		if t.Failed() {
			t.Logf("the relay said:\n%s", r.said())
		}
	})
	r.request("initialize", `{"protocolVersion":"2025-06-18","capabilities":{},"clientInfo":{"name":"test","version":"1"}}`)
	r.send(`{"jsonrpc":"2.0","method":"notifications/initialized"}`)
	return r
}

func (r *Relay) send(line string) {
	r.w.t.Helper()
	if _, err := io.WriteString(r.in, line+"\n"); err != nil {
		r.w.t.Fatalf("the relay is gone: %v\n%s", err, r.said())
	}
}

func (r *Relay) request(method, params string) {
	r.w.t.Helper()
	r.next++
	r.send(fmt.Sprintf(`{"jsonrpc":"2.0","id":%d,"method":%q,"params":%s}`, r.next, method, params))
}

// Ask is the agent's own call, which starts the server at the first one.
func (r *Relay) Ask() {
	r.w.t.Helper()
	r.request("tools/call", fmt.Sprintf(`{"name":"symbols","arguments":{"path":%q,"query":"Foo"}}`, r.w.path("repo/a.go")))
}

// Server makes the language server send msg.
func (r *Relay) Server(msg string) {
	r.w.t.Helper()
	r.seen++
	tmp := fmt.Sprintf("gopls/send/%04d.tmp", r.seen)
	r.w.write(tmp, msg)
	if err := os.Rename(r.w.path(tmp), r.w.path(strings.TrimSuffix(tmp, ".tmp")+".json")); err != nil {
		r.w.t.Fatal(err)
	}
}

// Progress is one $/progress notification of token.
func (r *Relay) Progress(token, kind string) {
	r.w.t.Helper()
	r.Server(fmt.Sprintf(`{"jsonrpc":"2.0","method":"$/progress","params":{"token":%s,"value":{"kind":%q,"title":"Loading packages"}}}`, token, kind))
}

// Phases are the phases of the backends in coder's record, as written.
func (r *Relay) Phases() []string {
	r.w.t.Helper()
	var rec struct {
		Backends []struct{ Phase string }
	}
	raw, err := r.w.R.HGet(context.Background(), bus.HelpersKey(r.w.Project), "coder").Result()
	if err != nil || json.Unmarshal([]byte(raw), &rec) != nil {
		return nil
	}
	var out []string
	for _, b := range rec.Backends {
		out = append(out, b.Phase)
	}
	return out
}

// Until waits until the record holds one backend in phase.
func (r *Relay) Until(phase, why string) {
	r.w.t.Helper()
	for end := time.Now().Add(15 * time.Second); ; time.Sleep(20 * time.Millisecond) {
		got := r.Phases()
		if len(got) == 1 && got[0] == phase {
			return
		}
		if time.Now().After(end) {
			raw, _ := r.w.R.HGet(context.Background(), bus.HelpersKey(r.w.Project), "coder").Result()
			r.w.t.Fatalf("%s: phases %q, want %q\nthe record: %s\nthe relay said: %s", why, got, phase, raw, r.said())
		}
	}
}

// Stays fails the test when the record leaves phase within d.
func (r *Relay) Stays(phase, why string, d time.Duration) {
	r.w.t.Helper()
	for end := time.Now().Add(d); time.Now().Before(end); time.Sleep(20 * time.Millisecond) {
		if got := r.Phases(); len(got) != 1 || got[0] != phase {
			r.w.t.Fatalf("%s: phases %q, want it to stay %q", why, got, phase)
		}
	}
}

func (r *Relay) answer() { r.w.t.Helper(); r.w.write("gopls/answer", "") }

// The record follows the server: starting until it is initialized, indexing
// while any of its progress tokens is open, else ready, and nothing once it is
// gone.
func TestDrE1TheRelaySaysWhereItsServerStands(t *testing.T) {
	w := NewWorld(t, forPR(t, "drE1"))
	r := startRelay(t, w)
	r.Ask()
	r.Until("starting", "the server has not answered initialize")
	var b []byte
	for end := time.Now().Add(10 * time.Second); len(b) == 0; time.Sleep(20 * time.Millisecond) {
		if b, _ = os.ReadFile(w.path("gopls/initialize.json")); time.Now().After(end) {
			t.Fatal("setup: the server was not asked to initialize")
		}
	}
	var said struct {
		Capabilities struct {
			Window struct{ WorkDoneProgress bool }
		}
	}
	if json.Unmarshal(b, &said) != nil || !said.Capabilities.Window.WorkDoneProgress {
		t.Errorf("the relay tells the server that it takes no progress: %s", b)
	}
	r.answer()
	r.Until("ready", "the server is initialized and reports no work")

	r.Server(`{"jsonrpc":"2.0","id":1,"method":"window/workDoneProgress/create","params":{"token":"setup"}}`)
	r.Stays("ready", "a token is created, no work has begun", 300*time.Millisecond)
	r.Progress(`"setup"`, "begin")
	r.Until("indexing", "the server reports work")
	r.Progress(`7`, "begin") // a token is a text or a number
	r.Progress(`"setup"`, "report")
	r.Progress(`"setup"`, "end")
	r.Stays("indexing", "one of two pieces of work has ended", 500*time.Millisecond)
	r.Progress(`"other"`, "end") // never begun
	r.Stays("indexing", "the end of a token that never began", 300*time.Millisecond)
	r.Progress(`7`, "end")
	r.Until("ready", "all the work has ended")

	// A call answered meanwhile changes nothing.
	r.Progress(`"again"`, "begin")
	r.Until("indexing", "the server works again")
	r.Ask()
	r.Stays("indexing", "a call was answered", 500*time.Millisecond)
	r.Progress(`"again"`, "end")
	r.Until("ready", "that work has ended")
}

// A server that dies in the middle of its work leaves no backend that indexes
// for ever, and the next one starts from the beginning.
func TestDrE1AServerThatDiesLeavesNoPhase(t *testing.T) {
	w := NewWorld(t, forPR(t, "drE1"))
	r := startRelay(t, w)
	r.answer()
	r.Ask()
	r.Until("ready", "the server is initialized")
	r.Progress(`"setup"`, "begin")
	r.Until("indexing", "the server reports work")
	w.write("gopls/die", "")
	for end := time.Now().Add(15 * time.Second); len(r.Phases()) > 0; time.Sleep(20 * time.Millisecond) {
		if time.Now().After(end) {
			t.Fatalf("the server is dead, and the record says %q", r.Phases())
		}
	}
	r.Ask()
	r.Until("ready", "a new server is initialized, and has reported no work")
}

// Many reports of one piece of work are one phase: the record is written when
// the phase changes, not at each of them.
func TestDrE1AReportIsNoWrite(t *testing.T) {
	w := NewWorld(t, forPR(t, "drE1"))
	r := startRelay(t, w)
	r.answer()
	r.Ask()
	r.Until("ready", "the server is initialized")
	r.Progress(`"setup"`, "begin")
	r.Until("indexing", "the server reports work")
	at := func() string {
		raw, _ := w.R.HGet(context.Background(), bus.HelpersKey(w.Project), "coder").Result()
		return raw
	}
	before := at()
	for range 50 {
		r.Progress(`"setup"`, "report")
	}
	r.Progress(`"last"`, "begin")
	time.Sleep(time.Second)
	if left, _ := filepath.Glob(w.path("gopls/send/*.json")); len(left) > 0 {
		t.Fatalf("setup: %d messages not sent", len(left))
	}
	if after := at(); after != before {
		t.Errorf("reports of one phase wrote the record again:\n%s\n%s", before, after)
	}
}
