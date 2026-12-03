package codeintel

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/netbja/agent-bus-monitor/cgroot"
)

// goplsPool is the fake MCP backend under the gopls server entry: its kind's
// compiled mapping, the fake's argv.
func goplsPool(t *testing.T) (*Pool, string) {
	t.Helper()
	p, calls := fakePool(t)
	p.Servers[0].Name, p.Servers[0].Kind = "gopls", "gopls"
	return p, calls
}

// goplsRelay is a coder's relay over one Go worktree, its pool the fake
// gopls; link is a symlink to the worktree's directory.
func goplsRelay(t *testing.T) (c *rpc, w Worktree, link string, p *Pool, calls string) {
	t.Helper()
	p, calls = goplsPool(t)
	w = goTree(t)
	touch(t, filepath.Join(w.Path, "a.go"))
	link = filepath.Join(t.TempDir(), "link")
	if err := os.Symlink(w.Path, link); err != nil {
		t.Fatal(err)
	}
	r := relayFor("coder", nil, Trees{Project: "demo", List: []Worktree{w}})
	r.Pool = p
	return serve(t, r), w, link, p, calls
}

func toolCall(name, args string) string {
	return `{"name":"` + name + `","arguments":` + args + `}`
}

// Each mapped call reaches gopls as its tool, with gopls's argument names,
// the path absolute with its symlinks resolved, and nothing else the agent
// sent (spec §3 r11, step 1h).
func TestRelayBackendGoplsMapping(t *testing.T) {
	c, w, link, _, calls := goplsRelay(t)
	file := filepath.Join(w.Path, "a.go")
	for i, x := range []struct {
		call string
		tool string
		args map[string]any
	}{
		{toolCall("symbols", `{"path":"`+link+`/a.go","query":"Foo"}`), "go_search", map[string]any{"query": "Foo"}},
		{toolCall("references", `{"path":"`+link+`/a.go","symbol":"T.M"}`), "go_symbol_references", map[string]any{"file": file, "symbol": "T.M"}},
	} {
		text, isErr := callText(t, c.call(i+1, "tools/call", x.call))
		if isErr {
			t.Fatalf("%s refused: %q", x.tool, text)
		}
		var a answer
		if err := json.Unmarshal([]byte(text[:strings.Index(text, "\n")]), &a); err != nil {
			t.Fatalf("%q: %v", text, err)
		}
		got, _ := json.Marshal(a.Args)
		want, _ := json.Marshal(x.args)
		if a.Tool != x.tool || string(got) != string(want) {
			t.Errorf("forwarded %s %s, want %s %s", a.Tool, got, x.tool, want)
		}
		if !strings.Contains(text, "read "+w.Path+" at ") {
			t.Errorf("no revision: %q", text)
		}
	}
	if got := callsOf(t, calls); !slices.Equal(got, []string{"go_search", "go_symbol_references"}) {
		t.Errorf("backend calls %v", got)
	}
}

// Every refusal of §3's table is said before any backend starts, and the
// backend gets no call: both forms or neither, a form gopls does not take,
// symbols without a query, the tools gopls lacks, and rename.
func TestRelayBackendGoplsRefusals(t *testing.T) {
	c, w, _, p, calls := goplsRelay(t)
	file := filepath.Join(w.Path, "a.go")
	for i, x := range []struct{ call, want string }{
		{toolCall("references", `{"path":"`+file+`","line":1,"column":2,"symbol":"Foo"}`), "references: give either line and column, or symbol"},
		{toolCall("definition", `{"path":"`+file+`"}`), "definition: give either line and column, or symbol"},
		{toolCall("references", `{"path":"`+file+`","symbol":"  "}`), "references: symbol is empty"},
		{toolCall("callers", `{"path":"`+file+`","symbol":"Foo"}`), "callers: takes line and column, not symbol"},
		{toolCall("symbols", `{"path":"`+file+`","line":1,"column":1}`), "symbols takes path and query only"},
		{toolCall("references", `{"path":"`+file+`","line":1,"column":2}`), "the gopls backend's references takes a symbol: give symbol (Foo, T.M, lib.Bar)"},
		{toolCall("symbols", `{"path":"`+file+`"}`), "the gopls backend needs a query: use grep"},
		{toolCall("symbols", `{"path":"`+file+`","query":" "}`), "the gopls backend needs a query: use grep"},
		{toolCall("definition", `{"path":"`+file+`","symbol":"Foo"}`), "the gopls backend has no definition: use grep and the files; use symbols with the name as query"},
		{toolCall("callers", `{"path":"`+file+`","line":1,"column":2}`), "the gopls backend has no callers: use grep and the files; use references on the function"},
		{toolCall("implementations", `{"path":"`+file+`","line":1,"column":2}`), "the gopls backend has no implementations: use grep and the files"},
		{toolCall("rename", `{"path":"`+file+`","line":1,"column":2,"new_name":"Bar"}`), "the gopls backend has no rename: use your editor's tools and git diff"},
	} {
		text, isErr := callText(t, c.call(i+1, "tools/call", x.call))
		if !isErr || !strings.Contains(text, x.want) {
			t.Errorf("%s: %v %q, want %q", x.call, isErr, text, x.want)
		}
	}
	if len(p.Running()) != 0 || len(callsOf(t, calls)) != 0 {
		t.Errorf("a refusal started %v, called %v", p.Running(), callsOf(t, calls))
	}
}

// rename is listed for no role, and a reviewer's rename call is an unknown
// tool, refused before any read (§7, r12).
func TestRelayBackendNoRename(t *testing.T) {
	for _, role := range []string{"coder", "coder2", "foureyes", "reviewer-codex"} {
		c := serve(t, relayFor(role, nil, Trees{}))
		if got := toolNames(t, c.call(1, "tools/list", "")); slices.Contains(got, "rename") {
			t.Errorf("%s offered rename: %v", role, got)
		}
	}
	p, calls := goplsPool(t)
	w := goTree(t)
	r := relayFor("foureyes", nil, Trees{Project: "demo", List: []Worktree{w}})
	r.Pool = p
	c := serve(t, r)
	if text, isErr := callText(t, c.call(1, "tools/call", toolCall("rename", `{"path":"`+w.Path+`/go.mod","line":1,"column":1,"new_name":"x"}`))); !isErr || !strings.Contains(text, "unknown tool rename") {
		t.Errorf("reviewer rename: %v %q", isErr, text)
	}
	if len(p.Running()) != 0 || len(callsOf(t, calls)) != 0 {
		t.Errorf("a reviewer's rename reached the backend")
	}
}

// A server entry names a kind; the mapping is the kind's, compiled in. An
// entry of a kind the relay does not know starts nothing, whatever its
// name or argv: a setting cannot add a tool mapping (§3, §9 r11).
func TestBackendMappingIsCompiled(t *testing.T) {
	for _, k := range []string{"", "edit_file", "mcp-language-server"} {
		p, calls := goplsPool(t)
		p.Servers[0].Kind = k
		w := goTree(t)
		q := "Foo"
		res := p.Call(context.Background(), w, "symbols", Call{File: w.Path, Query: &q})
		if !res.IsError || !strings.Contains(res.Content[0].Text, "has no tool mapping") || len(p.Running()) != 0 || len(callsOf(t, calls)) != 0 {
			t.Errorf("kind %q: %+v, running %v", k, res, p.Running())
		}
	}
	// The table as built: go.mod selects gopls mcp, of kind gopls, whose
	// mapping lists only go_search and go_symbol_references.
	if len(DefaultServers) != 1 || DefaultServers[0].Kind != "gopls" || !slices.Equal(DefaultServers[0].Markers, []string{"go.mod"}) ||
		!slices.Equal(DefaultServers[0].Argv, []string{"gopls", "mcp"}) {
		t.Errorf("servers %+v", DefaultServers)
	}
	var tools []string
	for rt, m := range kinds["gopls"].Tools {
		tools = append(tools, rt+"="+m.Tool)
	}
	slices.Sort(tools)
	if !slices.Equal(tools, []string{"references=go_symbol_references", "symbols=go_search"}) {
		t.Errorf("gopls maps %v", tools)
	}
}

// A real gopls mcp on a scratch module, when gopls is on PATH (skipped
// otherwise): go_search and go_symbol_references answer through §3's
// mapping (step 1h).
func TestBackendRealGopls(t *testing.T) {
	gopls, err := exec.LookPath("gopls")
	if err != nil {
		t.Skip("gopls is not installed")
	}
	w := goTree(t)
	os.WriteFile(filepath.Join(w.Path, "go.mod"), []byte("module scratch\n\ngo 1.22\n"), 0o644)
	file := filepath.Join(w.Path, "a.go")
	os.WriteFile(file, []byte("package scratch\n\ntype T struct{}\n\nfunc (T) M() {}\n\nfunc Foo() { T{}.M() }\n"), 0o644)
	p := &Pool{Servers: []Server{{Name: "gopls", Kind: "gopls", Markers: []string{"go.mod"}, Argv: []string{gopls, "mcp"}}},
		Env:    os.Environ(),
		Memory: &Memory{Root: &fakeRoot{mode: cgroot.ModeSoft}, SoftOK: true, Cap: 1 << 50, Client: os.Getpid()},
		Command: func(s Server, _ Worktree, env []string, _ string) (*exec.Cmd, error) {
			c := exec.Command(s.Argv[0], s.Argv[1:]...)
			c.Env = env
			return c, nil
		}}
	t.Cleanup(p.Close)
	ctx := context.Background()
	q, sym := "Foo", "T.M"
	if res := p.Call(ctx, w, "symbols", Call{File: file, Query: &q}); res.IsError || len(res.Content) == 0 || !strings.Contains(res.Content[0].Text, "Foo") {
		t.Errorf("go_search: %+v", res)
	}
	if res := p.Call(ctx, w, "references", Call{File: file, Symbol: &sym}); res.IsError || len(res.Content) == 0 || !strings.Contains(res.Content[0].Text, "a.go") {
		t.Errorf("go_symbol_references: %+v", res)
	}
}
