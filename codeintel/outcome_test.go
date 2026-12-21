package codeintel

import (
	"context"
	"encoding/json"
	"errors"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
)

// code-intel-finish G3: each pool answer carries its outcome, for the
// counters: answered, no-symbol (the symbol named, or at the position, does
// not exist), or refused:<reason>, reason one of Reasons.
func TestPoolCallOutcome(t *testing.T) {
	l := newLSPWorld(t)
	a := l.file("a.go")
	if res := l.call("symbols", q(l.w, "Foo")); res.outcome != OutcomeAnswered {
		t.Fatalf("answered: %q %q", res.outcome, text0(res))
	}
	l.answer(map[string]string{"workspace/symbol": `[]`})
	if res := l.call("definition", Call{File: a, Symbol: str("Nope")}); res.outcome != OutcomeNoSymbol {
		t.Errorf("no symbol: %q %q", res.outcome, text0(res))
	}
	// An empty answer at a position is an answer, not a missing symbol.
	l.answer(map[string]string{"textDocument/definition": `null`})
	if res := l.call("definition", atPos(a, 4, 6)); res.outcome != OutcomeAnswered {
		t.Errorf("empty answer: %q %q", res.outcome, text0(res))
	}
	sym := func(container string, char int) string {
		return `{"name":"M","kind":12,"containerName":"` + container + `","location":` + lspLoc(a, 5, char) + `}`
	}
	l.answer(map[string]string{"workspace/symbol": `[` + sym("T", 0) + `,` + sym("example.com/lib", 2) + `]`})
	if res := l.call("definition", Call{File: a, Symbol: str("M")}); res.outcome != "refused:query" {
		t.Errorf("ambiguous: %q %q", res.outcome, text0(res))
	}
	if res := l.call("definition", atPos(a, 99, 1)); res.outcome != "refused:position" {
		t.Errorf("position: %q %q", res.outcome, text0(res))
	}
	l.answer(map[string]string{"textDocument/definition": `{"$error":"internal"}`})
	if res := l.call("definition", atPos(a, 4, 6)); res.outcome != "refused:backend" {
		t.Errorf("server error: %q %q", res.outcome, text0(res))
	}
	if res := l.p.Call(context.Background(), Worktree{Path: resolve(t, t.TempDir())}, "symbols", refsArgs); res.outcome != "refused:no-backend" {
		t.Errorf("no marker: %q %q", res.outcome, text0(res))
	}
	p, _ := fakePool(t)
	p.Memory = nil
	if res := p.Call(context.Background(), goTree(t), "symbols", refsArgs); res.outcome != "refused:memory" {
		t.Errorf("no guard: %q %q", res.outcome, text0(res))
	}
	p, _ = fakePool(t)
	p.Command = nil
	p.Servers[0].Argv = []string{filepath.Join(t.TempDir(), "absent")}
	if res := p.Call(context.Background(), goTree(t), "symbols", refsArgs); res.outcome != "refused:start" {
		t.Errorf("no start: %q %q", res.outcome, text0(res))
	}
}

// A rename at a position prepareRename finds nothing at is no-symbol; one
// the server refuses is a refused query.
func TestRenameOutcome(t *testing.T) {
	w := newRenameWorld(t)
	for prep, want := range map[string]string{`null`: OutcomeNoSymbol, `{"$error":"no identifier here"}`: "refused:query"} {
		w.answer(map[string]string{"textDocument/prepareRename": prep, "textDocument/rename": changes(w.file("a.go"))})
		c := atPos(w.file("a.go"), 1, 1)
		c.NewName, c.Trees = str("Bar"), &w.trees
		if res := w.p.Call(context.Background(), w.w, "rename", c); res.outcome != want {
			t.Errorf("%s: %q %q", prep, res.outcome, text0(res))
		}
	}
}

// counted is what a Relay's Count got.
type counted struct {
	tool, outcome string
	elapsed       time.Duration
}

type countLog struct {
	mu  sync.Mutex
	got []counted
}

func (c *countLog) count(_ context.Context, tool, outcome string, elapsed time.Duration) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.got = append(c.got, counted{tool, outcome, elapsed})
	return nil
}

func (c *countLog) last(t *testing.T) counted {
	t.Helper()
	c.mu.Lock()
	defer c.mu.Unlock()
	if len(c.got) == 0 {
		t.Fatal("nothing counted")
	}
	return c.got[len(c.got)-1]
}

// The relay counts each tools/call at its end, the relay's own refusals
// included, each with its reason; a name that is none of the relay's tools
// counts as "unknown", so a client's names never reach the key. Other methods, and a
// tools/call without a name, count nothing.
func TestRelayCounts(t *testing.T) {
	dir := resolve(t, t.TempDir())
	file := filepath.Join(dir, "a.go")
	touch(t, file)
	trees := Trees{Project: "demo", List: []Worktree{{Path: dir, Branch: "dev", Head: "aaaa"}}}
	at := func(p string) string { b, _ := json.Marshal(p); return string(b) }
	for name, c := range map[string]struct {
		role     string
		identity error
		edit     func(*Relay)
		params   string
		tool     string
		outcome  string
	}{
		"identity":  {"coder", errors.New("not verified"), nil, `{"name":"symbols","arguments":{"path":` + at(file) + `}}`, "symbols", "refused:identity"},
		"unknown":   {"coder", nil, nil, `{"name":"edit_file","arguments":{}}`, "unknown", "refused:tool"},
		"read-only": {"foureyes", nil, nil, `{"name":"rename","arguments":{}}`, "rename", "refused:tool"},
		"args":      {"coder", nil, nil, `{"name":"symbols","arguments":{"cmd":1}}`, "symbols", "refused:args"},
		"no path":   {"coder", nil, nil, `{"name":"symbols","arguments":{}}`, "symbols", "refused:args"},
		"form":      {"coder", nil, nil, `{"name":"callers","arguments":{"path":` + at(file) + `}}`, "callers", "refused:args"},
		"new name":  {"coder", nil, nil, `{"name":"rename","arguments":{"path":` + at(file) + `,"line":1,"column":1}}`, "rename", "refused:args"},
		"worktree":  {"coder", nil, nil, `{"name":"symbols","arguments":{"path":"/nonexistent/x.go"}}`, "symbols", "refused:worktree"},
		"trees":     {"coder", nil, func(r *Relay) { r.Trees = func(context.Context) (Trees, error) { return Trees{}, errors.New("x") } }, `{"name":"symbols","arguments":{"path":` + at(file) + `}}`, "symbols", "refused:worktree"},
		"revision": {"coder", nil, func(r *Relay) {
			r.Stamp = func(context.Context, Worktree) (Revision, error) { return Revision{}, errors.New("x") }
		}, `{"name":"symbols","arguments":{"path":` + at(file) + `}}`, "symbols", "refused:revision"},
		"owner":   {"coder", nil, func(r *Relay) { r.Owns = nil }, `{"name":"rename","arguments":{"path":` + at(file) + `,"line":1,"column":1,"new_name":"x"}}`, "rename", "refused:owner"},
		"no pool": {"coder", nil, nil, `{"name":"symbols","arguments":{"path":` + at(file) + `}}`, "symbols", "refused:no-backend"},
	} {
		r := relayFor(c.role, c.identity, trees)
		if c.edit != nil {
			c.edit(r)
		}
		var log countLog
		r.Count = log.count
		serve(t, r).call(1, "tools/call", c.params)
		if got := log.last(t); got.tool != c.tool || got.outcome != c.outcome || got.elapsed < 0 {
			t.Errorf("%s: %+v, want %s %s", name, got, c.tool, c.outcome)
		}
		if len(log.got) != 1 {
			t.Errorf("%s: counted %d times", name, len(log.got))
		}
	}
	var log countLog
	r := relayFor("coder", nil, trees)
	r.Count = log.count
	s := serve(t, r)
	s.call(1, "tools/list", `{}`)
	s.call(2, "ping", `{}`)
	s.call(3, "tools/call", `{}`)
	s.call(4, "tools/call", `{"name":"symbols","arguments":{"path":`+at(file)+`}}`) // counted: the last
	if log.last(t).tool != "symbols" || len(log.got) != 1 {
		t.Errorf("counted %+v", log.got)
	}
}

// A pool answer's outcome and its latency reach the count; a failed count
// never fails the call, and says so on the relay's stderr once.
func TestRelayCountsAnAnswer(t *testing.T) {
	l := newLSPWorld(t)
	trees := Trees{Project: "demo", List: []Worktree{l.w}}
	r := relayFor("coder", nil, trees)
	r.Pool = l.p
	var log countLog
	r.Count = log.count
	call := `{"name":"symbols","arguments":{"path":"` + l.file("a.go") + `","query":"Foo"}}`
	if text, isErr := callText(t, serve(t, r).call(1, "tools/call", call)); isErr {
		t.Fatalf("refused: %q", text)
	}
	if got := log.last(t); got.tool != "symbols" || got.outcome != OutcomeAnswered || got.elapsed <= 0 {
		t.Errorf("%+v", got)
	}
	var stderr strings.Builder
	r.Stderr = &stderr
	r.Count = func(context.Context, string, string, time.Duration) error { return errors.New("NOPERM") }
	s := serve(t, r)
	for i := 1; i <= 2; i++ {
		if text, isErr := callText(t, s.call(i, "tools/call", call)); isErr {
			t.Fatalf("a failed count refused the call: %q", text)
		}
	}
	if n := strings.Count(stderr.String(), "not counted"); n != 1 || !strings.Contains(stderr.String(), "NOPERM") {
		t.Errorf("stderr %q", stderr.String())
	}
}

// Every reason the relay gives is a word the bus accepts: lowercase, no
// separator, at most 24 runes.
func TestReasonsAreWords(t *testing.T) {
	if len(Reasons) == 0 {
		t.Fatal("no reasons")
	}
	for _, r := range Reasons {
		if r == "" || len(r) > 24 || strings.ContainsAny(r, "|: ") || strings.ToLower(r) != r {
			t.Errorf("reason %q", r)
		}
	}
	if !slices.Contains(Reasons, "memory") || !slices.Contains(Reasons, "identity") {
		t.Errorf("%v", Reasons)
	}
}
