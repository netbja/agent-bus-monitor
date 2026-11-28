package caprun

import (
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/netbja/agent-bus-monitor/cgroot"
)

// The command's own cgroup (agent-resource-limits §6 first row, §12.7, step
// 4c): cmd-<pid> beside the agent's client leaf, made by cgroot's Child.

// nested: this process already runs in a command's own cgroup (cmd-<pid>,
// or a code-intel backend's ci-<n>). A run there makes no sibling, which
// would leave the outer command's memory.max and its end-of-run kill: it
// stays in it, under RLIMIT_AS (no-internal-processes forbids a child
// with memory on a cgroup that holds processes) (foureyes on 4c).
func nested(cgroup string) bool {
	for line := range strings.SplitSeq(cgroup, "\n") {
		if path, ok := strings.CutPrefix(line, "0::"); ok {
			leaf := filepath.Base(strings.TrimSpace(path))
			return strings.HasPrefix(leaf, "cmd-") || strings.HasPrefix(leaf, "ci-")
		}
	}
	return false
}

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

// endCgroup ends what is left in dir by the method the kernel offers
// (cgroot.KillAll: cgroup.kill, else freeze-and-kill, confirmed empty),
// then removes it. A cgroup that cannot be emptied or removed is an error:
// a process may outlive the run (reviewer-codex on 4c).
func endCgroup(dir string) error {
	_, kerr := cgroot.KillAll(dir)
	var rerr error
	for deadline := time.Now().Add(time.Second); ; time.Sleep(20 * time.Millisecond) {
		if rerr = removeDir(dir); rerr == nil || os.IsNotExist(rerr) {
			return nil // removed: nothing is left in it, whatever the kill said
		}
		if time.Now().After(deadline) {
			break
		}
	}
	if kerr != nil {
		return fmt.Errorf("the command's cgroup %s was not emptied: %w", dir, kerr)
	}
	return fmt.Errorf("the command's cgroup %s was not removed: %w", dir, rerr)
}

// removeDir is rmdir on a cgroup (its files are the kernel's); a test's
// temp tree replaces it.
var removeDir = os.Remove
