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
			if sel, ok := n.(*ast.SelectorExpr); ok && sel.Sel.Name == "TypedMergeApproval" && !strings.HasPrefix(filepath.ToSlash(rel), "cmd/busmon/") {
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
