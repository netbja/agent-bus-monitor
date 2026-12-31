// Package hostsize computes, from the machine this process really has, how
// many capped commands run at once and what memory each gets (spec
// docs/superpowers/specs/2026-12-31-remote-nodes-design.md §3.1): the same
// rule for a small laptop and a very large server, with no ceiling of its own.
package hostsize

import (
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"

	"github.com/netbja/agent-bus-monitor/cgroot"
	"github.com/netbja/agent-bus-monitor/config"
)

const (
	// CoresPerRun is the cores a run is counted for, a guess of the spec's to
	// be measured, not a limit: a run may use every idle core.
	CoresPerRun = 4
	// MemPerRun is the least memory a further slot needs.
	MemPerRun = 4 << 30
)

// Size is what this process may use; 0 is unknown, or no quota.
type Size struct {
	Cores float64 // the CPU affinity, or a cgroup's quota when it is lower
	Quota float64 // that quota in cores, 0 when none is below the affinity
	RAM   int64   // the machine's memory in bytes
	Mem   int64   // the lowest memory.max of the cgroups above, in bytes
}

// Read is this process's Size.
func Read() Size {
	ram, _ := memTotal()
	return read(cgroot.Default(), runtime.NumCPU(), ram)
}

// read walks the cgroups from the mount to this process's own. Go's
// GOMAXPROCS reads the last one alone, so a quota set on a parent escapes it.
// agentbus's own cgroups (agentbus.slice, a service of ours) and what is
// below them are left out: their caps are derived from the machine, not the
// reverse. Only cgroup v2 is read; a file that cannot be read is no limit.
func read(fs cgroot.FS, cpus int, ram int64) Size {
	s := Size{Cores: float64(cpus), RAM: ram}
	own, err := fs.OwnDir()
	if err != nil {
		return s
	}
	rel, err := filepath.Rel(fs.Mount, own)
	if err != nil {
		return s
	}
	dir := fs.Mount // in a container it is the container's own cgroup, limits included
	for _, seg := range append([]string{"."}, strings.Split(rel, "/")...) {
		if seg == ".." || strings.HasPrefix(seg, "agentbus") {
			break // "..": this process sits above the mount, nothing below is its own
		}
		dir = filepath.Join(dir, seg)
		if q := cpuMax(dir); q > 0 && q < s.Cores {
			s.Cores, s.Quota = q, q
		}
		if m := memMax(dir); m > 0 && (s.Mem == 0 || m < s.Mem) {
			s.Mem = m
		}
	}
	return s
}

// cpuMax is dir's cpu.max in cores, 0 for none.
func cpuMax(dir string) float64 {
	b, err := os.ReadFile(filepath.Join(dir, "cpu.max"))
	if err != nil {
		return 0
	}
	f := strings.Fields(string(b))
	if len(f) != 2 {
		return 0
	}
	quota, err1 := strconv.ParseFloat(f[0], 64) // "max" fails
	period, err2 := strconv.ParseFloat(f[1], 64)
	if err1 != nil || err2 != nil || quota <= 0 || period <= 0 {
		return 0
	}
	return quota / period
}

// memMax is dir's memory.max in bytes, 0 for none.
func memMax(dir string) int64 {
	b, err := os.ReadFile(filepath.Join(dir, "memory.max"))
	if err != nil {
		return 0
	}
	n, err := strconv.ParseInt(strings.TrimSpace(string(b)), 10, 64)
	if err != nil || n <= 0 {
		return 0
	}
	return n
}

// Limits are the person's keys the rule reads, as config.toml writes them.
type Limits struct {
	HolderHigh, HolderMax string // limits.holder_memory_high and _max
	AgentMax              string // limits.agent_memory_max
	Slots                 int    // limits.command_slots' number, 0 for auto or off
}

// LimitsOf reads them.
func LimitsOf(r config.Resolver) Limits {
	slots, _ := strconv.Atoi(r.String("limits.command_slots")) // auto and off: 0
	return Limits{HolderHigh: r.String("limits.holder_memory_high"), HolderMax: r.String("limits.holder_memory_max"),
		AgentMax: r.String("limits.agent_memory_max"), Slots: slots}
}

// Auto is what auto gives: Slots is at least 1; Mem is 0 when the machine's
// memory is unknown.
type Auto struct {
	Slots int
	Mem   int64
}

// Compute is the rule. The runs share three quarters of the smallest memory
// limit above them; the last quarter is the clients'. A key that is off
// drops out; with both holder keys off, 60 % of the RAM still counts: the
// person removed a kernel cap, not the machine's size. A number of slots the
// person set is the one the memory is shared by.
func Compute(s Size, l Limits) Auto {
	budget := lowest(bytesOf(l.HolderHigh, s.RAM), bytesOf(l.HolderMax, s.RAM))
	if budget == 0 {
		budget = s.RAM / 10 * 6
	}
	budget = lowest(budget, s.Mem) / 4 * 3
	slots := int(s.Cores / CoresPerRun)
	if budget > 0 {
		slots = min(slots, int(budget/MemPerRun))
	}
	a := Auto{Slots: max(1, slots)}
	if l.Slots > 0 {
		a.Slots = l.Slots
	}
	if budget > 0 {
		// A whole number of MiB: what is printed is what applies.
		a.Mem = max(1<<20, lowest(budget/int64(a.Slots), bytesOf(l.AgentMax, s.RAM))>>20<<20)
	}
	return a
}

// lowest is the smaller of two limits, 0 being none.
func lowest(a, b int64) int64 {
	if a == 0 || b != 0 && b < a {
		return b
	}
	return a
}

// bytesOf is a memory limit in bytes, 0 for off or one that says nothing here
// (a percentage of an unknown RAM).
func bytesOf(limit string, ram int64) int64 {
	v, err := config.LimitBytes(limit, ram)
	if err != nil || v == "" {
		return 0
	}
	n, err := strconv.ParseInt(v, 10, 64)
	if err != nil {
		return 0
	}
	return n
}
