package cpusplit

import (
	"math"
	"os"
	"path/filepath"
	"testing"
)

func write(t *testing.T, files map[string]string) string {
	t.Helper()
	dir := t.TempDir()
	for name, text := range files {
		p := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

// The split of two agents, a scope's and one in the holder's own tree: the
// capped part is what the agent's counter has over its client leaf's, ended
// commands included; the client is the leaf's process whose parent is not in
// it. A folder named client elsewhere is no agent, nor is
// a scope whose client has no process left.
func TestRead(t *testing.T) {
	const slice, scope = "user@1000.service/agentbus.slice/", "user@1000.service/agentbus.slice/agentbus-demo-v1-coder-t1.scope/"
	const term = slice + "agentbus-holder.demo.ab12.service/holder/agents/term-2/"
	cg := map[string]string{
		scope + "cpu.stat":            "usage_usec 100000000\nuser_usec 1\n",
		scope + "client/cpu.stat":     "usage_usec 20000000\n",
		scope + "client/cgroup.procs": "10\n11\n",
		term + "cpu.stat":             "usage_usec 300000000\n",
		term + "client/cpu.stat":      "usage_usec 300000000\n",
		term + "client/cgroup.procs":  "20\n99\n", // 99 has ended
		// An ended agent whose cgroup was left behind.
		slice + "agentbus-demo-v1-reviewer-t21.scope/cpu.stat":            "usage_usec 2594000000\n",
		slice + "agentbus-demo-v1-reviewer-t21.scope/client/cpu.stat":     "usage_usec 1000000\n",
		slice + "agentbus-demo-v1-reviewer-t21.scope/client/cgroup.procs": "",
		"user@1000.service/app.slice/client/cpu.stat":                     "usage_usec 9\n",
	}
	proc := write(t, map[string]string{
		"uptime": "1000.00 5.0\n",
		// pid (name) state ppid … utime stime … starttime
		"10/stat": "10 (a (b) c) S 1 0 0 0 0 0 0 0 0 0 300 200 7 7 0 0 0 0 60000 0\n",
		"11/stat": "11 (git) S 10 0 0 0 0 0 0 0 0 0 900 0 0 0 0 0 0 0 70000 0\n",
		"20/stat": "20 (codex) S 1 0 0 0 0 0 0 0 0 0 30000 0 0 0 0 0 0 0 0 0\n",
	})
	got, upper, err := Read(write(t, cg), proc)
	if err != nil || upper || len(got) != 2 {
		t.Fatalf("%+v %v %v", got, upper, err)
	}
	if want := (Agent{Name: "term-2", Client: 300, Age: 1000}); got[0] != want {
		t.Errorf("%+v, want %+v", got[0], want)
	}
	if want := (Agent{Name: "demo-v1-coder-t1", Capped: 80, Children: 15, Client: 5, Age: 400}); got[1] != want || math.Abs(got[1].Total()-100) > 1e-9 {
		t.Errorf("%+v, want %+v", got[1], want)
	}
	// A language server beside the client counts as capped: said.
	cg[scope+"ci-1/cpu.stat"] = "usage_usec 1\n"
	if _, upper, _ := Read(write(t, cg), proc); !upper {
		t.Error("ci-1 not said")
	}
	if got, _, err := Read(filepath.Join(proc, "none"), proc); err != nil || len(got) != 0 {
		t.Errorf("no cgroups: %+v %v", got, err)
	}
}
