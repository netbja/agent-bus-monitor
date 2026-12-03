package holder

import (
	"os"
	"strings"
	"testing"
)

// Each process of a terminal's tree carries its argv, its words joined by
// spaces (background-mcp-helper: a client's MCP server is told from a command
// by it); a missing process has none, and a long one is cut at argsMax.
func TestProcessTreeArgs(t *testing.T) {
	tree := processTree(os.Getpid())
	if len(tree) == 0 || tree[0].PID != os.Getpid() {
		t.Fatalf("tree %+v", tree)
	}
	want := strings.Join(os.Args, " ")
	if len(want) > argsMax {
		want = want[:argsMax]
	}
	if tree[0].Args != want {
		t.Fatalf("own args %q, want %q", tree[0].Args, want)
	}
	if procArgs(-1) != "" {
		t.Fatal("a missing process has args")
	}
	if got := argsOf([]byte("node\x00-e\x00a\nb\x00")); got != "node -e a\nb" {
		t.Fatalf("argsOf %q", got)
	}
	if got := argsOf([]byte(strings.Repeat("x", argsMax+100))); len(got) != argsMax {
		t.Fatalf("not cut: %d", len(got))
	}
}
