package dispatch

import (
	"errors"
	"fmt"
	"os"
	"slices"
	"strconv"
	"strings"

	"github.com/netbja/agent-bus-monitor/bus"
)

// statFields is what process identity needs of a process: its parent and
// its start time, a value fixed for the process's life that a recycled pid
// never repeats (Linux: /proc/<pid>/stat field 22, clock ticks since boot;
// macOS: sysctl kern.proc.pid, microseconds since the epoch; self-repair
// step 10). procStat reads it, per system.
type statFields struct {
	ppid  int
	start uint64
}

// parseStat reads one /proc/<pid>/stat line. The comm field (2) is in
// parentheses and may itself hold spaces or parens, so fields are counted from
// the LAST ')' — field 3 is the first one after it.
func parseStat(line string) (statFields, error) {
	i := strings.LastIndexByte(line, ')')
	if i < 0 {
		return statFields{}, fmt.Errorf("stat: no comm field")
	}
	f := strings.Fields(line[i+1:]) // f[0] is field 3
	if len(f) < 20 {
		return statFields{}, fmt.Errorf("stat: %d fields after comm", len(f))
	}
	ppid, err := strconv.Atoi(f[4-3])
	if err != nil {
		return statFields{}, fmt.Errorf("stat ppid: %w", err)
	}
	start, err := strconv.ParseUint(f[22-3], 10, 64)
	if err != nil {
		return statFields{}, fmt.Errorf("stat starttime: %w", err)
	}
	return statFields{ppid: ppid, start: start}, nil
}

func readStat(pid int) (statFields, error) {
	b, err := os.ReadFile("/proc/" + strconv.Itoa(pid) + "/stat")
	if err != nil {
		return statFields{}, err
	}
	return parseStat(string(b))
}

// ErrNoProcess: the system's process table, readable here, lists no such
// pid (Linux /proc, macOS sysctl). Only it proves a process gone; any other
// error (a system with neither, a failed read) proves nothing
// (pop-closed-by-hand, reviewer-codex).
var ErrNoProcess = errors.New("no such process")

// ProcStart is pid's start time (statFields.start). With the pid it
// identifies one process for its whole life: a recycled pid gets a new value.
// A pid the system lists no more is ErrNoProcess.
func ProcStart(pid int) (uint64, error) {
	f, err := procStat(pid)
	if err != nil {
		return 0, err
	}
	return f.start, nil
}

// BootID is this host's boot id, one per boot (Linux
// /proc/sys/kernel/random/boot_id, macOS kern.bootsessionuuid). With a pid
// and its start time it names one process on one host (first-run-trust).
func BootID() (string, error) {
	id, err := bootID()
	if err != nil {
		return "", err
	}
	if id = strings.TrimSpace(id); id == "" {
		return "", fmt.Errorf("empty boot id")
	}
	return id, nil
}

// AncestorAmong returns the OUTERMOST candidate on self's ancestor chain,
// self excluded. The pane's foreground set can include short-lived tool
// shells (or this very process) below the agent; the long-lived agent is the
// one furthest up, so the walk keeps the last match on its way to init.
func AncestorAmong(candidates []int, self int) (int, bool) {
	return ancestorAmong(candidates, self, func(pid int) (int, error) {
		f, err := procStat(pid)
		return f.ppid, err
	})
}

func ancestorAmong(candidates []int, self int, ppidOf func(int) (int, error)) (int, bool) {
	if len(candidates) == 0 {
		return 0, false
	}
	want := make(map[int]bool, len(candidates))
	for _, c := range candidates {
		want[c] = true
	}
	found, ok := 0, false
	pid, err := ppidOf(self)
	for hops := 0; err == nil && pid > 0 && hops < maxAncestors; hops++ {
		if want[pid] {
			found, ok = pid, true
		}
		if pid == 1 {
			break
		}
		pid, err = ppidOf(pid)
	}
	return found, ok
}

// ProcID is one process for its whole life: a pid and its start time.
type ProcID struct {
	PID   int
	Start uint64
}

// Ancestors is self's ancestor chain, nearest first, self excluded, each with
// its start time: up to init, or to the first process that cannot be read.
// Like ProcStart it reads the system's process table (procStat): Linux and
// macOS; elsewhere it is empty.
func Ancestors(self int) []ProcID {
	return ancestors(self, procStat)
}

// Chain is pid and all its ancestors, nearest first, each with its start time, or an
// error: unlike Ancestors it never stops early, as who is above would be missed. It is
// read until two walks agree, since a parent may end meanwhile.
func Chain(pid int) ([]ProcID, error) { return chain(pid, procStat) }

// maxAncestors bounds a walk.
const maxAncestors = 256

func chain(pid int, statOf func(int) (statFields, error)) ([]ProcID, error) {
	var last []ProcID
	err := errors.New("its ancestors keep changing")
	for range 10 {
		now, werr := walk(pid, statOf)
		if werr != nil {
			err, last = werr, nil
			continue
		}
		if slices.Equal(now, last) {
			return now, nil
		}
		last = now
	}
	return nil, fmt.Errorf("pid %d: %w", pid, err)
}

// walk is pid and its ancestors up to the one that has no parent.
func walk(pid int, statOf func(int) (statFields, error)) ([]ProcID, error) {
	var out []ProcID
	for pid > 0 {
		if len(out) == maxAncestors {
			return nil, fmt.Errorf("it has more than %d ancestors", maxAncestors)
		}
		f, err := statOf(pid)
		if err != nil {
			return nil, fmt.Errorf("pid %d, above it: %w", pid, err)
		}
		out = append(out, ProcID{PID: pid, Start: f.start})
		pid = f.ppid
	}
	return out, nil
}

func ancestors(self int, statOf func(int) (statFields, error)) []ProcID {
	var out []ProcID
	f, err := statOf(self)
	for hops := 0; err == nil && f.ppid > 0 && hops < maxAncestors; hops++ {
		pid := f.ppid
		if f, err = statOf(pid); err != nil {
			break
		}
		out = append(out, ProcID{PID: pid, Start: f.start})
	}
	return out
}

// procAgent is pid's "<project>/<agent>" from /proc/<pid>/environ ("" when
// unreadable, as on macOS, or not an agent's): a process of the same user,
// read only, never trusted for more than a restart in place.
func procAgent(pid int) string {
	b, err := os.ReadFile("/proc/" + strconv.Itoa(pid) + "/environ")
	if err != nil {
		return ""
	}
	return agentFromEnviron(b)
}

// agentFromEnviron reads AGENT_BUS_PROJECT and AGENT_BUS_AGENT from a
// NUL-separated environment: both, valid names, else "".
func agentFromEnviron(b []byte) string {
	var project, agent string
	for _, kv := range strings.Split(string(b), "\x00") {
		if v, ok := strings.CutPrefix(kv, "AGENT_BUS_PROJECT="); ok {
			project = v
		}
		if v, ok := strings.CutPrefix(kv, "AGENT_BUS_AGENT="); ok {
			agent = v
		}
	}
	if !bus.ValidName(project) || !bus.ValidName(agent) {
		return ""
	}
	return project + "/" + agent
}
