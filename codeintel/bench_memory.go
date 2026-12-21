package codeintel

import (
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

// BackendMemory is M2's reading of a backend, given the process the pool
// started (its watchdog): in a hard mode the memory.current and memory.peak
// of the backend's own cgroup, the first one in the watchdog's tree other
// than the watchdog's (the watchdog stays in the client's cgroup, §5);
// otherwise the process tree's VmRSS and VmHWM, summed (code-intel-finish
// §1, M2).
func BackendMemory(pid int, hard bool) (BenchMemory, error) {
	return backendMemory("/proc", "/sys/fs/cgroup", pid, hard)
}

func backendMemory(proc, cgfs string, pid int, hard bool) (BenchMemory, error) {
	if hard {
		pids, err := treePIDs(proc, pid)
		if err != nil {
			return BenchMemory{}, err
		}
		dir, err := cgroupOf(proc, cgfs, pid)
		if err != nil {
			return BenchMemory{}, err
		}
		for _, p := range pids[1:] {
			if d, err := cgroupOf(proc, cgfs, p); err == nil && d != dir {
				dir = d
				break
			}
		}
		cur, err := readCount(filepath.Join(dir, "memory.current"))
		if err != nil {
			return BenchMemory{}, err
		}
		peak, err := readCount(filepath.Join(dir, "memory.peak"))
		if err != nil {
			return BenchMemory{}, err
		}
		return BenchMemory{RSS: cur, Peak: peak, Source: "cgroup " + dir, Cgroup: dir}, nil
	}
	pids, err := treePIDs(proc, pid)
	if err != nil {
		return BenchMemory{}, err
	}
	m := BenchMemory{Source: "proc VmRSS/VmHWM"}
	for _, p := range pids {
		rss, hwm, err := statusKB(filepath.Join(proc, strconv.Itoa(p), "status"))
		if err != nil {
			continue // gone while read
		}
		m.RSS += rss
		m.Peak += hwm
	}
	return m, nil
}

// cgroupOf is pid's cgroup v2 directory under cgfs.
func cgroupOf(proc, cgfs string, pid int) (string, error) {
	b, err := os.ReadFile(filepath.Join(proc, strconv.Itoa(pid), "cgroup"))
	if err != nil {
		return "", err
	}
	for _, l := range strings.Split(string(b), "\n") {
		if p, ok := strings.CutPrefix(l, "0::"); ok {
			return filepath.Join(cgfs, filepath.Clean("/"+p)), nil
		}
	}
	return "", fmt.Errorf("process %d has no cgroup v2 path", pid)
}

// treePIDs is root and its descendants, read from proc's stat files.
func treePIDs(proc string, root int) ([]int, error) {
	ents, err := os.ReadDir(proc)
	if err != nil {
		return nil, err
	}
	kids := map[int][]int{}
	listed := false
	for _, e := range ents {
		pid, err := strconv.Atoi(e.Name())
		if err != nil {
			continue
		}
		st, err := os.ReadFile(filepath.Join(proc, e.Name(), "stat"))
		if err != nil {
			continue
		}
		if ppid, ok := statPPID(string(st)); ok {
			kids[ppid] = append(kids[ppid], pid)
			listed = listed || pid == root
		}
	}
	if !listed {
		return nil, fmt.Errorf("no process %d", root)
	}
	out, seen := []int{}, map[int]bool{}
	for queue := []int{root}; len(queue) > 0; queue = queue[1:] {
		p := queue[0]
		if seen[p] {
			continue
		}
		seen[p] = true
		out = append(out, p)
		queue = append(queue, kids[p]...)
	}
	return out, nil
}

// statusKB is a status file's VmRSS and VmHWM, in bytes.
func statusKB(path string) (rss, hwm int64, err error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return 0, 0, err
	}
	for _, l := range strings.Split(string(b), "\n") {
		k, v, ok := strings.Cut(l, ":")
		if !ok {
			continue
		}
		f := strings.Fields(v)
		if len(f) == 0 {
			continue
		}
		n, _ := strconv.ParseInt(f[0], 10, 64)
		switch k {
		case "VmRSS":
			rss = n * 1024
		case "VmHWM":
			hwm = n * 1024
		}
	}
	return rss, hwm, nil
}

// readCount is a cgroup file's one number.
func readCount(path string) (int64, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return 0, err
	}
	return strconv.ParseInt(strings.TrimSpace(string(b)), 10, 64)
}
