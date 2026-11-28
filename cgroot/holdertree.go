package cgroot

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"syscall"
)

// A delegated holder's cgroup tree (resource-limits §12.6, step 4d-1; spec
// docs/superpowers/specs/2026-11-25-agent-resource-limits-design.md). In a
// holder unit with Delegate=yes the holder owns its cgroup: it moves itself
// into holder/self (its own cap), and gives each terminal its own
// holder/agents/<name> with cap B, the pane born in that cgroup's client
// leaf by CLONE_INTO_CGROUP. No pane is ever born in holder/self.

// DelegatedEnv marks a holder unit written with Delegate=yes (step 4d-2's
// unit text): without it the holder never makes this tree, whatever the
// tree's files allow, so a unit systemd still manages is never written.
const DelegatedEnv = "AGENTBUS_HOLDER_DELEGATED"

// Controllers are what the tree enables down to each agent's cgroup.
const Controllers = "+memory +pids +cpu"

// HolderTree is the holder's tree under its unit's cgroup.
type HolderTree struct {
	Unit   string // the holder unit's cgroup
	Self   string // Unit/holder/self: the holder alone
	Agents string // Unit/holder/agents: one cgroup per terminal

	mkdir func(string) error // seams (tests): the kernel's mkdir and rmdir of a cgroup
	rmdir func(string) error
}

// SetupHolder makes the tree in unit, the holder unit's cgroup, for the
// holder's pid: holder/self and holder/agents, the holder moved into
// holder/self (unit's root then holds no process, cgroup v2's rule), the
// controllers enabled down to holder/agents, and selfMax (bytes; "" none)
// as holder/self's memory.max. A unit that does not delegate memory, or
// whose subtree_control is not writable, is refused before anything moves.
func SetupHolder(unit string, pid int, selfMax string) (*HolderTree, error) {
	b, err := os.ReadFile(filepath.Join(unit, "cgroup.controllers"))
	if err != nil {
		return nil, fmt.Errorf("cgroot: %s: %w", unit, err)
	}
	if !hasWord(string(b), "memory") {
		return nil, fmt.Errorf("cgroot: %s: memory not delegated (cgroup.controllers %q)", unit, strings.TrimSpace(string(b)))
	}
	if !writable(filepath.Join(unit, "cgroup.subtree_control")) {
		return nil, fmt.Errorf("cgroot: %s: cgroup.subtree_control not writable", unit)
	}
	t := &HolderTree{Unit: unit, Self: filepath.Join(unit, "holder", "self"), Agents: filepath.Join(unit, "holder", "agents"),
		mkdir: func(p string) error { return os.Mkdir(p, 0o755) }, rmdir: os.Remove}
	for _, d := range []string{filepath.Join(unit, "holder"), t.Self, t.Agents} {
		if err := os.Mkdir(d, 0o755); err != nil && !errors.Is(err, os.ErrExist) { // a restart of the unit may find them
			return nil, fmt.Errorf("cgroot: %w", err)
		}
	}
	steps := []struct{ file, value string }{
		{filepath.Join(t.Self, "cgroup.procs"), strconv.Itoa(pid)},
		{filepath.Join(unit, "cgroup.subtree_control"), Controllers},
		{filepath.Join(unit, "holder", "cgroup.subtree_control"), Controllers},
		{filepath.Join(t.Agents, "cgroup.subtree_control"), Controllers},
	}
	if selfMax != "" {
		steps = append(steps, struct{ file, value string }{filepath.Join(t.Self, "memory.max"), selfMax})
	}
	for i, s := range steps {
		if err := os.WriteFile(s.file, []byte(s.value), 0o644); err != nil {
			moved := ""
			if i > 0 {
				moved = " (the holder is in holder/self already)"
			}
			return nil, fmt.Errorf("cgroot: %s: %w%s", s.file, err, moved)
		}
	}
	return t, nil
}

// AgentCgroup is one terminal's cgroup: FD is on its client leaf, for
// CLONE_INTO_CGROUP (the caller closes it once the pane is started).
// Uncapped says why cap B is not set (§12.6: the pane still gets its own
// leaf in holder/agents, inside cap A); "" when it is, or none was asked.
type AgentCgroup struct {
	FD       int
	Dir      string
	Uncapped string
}

// Agent makes holder/agents/<name> with cap B, mem and swap (bytes; "" sets
// none), the controllers its cmd-/ci- children need, and its client leaf.
// An existing name is refused: its counts would be another's. A cap or
// controller that cannot be written leaves the cgroup uncapped and says
// why; a cgroup or leaf that cannot be made fails, and the pane is not
// started there or anywhere in holder/self.
func (t *HolderTree) Agent(name, mem, swap string) (AgentCgroup, error) {
	if name == "" || name == "." || name == ".." || name == "self" || strings.ContainsAny(name, "/\x00") {
		return AgentCgroup{FD: -1}, fmt.Errorf("cgroot: invalid agent cgroup name %q", name)
	}
	dir := filepath.Join(t.Agents, name)
	if err := t.mkdir(dir); err != nil {
		return AgentCgroup{FD: -1}, fmt.Errorf("cgroot: %w", err)
	}
	a := AgentCgroup{FD: -1, Dir: dir}
	var why []string
	for _, s := range []struct{ file, value string }{{"memory.max", mem}, {"memory.swap.max", swap}, {"cgroup.subtree_control", Controllers}} {
		if s.value == "" {
			continue
		}
		if err := os.WriteFile(filepath.Join(dir, s.file), []byte(s.value), 0o644); err != nil {
			why = append(why, s.file+": "+err.Error())
		}
	}
	a.Uncapped = strings.Join(why, "; ")
	client := filepath.Join(dir, "client")
	if err := t.mkdir(client); err != nil {
		return a, fmt.Errorf("cgroot: %w", err)
	}
	fd, err := syscall.Open(client, syscall.O_RDONLY|syscall.O_DIRECTORY|syscall.O_CLOEXEC, 0)
	if err != nil {
		return a, fmt.Errorf("cgroot: open %s: %w", client, err)
	}
	a.FD = fd
	return a, nil
}

// Remove removes an agent's cgroups at its terminal's end, the deepest
// first (client, cmd-<pid>, ci-<n>, then the agent's own). One that still
// holds a process stays, and the error names it. Only a cgroup under
// holder/agents is removed.
func (t *HolderTree) Remove(dir string) error {
	if rel, err := filepath.Rel(t.Agents, dir); err != nil || rel == "." || strings.HasPrefix(rel, "..") || strings.Contains(rel, "/") {
		return fmt.Errorf("cgroot: %s is not an agent's cgroup under %s", dir, t.Agents)
	}
	var dirs []string
	err := filepath.WalkDir(dir, func(p string, d os.DirEntry, err error) error {
		if err != nil {
			if errors.Is(err, os.ErrNotExist) {
				return nil // gone already
			}
			return err
		}
		if d.IsDir() {
			dirs = append(dirs, p)
		}
		return nil
	})
	if err != nil {
		return fmt.Errorf("cgroot: %w", err)
	}
	sort.Slice(dirs, func(i, j int) bool { return len(dirs[i]) > len(dirs[j]) }) // children before parents
	var errs []error
	for _, d := range dirs {
		if err := t.rmdir(d); err != nil && !errors.Is(err, os.ErrNotExist) {
			errs = append(errs, fmt.Errorf("cgroot: %s kept: %w", d, err))
		}
	}
	return errors.Join(errs...)
}

// OwnDir is this process's cgroup directory (the holder: its unit's).
func (fs FS) OwnDir() (string, error) {
	rel, why := fs.own()
	if why != "" {
		return "", errors.New("cgroot: " + why)
	}
	return filepath.Join(fs.Mount, rel), nil
}

// MemTotal is the host's RAM in bytes (/proc/meminfo), for a limit given
// as a percentage of it.
func MemTotal() (int64, error) {
	b, err := os.ReadFile("/proc/meminfo")
	if err != nil {
		return 0, err
	}
	return parseMemTotal(b)
}

func parseMemTotal(b []byte) (int64, error) {
	for _, l := range strings.Split(string(b), "\n") {
		if rest, ok := strings.CutPrefix(l, "MemTotal:"); ok {
			f := strings.Fields(rest)
			if len(f) == 2 && f[1] == "kB" {
				if n, err := strconv.ParseInt(f[0], 10, 64); err == nil && n > 0 {
					return n * 1024, nil
				}
			}
		}
	}
	return 0, errors.New("cgroot: no MemTotal in /proc/meminfo")
}
