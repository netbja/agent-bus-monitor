package codeintel

// The backends' memory (code-intel §6): counted against the agent's cap and
// refused before an OOM. Each backend has a budget, reserved before it
// starts: it starts only when the agent's usage, the running backends'
// unused budgets and its own fit under the cap. In a hard mode (a delegated
// root with a whole-cgroup kill) each backend runs in its own ci-<n> under
// the agent's root, the budget its memory.max, and the kernel holds it. In
// soft mode no backend starts unless the person allowed it
// (code_intel.soft_memory_ok); then runtime limits and a 2 s RSS watch are
// the bound, and a backend that grows faster than that within 2 s, the
// agent near its cap, can still push the agent over (§6's residual).

import (
	"errors"
	"fmt"
	"io/fs"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/netbja/agent-bus-monitor/cgroot"
)

const (
	// DefaultBackendMemory is code_intel.backend_memory's default (§9).
	DefaultBackendMemory int64 = 2 << 30
	// AgentCapPercent is the agent's cap when none is set: resource-limits'
	// default for limits.agent_memory_max (§8 there), read here only.
	AgentCapPercent = 30
	// MemoryWatchEvery is the soft watch's period (§6).
	MemoryWatchEvery = 2 * time.Second
)

// Memory is a relay's guard over its backends' memory.
type Memory struct {
	Root   cgroot.Root // the agent's cgroup root (cgroot.Self)
	Budget int64       // code_intel.backend_memory in bytes; 0: DefaultBackendMemory
	// Cap is the agent's cap in bytes (limits.agent_memory_max resolved);
	// 0: the hard root's memory.max, else AgentCapPercent of RAM.
	Cap    int64
	SoftOK bool // code_intel.soft_memory_ok
	Client int  // the agent's client: the relay's parent
	// TreeRSS is a process tree's resident memory; nil: TreeRSS.
	TreeRSS func(pid int) (int64, error)
	RAM     func() (int64, error) // nil: cgroot.MemTotal
}

func (m *Memory) budget() int64 {
	if m.Budget > 0 {
		return m.Budget
	}
	return DefaultBackendMemory
}

// hard is whether the root bounds each backend itself, else why not: a
// hard mode needs a memory limit and a whole-cgroup kill (r8).
func (m *Memory) hard() (bool, string) {
	switch {
	case m.Root == nil:
		return false, "no cgroup root"
	case m.Root.Mode() == cgroot.ModeSoft || !m.Root.Delegated():
		return false, m.Root.Reason()
	case m.Root.Kill() == cgroot.KillNone:
		return false, "neither cgroup.kill nor cgroup.freeze in " + m.Root.Path()
	}
	return true, ""
}

func (m *Memory) cap() (int64, error) {
	if m.Cap > 0 {
		return m.Cap, nil
	}
	if ok, _ := m.hard(); ok {
		if _, max, _, err := m.Root.Usage(); err == nil && max > 0 {
			return int64(max), nil
		}
	}
	ram := m.RAM
	if ram == nil {
		ram = cgroot.MemTotal
	}
	total, err := ram()
	if err != nil {
		return 0, fmt.Errorf("the agent's memory cap: %w", err)
	}
	return total * AgentCapPercent / 100, nil
}

func (m *Memory) rss(pid int) (int64, error) {
	if m.TreeRSS != nil {
		return m.TreeRSS(pid)
	}
	return TreeRSS(pid)
}

// usage is the agent's: its client's process tree, the relay and its
// backends included.
func (m *Memory) usage() (int64, error) {
	n, err := m.rss(m.Client)
	if err != nil {
		return 0, fmt.Errorf("the agent's memory use: %w", err)
	}
	return n, nil
}

// refusal is an answer to the agent, said as is.
type refusal string

func (r refusal) Error() string { return string(r) }

// admit checks one more backend fits (p.mu held) and returns the cgroup
// to start it in ("" in soft mode) and its environment's additions.
func (p *Pool) admit() (cgroup string, env []string, err error) {
	m := p.Memory
	if m == nil {
		return "", nil, refusal("code-intel: no memory guard configured (§6): use grep")
	}
	hard, why := m.hard()
	if !hard && !m.SoftOK {
		return "", nil, refusal(fmt.Sprintf("code-intel has no hard memory bound here (mode soft): set code_intel.soft_memory_ok, or use grep (%s)", why))
	}
	budget := m.budget()
	capb, err := m.cap()
	if err != nil {
		return "", nil, err
	}
	used, err := m.usage()
	if err != nil {
		return "", nil, err
	}
	for _, b := range p.running { // each running backend's unused budget is reserved
		if !b.alive() {
			continue
		}
		own, err := m.rss(b.cmd.Process.Pid)
		if err != nil {
			return "", nil, fmt.Errorf("a backend's memory use: %w", err)
		}
		used += max(0, b.budget-own)
	}
	if used+budget > capb {
		return "", nil, refusal(fmt.Sprintf("memory cap reached (%s + %s > %s): code-intel unavailable, use grep", size(used), size(budget), size(capb)))
	}
	if !hard {
		return "", []string{"GOMEMLIMIT=" + strconv.FormatInt(budget, 10), "NODE_OPTIONS=--max-old-space-size=" + strconv.FormatInt(budget>>20, 10)}, nil
	}
	for range 1000 { // ci-<n>: a former relay's leftover is never reused, its counts are another's
		p.ci++
		fd, path, err := m.Root.Child("ci-"+strconv.Itoa(p.ci), strconv.FormatInt(budget, 10), strconv.FormatInt(budget*9/10, 10), "0")
		if errors.Is(err, fs.ErrExist) {
			continue
		}
		if err != nil {
			return "", nil, fmt.Errorf("the backend's cgroup: %w", err)
		}
		syscall.Close(fd) // the watchdog opens the directory itself (--cgroup)
		return path, nil, nil
	}
	return "", nil, errors.New("the backend's cgroup: no free ci-<n>")
}

// WatchMemory is §6's soft watch, every MemoryWatchEvery: in soft mode a
// backend above its budget is killed, and later calls to its worktree say
// so. In a hard mode the kernel holds each budget: nothing is read.
func (p *Pool) WatchMemory() {
	killed := false
	defer func() {
		if killed {
			p.notify()
		}
	}()
	p.mu.Lock()
	defer p.mu.Unlock()
	m := p.Memory
	if m == nil {
		return
	}
	if hard, _ := m.hard(); hard {
		return
	}
	for tree, b := range p.running {
		if !b.alive() {
			continue
		}
		own, err := m.rss(b.cmd.Process.Pid)
		if err != nil || own <= b.budget {
			continue
		}
		b.stop()
		delete(p.running, tree)
		if p.killed == nil {
			p.killed = map[string]string{}
		}
		p.killed[tree] = fmt.Sprintf("code-intel: the %s backend for %s was killed above its memory budget (%s + %s, code_intel.backend_memory %s): use grep and the files", b.server, tree, size(b.budget), size(own-b.budget), size(b.budget))
		p.reason, p.why = ReasonCap, p.killed[tree]
		killed = true
	}
}

// size is n as a refusal says it: G with one decimal from 1G, else M, K, B.
func size(n int64) string {
	switch {
	case n >= 1<<30:
		return fmt.Sprintf("%.1fG", float64(n)/(1<<30))
	case n >= 1<<20:
		return fmt.Sprintf("%.1fM", float64(n)/(1<<20))
	case n >= 1<<10:
		return fmt.Sprintf("%.1fK", float64(n)/(1<<10))
	}
	return fmt.Sprintf("%d B", n)
}

// procRow is one process: its pid, its parent and its RSS in bytes.
type procRow struct {
	pid, ppid int
	rss       int64
}

// treeSum is root's RSS and its descendants', each pid once, and whether
// root is listed (a zombie is, with nothing resident).
func treeSum(rows []procRow, root int) (int64, bool) {
	kids := map[int][]procRow{}
	var top *procRow
	for i, r := range rows {
		kids[r.ppid] = append(kids[r.ppid], r)
		if r.pid == root {
			top = &rows[i]
		}
	}
	if top == nil {
		return 0, false
	}
	seen := map[int]bool{}
	var sum int64
	queue := []procRow{*top}
	for len(queue) > 0 {
		r := queue[0]
		queue = queue[1:]
		if seen[r.pid] {
			continue
		}
		seen[r.pid] = true
		sum += r.rss
		queue = append(queue, kids[r.pid]...)
	}
	return sum, true
}

// statPPID is the parent pid in a /proc/<pid>/stat line. Its comm, in
// parentheses, may hold spaces and ')': the fields follow the last ')',
// state first, then the parent.
func statPPID(line string) (int, bool) {
	r := strings.LastIndexByte(line, ')')
	if r < 0 {
		return 0, false
	}
	f := strings.Fields(line[r+1:])
	if len(f) < 2 {
		return 0, false
	}
	ppid, err := strconv.Atoi(f[1])
	return ppid, err == nil
}

// parsePS reads ps -o pid=,ppid=,rss= (RSS in KiB); a line not three
// numbers is skipped.
func parsePS(out string) []procRow {
	var rows []procRow
	for _, l := range strings.Split(out, "\n") {
		f := strings.Fields(l)
		if len(f) != 3 {
			continue
		}
		pid, e1 := strconv.Atoi(f[0])
		ppid, e2 := strconv.Atoi(f[1])
		kb, e3 := strconv.ParseInt(f[2], 10, 64)
		if e1 != nil || e2 != nil || e3 != nil {
			continue
		}
		rows = append(rows, procRow{pid, ppid, kb * 1024})
	}
	return rows
}

// TreeRSS is pid's process tree's resident memory: /proc on Linux, ps on
// macOS (§6). An unlisted pid is an error.
func TreeRSS(pid int) (int64, error) {
	rows, err := procTable()
	if err != nil {
		return 0, err
	}
	n, listed := treeSum(rows, pid)
	if !listed {
		return 0, fmt.Errorf("no process %d", pid)
	}
	return n, nil
}
