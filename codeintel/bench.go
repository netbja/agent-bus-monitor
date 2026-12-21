package codeintel

// The measurement harness (code-intel-finish §1, G2): agentbus code-intel
// bench drives a relay over its own MCP stdio, as an agent would, and
// reports M1-M6 per worktree. It is run by a person or master, never by the
// dispatcher, and stores nothing: the report is printed, once.

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"io/fs"
	"math/rand/v2"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
)

// BenchCalls is M3's calls per tool when the caller sets none.
const BenchCalls = 20

// benchTools are M3's tools, in the order they run.
var benchTools = []string{"definition", "references", "callers", "implementations", "symbols"}

// BenchConfig is one bench run.
type BenchConfig struct {
	// Relay is the relay driven: its Pool, Trees and Stamp. Bench sets its
	// Owns (a rename only in a detached worktree: the scratch copy) and
	// serves it over a pipe.
	Relay     *Relay
	Worktrees []string // the worktrees benched, in order
	Calls     int      // M3's calls per tool; 0: BenchCalls
	Seed      uint64   // the symbols' draw
	// Scratch makes a detached copy of the worktree at its HEAD, listed by
	// the relay's Trees (M5, M6), and the function that removes it.
	Scratch func(ctx context.Context, worktree string) (path string, remove func() error, err error)
	// Checkout moves the scratch copy's HEAD to rev (M6).
	Checkout func(ctx context.Context, path, rev string) error
	// Memory reads a backend's memory, given its process (M2).
	Memory func(pid int) (BenchMemory, error)
	Clock  func() time.Time // nil: time.Now
}

// BenchMemory is one memory reading: the backend's resident size now and
// its peak, and where it was read (a cgroup's memory.current and
// memory.peak, or /proc's VmRSS and VmHWM).
type BenchMemory struct {
	RSS    int64  `json:"rss_bytes"`
	Peak   int64  `json:"peak_bytes"`
	Source string `json:"source"`
	Cgroup string `json:"cgroup,omitempty"` // the cgroup read, in a hard mode
	Error  string `json:"error,omitempty"`
}

// BenchReport is the bench's one report.
type BenchReport struct {
	V         int           `json:"v"`
	Seed      uint64        `json:"seed"`
	Calls     int           `json:"calls_per_tool"`
	Memory    string        `json:"memory_mode"` // the pool's bound: hard, soft, or ""
	Worktrees []BenchResult `json:"worktrees"`
	Daemon    *DaemonReport `json:"m7_daemon,omitempty"` // --daemon only
}

// BenchResult is one worktree's measures.
type BenchResult struct {
	Worktree  string `json:"worktree"`
	Head      string `json:"head"`
	Symbols   int    `json:"symbols"` // exported names the draw chose from
	Error     string `json:"error,omitempty"`
	ColdStart Timed  `json:"m1_cold_start"`
	Memory    struct {
		AfterLoad BenchMemory `json:"after_load"`
		End       BenchMemory `json:"end"`
	} `json:"m2_memory"`
	Latency    map[string]ToolStats `json:"m3_latency"`
	References RefStats             `json:"m4_references"`
	Rename     struct {
		Timed
		Files int `json:"files"`
	} `json:"m5_rename"`
	AfterCheckout Timed    `json:"m6_after_checkout"`
	Refusals      []string `json:"refusals,omitempty"` // the first refusal per tool, said in full
}

// Timed is one call's time, and whether it was refused.
type Timed struct {
	MS      float64 `json:"ms"`
	Refused bool    `json:"refused,omitempty"`
}

// ToolStats are one tool's warm calls.
type ToolStats struct {
	Calls   int     `json:"calls"`
	Refused int     `json:"refused"`
	P50     float64 `json:"p50_ms"`
	P95     float64 `json:"p95_ms"`
}

// RefStats are references' answers (M4).
type RefStats struct {
	Calls     int     `json:"calls"`
	Locations int     `json:"locations"` // shown, at most 200 per call
	Mean      float64 `json:"mean"`
	MoreShare float64 `json:"more_share"` // the share of calls past the cap
}

// warmCalls runs each bench tool on every drawn symbol, in benchTools'
// order (M3), and counts references' answers (M4); refused hears each
// refusal.
func warmCalls(c *benchClient, now func() time.Time, drawn []benchSymbol, refused func(tool, text string)) (map[string]ToolStats, RefStats, error) {
	lat, refs, more := map[string]ToolStats{}, RefStats{}, 0
	for _, tool := range benchTools {
		var times []float64
		st := ToolStats{}
		for _, s := range drawn {
			text, isErr, ms, err := c.tool(now, tool, benchArgs(tool, s))
			if err != nil {
				return lat, refs, err
			}
			st.Calls++
			times = append(times, ms)
			if isErr {
				st.Refused++
				refused(tool, text)
				continue
			}
			if tool == "references" {
				n, m := answerLocations(text)
				refs.Calls++
				refs.Locations += n
				if m {
					more++
				}
			}
		}
		st.P50, st.P95 = percentile(times, 50), percentile(times, 95)
		lat[tool] = st
	}
	if refs.Calls > 0 {
		refs.Mean = float64(refs.Locations) / float64(refs.Calls)
		refs.MoreShare = float64(more) / float64(refs.Calls)
	}
	return lat, refs, nil
}

// benchSymbol is one exported top-level name: its file and its 1-based
// position, the name's first character.
type benchSymbol struct {
	Name         string
	File         string
	Line, Column int
}

// exportedDecl finds a top-level exported func, method or type.
var exportedDecl = regexp.MustCompile(`^(?:func (?:\([^)]*\) )?|type )([A-Z][A-Za-z0-9_]*)`)

// exportedSymbols are tree's exported top-level names, file by file in
// path order: test files, vendor, testdata and hidden folders left out.
func exportedSymbols(tree string) ([]benchSymbol, error) {
	var out []benchSymbol
	err := filepath.WalkDir(tree, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		name := d.Name()
		if d.IsDir() {
			if path != tree && (strings.HasPrefix(name, ".") || name == "vendor" || name == "testdata") {
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(name, ".go") || strings.HasSuffix(name, "_test.go") {
			return nil
		}
		f, err := os.Open(path)
		if err != nil {
			return err
		}
		defer f.Close()
		sc := bufio.NewScanner(f)
		sc.Buffer(make([]byte, 0, 64<<10), 1<<20)
		for n := 1; sc.Scan(); n++ {
			line := sc.Text()
			if m := exportedDecl.FindStringSubmatchIndex(line); m != nil {
				out = append(out, benchSymbol{Name: line[m[2]:m[3]], File: path, Line: n, Column: len([]rune(line[:m[2]])) + 1})
			}
		}
		return sc.Err()
	})
	return out, err
}

// drawSymbols draws n symbols from syms with seed, with replacement.
func drawSymbols(syms []benchSymbol, n int, seed uint64) []benchSymbol {
	r := rand.New(rand.NewPCG(seed, seed^0x9e3779b97f4a7c15))
	out := make([]benchSymbol, n)
	for i := range out {
		out[i] = syms[r.IntN(len(syms))]
	}
	return out
}

// benchClient speaks MCP to the relay over a pipe, one call at a time.
type benchClient struct {
	in   io.WriteCloser
	out  *bufio.Reader
	id   int
	done chan error
}

// call sends method and waits for its answer's result.
func (c *benchClient) call(method string, params any) (json.RawMessage, error) {
	c.id++
	b, err := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": c.id, "method": method, "params": params})
	if err != nil {
		return nil, err
	}
	if _, err := c.in.Write(append(b, '\n')); err != nil {
		return nil, err
	}
	line, err := c.out.ReadBytes('\n')
	if err != nil {
		return nil, fmt.Errorf("the relay ended: %w", err)
	}
	var r struct {
		Result json.RawMessage `json:"result"`
		Error  *struct {
			Message string `json:"message"`
		} `json:"error"`
	}
	if err := json.Unmarshal(line, &r); err != nil {
		return nil, err
	}
	if r.Error != nil {
		return nil, fmt.Errorf("%s: %s", method, r.Error.Message)
	}
	return r.Result, nil
}

// startClient serves r over a pipe and opens the MCP session; end closes
// the client's side and waits for the relay to return (its pool closed).
func startClient(ctx context.Context, r *Relay) (*benchClient, func(), error) {
	inR, inW := io.Pipe()
	outR, outW := io.Pipe()
	c := &benchClient{in: inW, out: bufio.NewReader(outR), done: make(chan error, 1)}
	go func() { c.done <- r.Serve(ctx, inR, outW); outW.Close() }()
	end := func() { inW.Close(); <-c.done }
	if _, err := c.call("initialize", map[string]any{"protocolVersion": protocolVersion, "capabilities": map[string]any{},
		"clientInfo": map[string]any{"name": "agentbus code-intel bench", "version": "1"}}); err != nil {
		end()
		return nil, nil, fmt.Errorf("code-intel bench: %w", err)
	}
	return c, end, nil
}

// tool calls a tool: its answer's text, whether it was refused, and how
// long it took.
func (c *benchClient) tool(now func() time.Time, name string, args map[string]any) (string, bool, float64, error) {
	t0 := now()
	raw, err := c.call("tools/call", map[string]any{"name": name, "arguments": args})
	ms := float64(now().Sub(t0)) / float64(time.Millisecond)
	if err != nil {
		return "", false, ms, err
	}
	var r result
	if err := json.Unmarshal(raw, &r); err != nil {
		return "", false, ms, err
	}
	var text []string
	for _, c := range r.Content {
		text = append(text, c.Text)
	}
	return strings.Join(text, "\n"), r.IsError, ms, nil
}

// Bench runs M1-M6 on each worktree, in order, over one MCP session.
func Bench(ctx context.Context, cfg BenchConfig) (BenchReport, error) {
	now := cfg.Clock
	if now == nil {
		now = time.Now
	}
	calls := cfg.Calls
	if calls <= 0 {
		calls = BenchCalls
	}
	rep := BenchReport{V: 1, Seed: cfg.Seed, Calls: calls}
	if cfg.Relay == nil || cfg.Relay.Pool == nil {
		return rep, fmt.Errorf("code-intel bench: no backend pool")
	}
	rep.Memory = cfg.Relay.Pool.MemoryMode()
	trees, err := cfg.Relay.Trees(ctx)
	if err != nil {
		return rep, fmt.Errorf("code-intel bench: the worktrees unreadable: %w", err)
	}
	var targets []Worktree
	for _, path := range cfg.Worktrees {
		w, err := trees.Resolve(path)
		if err != nil || w.Path != filepath.Clean(path) {
			return rep, fmt.Errorf("code-intel bench: %s is not a worktree of %s", path, trees.Project)
		}
		targets = append(targets, w)
	}
	// A rename only in a detached worktree: the bench's scratch copies.
	cfg.Relay.Owns = func(_ context.Context, branch string) (bool, error) { return branch == "", nil }
	c, end, err := startClient(ctx, cfg.Relay)
	if err != nil {
		return rep, err
	}
	defer end()
	for _, w := range targets {
		res, err := benchTree(ctx, cfg, c, now, w, calls)
		if err != nil {
			res.Error = err.Error()
		}
		rep.Worktrees = append(rep.Worktrees, res)
	}
	return rep, nil
}

// benchTree measures one worktree; an error ends its run, the measures
// taken so far kept.
func benchTree(ctx context.Context, cfg BenchConfig, c *benchClient, now func() time.Time, w Worktree, calls int) (BenchResult, error) {
	res := BenchResult{Worktree: w.Path, Head: w.Head, Latency: map[string]ToolStats{}}
	syms, err := exportedSymbols(w.Path)
	if err != nil {
		return res, err
	}
	res.Symbols = len(syms)
	if len(syms) == 0 {
		return res, fmt.Errorf("no exported Go symbol in %s", w.Path)
	}
	drawn := drawSymbols(syms, calls, cfg.Seed)
	refused := func(tool, text string) {
		if !slices.ContainsFunc(res.Refusals, func(s string) bool { return strings.HasPrefix(s, tool+": ") }) {
			res.Refusals = append(res.Refusals, tool+": "+strings.Join(strings.Fields(text), " "))
		}
	}
	// M1: the first call starts the worktree's backend.
	text, isErr, ms, err := c.tool(now, "symbols", map[string]any{"path": drawn[0].File, "query": drawn[0].Name})
	if err != nil {
		return res, err
	}
	res.ColdStart = Timed{MS: ms, Refused: isErr}
	if isErr {
		refused("symbols", text)
	}
	// M2: the backend's memory once loaded.
	res.Memory.AfterLoad = benchMemory(cfg, w.Path)
	// M3 and M4.
	if res.Latency, res.References, err = warmCalls(c, now, drawn, refused); err != nil {
		return res, err
	}
	res.Memory.End = benchMemory(cfg, w.Path)
	// M5 and M6, in a scratch copy: the worktree itself is never changed.
	if cfg.Scratch == nil {
		return res, nil
	}
	path, remove, err := cfg.Scratch(ctx, w.Path)
	if err != nil {
		return res, fmt.Errorf("the scratch copy: %w", err)
	}
	defer remove()
	target := syms[0] // the first file's first name: the same at each run
	file := filepath.Join(path, mustRel(w.Path, target.File))
	text, isErr, ms, err = c.tool(now, "rename", map[string]any{"path": file, "line": target.Line, "column": target.Column, "new_name": target.Name + "Bench"})
	if err != nil {
		return res, err
	}
	res.Rename.Timed = Timed{MS: ms, Refused: isErr}
	if isErr {
		refused("rename", text)
	} else {
		res.Rename.Files = renamedFiles(text)
	}
	if cfg.Checkout == nil {
		return res, nil
	}
	if err := cfg.Checkout(ctx, path, "HEAD~1"); err != nil {
		return res, fmt.Errorf("the scratch copy's checkout: %w", err)
	}
	text, isErr, ms, err = c.tool(now, "definition", map[string]any{"path": file, "line": target.Line, "column": target.Column}) // by position: a name may match several symbols
	if err != nil {
		return res, err
	}
	res.AfterCheckout = Timed{MS: ms, Refused: isErr}
	if isErr {
		refused("definition after checkout", text)
	}
	return res, nil
}

// benchArgs are a tool's arguments on s: a position, or symbols' query.
func benchArgs(tool string, s benchSymbol) map[string]any {
	if tool == "symbols" {
		return map[string]any{"path": s.File, "query": s.Name}
	}
	return map[string]any{"path": s.File, "line": s.Line, "column": s.Column}
}

// benchMemory reads the memory of tree's backend, as the pool runs it now.
func benchMemory(cfg BenchConfig, tree string) BenchMemory {
	if cfg.Memory == nil {
		return BenchMemory{Error: "not read"}
	}
	p := cfg.Relay.Pool
	p.mu.Lock()
	st := p.state()
	p.mu.Unlock()
	for _, b := range st.Backends {
		if b.Worktree == tree {
			m, err := cfg.Memory(b.PID)
			if err != nil {
				m.Error = err.Error()
			}
			return m
		}
	}
	return BenchMemory{Error: "no backend running for " + tree}
}

var (
	locationLine = regexp.MustCompile(`^\S+:\d+:\d+(\s|$)`)
	moreLine     = regexp.MustCompile(`^\(\d+ more; narrow the query\)$`)
	renamedLine  = regexp.MustCompile(`^renamed to \S+ in (\d+) files:`)
)

// answerLocations counts an answer's locations and says whether it was cut
// at the cap.
func answerLocations(text string) (int, bool) {
	n, more := 0, false
	for _, l := range strings.Split(text, "\n") {
		switch {
		case moreLine.MatchString(l):
			more = true
		case locationLine.MatchString(l):
			n++
		}
	}
	return n, more
}

// renamedFiles is the files a rename's answer says it changed.
func renamedFiles(text string) int {
	for _, l := range strings.Split(text, "\n") {
		if m := renamedLine.FindStringSubmatch(l); m != nil {
			n, _ := strconv.Atoi(m[1])
			return n
		}
	}
	return 0
}

// percentile is the nearest-rank p-th percentile of ms, 0 for none.
func percentile(ms []float64, p int) float64 {
	if len(ms) == 0 {
		return 0
	}
	s := slices.Clone(ms)
	slices.Sort(s)
	i := (p*len(s)+99)/100 - 1
	return s[max(0, min(i, len(s)-1))]
}

func mustRel(base, path string) string {
	r, err := filepath.Rel(base, path)
	if err != nil {
		return path
	}
	return r
}
