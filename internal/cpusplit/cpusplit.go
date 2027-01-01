// Package cpusplit says what used the CPU of the agents that run now: their
// capped commands, the client's other children, or the client itself (spec
// docs/superpowers/specs/2026-12-31-remote-nodes-design.md §2). It reads the
// kernel's own counters once, no sampling: a cgroup keeps the CPU of the
// children it no longer has.
package cpusplit

import (
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
)

// Agent is one agent's CPU since its launch, in seconds.
type Agent struct {
	Name                     string // its cgroup's, without agentbus- and .scope
	Capped, Children, Client float64
	Age                      float64 // of its oldest client process, in seconds, 0 unknown
}

// Total is all of it.
func (a Agent) Total() float64 { return a.Capped + a.Children + a.Client }

// userHZ is the unit of /proc's CPU times: 100 on every Linux Go runs on.
const userHZ = 100

// Read is every agent in a cgroup of its own below dir, the most CPU first.
// upperBound: a language server of code-intel sits beside a client now, so
// Capped counts it too. A dir that is not there gives none.
func Read(dir, proc string) (agents []Agent, upperBound bool, err error) {
	uptime := first(filepath.Join(proc, "uptime"))
	err = filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil || !d.IsDir() {
			if p == dir && !os.IsNotExist(err) {
				return err
			}
			return nil // a cgroup that ended meanwhile
		}
		if d.Name() != "client" || !strings.Contains(p, "/agentbus") {
			return nil
		}
		scope := filepath.Dir(p)
		total, ok1 := usage(scope)
		leaf, ok2 := usage(p)
		if !ok1 || !ok2 {
			return fs.SkipDir
		}
		procs, _ := os.ReadFile(filepath.Join(p, "cgroup.procs"))
		pids := strings.Fields(string(procs))
		if len(pids) == 0 {
			return fs.SkipDir // it ended: a cgroup left behind is no agent that runs
		}
		own, age := client(pids, proc, uptime)
		agents = append(agents, Agent{Name: strings.TrimSuffix(strings.TrimPrefix(filepath.Base(scope), "agentbus-"), ".scope"),
			Capped: max(0, total-leaf), Children: max(0, leaf-own), Client: min(own, leaf), Age: age})
		if ci, _ := filepath.Glob(filepath.Join(scope, "ci-*")); len(ci) > 0 {
			upperBound = true
		}
		return fs.SkipDir
	})
	slices.SortStableFunc(agents, func(a, b Agent) int {
		switch {
		case a.Total() > b.Total():
			return -1
		case a.Total() < b.Total():
			return 1
		}
		return 0
	})
	return agents, upperBound, err
}

// usage is a cgroup's CPU in seconds.
func usage(dir string) (float64, bool) {
	b, err := os.ReadFile(filepath.Join(dir, "cpu.stat"))
	if err != nil {
		return 0, false
	}
	for l := range strings.Lines(string(b)) {
		if v, ok := strings.CutPrefix(l, "usage_usec "); ok {
			n, err := strconv.ParseFloat(strings.TrimSpace(v), 64)
			return n / 1e6, err == nil
		}
	}
	return 0, false
}

// client is the CPU of the root processes of a leaf's pids, those whose parent
// is not one of them, and the age of the oldest: the client, not what it started.
func client(pids []string, proc string, uptime float64) (own, age float64) {
	for _, pid := range pids {
		b, err := os.ReadFile(filepath.Join(proc, pid, "stat"))
		if err != nil {
			continue
		}
		// The name, in brackets, may hold spaces and brackets: count after it
		// (proc(5): ppid is field 4, utime 14, stime 15, starttime 22).
		f := strings.Fields(string(b)[strings.LastIndexByte(string(b), ')')+1:])
		if len(f) < 20 || slices.Contains(pids, f[1]) {
			continue
		}
		u, _ := strconv.ParseFloat(f[11], 64)
		s, _ := strconv.ParseFloat(f[12], 64)
		start, _ := strconv.ParseFloat(f[19], 64)
		own += (u + s) / userHZ
		if uptime > 0 {
			age = max(age, uptime-start/userHZ)
		}
	}
	return own, age
}

// first is a file's first number, 0 when it has none.
func first(path string) float64 {
	b, _ := os.ReadFile(path)
	f := strings.Fields(string(b))
	if len(f) == 0 {
		return 0
	}
	n, _ := strconv.ParseFloat(f[0], 64)
	return n
}
