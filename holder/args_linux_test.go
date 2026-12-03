package holder

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// procArgs reads a process's argv, its words joined by spaces and cut at
// argsMax; a missing process has none (background-mcp-helper).
func TestProcArgs(t *testing.T) {
	want := strings.Join(os.Args, " ")
	if len(want) > argsMax {
		want = want[:argsMax]
	}
	if got := procArgs(os.Getpid()); got != want {
		t.Fatalf("own args %q, want %q", got, want)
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

// reviewer-codex on r1: any same-uid peer of the holder socket may ask for a
// terminal's tree, so argv never leaves the holder: the reply carries only
// the clients a process is the helper of, matched here. A process started
// with codegraph's argv shape is codex's helper; this test process is none's.
func TestProcessTreeSendsNoArgv(t *testing.T) {
	tree := processTree(os.Getpid())
	if len(tree) == 0 {
		t.Fatal("no tree")
	}
	b, err := json.Marshal(tree)
	if err != nil {
		t.Fatal(err)
	}
	for _, a := range os.Args[1:] {
		if len(a) > 3 && strings.Contains(string(b), a) {
			t.Fatalf("the reply carries argv word %q: %s", a, b)
		}
	}
	if strings.Contains(string(b), `"args"`) || tree[0].HelperOf != nil {
		t.Fatalf("reply %s", b)
	}
}

// A child whose argv has codegraph's MCP server shape is reported as codex's
// helper, by name only.
func TestProcessTreeHelperOf(t *testing.T) {
	script := filepath.Join(t.TempDir(), ".codegraph", "versions", "v1", "lib", "dist", "bin", "codegraph.js")
	if err := os.MkdirAll(filepath.Dir(script), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(script, []byte("sleep 5\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command("/bin/sh")
	cmd.Args = []string{"/opt/node", script, "serve", "--mcp", "--path", "/secret-token-xyz"}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { cmd.Process.Kill(); cmd.Wait() })
	for i := 0; i < 100; i++ {
		for _, p := range processTree(os.Getpid()) {
			if p.PID == cmd.Process.Pid && len(p.HelperOf) == 1 && p.HelperOf[0] == "codex" {
				b, _ := json.Marshal(processTree(os.Getpid()))
				if strings.Contains(string(b), "secret-token-xyz") {
					t.Fatalf("argv in the reply: %s", b)
				}
				return
			}
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("the child was never reported as codex's helper")
}
