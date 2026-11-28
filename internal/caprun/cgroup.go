package caprun

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

// The command's own cgroup (agent-resource-limits §6 first row, §12.7, step
// 4c): cmd-<pid> beside the agent's client leaf, made by cgroot's Child.

// cpuMax is cpu.max for a percentage of one CPU.
func cpuMax(pct int) string { return strconv.Itoa(pct*1000) + " 100000" }

// oomKilled: the cgroup's memory.events counts an OOM kill. It holds only
// this command, so the count is exact.
func oomKilled(dir string) bool {
	b, err := os.ReadFile(filepath.Join(dir, "memory.events"))
	if err != nil {
		return false
	}
	for _, l := range strings.Split(string(b), "\n") {
		if v, ok := strings.CutPrefix(l, "oom_kill "); ok {
			n, _ := strconv.ParseUint(strings.TrimSpace(v), 10, 64)
			return n > 0
		}
	}
	return false
}

// removeCgroup kills what is left in dir (a process that left the group,
// setsid) and removes it, waiting up to a second for it to empty.
func removeCgroup(dir string) {
	_ = os.WriteFile(filepath.Join(dir, "cgroup.kill"), []byte("1"), 0o644)
	for deadline := time.Now().Add(time.Second); ; time.Sleep(20 * time.Millisecond) {
		if err := removeDir(dir); err == nil || os.IsNotExist(err) || time.Now().After(deadline) {
			return
		}
	}
}

// removeDir is rmdir on a cgroup (its files are the kernel's); a test's
// temp tree replaces it.
var removeDir = os.Remove
