package dispatch

import (
	"context"
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/netbja/agent-bus-monitor/bus"
	"github.com/netbja/agent-bus-monitor/internal/testredis"
)

// background-work-visible step 1, moved here by holder-drain-auto 1A: the
// hooks reader reads an agent's hook record as its hooks' facts, for the
// agent's own process (pid and start, §3.1 B) only.
func TestHooksFromTheRecord(t *testing.T) {
	testredis.Configure(t)
	r, err := bus.Connect("")
	if err != nil {
		t.Fatal(err)
	}
	b, err := bus.Open(r, "bg"+strconv.FormatInt(time.Now().UnixNano(), 10))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _, _ = bus.DeleteProject(context.Background(), r, b.Project()); _ = r.Close() })
	ctx := context.Background()
	hooks := HooksFrom(b)
	me := bus.ProcID{PID: 42, Start: 1797000000000123}
	if _, ok := hooks("coder", me); ok {
		t.Fatal("no record read as a reading")
	}
	tasks := []bus.BgTask{{IDHash: bus.BgIDHash("a"), Type: "shell", Status: "running"}, {IDHash: bus.BgIDHash("b"), Type: "shell", Status: "running"},
		{IDHash: bus.BgIDHash("s"), Type: "subagent", Status: "running"},
		// dispatch-bg-tasks: a command monitor is a process task (Proc, kept
		// through the write); a monitor an MCP server serves is not.
		{IDHash: bus.BgIDHash("m"), Type: "monitor", Status: "running", Proc: true}, {IDHash: bus.BgIDHash("n"), Type: "monitor", Status: "running"}}
	if err := b.WriteBgTasks(ctx, "coder", me, bus.BgTasks{Event: "Stop", Tasks: tasks, Crons: []bus.BgCron{{IDHash: bus.BgIDHash("c"), Schedule: "*/30 * * * *"}}}); err != nil {
		t.Fatal(err)
	}
	h, ok := hooks("coder", me)
	if !ok || h.Subagents != 1 || h.Tasks != 4 || h.ProcTasks != 3 { // a cron is no running work
		t.Fatalf("facts %+v %v", h, ok)
	}
	for _, other := range []bus.ProcID{{PID: 43, Start: me.Start}, {PID: 42, Start: me.Start + 1}, {PID: 42}, {Start: me.Start}} {
		if _, ok := hooks("coder", other); ok {
			t.Fatalf("another (or an unproved) process's record read: %+v", other)
		}
	}
	if err := b.WriteBgTasks(ctx, "coder", me, bus.BgTasks{Event: "Stop"}); err != nil {
		t.Fatal(err)
	}
	if h, ok := hooks("coder", me); !ok || h.Subagents != 0 || h.Tasks != 0 || h.ProcTasks != 0 {
		t.Fatalf("an empty list is a reading of none: %+v %v", h, ok)
	}
	_ = r.Close() // a failed read is no reading, never none
	if _, ok := hooks("coder", me); ok {
		t.Fatal("a failed read gave a reading")
	}
}

// No bus, no reader: a runtime built without one keeps Hooks nil, so the
// judgement reads its hooks as not read (unknown), never none.
func TestHooksFromNoBus(t *testing.T) {
	if HooksFrom(nil) != nil {
		t.Fatal("a reader with no bus")
	}
}

// holder-drain-auto §3.1 A: every production HostRuntime sets its Hooks, so
// no runtime judges a Claude agent unknown for a source it never wired.
func TestNoHostRuntimeWithoutHooks(t *testing.T) {
	root, err := filepath.Abs("..")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(root, "go.mod")); err != nil {
		t.Fatalf("module root: %v", err)
	}
	fset := token.NewFileSet()
	var found []string
	seen := 0
	err = filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			if path != root && (strings.HasPrefix(d.Name(), ".") || d.Name() == "testdata" || d.Name() == "vendor") {
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
			return nil
		}
		f, err := parser.ParseFile(fset, path, nil, 0)
		if err != nil {
			return err
		}
		lits, missing := runtimesWithoutHooks(fset, f)
		seen += lits
		for _, m := range missing {
			rel, _ := filepath.Rel(root, m)
			found = append(found, rel)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if seen < 2 { // the dispatcher's and the drain's (spec §3.1 A): the walk found them
		t.Fatalf("found %d HostRuntime literals, want at least 2", seen)
	}
	if len(found) > 0 {
		sort.Strings(found)
		t.Fatalf("a HostRuntime without Hooks judges every hooks client unknown (holder-drain-auto §3.1 A):\n%s", strings.Join(found, "\n"))
	}
	// The walk itself, on a fixture.
	const src = `package fx

import "github.com/netbja/agent-bus-monitor/dispatch"

var a = &dispatch.HostRuntime{Project: "p"}
var b = dispatch.HostRuntime{Project: "p", Hooks: nil}
var c = &HostRuntime{}
var d = &dispatch.Other{}
`
	f, err := parser.ParseFile(fset, "fx.go", src, 0)
	if err != nil {
		t.Fatal(err)
	}
	lits, missing := runtimesWithoutHooks(fset, f)
	if lits != 3 || strings.Join(missing, ",") != "fx.go:5,fx.go:7" {
		t.Fatalf("fixture: %d literals, missing %v", lits, missing)
	}
}

// runtimesWithoutHooks counts f's HostRuntime composite literals and names
// (file:line) those with no Hooks key.
func runtimesWithoutHooks(fset *token.FileSet, f *ast.File) (int, []string) {
	n := 0
	var missing []string
	ast.Inspect(f, func(node ast.Node) bool {
		cl, ok := node.(*ast.CompositeLit)
		if !ok {
			return true
		}
		name := ""
		switch ty := cl.Type.(type) {
		case *ast.Ident:
			name = ty.Name
		case *ast.SelectorExpr:
			name = ty.Sel.Name
		}
		if name != "HostRuntime" {
			return true
		}
		n++
		for _, e := range cl.Elts {
			if kv, ok := e.(*ast.KeyValueExpr); ok {
				if k, ok := kv.Key.(*ast.Ident); ok && k.Name == "Hooks" {
					return true
				}
			}
		}
		p := fset.Position(cl.Pos())
		missing = append(missing, p.Filename+":"+strconv.Itoa(p.Line))
		return true
	})
	return n, missing
}
