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
	// Shared is Agents/uncapped: the uncapped leaf a pane starts in when
	// its own cgroup cannot be made (§12.6): inside cap A, never holder/self.
	Shared string

	mkdir func(string) error // seams (tests): the kernel's mkdir and rmdir of a cgroup
	rmdir func(string) error
}

// SharedName is the shared uncapped cgroup's name under holder/agents; no
// terminal's own cgroup takes it.
const SharedName = "uncapped"

// cgMkdir and cgRmdir are the kernel's mkdir and rmdir of a cgroup (tests:
// a fake tree's rmdir removes its plain files first).
var (
	cgMkdir = func(p string) error { return os.Mkdir(p, 0o755) }
	cgRmdir = os.Remove
)

// SetupHolder makes the tree in unit, the holder unit's cgroup, for the
// holder's pid: holder/self, holder/agents and the shared uncapped leaf, the
// holder moved into holder/self (unit's root then holds no process, cgroup
// v2's rule), the controllers enabled down to holder/agents, and selfMax
// (bytes; "" none) as holder/self's memory.max.
//
// Nothing moves before the unit is checked: memory, pids and cpu all in its
// cgroup.controllers, its subtree_control writable. A step that fails after
// that undoes the ones done, in reverse (the controllers disabled, the
// holder moved back to the unit's root, the cgroups made removed), so the
// holder runs as before, in its unit's cgroup (reviewer-codex on 4d-1); an
// undo that fails too is named in the error.
func SetupHolder(unit string, pid int, selfMax string) (*HolderTree, error) {
	b, err := os.ReadFile(filepath.Join(unit, "cgroup.controllers"))
	if err != nil {
		return nil, fmt.Errorf("cgroot: %s: %w", unit, err)
	}
	for _, c := range strings.Fields(strings.ReplaceAll(Controllers, "+", "")) {
		if !hasWord(string(b), c) {
			return nil, fmt.Errorf("cgroot: %s: %s not delegated (cgroup.controllers %q)", unit, c, strings.TrimSpace(string(b)))
		}
	}
	if !writable(filepath.Join(unit, "cgroup.subtree_control")) {
		return nil, fmt.Errorf("cgroot: %s: cgroup.subtree_control not writable", unit)
	}
	t := &HolderTree{Unit: unit, Self: filepath.Join(unit, "holder", "self"), Agents: filepath.Join(unit, "holder", "agents"),
		mkdir: cgMkdir, rmdir: cgRmdir}
	t.Shared = filepath.Join(t.Agents, SharedName)
	var undo []func() error // the steps done, undone in reverse on a failure
	fail := func(err error) (*HolderTree, error) {
		var left []string
		for i := len(undo) - 1; i >= 0; i-- {
			if uerr := undo[i](); uerr != nil {
				left = append(left, uerr.Error())
			}
		}
		if len(left) > 0 {
			return nil, fmt.Errorf("cgroot: %w; undoing it failed: %s", err, strings.Join(left, "; "))
		}
		return nil, fmt.Errorf("cgroot: %w (undone)", err)
	}
	for _, d := range []string{filepath.Join(unit, "holder"), t.Self, t.Agents} {
		switch err := t.mkdir(d); {
		case err == nil:
			d := d
			undo = append(undo, func() error { return t.rmdir(d) })
		case !errors.Is(err, os.ErrExist): // a restart of the unit may find them
			return fail(err)
		}
	}
	write := func(file, value, back string) error {
		if err := os.WriteFile(file, []byte(value), 0o644); err != nil {
			return fmt.Errorf("%s: %w", file, err)
		}
		if back != "" {
			undo = append(undo, func() error { return os.WriteFile(file, []byte(back), 0o644) })
		}
		return nil
	}
	off := strings.ReplaceAll(Controllers, "+", "-")
	steps := []struct{ file, value, back string }{
		{filepath.Join(t.Self, "cgroup.procs"), strconv.Itoa(pid), ""},
		{filepath.Join(unit, "cgroup.subtree_control"), Controllers, off},
		{filepath.Join(unit, "holder", "cgroup.subtree_control"), Controllers, off},
		{filepath.Join(t.Agents, "cgroup.subtree_control"), Controllers, off},
	}
	for i, st := range steps {
		if err := write(st.file, st.value, st.back); err != nil {
			return fail(err)
		}
		if i == 0 { // back to the unit's root, after its controllers are off again
			undo = append(undo, func() error {
				return os.WriteFile(filepath.Join(unit, "cgroup.procs"), []byte(strconv.Itoa(pid)), 0o644)
			})
		}
	}
	if selfMax != "" {
		if err := write(filepath.Join(t.Self, "memory.max"), selfMax, ""); err != nil {
			return fail(err)
		}
	}
	for _, d := range []string{t.Shared, filepath.Join(t.Shared, "client")} {
		switch err := t.mkdir(d); {
		case err == nil:
			d := d
			undo = append(undo, func() error { return t.rmdir(d) })
		case !errors.Is(err, os.ErrExist):
			return fail(err)
		}
	}
	return t, nil
}

// AgentCgroup is one terminal's cgroup: FD is on its client leaf, for
// CLONE_INTO_CGROUP (the caller closes it once the pane is started).
// Uncapped says why cap B is not set (§12.6: the pane still starts in a
// leaf of holder/agents, inside cap A); "" when it is, or none was asked.
// Note is anything else said of it (its children's controllers). Shared:
// the leaf is the shared uncapped one, which a terminal's end leaves alone.
type AgentCgroup struct {
	FD       int
	Dir      string
	Uncapped string
	Note     string
	Shared   bool
}

// Agent makes holder/agents/<name> with cap B, mem and swap (bytes; "" sets
// none), the controllers its cmd-/ci- children need, and its client leaf.
// An existing name is refused: its counts would be another's. A cap that
// cannot be written sets none: both limits go back to max, so what the
// result says is what applies (reviewer-codex on 4d-1), and Uncapped says
// why. A cgroup or leaf that cannot be made is removed again and fails: the
// caller then takes SharedLeaf.
func (t *HolderTree) Agent(name, mem, swap string) (AgentCgroup, error) {
	if name == "" || name == "." || name == ".." || name == "self" || name == SharedName || strings.ContainsAny(name, "/\x00") {
		return AgentCgroup{FD: -1}, fmt.Errorf("cgroot: invalid agent cgroup name %q", name)
	}
	dir := filepath.Join(t.Agents, name)
	if err := t.mkdir(dir); err != nil {
		return AgentCgroup{FD: -1}, fmt.Errorf("cgroot: %w", err)
	}
	a := AgentCgroup{FD: -1, Dir: dir}
	for _, s := range []struct{ file, value string }{{"memory.max", mem}, {"memory.swap.max", swap}} {
		if s.value == "" {
			continue
		}
		if err := os.WriteFile(filepath.Join(dir, s.file), []byte(s.value), 0o644); err != nil {
			a.Uncapped = s.file + ": " + err.Error()
			break
		}
	}
	if a.Uncapped != "" { // none rather than half: what is said is what applies
		for _, f := range []string{"memory.max", "memory.swap.max"} {
			if err := os.WriteFile(filepath.Join(dir, f), []byte("max"), 0o644); err != nil {
				a.Uncapped += "; " + f + " could not go back to max (" + err.Error() + "): it may still apply"
			}
		}
	}
	if err := os.WriteFile(filepath.Join(dir, "cgroup.subtree_control"), []byte(Controllers), 0o644); err != nil {
		a.Note = "its children's controllers: " + err.Error()
	}
	client := filepath.Join(dir, "client")
	leave := func(err error) (AgentCgroup, error) { // the cgroups made go again (foureyes on 4d-1)
		if rerr := t.Remove(dir); rerr != nil {
			err = fmt.Errorf("%w; %v", err, rerr)
		}
		return AgentCgroup{FD: -1}, fmt.Errorf("cgroot: %w", err)
	}
	if err := t.mkdir(client); err != nil {
		return leave(err)
	}
	fd, err := syscall.Open(client, syscall.O_RDONLY|syscall.O_DIRECTORY|syscall.O_CLOEXEC, 0)
	if err != nil {
		return leave(fmt.Errorf("open %s: %w", client, err))
	}
	a.FD = fd
	return a, nil
}

// SharedLeaf is the shared uncapped leaf, for a pane whose own cgroup could
// not be made (§12.6); a terminal's end neither kills nor removes it.
func (t *HolderTree) SharedLeaf() (AgentCgroup, error) {
	client := filepath.Join(t.Shared, "client")
	fd, err := syscall.Open(client, syscall.O_RDONLY|syscall.O_DIRECTORY|syscall.O_CLOEXEC, 0)
	if err != nil {
		return AgentCgroup{FD: -1}, fmt.Errorf("cgroot: open %s: %w", client, err)
	}
	return AgentCgroup{FD: fd, Dir: t.Shared, Shared: true}, nil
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
