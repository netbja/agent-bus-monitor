package bus

import (
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// mergeApprovalCallers are the non-test .go files under root that call
// TypedMergeApproval outside cmd/busmon/ (merge-ready §6: the person's yes
// has one writer, busmon's m; no agentbus verb reaches it).
func mergeApprovalCallers(t *testing.T, root string) []string {
	return busmonOnlyCallers(t, root, "TypedMergeApproval")
}

// busmonOnlyCallers are the non-test .go files under root that call method
// outside cmd/busmon/.
func busmonOnlyCallers(t *testing.T, root, method string) []string {
	t.Helper()
	var out []string
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			if n := d.Name(); path != root && (n == ".git" || n == ".worktrees" || n == "testdata" || n == "node_modules" || strings.HasPrefix(n, ".")) {
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
			return nil
		}
		rel, _ := filepath.Rel(root, path)
		f, err := parser.ParseFile(token.NewFileSet(), path, nil, 0)
		if err != nil {
			return err
		}
		ast.Inspect(f, func(n ast.Node) bool {
			if sel, ok := n.(*ast.SelectorExpr); ok && sel.Sel.Name == method && !strings.HasPrefix(filepath.ToSlash(rel), "cmd/busmon/") {
				out = append(out, filepath.ToSlash(rel))
			}
			return true
		})
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func TestOnlyBusmonWritesMergeApprovals(t *testing.T) {
	if got := mergeApprovalCallers(t, ".."); len(got) != 0 {
		t.Fatalf("only busmon writes the person's merge yes; called from %v", got)
	}
	// claude-bp §2.2: the guardrail yes has the same one writer
	if got := busmonOnlyCallers(t, "..", "TypedGuardrailMergeApproval"); len(got) != 0 {
		t.Fatalf("only busmon writes the person's guardrail yes; called from %v", got)
	}
	// The walk finds a planted caller, and lets busmon's own through.
	root := t.TempDir()
	plant := func(rel, src string) {
		p := filepath.Join(root, rel)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(src), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	call := "package main\nfunc f(b interface{ TypedMergeApproval() }) { b.TypedMergeApproval() }\n"
	plant("cmd/busmon/m.go", call)
	plant("cmd/busmon/m_test.go", call)
	if got := mergeApprovalCallers(t, root); len(got) != 0 {
		t.Fatalf("busmon's own call refused: %v", got)
	}
	plant("cmd/agentbus/merge.go", call)
	if got := mergeApprovalCallers(t, root); len(got) != 1 || got[0] != "cmd/agentbus/merge.go" {
		t.Fatalf("a planted caller in agentbus: %v", got)
	}
}

// quiet-update-drain, security F1: the person's yes to the drain ask has one
// writer, busmon's ask page; no agentbus verb, the updater included, writes it.
func TestOnlyBusmonWritesDrainApprovals(t *testing.T) {
	if got := busmonOnlyCallers(t, "..", "TypedDrainApproval"); len(got) != 0 {
		t.Fatalf("only busmon writes the person's drain yes; called from %v", got)
	}
	root := t.TempDir()
	p := filepath.Join(root, "update", "drain.go")
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte("package update\nfunc f(b interface{ TypedDrainApproval() }) { b.TypedDrainApproval() }\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if got := busmonOnlyCallers(t, root, "TypedDrainApproval"); len(got) != 1 || got[0] != "update/drain.go" {
		t.Fatalf("a planted caller in update: %v", got)
	}
}
