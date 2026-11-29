package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/netbja/agent-bus-monitor/cgroot"
)

// The holder's delegated tree (resource-limits §12.6, step 4d-1): only on
// Linux and only in a unit that says it is delegated (cgroot.DelegatedEnv,
// written with Delegate=yes in 4d-2); holder/self's cap and cap B in bytes,
// percentages of RAM worked out.
func TestHolderCgroups(t *testing.T) {
	unit := filepath.Join(t.TempDir(), "agentbus-holder-demo-v1.service")
	os.MkdirAll(unit, 0o755)
	os.WriteFile(filepath.Join(unit, "cgroup.controllers"), []byte("cpu memory pids\n"), 0o644)
	os.WriteFile(filepath.Join(unit, "cgroup.subtree_control"), nil, 0o644)
	env := map[string]string{cgroot.DelegatedEnv: "1"}
	d := holderCgroupDeps{goos: "linux", getenv: func(k string) string { return env[k] }, pid: 4242,
		ownDir: func() (string, error) { return unit, nil }, ram: func() (int64, error) { return 16 << 30, nil }}
	if c, why := holderCgroups(holderCgroupDeps{goos: "darwin"}); c != nil || why == "" {
		t.Fatalf("darwin: %v %q", c, why)
	}
	nd := d
	nd.getenv = func(string) string { return "" }
	if c, why := holderCgroups(nd); c != nil || !strings.Contains(why, cgroot.DelegatedEnv) {
		t.Fatalf("not marked delegated: %v %q", c, why)
	}
	c, why := holderCgroups(d)
	if c == nil {
		t.Fatalf("delegated: %q", why)
	}
	if mem, swap, why := c.Limits(); mem != "5153960755" || swap != "2147483648" || why != "" { // 30% of 16G, 2G: the defaults
		t.Fatalf("cap B %q %q %q", mem, swap, why)
	}
	if _, err := c.Setup(); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(filepath.Join(unit, "holder", "self", "memory.max")); string(b) != "2147483648" { // limits.holder_self_max 2G
		t.Fatalf("holder/self memory.max %q", b)
	}
	if b, _ := os.ReadFile(filepath.Join(unit, "holder", "self", "cgroup.procs")); string(b) != "4242" {
		t.Fatalf("holder/self cgroup.procs %q", b)
	}
	// Unknown RAM: a percentage cannot be worked out, so that cap is not
	// set, and why is said, never a wrong one; a size still is.
	d.ram = func() (int64, error) { return 0, os.ErrNotExist }
	if c, _ := holderCgroups(d); c == nil {
		t.Fatal("no tree for unknown RAM")
	} else if mem, swap, why := c.Limits(); mem != "" || swap != "2147483648" || !strings.Contains(why, "limits.agent_memory_max") {
		t.Fatalf("cap B %q %q %q from unknown RAM", mem, swap, why)
	}
}
