package main

import (
	"context"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/netbja/agent-bus-monitor/internal/hostsize"
	"github.com/netbja/agent-bus-monitor/internal/runslot"
)

// limits machine shows the machine, what auto gives here, where each value
// comes from, the runs going and the agents' CPU.
func TestLimitsMachine(t *testing.T) {
	stateEnv(t, "[limits]\ncommand_cpu = 300\ncommand_wait = \"90s\"\nagent_memory_max = \"off\"\n")
	machine(t, hostsize.Auto{Slots: 2, Mem: 12 << 30}, hostsize.Size{Cores: 8, Quota: 8, RAM: 1 << 40, Mem: 32 << 30})
	held, err := takeRunSlot(context.Background(), os.Getenv, 0, io.Discard)
	if err != nil || held.s == nil {
		t.Fatal(held, err)
	}
	defer held.release()
	os.Setenv(runslot.Env, "")

	root := t.TempDir()
	cg, proc := filepath.Join(root, "cg"), filepath.Join(root, "proc")
	scope := filepath.Join(cg, "agentbus.slice", "agentbus-demo-v1-coder-t1.scope")
	for name, text := range map[string]string{
		filepath.Join(proc, "loadavg"):                 "24.00 9.00 8.00 3/900 1234\n",
		filepath.Join(proc, "pressure", "cpu"):         "some avg10=54.12 avg60=1.00 avg300=1.00 total=1\n",
		filepath.Join(scope, "cpu.stat"):               "usage_usec 200000000\n",
		filepath.Join(scope, "client", "cpu.stat"):     "usage_usec 50000000\n",
		filepath.Join(scope, "client", "cgroup.procs"): "77\n", // no such process in proc: its own time is unknown
	} {
		if err := os.MkdirAll(filepath.Dir(name), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(name, []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	see := func(cgroups string) string {
		t.Helper()
		var out, errw strings.Builder
		if code := runLimitsMachine(os.Getenv, cgroups, proc, &out, &errw); code != 0 || errw.Len() != 0 {
			t.Fatalf("exit %d, %q", code, errw.String())
		}
		return strings.Join(strings.Fields(out.String()), " ")
	}
	got := see(cg)
	for _, want := range []string{
		"This machine: 8 cores, 1024G of RAM", "a CPU quota above agentbus gives those 8 cores", "a memory limit above agentbus: 32G",
		"load 24.00 over the last minute; some task waited for a CPU 54.12% of the last 10 s",
		"limits.command_slots auto = 2 default", "limits.command_memory auto = 12G default", "limits.command_cpu 300% config.toml",
		"limits.command_wait 1m30s config.toml", "limits.command_time 30m default", "limits.agent_memory_max off config.toml",
		"limits.holder_memory_high 60% = 614.4G default",
		"Capped runs: 1 going, 2 at most, 0 waiting", "200 s 75% 25% 0% - demo-v1-coder-t1", "200 s 75% 25% 0% - all",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("no %q in:\n%s", want, got)
		}
	}
	if strings.Contains(got, "code-intel") {
		t.Error("code-intel named though it is off")
	}
	// A language server beside a client: the column is an upper bound.
	if err := os.Mkdir(filepath.Join(scope, "ci-1"), 0o755); err != nil {
		t.Fatal(err)
	}
	if got := see(cg); !strings.Contains(got, "the runs themselves used that much or less") {
		t.Errorf("code-intel's share not said:\n%s", got)
	}
	if got := see(filepath.Join(root, "none")); !strings.Contains(got, "none runs in a cgroup of its own here") {
		t.Errorf("without cgroups: %s", got)
	}
}
