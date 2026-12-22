package codeintel

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"
)

// code-intel step 1d: the relay, agentbus code-intel mcp, without backends.
// MCP over stdio (JSON-RPC 2.0, one message per line); the launch checked
// before any tool is offered (§7); rename listed only for a role outside the
// read-only ones; every call's path resolved to its deepest worktree or
// refused (§4); each answer carrying the revision it read (§3).

func verified() Identity {
	return Identity{Found: true, SnapPID: 4242, SnapStart: 987654, ParentPID: 4242, ParentStart: 987654,
		Roles: []string{"master", "coder", "foureyes"}}
}

func TestCheckLaunch(t *testing.T) {
	ok := Launch{Project: "demo", Agent: "coder", Role: "coder"}
	if err := CheckLaunch(ok, verified()); err != nil {
		t.Fatalf("a verified launch refused: %v", err)
	}
	for name, c := range map[string]struct {
		l  Launch
		id func(*Identity)
	}{
		"no snapshot":      {ok, func(i *Identity) { i.Found = false }},
		"unverified":       {ok, func(i *Identity) { i.SnapPID, i.SnapStart = 0, 0 }},
		"another parent":   {ok, func(i *Identity) { i.ParentPID = 4243 }},
		"a recycled pid":   {ok, func(i *Identity) { i.ParentStart = 987655 }},
		"no parent start":  {ok, func(i *Identity) { i.ParentStart = 0; i.SnapStart = 0 }},
		"role is not name": {Launch{Project: "demo", Agent: "coder", Role: "foureyes"}, func(*Identity) {}},
		"role not in file": {Launch{Project: "demo", Agent: "coder9", Role: "coder9"}, func(*Identity) {}},
		"no roles read":    {ok, func(i *Identity) { i.Roles = nil }},
		"empty role":       {Launch{Project: "demo", Agent: "", Role: ""}, func(*Identity) {}},
	} {
		id := verified()
		c.id(&id)
		err := CheckLaunch(c.l, id)
		if err == nil || !strings.HasPrefix(err.Error(), "code-intel: launch identity not verified") {
			t.Errorf("%s: %v", name, err)
		}
	}
}

// rpc drives a relay over a pipe: each request one line, each answer read
// back, decoded.
// Its output is read as it comes, so a reply the test did not expect never
// blocks the relay: it surfaces as the next read, and fails the test.
type rpc struct {
	t   *testing.T
	in  *io.PipeWriter
	out chan string
	end chan error
}

func serve(t *testing.T, r *Relay) *rpc {
	t.Helper()
	inR, inW := io.Pipe()
	outR, outW := io.Pipe()
	c := &rpc{t: t, in: inW, out: make(chan string, 64), end: make(chan error, 1)}
	go func() { c.end <- r.Serve(context.Background(), inR, outW); outW.Close() }()
	go func() {
		br := bufio.NewReader(outR)
		for {
			line, err := br.ReadString('\n')
			if err != nil {
				close(c.out)
				return
			}
			c.out <- line
		}
	}()
	t.Cleanup(func() { inW.Close() })
	return c
}

func (c *rpc) send(line string) {
	c.t.Helper()
	if _, err := io.WriteString(c.in, line+"\n"); err != nil {
		c.t.Fatal(err)
	}
}

type reply struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id"`
	Result  json.RawMessage `json:"result"`
	Error   *struct {
		Code    int    `json:"code"`
		Message string `json:"message"`
	} `json:"error"`
}

func (c *rpc) read() reply {
	c.t.Helper()
	var line string
	select {
	case l, open := <-c.out:
		if !open {
			c.t.Fatal("no reply: the relay's output closed")
		}
		line = l
	case <-time.After(5 * time.Second):
		c.t.Fatal("no reply within 5s")
	}
	var r reply
	if err := json.Unmarshal([]byte(line), &r); err != nil || r.JSONRPC != "2.0" {
		c.t.Fatalf("reply %q: %v", line, err)
	}
	return r
}

func (c *rpc) call(id int, method, params string) reply {
	c.t.Helper()
	if params == "" {
		params = "{}"
	}
	c.send(`{"jsonrpc":"2.0","id":` + itoa(id) + `,"method":"` + method + `","params":` + params + `}`)
	r := c.read()
	if string(r.ID) != itoa(id) {
		c.t.Fatalf("reply to %s, want %d", r.ID, id)
	}
	return r
}

func itoa(n int) string { b, _ := json.Marshal(n); return string(b) }

func relayFor(role string, id error, trees Trees) *Relay {
	return &Relay{Project: "demo", Role: role, ReadOnly: DefaultReadOnlyRoles, Identity: id,
		Owns:  func(_ context.Context, branch string) (bool, error) { return branch == "dev", nil },
		Trees: func(context.Context) (Trees, error) { return trees, nil },
		Stamp: func(_ context.Context, w Worktree) (Revision, error) {
			return Revision{Worktree: w.Path, Branch: w.Branch, Head: w.Head, Dirty: true}, nil
		}}
}

func toolNames(t *testing.T, r reply) []string {
	t.Helper()
	var res struct {
		Tools []struct {
			Name        string          `json:"name"`
			InputSchema json.RawMessage `json:"inputSchema"`
		} `json:"tools"`
	}
	if r.Error != nil || json.Unmarshal(r.Result, &res) != nil {
		t.Fatalf("tools/list: %+v %s", r.Error, r.Result)
	}
	var out []string
	for _, x := range res.Tools {
		if len(x.InputSchema) == 0 {
			t.Errorf("%s has no input schema", x.Name)
		}
		out = append(out, x.Name)
	}
	return out
}

func TestRelayHandshake(t *testing.T) {
	c := serve(t, relayFor("coder", nil, Trees{Project: "demo"}))
	r := c.call(1, "initialize", `{"protocolVersion":"2025-06-18","capabilities":{},"clientInfo":{"name":"t","version":"1"}}`)
	var init struct {
		ProtocolVersion string `json:"protocolVersion"`
		Capabilities    struct {
			Tools *struct{} `json:"tools"`
		} `json:"capabilities"`
		ServerInfo struct {
			Name string `json:"name"`
		} `json:"serverInfo"`
	}
	if r.Error != nil || json.Unmarshal(r.Result, &init) != nil || init.ProtocolVersion != "2025-06-18" ||
		init.Capabilities.Tools == nil || init.ServerInfo.Name != "code-intel" {
		t.Fatalf("initialize: %+v %s", r.Error, r.Result)
	}
	// An older version it knows is echoed; one it does not know is answered
	// with its own.
	if r := c.call(9, "initialize", `{"protocolVersion":"2024-11-05"}`); !strings.Contains(string(r.Result), `"protocolVersion":"2024-11-05"`) {
		t.Fatalf("a known older version: %s", r.Result)
	}
	if r := c.call(2, "initialize", `{"protocolVersion":"1999-01-01"}`); !strings.Contains(string(r.Result), `"protocolVersion":"`+protocolVersion+`"`) {
		t.Fatalf("an unknown version: %s", r.Result)
	}
	c.send(`{"jsonrpc":"2.0","method":"notifications/initialized"}`) // a notification: no reply
	if r := c.call(3, "ping", ""); r.Error != nil || string(r.Result) != "{}" {
		t.Fatalf("ping: %+v %s", r.Error, r.Result)
	}
	if r := c.call(4, "resources/list", ""); r.Error == nil || r.Error.Code != -32601 {
		t.Fatalf("an unknown method: %+v", r.Error)
	}
	c.send(`{not json`)
	if r := c.read(); r.Error == nil || r.Error.Code != -32700 || string(r.ID) != "null" {
		t.Fatalf("a parse error: %+v %s", r.Error, r.ID)
	}
	c.send(`[{"jsonrpc":"2.0","id":5,"method":"ping"}]`)
	if r := c.read(); r.Error == nil || r.Error.Code != -32600 {
		t.Fatalf("a batch: %+v", r.Error)
	}
	c.send(`{"jsonrpc":"1.0","id":6,"method":"ping"}`)
	if r := c.read(); r.Error == nil || r.Error.Code != -32600 || string(r.ID) != "6" {
		t.Fatalf("not 2.0: %+v", r.Error)
	}
	// Its stdin closed, it returns: the relay ends with its client (§5).
	c.in.Close()
	if err := <-c.end; err != nil {
		t.Fatalf("Serve at EOF: %v", err)
	}
}

// One line longer than the limit is refused whole, and the next is read.
func TestRelayLongLine(t *testing.T) {
	c := serve(t, relayFor("coder", nil, Trees{Project: "demo"}))
	c.send(`{"jsonrpc":"2.0","id":1,"method":"ping","params":{"pad":"` + strings.Repeat("x", maxLine) + `"}}`)
	if r := c.read(); r.Error == nil || r.Error.Code != -32700 {
		t.Fatalf("an over-long line: %+v", r.Error)
	}
	if r := c.call(2, "ping", ""); r.Error != nil {
		t.Fatalf("after a long line: %+v", r.Error)
	}
}

// The five read tools for every verified role; rename, which the relay
// applies itself from step 1i (§3.1, Q8 A), only outside the read-only
// roles (§7).
func TestRelayToolsPerRole(t *testing.T) {
	read := []string{"symbols", "definition", "references", "callers", "implementations"}
	for role, want := range map[string][]string{
		"coder": append(slices.Clone(read), "rename"), "coder2": append(slices.Clone(read), "rename"),
		"foureyes": read, "reviewer-codex": read,
	} {
		if got := toolNames(t, serve(t, relayFor(role, nil, Trees{})).call(1, "tools/list", "")); strings.Join(got, ",") != strings.Join(want, ",") {
			t.Errorf("%s: %v", role, got)
		}
	}
	unverified := errors.New("code-intel: launch identity not verified: no snapshot")
	c := serve(t, relayFor("coder", unverified, Trees{}))
	if got := toolNames(t, c.call(1, "tools/list", "")); len(got) != 0 {
		t.Errorf("an unverified launch offers %v", got)
	}
	if text, isErr := callText(t, c.call(2, "tools/call", `{"name":"symbols","arguments":{"path":"/x"}}`)); !isErr || !strings.Contains(text, "launch identity not verified") {
		t.Errorf("an unverified call: %v %q", isErr, text)
	}
}

// callText is a tools/call reply as the agent sees it, and whether it is an
// error: Claude Code shows the model structuredContent when a reply has one,
// and content only when it has none.
func callText(t *testing.T, r reply) (string, bool) {
	t.Helper()
	if r.Error != nil {
		t.Fatalf("tools/call: a protocol error %+v", r.Error)
	}
	var res struct {
		Content []struct {
			Type string `json:"type"`
			Text string `json:"text"`
		} `json:"content"`
		Structured json.RawMessage `json:"structuredContent"`
		IsError    bool            `json:"isError"`
	}
	if err := json.Unmarshal(r.Result, &res); err != nil || len(res.Content) == 0 || res.Content[0].Type != "text" {
		t.Fatalf("tools/call result %s: %v", r.Result, err)
	}
	if len(res.Structured) > 0 {
		return string(res.Structured), res.IsError
	}
	var b strings.Builder
	for _, x := range res.Content {
		b.WriteString(x.Text + "\n")
	}
	return b.String(), res.IsError
}

var revisionRE = regexp.MustCompile(`(?m)^read (\S+) at (\S*?)(?: \((\S+)\))?(, with uncommitted changes)?$`)

// callRevision is the revision the agent reads in a reply; nil for none.
func callRevision(t *testing.T, r reply) *Revision {
	t.Helper()
	text, _ := callText(t, r)
	m := revisionRE.FindStringSubmatch(text)
	if m == nil {
		return nil
	}
	return &Revision{Worktree: m[1], Head: m[2], Branch: m[3], Dirty: m[4] != ""}
}

// Every tool's answer reaches the agent, with the revision it read: G4 found
// each one showing the revision alone.
func TestRelayShowsTheAnswer(t *testing.T) {
	l := newLSPWorld(t)
	a := l.file("a.go")
	item := `{"name":"Foo","kind":12,"uri":"` + fileURI(a) + `","range":` + lspRange(3, 0, 3, 13) + `,"selectionRange":` + lspRange(3, 5, 3, 8) + `}`
	l.answer(map[string]string{
		"textDocument/documentSymbol":       `[` + item + `]`,
		"textDocument/definition":           lspLoc(a, 3, 5),
		"textDocument/references":           `[` + lspLoc(a, 3, 5) + `,` + lspLoc(a, 5, 13) + `]`,
		"textDocument/prepareCallHierarchy": `[` + item + `]`,
		"callHierarchy/incomingCalls":       `[{"from":{"name":"Bar","uri":"` + fileURI(a) + `"},"fromRanges":[` + lspRange(5, 13, 5, 16) + `]}]`,
		"textDocument/implementation":       lspLoc(a, 5, 5),
		"textDocument/prepareRename":        lspRange(3, 5, 3, 8),
		"textDocument/rename":               `{"changes":{"` + fileURI(a) + `":[{"range":` + lspRange(3, 5, 3, 8) + `,"newText":"Baz"}]}}`,
	})
	r := relayFor("coder", nil, Trees{Project: "demo", List: []Worktree{l.w}})
	r.Pool = l.p
	c := serve(t, r)
	for i, x := range []struct {
		tool, args string
		want       []string
	}{
		{"symbols", ``, []string{"a.go:4:6", "Foo"}},
		{"definition", `,"line":6,"column":14`, []string{"a.go:4:6  func Foo() {}"}},
		{"references", `,"line":4,"column":6`, []string{"a.go:4:6  func Foo() {}", "a.go:6:14  func Bar() { Foo() }"}},
		{"callers", `,"line":4,"column":6`, []string{"a.go:6:14", "Bar"}},
		{"implementations", `,"line":4,"column":6`, []string{"a.go:6:6  func Bar() { Foo() }"}},
		{"rename", `,"line":4,"column":6,"new_name":"Baz"`, []string{"a.go", "git diff is the preview"}}, // last: it writes a.go
	} {
		rep := c.call(i+1, "tools/call", `{"name":"`+x.tool+`","arguments":{"path":"`+a+`"`+x.args+`}}`)
		text, isErr := callText(t, rep)
		if isErr {
			t.Errorf("%s refused: %q", x.tool, text)
		}
		for _, want := range x.want {
			if !strings.Contains(text, want) {
				t.Errorf("%s: the agent sees %q, want %q", x.tool, text, want)
			}
		}
		if rev := callRevision(t, rep); rev == nil || *rev != (Revision{Worktree: l.w.Path, Branch: "dev", Head: l.w.Head, Dirty: true}) {
			t.Errorf("%s: revision %+v", x.tool, rev)
		}
	}
}

func TestRelayCallResolvesTheWorktree(t *testing.T) {
	main := t.TempDir()
	nested := filepath.Join(main, ".worktrees", "task")
	mkdir(t, nested)
	sibling := main + "c" // /a/bc is not inside /a/b
	mkdir(t, sibling)
	main, nested, sibling = resolve(t, main), resolve(t, nested), resolve(t, sibling)
	touch(t, filepath.Join(nested, "x.go"), filepath.Join(main, "go.mod"), filepath.Join(sibling, "x.go"))
	trees := Trees{Project: "demo", List: []Worktree{
		{Path: main, Branch: "dev", Head: "aaaa"},
		{Path: nested, Branch: "coder/task", Head: "bbbb"},
	}}
	c := serve(t, relayFor("coder", nil, trees))
	id := 0
	call := func(args string) reply {
		id++
		return c.call(id, "tools/call", `{"name":"definition","arguments":`+args+`}`)
	}
	at := func(p string) string { b, _ := json.Marshal(p); return string(b) }

	// A file in the nested worktree is read there, and says so.
	r := call(`{"path":` + at(filepath.Join(nested, "x.go")) + `,"line":3,"column":7}`)
	text, isErr := callText(t, r)
	rev := callRevision(t, r)
	if !isErr || rev == nil || rev.Worktree != nested || rev.Branch != "coder/task" || rev.Head != "bbbb" || !rev.Dirty {
		t.Fatalf("nested: %v %+v %q", isErr, rev, text)
	}
	if !strings.Contains(text, "no code-intel backend for this worktree") || !strings.Contains(text, "use grep") ||
		!strings.Contains(text, nested) || !strings.Contains(text, "bbbb") {
		t.Fatalf("nested text %q", text)
	}
	// The main checkout's own file is read in the main checkout.
	if rev := callRevision(t, call(`{"path":`+at(filepath.Join(main, "go.mod"))+`,"line":1,"column":1}`)); rev == nil || rev.Worktree != main {
		t.Fatalf("main: %+v", rev)
	}
	// Refused, with no revision: outside every worktree, the sibling
	// sharing a prefix, a relative path.
	for _, p := range []string{filepath.Join(sibling, "x.go"), "/nonexistent/x.go", "x.go"} {
		r := call(`{"path":` + at(p) + `,"line":1,"column":1}`)
		text, isErr := callText(t, r)
		if !isErr || callRevision(t, r) != nil || !(strings.Contains(text, "not a worktree of demo") || strings.Contains(text, "not an absolute path")) {
			t.Errorf("%s: %v %q", p, isErr, text)
		}
	}
}

func TestRelayCallArguments(t *testing.T) {
	dir := resolve(t, t.TempDir())
	trees := Trees{Project: "demo", List: []Worktree{{Path: dir, Branch: "dev", Head: "aaaa"}}}
	touch(t, filepath.Join(dir, "a.go"))
	file := `"` + filepath.Join(dir, "a.go") + `"`
	for name, c := range map[string]struct {
		role, params, want string
	}{
		"no path":          {"coder", `{"name":"symbols","arguments":{}}`, "path is required"},
		"empty path":       {"coder", `{"name":"symbols","arguments":{"path":""}}`, "path is required"},
		"path not text":    {"coder", `{"name":"symbols","arguments":{"path":7}}`, "invalid arguments"},
		"no line":          {"coder", `{"name":"references","arguments":{"path":` + file + `,"column":1}}`, "line and column are required"},
		"line 0":           {"coder", `{"name":"callers","arguments":{"path":` + file + `,"line":0,"column":1}}`, "line and column are required"},
		"no new name":      {"coder", `{"name":"rename","arguments":{"path":` + file + `,"line":1,"column":1}}`, "new_name is required"},
		"unknown tool":     {"coder", `{"name":"edit_file","arguments":{"path":` + file + `}}`, "unknown tool edit_file"},
		"rename read-only": {"foureyes", `{"name":"rename","arguments":{"path":` + file + `,"line":1,"column":1,"new_name":"x"}}`, "unknown tool rename"},
		"unknown arg":      {"coder", `{"name":"symbols","arguments":{"path":` + file + `,"command":"rm"}}`, "invalid arguments"},
	} {
		r := serve(t, relayFor(c.role, nil, trees)).call(1, "tools/call", c.params)
		text, isErr := callText(t, r)
		if !isErr || !strings.Contains(text, c.want) || callRevision(t, r) != nil {
			t.Errorf("%s: %v %q", name, isErr, text)
		}
	}
	// A query is optional for symbols; a coder's rename reaches the worktree.
	for _, params := range []string{
		`{"name":"symbols","arguments":{"path":` + file + `}}`,
		`{"name":"symbols","arguments":{"path":` + file + `,"query":"Relay"}}`,
		`{"name":"rename","arguments":{"path":` + file + `,"line":1,"column":1,"new_name":"x"}}`,
	} {
		if rev := callRevision(t, serve(t, relayFor("coder", nil, trees)).call(1, "tools/call", params)); rev == nil || rev.Worktree != dir {
			t.Errorf("%s: %+v", params, rev)
		}
	}
	// tools/call without a name, or with params not an object, is a protocol error.
	for _, params := range []string{`{}`, `[]`} {
		if r := serve(t, relayFor("coder", nil, trees)).call(1, "tools/call", params); r.Error == nil || r.Error.Code != -32602 {
			t.Errorf("%s: %+v", params, r.Error)
		}
	}
}

// The worktree list or the revision unreadable: the call is refused, never
// answered without its revision.
func TestRelayCallFailsClosed(t *testing.T) {
	dir := resolve(t, t.TempDir())
	file := filepath.Join(dir, "a.go")
	touch(t, file)
	r := relayFor("coder", nil, Trees{})
	r.Trees = func(context.Context) (Trees, error) { return Trees{}, errors.New("git: not a repository") }
	text, isErr := callText(t, serve(t, r).call(1, "tools/call", `{"name":"symbols","arguments":{"path":"`+file+`"}}`))
	if !isErr || !strings.Contains(text, "worktrees of demo unreadable") {
		t.Errorf("trees: %v %q", isErr, text)
	}
	r = relayFor("coder", nil, Trees{Project: "demo", List: []Worktree{{Path: dir}}})
	r.Stamp = func(context.Context, Worktree) (Revision, error) { return Revision{}, errors.New("git: bad HEAD") }
	resp := serve(t, r).call(1, "tools/call", `{"name":"symbols","arguments":{"path":"`+file+`"}}`)
	if text, isErr := callText(t, resp); !isErr || !strings.Contains(text, "revision of "+dir+" unreadable") || callRevision(t, resp) != nil {
		t.Errorf("stamp: %v %q", isErr, text)
	}
}

func mkdir(t *testing.T, dir string) {
	t.Helper()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
}

// resolve is dir as List would list it: symlinks resolved (a temp dir
// under a linked /tmp included).
func resolve(t *testing.T, dir string) string {
	t.Helper()
	p, err := filepath.EvalSymlinks(dir)
	if err != nil {
		t.Fatal(err)
	}
	return p
}

func touch(t *testing.T, files ...string) {
	t.Helper()
	for _, f := range files {
		if err := os.WriteFile(f, nil, 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

// §7: a rename applies only in the agent's own task worktree. The relay asks
// Owns with the branch read now; refused otherwise, or when the board cannot
// be read, or with no Owns at all. The read tools ask nothing.
func TestRelayRenameOwnership(t *testing.T) {
	dir := resolve(t, t.TempDir())
	touch(t, filepath.Join(dir, "a.go"))
	trees := Trees{Project: "demo", List: []Worktree{{Path: dir, Branch: "dev", Head: "aaaa"}}}
	rename := `{"name":"rename","arguments":{"path":"` + filepath.Join(dir, "a.go") + `","line":1,"column":1,"new_name":"x"}}`
	var asked []string
	r := relayFor("coder", nil, trees)
	r.Stamp = func(_ context.Context, w Worktree) (Revision, error) {
		return Revision{Worktree: w.Path, Branch: "coder/t1", Head: "bbbb"}, nil
	}
	r.Owns = func(_ context.Context, branch string) (bool, error) {
		asked = append(asked, branch)
		return branch == "coder/t1", nil
	}
	if rev := callRevision(t, serve(t, r).call(1, "tools/call", rename)); rev == nil || len(asked) != 1 || asked[0] != "coder/t1" {
		t.Fatalf("own branch: %+v asked %v", rev, asked)
	}
	for name, owns := range map[string]func(context.Context, string) (bool, error){
		"not mine":   func(context.Context, string) (bool, error) { return false, nil },
		"unreadable": func(context.Context, string) (bool, error) { return false, errors.New("broker down") },
		"no check":   nil,
	} {
		r := relayFor("coder", nil, trees)
		r.Owns = owns
		resp := serve(t, r).call(1, "tools/call", rename)
		text, isErr := callText(t, resp)
		if !isErr || !strings.HasPrefix(text, "rename refused: ") || callRevision(t, resp) != nil {
			t.Errorf("%s: %v %q", name, isErr, text)
		}
		if name == "unreadable" && !strings.Contains(text, "broker down") {
			t.Errorf("unreadable: %q", text)
		}
	}
	asked = nil
	r = relayFor("coder", nil, trees)
	r.Owns = func(_ context.Context, b string) (bool, error) { asked = append(asked, b); return false, nil }
	serve(t, r).call(1, "tools/call", `{"name":"definition","arguments":{"path":"`+filepath.Join(dir, "a.go")+`","line":1,"column":1}}`)
	if len(asked) != 0 {
		t.Errorf("a read tool asked ownership: %v", asked)
	}
}

// foureyes on 1d: the line limit's exact boundary, a null id as a
// notification, a blank new_name.
func TestRelayEdges(t *testing.T) {
	c := serve(t, relayFor("coder", nil, Trees{Project: "demo"}))
	at := func(n int) string { // a ping exactly n bytes long, its newline aside
		head, tail := `{"jsonrpc":"2.0","id":1,"method":"ping","params":{"pad":"`, `"}}`
		return head + strings.Repeat("x", n-len(head)-len(tail)) + tail
	}
	c.send(at(maxLine))
	if r := c.read(); r.Error != nil {
		t.Fatalf("a line of exactly %d bytes: %+v", maxLine, r.Error)
	}
	c.send(at(maxLine + 1))
	if r := c.read(); r.Error == nil || r.Error.Code != -32700 {
		t.Fatalf("one byte over: %+v", r.Error)
	}
	c.send(`{"jsonrpc":"2.0","id":null,"method":"ping"}`)
	if r := c.call(7, "ping", ""); r.Error != nil { // its reply is the next one read: none for the null id
		t.Fatalf("after a null id: %+v", r.Error)
	}
	dir := resolve(t, t.TempDir())
	touch(t, filepath.Join(dir, "a.go"))
	r := serve(t, relayFor("coder", nil, Trees{Project: "demo", List: []Worktree{{Path: dir, Branch: "dev"}}})).
		call(1, "tools/call", `{"name":"rename","arguments":{"path":"`+filepath.Join(dir, "a.go")+`","line":1,"column":1,"new_name":"  \t "}}`)
	if text, isErr := callText(t, r); !isErr || !strings.Contains(text, "new_name is required") {
		t.Fatalf("a blank new_name: %v %q", isErr, text)
	}
}
