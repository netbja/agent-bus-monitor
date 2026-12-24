package codeintel

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"testing/iotest"
	"time"

	"github.com/netbja/agent-bus-monitor/cgroot"
)

// lspWorld is a fake language server's pool over one git worktree holding
// go.mod and a.go, committed; answers is the file the server reads its
// answers from at each request.
type lspWorld struct {
	t       *testing.T
	p       *Pool
	log     string
	answers string
	g       repo
	w       Worktree
}

const aGo = "package a\n\n// é😀 Foo\nfunc Foo() {}\n\nfunc Bar() { Foo() }\n"

func newLSPWorld(t *testing.T, env ...string) *lspWorld {
	t.Helper()
	g := newRepo(t)
	os.WriteFile(filepath.Join(g.dir, "go.mod"), []byte("module a\n"), 0o644)
	os.WriteFile(filepath.Join(g.dir, "a.go"), []byte(aGo), 0o644)
	os.WriteFile(filepath.Join(g.dir, "c.go"), []byte("package a\n"), 0o644)
	os.WriteFile(filepath.Join(g.dir, ".gitignore"), []byte(".worktrees/\ngen/\n"), 0o644)
	g.git("add", ".")
	g.git("commit", "-qm", "two")
	dir := resolve(t, g.dir)
	answers := filepath.Join(t.TempDir(), "answers.json")
	os.WriteFile(answers, []byte("{}"), 0o644)
	p, log := fakePool(t, append(env, "LSPTEST_ANSWERS="+answers)...)
	p.GitEnv = g.env
	head := strings.TrimSpace(g.git("rev-parse", "HEAD"))
	return &lspWorld{t: t, p: p, log: log, answers: answers, g: g, w: Worktree{Path: dir, Branch: "dev", Head: head}}
}

// answer sets what the server answers each method, raw JSON.
func (l *lspWorld) answer(m map[string]string) {
	l.t.Helper()
	raw := map[string]json.RawMessage{}
	for k, v := range m {
		raw[k] = json.RawMessage(v)
	}
	b, _ := json.Marshal(raw)
	if err := os.WriteFile(l.answers, b, 0o644); err != nil {
		l.t.Fatal(err)
	}
}

func (l *lspWorld) file(name string) string { return filepath.Join(l.w.Path, name) }

// call runs one tool on the pool; pos is line and column, or nil.
func (l *lspWorld) call(tool string, c Call) result {
	return l.p.Call(context.Background(), l.w, tool, c)
}

func atPos(path string, line, col int) Call { return Call{File: path, Line: &line, Column: &col} }

func text0(r result) string {
	if len(r.Content) == 0 {
		return ""
	}
	return r.Content[0].Text
}

// sent is every method the server got since mark, lifecycle included,
// once each didOpen has its didClose: the relay sends didClose after the
// answer, so the server may log it after the call returns.
func (l *lspWorld) sent(mark int) []logged {
	l.t.Helper()
	for end := time.Now().Add(2 * time.Second); ; time.Sleep(5 * time.Millisecond) {
		var out []logged
		open := 0
		for _, m := range logOf(l.t, l.log)[mark:] {
			switch m.Method {
			case "":
				continue
			case "textDocument/didOpen":
				open++
			case "textDocument/didClose":
				open--
			}
			out = append(out, m)
		}
		if open == 0 || time.Now().After(end) {
			return out
		}
	}
}

func (l *lspWorld) mark() int { return len(logOf(l.t, l.log)) }

func methods(ms []logged) []string {
	var out []string
	for _, m := range ms {
		out = append(out, m.Method)
	}
	return out
}

func lspRange(l1, c1, l2, c2 int) string {
	return fmt.Sprintf(`{"start":{"line":%d,"character":%d},"end":{"line":%d,"character":%d}}`, l1, c1, l2, c2)
}

func lspLoc(path string, line, char int) string {
	return `{"uri":"` + fileURI(path) + `","range":` + lspRange(line, char, line, char) + `}`
}

// Framing: a message split across reads, two in one read, and the limits:
// a header without Content-Length, a header line too long, a length past
// 16 MiB. Through the pool, such a frame ends the backend.
func TestLSPFraming(t *testing.T) {
	one, two := `{"jsonrpc":"2.0","id":1,"result":"é"}`, `{"jsonrpc":"2.0","method":"x"}`
	var buf bytes.Buffer
	writeFrame(&buf, []byte(one))
	writeFrame(&buf, []byte(two))
	if !strings.HasPrefix(buf.String(), fmt.Sprintf("Content-Length: %d\r\n\r\n{", len(one))) {
		t.Fatalf("framed %q", buf.String())
	}
	for name, br := range map[string]*bufio.Reader{
		"split":  bufio.NewReader(iotest.OneByteReader(bytes.NewReader(buf.Bytes()))),
		"in one": bufio.NewReader(bytes.NewReader(buf.Bytes())),
	} {
		a, err1 := readFrame(br)
		b, err2 := readFrame(br)
		if err1 != nil || err2 != nil || string(a) != one || string(b) != two {
			t.Errorf("%s: %q %v, %q %v", name, a, err1, b, err2)
		}
	}
	for name, in := range map[string]string{
		"no length":   "Content-Type: x\r\n\r\n{}",
		"bad length":  "Content-Length: -3\r\n\r\n{}",
		"long header": "X: " + strings.Repeat("y", maxHeader) + "\r\n",
		"past 16 MiB": fmt.Sprintf("Content-Length: %d\r\n\r\n{", maxBackendLine+1),
		"no colon":    "Content-Length 2\r\n\r\n{}",
	} {
		if _, err := readFrame(bufio.NewReaderSize(strings.NewReader(in), 64<<10)); err == nil {
			t.Errorf("%s: read", name)
		}
	}
	big := `{"pad":"` + strings.Repeat("x", maxBackendLine+1-10) + `"}`
	if _, err := readFrame(bufio.NewReader(strings.NewReader(fmt.Sprintf("Content-Length: %d\r\n\r\n%s", len(big), big)))); err == nil || len(big) != maxBackendLine+1 {
		t.Errorf("a whole frame past 16 MiB read (%d bytes)", len(big))
	}
	if _, err := readFrame(bufio.NewReader(strings.NewReader("Content-Length: 9\r\n\r\n{}"))); err == nil {
		t.Error("a short body read")
	}

	l := newLSPWorld(t)
	pid := answered(t, l.call("symbols", q(l.w, "Foo"))).PID
	res := l.call("symbols", q(l.w, "big"))
	if !res.IsError || !strings.Contains(text0(res), "failed") {
		t.Errorf("a frame past 16 MiB: %+v", res)
	}
	if !deadWithin([]int{pid}, stopBudget) || len(l.p.Running()) != 0 {
		t.Error("the backend outlived a frame past 16 MiB")
	}
}

// The handshake: the relay's pid, the worktree as root and only folder,
// applyEdit false, UTF-16 positions, no dynamic file watching, progress
// taken (dev-review §E1); then initialized.
func TestLSPHandshake(t *testing.T) {
	l := newLSPWorld(t)
	answered(t, l.call("symbols", q(l.w, "Foo")))
	ms := l.sent(0)
	if len(ms) < 2 || ms[0].Method != "initialize" || ms[1].Method != "initialized" {
		t.Fatalf("sent %v", methods(ms))
	}
	var p struct {
		ProcessID  int    `json:"processId"`
		RootURI    string `json:"rootUri"`
		ClientInfo struct {
			Name string `json:"name"`
		} `json:"clientInfo"`
		Folders []struct {
			URI string `json:"uri"`
		} `json:"workspaceFolders"`
		Caps struct {
			General struct {
				Encodings []string `json:"positionEncodings"`
			} `json:"general"`
			Workspace struct {
				ApplyEdit *bool `json:"applyEdit"`
				Watch     struct {
					Dynamic *bool `json:"dynamicRegistration"`
				} `json:"didChangeWatchedFiles"`
			} `json:"workspace"`
			Window struct {
				Progress bool `json:"workDoneProgress"`
			} `json:"window"`
		} `json:"capabilities"`
	}
	if err := json.Unmarshal(ms[0].Params, &p); err != nil {
		t.Fatal(err)
	}
	root := fileURI(l.w.Path)
	if p.ProcessID != os.Getpid() || p.RootURI != root || len(p.Folders) != 1 || p.Folders[0].URI != root || p.ClientInfo.Name != "agentbus-code-intel" {
		t.Errorf("initialize %s", ms[0].Params)
	}
	if p.Caps.Workspace.ApplyEdit == nil || *p.Caps.Workspace.ApplyEdit || p.Caps.Workspace.Watch.Dynamic == nil || *p.Caps.Workspace.Watch.Dynamic ||
		!slices.Equal(p.Caps.General.Encodings, []string{"utf-16"}) || !p.Caps.Window.Progress {
		t.Errorf("capabilities %s", ms[0].Params)
	}
}

// Each relay tool sends exactly its row of §3.1's table, a positional one
// between didOpen (version 1, the file's text) and didClose; nothing outside
// lspMethods ever reaches the server, and a method outside it is never sent.
func TestLSPMethodsPerTool(t *testing.T) {
	l := newLSPWorld(t)
	a := l.file("a.go")
	item := `{"name":"Foo","kind":12,"uri":"` + fileURI(a) + `","range":` + lspRange(3, 0, 3, 13) + `,"selectionRange":` + lspRange(3, 5, 3, 8) + `}`
	l.answer(map[string]string{
		"textDocument/prepareCallHierarchy": `[` + item + `,` + item + `]`,
		"callHierarchy/incomingCalls":       `[{"from":{"name":"Bar","uri":"` + fileURI(a) + `"},"fromRanges":[` + lspRange(5, 13, 5, 16) + `]}]`,
		"textDocument/definition":           lspLoc(a, 3, 5),
		"textDocument/references":           `[` + lspLoc(a, 3, 5) + `,` + lspLoc(a, 5, 13) + `]`,
		"textDocument/implementation":       `[]`,
		"textDocument/documentSymbol":       `[]`,
		"textDocument/prepareRename":        lspRange(3, 5, 3, 8),
		"textDocument/rename":               `{"changes":{}}`,
	})
	answered(t, l.call("symbols", q(l.w, "Foo"))) // started: the lifecycle aside
	for _, x := range []struct {
		tool string
		c    Call
		want []string
	}{
		{"symbols", q(l.w, "Foo"), []string{"workspace/symbol"}},
		{"symbols", Call{File: a}, []string{"textDocument/didOpen", "textDocument/documentSymbol", "textDocument/didClose"}},
		{"definition", atPos(a, 6, 14), []string{"textDocument/didOpen", "textDocument/definition", "textDocument/didClose"}},
		{"references", atPos(a, 6, 14), []string{"textDocument/didOpen", "textDocument/references", "textDocument/didClose"}},
		{"callers", atPos(a, 4, 6), []string{"textDocument/didOpen", "textDocument/prepareCallHierarchy", "callHierarchy/incomingCalls", "callHierarchy/incomingCalls", "textDocument/didClose"}},
		{"implementations", atPos(a, 4, 6), []string{"textDocument/didOpen", "textDocument/implementation", "textDocument/didClose"}},
		{"rename", Call{File: a, Line: atPos(a, 4, 6).Line, Column: atPos(a, 4, 6).Column, NewName: str("Baz")}, []string{"textDocument/didOpen", "textDocument/prepareRename", "textDocument/rename", "textDocument/didClose"}},
	} {
		mark := l.mark()
		res := l.call(x.tool, x.c)
		got := methods(l.sent(mark))
		if !slices.Equal(got, x.want) {
			t.Errorf("%s sent %v, want %v (%q)", x.tool, got, x.want, text0(res))
		}
		if x.want[0] == "textDocument/didOpen" {
			var open struct {
				TextDocument struct {
					URI     string `json:"uri"`
					Version int    `json:"version"`
					Text    string `json:"text"`
				} `json:"textDocument"`
			}
			json.Unmarshal(l.sent(mark)[0].Params, &open)
			if open.TextDocument.URI != fileURI(a) || open.TextDocument.Version != 1 || open.TextDocument.Text != aGo {
				t.Errorf("%s didOpen %+v", x.tool, open.TextDocument)
			}
		}
		if x.tool == "references" {
			var p struct {
				Context struct {
					Include bool `json:"includeDeclaration"`
				} `json:"context"`
			}
			json.Unmarshal(l.sent(mark)[1].Params, &p)
			if !p.Context.Include {
				t.Error("references without the declaration")
			}
		}
	}
	l.p.mu.Lock()
	b := l.p.running[l.w.Path]
	l.p.mu.Unlock()
	b.call.Lock()
	_, err := b.request(context.Background(), "workspace/executeCommand", map[string]any{"command": "x"})
	nerr := b.notify("textDocument/didSave", nil)
	b.call.Unlock()
	if err == nil || nerr == nil {
		t.Error("a method outside the list was sent")
	}
	l.p.Close()
	for _, m := range l.sent(0) {
		if !slices.Contains(lspMethods, m.Method) {
			t.Errorf("the server got %s", m.Method)
		}
	}
}

// The server's requests get §3.1's answers and nothing is acted on: its
// applyEdit is answered applied false and no file changes.
func TestLSPServerRequests(t *testing.T) {
	l := newLSPWorld(t)
	before, _ := os.ReadFile(l.file("go.mod"))
	answered(t, l.call("symbols", q(l.w, "ask")))
	got := map[string]string{}
	for _, m := range logOf(t, l.log) {
		if m.Request != "" {
			got[m.Request] = string(m.Result) + "|" + string(m.Error)
		}
	}
	want := map[string]string{
		"workspace/applyEdit":            `{"applied":false,"failureReason":"code-intel applies only its own rename"}|null`,
		"workspace/configuration":        `[null,null]|null`,
		"client/registerCapability":      `null|null`, // result|error, absent logged null
		"client/unregisterCapability":    `null|null`,
		"window/workDoneProgress/create": `null|null`,
		"window/showMessageRequest":      `null|null`,
		"x/unknown":                      `null|{"code":-32601,"message":"method not found"}`,
	}
	for k, v := range want {
		if got[k] != v {
			t.Errorf("%s answered %q, want %q", k, got[k], v)
		}
	}
	if after, _ := os.ReadFile(l.file("go.mod")); !bytes.Equal(before, after) {
		t.Errorf("the server's applyEdit changed go.mod: %q", after)
	}
	if text, err := os.ReadFile(l.file("go.mod")); err != nil || strings.Contains(string(text), "applied") {
		t.Errorf("go.mod %q", text)
	}
}

// Positions: a line with multi-byte characters and an emoji before the
// symbol converts both ways (code points to UTF-16 and back); a column past
// the line's end, a line past the file's, and a file not UTF-8 are refused
// with no request sent and no backend started.
func TestLSPPositions(t *testing.T) {
	tx := newText([]byte(aGo))
	// line 3 is "// é😀 Foo": F is code point 7, UTF-16 unit 7 (é 1, 😀 2).
	p, err := tx.toLSP(3, 7)
	if err != nil || p != (pos{Line: 2, Character: 7}) {
		t.Errorf("to LSP: %+v %v", p, err)
	}
	if l, c := tx.fromLSP(pos{Line: 2, Character: 7}); l != 3 || c != 7 {
		t.Errorf("from LSP: %d:%d", l, c)
	}
	if l, c := tx.fromLSP(pos{Line: 2, Character: 5}); l != 3 || c != 5 { // inside the emoji: its start
		t.Errorf("inside a pair: %d:%d", l, c)
	}
	if off, ok := tx.offset(pos{Line: 2, Character: 7}); !ok || aGo[off:off+3] != "Foo" {
		t.Errorf("offset %d %v", off, ok)
	}
	if _, ok := tx.offset(pos{Line: 2, Character: 5}); ok {
		t.Error("an offset inside a surrogate pair")
	}
	if p, err := tx.toLSP(3, 10); err != nil || p.Character != 10 { // the line's end
		t.Errorf("end of line: %+v %v", p, err)
	}
	crlf := newText([]byte("a\r\nb\rc\n"))
	if crlf.lines() != 4 || string(crlf.line(1)) != "b" || string(crlf.line(2)) != "c" {
		t.Errorf("line breaks: %d", crlf.lines())
	}

	l := newLSPWorld(t)
	os.WriteFile(l.file("bad.go"), []byte("package a\xff\n"), 0o644)
	for _, x := range []struct {
		c    Call
		want string
	}{
		{atPos(l.file("a.go"), 3, 11), "line 3 has 9 characters"},
		{atPos(l.file("a.go"), 9, 1), "the file has 7 lines"},
		{atPos(l.file("bad.go"), 1, 1), "is not UTF-8"},
	} {
		if res := l.call("definition", x.c); !res.IsError || !strings.Contains(text0(res), x.want) {
			t.Errorf("%+v: %q, want %q", x.c, text0(res), x.want)
		}
	}
	if len(l.p.Running()) != 0 || len(logOf(t, l.log)) != 0 {
		t.Error("a refused position reached a server")
	}
	// Sent and answered through the emoji line.
	l.answer(map[string]string{"textDocument/definition": lspLoc(l.file("a.go"), 2, 7)})
	mark := l.mark()
	res := l.call("definition", atPos(l.file("a.go"), 3, 7))
	if text := text0(res); !strings.HasPrefix(text, "a.go:3:7  // é😀 Foo") {
		t.Errorf("answer %q", text)
	}
	var sent struct {
		Position pos `json:"position"`
	}
	ms := l.sent(mark)
	json.Unmarshal(ms[len(ms)-2].Params, &sent)
	if sent.Position != (pos{Line: 2, Character: 7}) {
		t.Errorf("sent %+v", sent.Position)
	}
}

// Changes on disk reach the server at the next call, in one
// didChangeWatchedFiles: an edited tracked file, a new untracked one, a
// deleted one, and the files a HEAD change touched; an unchanged tree sends
// none, and a file git ignores is never reported.
func TestLSPChangesOnDisk(t *testing.T) {
	l := newLSPWorld(t)
	call := func() []fileEvent {
		t.Helper()
		mark := l.mark()
		answered(t, l.call("symbols", q(l.w, "Foo")))
		var out []fileEvent
		for _, m := range l.sent(mark) {
			if m.Method == "workspace/didChangeWatchedFiles" {
				if out != nil {
					t.Error("two didChangeWatchedFiles in one call")
				}
				var p struct {
					Changes []fileEvent `json:"changes"`
				}
				json.Unmarshal(m.Params, &p)
				out = p.Changes
			}
		}
		return out
	}
	ev := func(name string, typ int) fileEvent { return fileEvent{URI: fileURI(l.file(name)), Type: typ} }
	if got := call(); got != nil {
		t.Errorf("the first call reported %v", got)
	}
	os.WriteFile(l.file("a.go"), []byte(aGo+"// more\n"), 0o644)
	os.WriteFile(l.file("new.go"), []byte("package a\n"), 0o644)
	os.Remove(l.file("c.go"))
	os.MkdirAll(l.file("gen"), 0o755)
	os.WriteFile(l.file("gen/x.go"), []byte("package gen\n"), 0o644)
	if got, want := call(), []fileEvent{ev("a.go", fileChanged), ev("c.go", fileDeleted), ev("new.go", fileCreated)}; !slices.Equal(got, want) {
		t.Errorf("changes %v, want %v", got, want)
	}
	if got := call(); got != nil {
		t.Errorf("an unchanged tree reported %v", got)
	}
	os.WriteFile(l.file("a.go"), []byte(aGo+"// again\n"), 0o644) // dirty already: its size changed
	if got, want := call(), []fileEvent{ev("a.go", fileChanged)}; !slices.Equal(got, want) {
		t.Errorf("a dirty file edited again: %v", got)
	}
	os.WriteFile(l.file("gen/x.go"), []byte("package gen // ignored\n"), 0o644)
	if got := call(); got != nil {
		t.Errorf("an ignored file reported %v", got)
	}
	// A HEAD change: b.go committed on another branch and checked out.
	l.g.git("add", ".")
	l.g.git("commit", "-qm", "three")
	l.g.git("checkout", "-q", "-b", "other")
	os.WriteFile(l.file("b.go"), []byte("package a\n"), 0o644)
	l.g.git("add", "b.go")
	l.g.git("commit", "-qm", "four")
	got := call()
	for _, w := range []fileEvent{ev("a.go", fileChanged), ev("b.go", fileCreated), ev("c.go", fileDeleted), ev("new.go", fileChanged)} {
		if !slices.Contains(got, w) {
			t.Errorf("after the HEAD change %v lacks %v", got, w)
		}
	}
	// A file added and committed between two calls is clean in both
	// statuses: Created all the same, from the diff (reviewer-codex r1).
	os.WriteFile(l.file("d.go"), []byte("package a\n"), 0o644)
	l.g.git("add", "d.go")
	l.g.git("commit", "-qm", "five")
	if got, want := call(), []fileEvent{ev("d.go", fileCreated)}; !slices.Equal(got, want) {
		t.Errorf("a committed addition: %v, want %v", got, want)
	}
	// A HEAD change whose diff git cannot read: said in the answer, nothing
	// reported, the last state kept and the diff tried again (reviewer-codex r1).
	os.WriteFile(l.file("e.go"), []byte("package a\n"), 0o644)
	l.g.git("add", "e.go")
	l.g.git("commit", "-qm", "six")
	l.p.mu.Lock()
	b := l.p.running[l.w.Path]
	l.p.mu.Unlock()
	b.call.Lock()
	real := b.disk.head
	b.disk.head = strings.Repeat("d", 40) // a commit git does not have
	b.call.Unlock()
	mark := l.mark()
	res := l.call("symbols", q(l.w, "Foo"))
	if text := text0(res); res.IsError || !strings.Contains(text, "note: changes on disk not reported to the server: the files between dddddddddddd and ") {
		t.Errorf("an unreadable diff: %q", text)
	}
	for _, m := range l.sent(mark) {
		if m.Method == "workspace/didChangeWatchedFiles" {
			t.Errorf("an unreadable diff reported %s", m.Params)
		}
	}
	b.call.Lock()
	kept := b.disk.head
	b.disk.head = real // the old commit readable again
	b.call.Unlock()
	if kept != strings.Repeat("d", 40) {
		t.Errorf("the baseline moved on to %s", kept)
	}
	if got, want := call(), []fileEvent{ev("e.go", fileCreated)}; !slices.Equal(got, want) {
		t.Errorf("the diff tried again: %v, want %v", got, want)
	}
	// A tracked file reported gone, then put back: Created, since the server
	// was told it was deleted (foureyes r2).
	os.Remove(l.file("e.go"))
	if got, want := call(), []fileEvent{ev("e.go", fileDeleted)}; !slices.Equal(got, want) {
		t.Errorf("gone: %v, want %v", got, want)
	}
	os.WriteFile(l.file("e.go"), []byte("package a\n"), 0o644)
	if got, want := call(), []fileEvent{ev("e.go", fileCreated)}; !slices.Equal(got, want) {
		t.Errorf("put back: %v, want %v", got, want)
	}
}

// The symbol convenience: one match is used as the position; none answers
// "no symbol"; several are refused and listed, no positional request sent;
// T.M keeps only the container T; gopls's "T.M" names count as T's.
func TestLSPSymbolConvenience(t *testing.T) {
	l := newLSPWorld(t)
	a := l.file("a.go")
	sym := func(name, container string, line, char int) string {
		return `{"name":"` + name + `","kind":12,"containerName":"` + container + `","location":` + lspLoc(a, line, char) + `}`
	}
	answered(t, l.call("symbols", q(l.w, "Foo"))) // started: the lifecycle aside
	l.answer(map[string]string{
		"workspace/symbol":        `[` + sym("Foo", "a", 3, 5) + `,` + sym("Food", "a", 5, 5) + `,` + sym("M", "T", 5, 0) + `,` + sym("U.M", "example.com/lib", 5, 2) + `]`,
		"textDocument/definition": lspLoc(a, 3, 5),
	})
	sent := func(c Call) ([]logged, string) {
		mark := l.mark()
		res := l.call("definition", c)
		return l.sent(mark), text0(res)
	}
	ms, text := sent(Call{File: a, Symbol: str("Foo")})
	if got := methods(ms); !slices.Equal(got, []string{"workspace/symbol", "textDocument/didOpen", "textDocument/definition", "textDocument/didClose"}) {
		t.Fatalf("one match: %v %q", got, text)
	}
	var p struct {
		Position pos `json:"position"`
	}
	json.Unmarshal(ms[2].Params, &p)
	if p.Position != (pos{Line: 3, Character: 5}) || !strings.HasPrefix(text, "a.go:4:6  func Foo() {}") {
		t.Errorf("one match: %+v %q", p.Position, text)
	}
	if _, text := sent(Call{File: a, Symbol: str("Nope")}); !strings.Contains(text, "no symbol Nope") {
		t.Errorf("none: %q", text)
	}
	ms, text = sent(Call{File: a, Symbol: str("M")})
	if got := methods(ms); !slices.Equal(got, []string{"workspace/symbol"}) || !strings.Contains(text, "matches 2 symbols") ||
		!strings.Contains(text, "a.go:6:1") || !strings.Contains(text, "a.go:6:3") {
		t.Errorf("two: %v %q", got, text)
	}
	for name, want := range map[string]string{"T.M": "line\":5,\"character\":0", "U.M": "line\":5,\"character\":2", "lib.U.M": "line\":5,\"character\":2"} {
		ms, text := sent(Call{File: a, Symbol: str(name)})
		if len(ms) != 4 || !strings.Contains(string(ms[2].Params), want) {
			t.Errorf("%s: %v %q", name, methods(ms), text)
		}
	}
}

// Answers: a path inside the worktree relative, outside it absolute, and at
// most 200 locations, then how many more.
func TestLSPAnswers(t *testing.T) {
	l := newLSPWorld(t)
	outside := filepath.Join(resolve(t, t.TempDir()), "std.go")
	os.WriteFile(outside, []byte("package std\nfunc Println() {}\n"), 0o644)
	l.answer(map[string]string{"textDocument/definition": `[` + lspLoc(l.file("a.go"), 3, 5) + `,` + lspLoc(outside, 1, 5) + `]`})
	text := text0(l.call("definition", atPos(l.file("a.go"), 6, 14)))
	if !strings.Contains(text, "a.go:4:6  func Foo() {}\n"+outside+":2:6  func Println() {}") {
		t.Errorf("paths %q", text)
	}
	var locs []string
	for i := 0; i < 205; i++ {
		locs = append(locs, lspLoc(l.file("a.go"), 3, 5))
	}
	l.answer(map[string]string{"textDocument/references": `[` + strings.Join(locs, ",") + `]`})
	text = text0(l.call("references", atPos(l.file("a.go"), 4, 6)))
	lines := strings.Split(text, "\n")
	if strings.Count(text, "a.go:4:6") != 200 || !slices.Contains(lines, "(5 more; narrow the query)") {
		t.Errorf("the cap: %d locations, %q", strings.Count(text, "a.go:4:6"), lines[len(lines)-2:])
	}
	l.answer(map[string]string{"textDocument/references": `null`})
	if text := text0(l.call("references", atPos(l.file("a.go"), 4, 6))); !strings.HasPrefix(text, "no results") {
		t.Errorf("none: %q", text)
	}
}

// The first answer from each backend says that ignored files are not
// reported; a server's error answer is a refusal and keeps the backend; a
// tool the server did not offer is refused and never sent.
func TestLSPNotesErrorsAndCapabilities(t *testing.T) {
	l := newLSPWorld(t, `LSPTEST_CAPS={"workspaceSymbolProvider":true,"definitionProvider":true}`)
	first := text0(l.call("symbols", q(l.w, "Foo")))
	second := text0(l.call("symbols", q(l.w, "Foo")))
	if !strings.Contains(first, ignoredNote) || strings.Contains(second, ignoredNote) {
		t.Errorf("first %q, second %q", first, second)
	}
	l.answer(map[string]string{"textDocument/definition": `{"$error":"no package"}`})
	pid := answered(t, l.call("symbols", q(l.w, "Foo"))).PID
	if res := l.call("definition", atPos(l.file("a.go"), 4, 6)); !res.IsError || !strings.Contains(text0(res), "answered textDocument/definition: no package") {
		t.Errorf("an error answer: %+v", res)
	}
	if answered(t, l.call("symbols", q(l.w, "Foo"))).PID != pid {
		t.Error("an error answer dropped the backend")
	}
	mark := l.mark()
	for tool, want := range map[string]string{
		"callers": "the fake backend has no callers", "implementations": "the fake backend has no implementations",
		"rename": "the fake backend has no rename: use your editor's tools and git diff",
	} {
		c := atPos(l.file("a.go"), 4, 6)
		c.NewName = str("X")
		if res := l.call(tool, c); !res.IsError || !strings.Contains(text0(res), want) {
			t.Errorf("%s: %q", tool, text0(res))
		}
	}
	if got := methods(l.sent(mark)); len(got) != 0 {
		t.Errorf("an unoffered tool sent %v", got)
	}
}

// A real gopls (the pinned v0.24.0 that code-intel install built, else one
// on PATH; skipped with neither) on a scratch module: definition, references, callers and implementations by position,
// definition by name, and a rename applied inside the worktree, git diff
// showing it.
func TestLSPRealGopls(t *testing.T) {
	gopls := realGopls(t, os.Getenv)
	if gopls == "" {
		t.Skip("gopls is not installed: neither code-intel install's pinned copy nor one on PATH")
	}
	g := newRepo(t)
	files := map[string]string{
		"go.mod": "module scratch\n\ngo 1.22\n",
		"a.go":   "package scratch\n\ntype I interface{ M() }\n\ntype T struct{}\n\nfunc (T) M() {}\n\nfunc Foo() { T{}.M() }\n",
		"b.go":   "package scratch\n\nfunc Bar() { Foo() }\n",
	}
	for name, body := range files {
		os.WriteFile(filepath.Join(g.dir, name), []byte(body), 0o644)
	}
	g.git("add", ".")
	g.git("commit", "-qm", "scratch")
	w := Worktree{Path: resolve(t, g.dir), Branch: "dev"}
	p := &Pool{Servers: []Server{{Name: "gopls", Protocol: ProtocolLSP, Markers: []string{"go.mod"}, Argv: []string{gopls}}},
		Env: append(slices.Clone(g.env), "GOPATH="+os.Getenv("GOPATH"), "GOMODCACHE="+os.Getenv("GOMODCACHE"), "GOCACHE="+t.TempDir(), "GOFLAGS=-mod=mod"), GitEnv: g.env,
		Memory: &Memory{Root: &fakeRoot{mode: cgroot.ModeSoft}, SoftOK: true, Cap: 1 << 50, Client: os.Getpid()},
		Command: func(s Server, _ Worktree, env []string, _ string) (*exec.Cmd, error) {
			c := exec.Command(s.Argv[0], s.Argv[1:]...)
			c.Env = env
			return c, nil
		}}
	t.Cleanup(p.Close)
	ctx := context.Background()
	a, b := filepath.Join(w.Path, "a.go"), filepath.Join(w.Path, "b.go")
	for _, x := range []struct {
		tool string
		c    Call
		want string
	}{
		{"definition", atPos(b, 3, 14), "a.go:9:6"},
		{"definition", Call{File: a, Symbol: str("T.M")}, "a.go:7:10"},
		{"references", atPos(a, 9, 6), "b.go:3:14"},
		{"callers", atPos(a, 9, 6), "b.go:3:14  in Bar"},
		{"implementations", atPos(a, 3, 6), "a.go:5:6"},
	} {
		res := p.Call(ctx, w, x.tool, x.c)
		if res.IsError || !strings.Contains(text0(res), x.want) {
			t.Errorf("%s: %q, want %q", x.tool, text0(res), x.want)
		}
	}
	c := atPos(a, 9, 6)
	c.NewName = str("Qux")
	if res := p.Call(ctx, w, "rename", c); res.IsError || !strings.Contains(text0(res), "git diff is the preview") {
		t.Fatalf("rename: %q", text0(res))
	}
	diff := g.git("diff", "--stat")
	if !strings.Contains(diff, "a.go") || !strings.Contains(diff, "b.go") {
		t.Errorf("git diff %q", diff)
	}
	if body, _ := os.ReadFile(b); !strings.Contains(string(body), "Qux()") {
		t.Errorf("b.go %q", body)
	}
}

// The real-gopls test runs the copy code-intel install built, the relay's
// own (ServersAt's directory under the data home), before one on PATH, so
// it runs wherever the install ran; with neither it skips.
func TestRealGoplsFindsThePinnedCopyFirst(t *testing.T) {
	pins, err := LoadPins()
	if err != nil {
		t.Fatal(err)
	}
	exe := func(path string) string {
		os.MkdirAll(filepath.Dir(path), 0o755)
		if err := os.WriteFile(path, []byte("#!/bin/sh\n"), 0o755); err != nil {
			t.Fatal(err)
		}
		return path
	}
	data, bin := t.TempDir(), t.TempDir()
	getenv := func(k string) string {
		if k == "XDG_DATA_HOME" {
			return data
		}
		return ""
	}
	t.Setenv("PATH", bin)
	if got := realGopls(t, getenv); got != "" {
		t.Errorf("with no gopls anywhere: %q", got)
	}
	onPath := exe(filepath.Join(bin, "gopls"))
	if got := realGopls(t, getenv); got != onPath {
		t.Errorf("with gopls only on PATH: %q, want %q", got, onPath)
	}
	pinned := exe(filepath.Join(data, "agentbus", "code-intel", pins.Version, "bin", "gopls"))
	if got := realGopls(t, getenv); got != pinned {
		t.Errorf("with the pinned copy installed: %q, want %q", got, pinned)
	}
}

// realGopls is the gopls TestLSPRealGopls runs: the pinned copy at the
// path the relay itself uses (ServersAt over the pins' directory), else one
// on PATH, else "".
func realGopls(t *testing.T, getenv func(string) string) string {
	pins, err := LoadPins()
	if err != nil {
		t.Fatal(err)
	}
	for _, s := range ServersAt(DefaultServers, pins.BinDir(getenv), pins, runtime.GOOS+"/"+runtime.GOARCH) {
		if s.Name != "gopls" {
			continue
		}
		if _, err := os.Stat(s.Argv[0]); err == nil {
			return s.Argv[0]
		}
	}
	p, _ := exec.LookPath("gopls")
	return p
}
