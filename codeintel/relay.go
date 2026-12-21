package codeintel

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"slices"
	"strings"
	"time"
)

// The relay, agentbus code-intel mcp (code-intel §3, §7): the one MCP server
// the launcher declares, over stdio, JSON-RPC 2.0, one message per line. It
// offers only its own tools; a call that passes the launch check, its
// arguments and §4's worktree resolution goes to its worktree's language
// server (backend.go, lsp.go), or, with no pool, answers that there is none; either way
// with the revision it read.

// DefaultReadOnlyRoles are code_intel.read_only_roles' default (§9): roles
// rename is never listed for. The setting itself is the launcher step's.
var DefaultReadOnlyRoles = []string{"foureyes", "reviewer-codex"}

// Launch is what the launcher wrote into the client's MCP config (§7): fixed
// for the relay's life, never read from the environment.
type Launch struct {
	Project, Agent, Role string
}

// Identity is what the launch is checked against: the agent's verified
// snapshot ({p}:agents, written only through putSnapshot), the relay's
// parent read from the system, and the roles of the project's roles.toml.
type Identity struct {
	Found       bool   // a snapshot exists for the agent
	SnapPID     int    // its verified pid (0: unverified)
	SnapStart   uint64 // and that pid's start time
	ParentPID   int    // the relay's parent
	ParentStart uint64 // and its start time, read now
	Roles       []string
}

// errLaunch is §7's refusal: the relay then offers no tool.
const errLaunch = "code-intel: launch identity not verified"

// CheckLaunch is §7's check before any tool is offered: the relay's parent
// is the agent's verified client, same pid and same start; the role is the
// agent's own name and a role of the project.
func CheckLaunch(l Launch, id Identity) error {
	switch {
	case !id.Found:
		return fmt.Errorf("%s: no snapshot of %q", errLaunch, l.Agent)
	case id.SnapPID <= 0 || id.SnapStart == 0:
		return fmt.Errorf("%s: %q has no verified process", errLaunch, l.Agent)
	case id.ParentPID != id.SnapPID || id.ParentStart != id.SnapStart:
		return fmt.Errorf("%s: the relay's parent is not %q's client", errLaunch, l.Agent)
	case l.Role == "" || l.Role != l.Agent:
		return fmt.Errorf("%s: role %q is not the agent's name %q", errLaunch, l.Role, l.Agent)
	case !slices.Contains(id.Roles, l.Role):
		return fmt.Errorf("%s: %q is no role of the project", errLaunch, l.Role)
	}
	return nil
}

// Relay is one agent's relay.
type Relay struct {
	Project  string
	Role     string
	ReadOnly []string // roles without rename
	Identity error    // CheckLaunch's verdict: non-nil offers no tool
	// Trees lists the project's worktrees, read at each call (§4).
	Trees func(context.Context) (Trees, error)
	// Stamp reads a worktree's revision for the answer (§3).
	Stamp func(context.Context, Worktree) (Revision, error)
	// Owns reports whether branch is this agent's own task branch (§7),
	// read again at each rename; nil owns nothing.
	Owns func(ctx context.Context, branch string) (bool, error)
	// Pool is the backends; nil starts none. Serve closes it when the
	// client ends (§5) and sweeps it every SweepEvery.
	Pool       *Pool
	SweepEvery time.Duration // 0: SweepEvery
	WatchEvery time.Duration // the soft memory watch (§6); 0: MemoryWatchEvery
	// Count records each tools/call at its end (code-intel-finish G3): the
	// tool, ToolUnknown for a name that is none of the relay's, the outcome and the time it
	// took. nil counts nothing. Its error never fails the call: the first
	// is said once on Stderr.
	Count  func(ctx context.Context, tool, outcome string, elapsed time.Duration) error
	Stderr io.Writer

	countFailed bool
}

// protocolVersion is the MCP revision the relay speaks when the client asks
// for one it does not know.
const protocolVersion = "2025-06-18"

var knownVersions = []string{"2024-11-05", "2025-03-26", "2025-06-18"}

// maxLine bounds one message: a longer line is refused whole, unbuffered.
const maxLine = 1 << 20

// tool is one relay tool as tools/list shows it.
type tool struct {
	Name        string          `json:"name"`
	Description string          `json:"description"`
	InputSchema json.RawMessage `json:"inputSchema"`
}

const (
	pathSchema = `"path":{"type":"string","description":"the file's absolute path, in one of the project's worktrees"}`
	lineSchema = `"line":{"type":"integer","minimum":1},"column":{"type":"integer","minimum":1}`
	posSchema  = `{"type":"object","properties":{` + pathSchema + `,` + lineSchema + `},"required":["path","line","column"],"additionalProperties":false}`
	// eitherSchema is definition's and references': a position or a symbol,
	// one of the two (r11).
	eitherSchema = `{"type":"object","properties":{` + pathSchema + `,` + lineSchema + `,"symbol":{"type":"string","description":"the symbol's name, optionally qualified: Foo, T.M, lib.Bar; in place of line and column"}},"required":["path"],"additionalProperties":false}`
)

// tools is §3's table, in its order; rename last.
var tools = []tool{
	{"symbols", "Symbols of a file, or matching a query, in its worktree.", json.RawMessage(`{"type":"object","properties":{` + pathSchema + `,"query":{"type":"string"}},"required":["path"],"additionalProperties":false}`)},
	{"definition", "Where a symbol is defined, given by position or by name.", json.RawMessage(eitherSchema)},
	{"references", "Every reference to a symbol, given by position or by name.", json.RawMessage(eitherSchema)},
	{"callers", "The callers of the function at a position.", json.RawMessage(posSchema)},
	{"implementations", "The implementations of the interface or method at a position.", json.RawMessage(posSchema)},
	{"rename", "Rename the symbol at a position, in your own task worktree only; git diff is the preview.", json.RawMessage(`{"type":"object","properties":{` + pathSchema + `,"line":{"type":"integer","minimum":1},"column":{"type":"integer","minimum":1},"new_name":{"type":"string"}},"required":["path","line","column","new_name"],"additionalProperties":false}`)},
}

// offered is the tools this relay lists, the ones a call may name.
func (r *Relay) offered() []tool { return r.callable() }

// callable is the tools a call may name: none unverified, rename only for a
// role outside the read-only ones (§7). The relay applies a rename itself,
// every file in it checked (§3.1, step 1i).
func (r *Relay) callable() []tool {
	out := []tool{} // never null: an unverified relay lists []
	if r.Identity != nil {
		return out
	}
	for _, t := range tools {
		if t.Name == "rename" && slices.Contains(r.ReadOnly, r.Role) {
			continue
		}
		out = append(out, t)
	}
	return out
}

type request struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id"`
	Method  string          `json:"method"`
	Params  json.RawMessage `json:"params"`
}

type rpcError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

// Serve answers in until it closes: the relay ends with its client (§5).
func (r *Relay) Serve(ctx context.Context, in io.Reader, out io.Writer) error {
	if r.Pool != nil {
		quit := make(chan struct{})
		swept := make(chan struct{})
		go r.sweeper(ctx, quit, swept)
		defer func() { close(quit); <-swept; r.Pool.Close() }()
	}
	br := bufio.NewReaderSize(in, 64<<10)
	w := bufio.NewWriter(out)
	for {
		line, long, err := readLine(br)
		if len(bytes.TrimSpace(line)) > 0 || long {
			if resp := r.handle(ctx, line, long); resp != nil {
				if _, werr := w.Write(append(resp, '\n')); werr != nil {
					return werr
				}
				if werr := w.Flush(); werr != nil {
					return werr
				}
			}
		}
		if errors.Is(err, io.EOF) {
			return nil
		}
		if err != nil {
			return err
		}
	}
}

// sweeper re-reads the worktrees every SweepEvery and stops the backends
// that ended, idled or lost their worktree (§4, §5); every WatchEvery it
// runs the soft memory watch (§6).
func (r *Relay) sweeper(ctx context.Context, quit, swept chan struct{}) {
	defer close(swept)
	every := r.SweepEvery
	if every <= 0 {
		every = SweepEvery
	}
	watch := r.WatchEvery
	if watch <= 0 {
		watch = MemoryWatchEvery
	}
	t, mt := time.NewTicker(every), time.NewTicker(watch)
	defer t.Stop()
	defer mt.Stop()
	for {
		select {
		case <-quit:
			return
		case <-ctx.Done():
			return
		case <-mt.C:
			r.Pool.WatchMemory()
		case <-t.C:
			trees, err := r.Trees(ctx)
			if err != nil {
				r.Pool.Sweep(nil)
				continue
			}
			r.Pool.Sweep(&trees)
		}
	}
}

// readLine is one line without its newline; long reports one past maxLine,
// whose bytes are read and dropped.
func readLine(br *bufio.Reader) ([]byte, bool, error) {
	var buf []byte
	for {
		chunk, err := br.ReadSlice('\n')
		if len(buf)+len(chunk) > maxLine+1 {
			buf = nil
			for errors.Is(err, bufio.ErrBufferFull) {
				_, err = br.ReadSlice('\n')
			}
			return nil, true, err
		}
		buf = append(buf, chunk...)
		if errors.Is(err, bufio.ErrBufferFull) {
			continue
		}
		return bytes.TrimRight(buf, "\r\n"), false, err
	}
}

// handle answers one message; nil for a notification.
func (r *Relay) handle(ctx context.Context, line []byte, long bool) []byte {
	if long {
		return fail(nil, -32700, "parse error: a message longer than 1 MiB")
	}
	if t := bytes.TrimSpace(line); len(t) > 0 && t[0] == '[' {
		return fail(nil, -32600, "invalid request: batches are not supported")
	}
	var q request
	if err := json.Unmarshal(line, &q); err != nil {
		return fail(nil, -32700, "parse error")
	}
	if q.JSONRPC != "2.0" || q.Method == "" {
		return fail(q.ID, -32600, "invalid request")
	}
	if len(q.ID) == 0 || string(q.ID) == "null" {
		return nil // a notification (notifications/initialized, cancelled): no reply
	}
	switch q.Method {
	case "initialize":
		var p struct {
			ProtocolVersion string `json:"protocolVersion"`
		}
		_ = json.Unmarshal(q.Params, &p)
		v := protocolVersion
		if slices.Contains(knownVersions, p.ProtocolVersion) {
			v = p.ProtocolVersion
		}
		return ok(q.ID, map[string]any{
			"protocolVersion": v,
			"capabilities":    map[string]any{"tools": map[string]any{}},
			"serverInfo":      map[string]any{"name": "code-intel", "version": "1"},
			"instructions":    "Code navigation in this project's worktrees. When a tool is absent or refuses, use grep and the files.",
		})
	case "ping":
		return ok(q.ID, map[string]any{})
	case "tools/list":
		return ok(q.ID, map[string]any{"tools": r.offered()})
	case "tools/call":
		var p struct {
			Name      string          `json:"name"`
			Arguments json.RawMessage `json:"arguments"`
		}
		if err := json.Unmarshal(q.Params, &p); err != nil || p.Name == "" {
			return fail(q.ID, -32602, "invalid params: tools/call takes a tool name")
		}
		began := time.Now()
		res := r.call(ctx, p.Name, p.Arguments)
		r.count(ctx, p.Name, res.outcome, time.Since(began))
		return ok(q.ID, res)
	}
	return fail(q.ID, -32601, "method not found: "+q.Method)
}

// args are every tool's arguments; a tool takes its own.
type args struct {
	Path    *string `json:"path"`
	Query   *string `json:"query"`
	Symbol  *string `json:"symbol"`
	Line    *int    `json:"line"`
	Column  *int    `json:"column"`
	NewName *string `json:"new_name"`
}

// result is a tools/call answer: a refusal is a tool error the agent reads,
// not a protocol error.
type result struct {
	Content    []content `json:"content"`
	IsError    bool      `json:"isError"`
	Structured any       `json:"structuredContent,omitempty"`
	outcome    string    // for the counters (outcome.go); never sent
}

type content struct {
	Type string `json:"type"`
	Text string `json:"text"`
}

func refuse(text string) result {
	return result{Content: []content{{"text", text}}, IsError: true}
}

// call runs one tool: the launch, the tool, its arguments, then the path's
// worktree and its revision, each failing closed.
func (r *Relay) call(ctx context.Context, name string, raw json.RawMessage) result {
	if r.Identity != nil {
		return refuseAs("identity", r.Identity.Error())
	}
	if !slices.ContainsFunc(r.callable(), func(t tool) bool { return t.Name == name }) {
		return refuseAs("tool", "unknown tool "+name)
	}
	var a args
	if len(raw) == 0 {
		raw = []byte("{}")
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&a); err != nil {
		return refuseAs("args", "invalid arguments for "+name+": "+err.Error())
	}
	if a.Path == nil || *a.Path == "" {
		return refuseAs("args", name+": path is required")
	}
	if msg := a.form(name); msg != "" {
		return refuseAs("args", msg)
	}
	if name == "rename" && (a.NewName == nil || strings.TrimSpace(*a.NewName) == "") {
		return refuseAs("args", "rename: new_name is required")
	}
	trees, err := r.Trees(ctx)
	if err != nil {
		return refuseAs("worktree", fmt.Sprintf("code-intel: the worktrees of %s unreadable: %v", r.Project, err))
	}
	if r.Pool != nil { // every call checks each backend's worktree is still listed (§5)
		r.Pool.Sweep(&trees)
	}
	w, file, err := trees.ResolveFile(*a.Path)
	if err != nil {
		return refuseAs("worktree", err.Error())
	}
	rev, err := r.Stamp(ctx, w)
	if err != nil {
		return refuseAs("revision", fmt.Sprintf("code-intel: the revision of %s unreadable: %v", w.Path, err))
	}
	if name == "rename" { // one writer per file (§7): the agent's own task worktree only
		if err := r.ownsTree(ctx, w, rev); err != nil {
			return refuseAs("owner", err.Error())
		}
	}
	res := refuseAs("no-backend", "no code-intel backend for this worktree yet: use grep and the files")
	if r.Pool != nil {
		res = r.Pool.Call(ctx, w, name, Call{File: file, Query: a.Query, Symbol: a.Symbol, Line: a.Line, Column: a.Column, NewName: a.NewName, Trees: &trees})
	}
	res.Content = append(res.Content, content{"text", "read " + describe(rev)})
	st := map[string]any{"revision": rev}
	if res.Structured != nil {
		st["result"] = res.Structured
	}
	res.Structured = st
	return res
}

// count gives a finished call to Count: a name that is none of the relay's
// tools as ToolUnknown (one this role is not offered keeps its name: the
// set stays closed). Serve handles one message at a time, so countFailed
// needs no lock.
func (r *Relay) count(ctx context.Context, name, outcome string, elapsed time.Duration) {
	if r.Count == nil {
		return
	}
	if !slices.ContainsFunc(tools, func(t tool) bool { return t.Name == name }) {
		name = ToolUnknown
	}
	if err := r.Count(ctx, name, outcome, elapsed); err != nil && !r.countFailed {
		r.countFailed = true
		if r.Stderr != nil {
			fmt.Fprintln(r.Stderr, "agentbus code-intel mcp: calls not counted ({p}:ciuse):", err)
		}
	}
}

// form checks how the call names its symbol, before any read (§3, r11):
// definition and references take a position or a symbol, exactly one;
// callers, implementations and rename a position; symbols neither. It is
// the refusal, or "".
func (a args) form(name string) string {
	pos := a.Line != nil || a.Column != nil
	if name == "symbols" {
		if pos || a.Symbol != nil {
			return "symbols takes path and query only"
		}
		return ""
	}
	if name == "definition" || name == "references" {
		if pos == (a.Symbol != nil) {
			return name + ": give either line and column, or symbol (Foo, T.M, lib.Bar), not both"
		}
		if a.Symbol != nil {
			if strings.TrimSpace(*a.Symbol) == "" {
				return name + ": symbol is empty"
			}
			return ""
		}
	} else if a.Symbol != nil {
		return name + ": takes line and column, not symbol"
	}
	if a.Line == nil || a.Column == nil || *a.Line < 1 || *a.Column < 1 {
		return name + ": line and column are required, from 1"
	}
	return ""
}

// ownsTree refuses a rename outside the agent's own task worktree: its
// branch, as read now, the work branch of a request the agent holds and no
// other open request names.
func (r *Relay) ownsTree(ctx context.Context, w Worktree, rev Revision) error {
	if r.Owns == nil {
		return fmt.Errorf("rename refused: %s is not one of your task worktrees", w.Path)
	}
	own, err := r.Owns(ctx, rev.Branch)
	if err != nil {
		return fmt.Errorf("rename refused: the board unreadable: %v", err)
	}
	if !own {
		return fmt.Errorf("rename refused: %s is not one of your task worktrees (declare its branch with agentbus request branch <task> <branch>)", w.Path)
	}
	return nil
}

// describe is a revision as the answer's text says it.
func describe(rev Revision) string {
	s := rev.Worktree + " at " + rev.Head
	if rev.Branch != "" {
		s += " (" + rev.Branch + ")"
	}
	if rev.Dirty {
		s += ", with uncommitted changes"
	}
	return s
}

func ok(id json.RawMessage, v any) []byte {
	return encode(map[string]any{"jsonrpc": "2.0", "id": id, "result": v})
}

func fail(id json.RawMessage, code int, msg string) []byte {
	if len(id) == 0 {
		id = json.RawMessage("null")
	}
	return encode(map[string]any{"jsonrpc": "2.0", "id": id, "error": rpcError{code, msg}})
}

func encode(v any) []byte {
	b, err := json.Marshal(v)
	if err != nil { // only a value of ours: never
		return []byte(`{"jsonrpc":"2.0","id":null,"error":{"code":-32603,"message":"internal error"}}`)
	}
	return b
}
