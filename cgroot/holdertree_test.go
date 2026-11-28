package cgroot

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
)

// A delegated holder's tree (resource-limits §12.6, step 4d-1): holder/self
// with the holder in it and its own cap, the controllers enabled down to
// holder/agents, and per terminal holder/agents/<name> with cap B and its
// client leaf. A fake tree under a temp dir: plain files stand for the
// kernel's.

func fakeUnit(t *testing.T) string {
	t.Helper()
	dir := filepath.Join(t.TempDir(), "agentbus.slice", "agentbus-holder-demo-v1.service")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	for f, v := range map[string]string{"cgroup.controllers": "cpu memory pids\n", "cgroup.subtree_control": "", "cgroup.procs": "4242\n"} {
		if err := os.WriteFile(filepath.Join(dir, f), []byte(v), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

func read(t *testing.T, p string) string {
	t.Helper()
	b, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	return strings.TrimSpace(string(b))
}

func TestSetupHolder(t *testing.T) {
	unit := fakeUnit(t)
	tr, err := SetupHolder(unit, 4242, "2147483648")
	if err != nil {
		t.Fatal(err)
	}
	if tr.Self != filepath.Join(unit, "holder", "self") || tr.Agents != filepath.Join(unit, "holder", "agents") {
		t.Fatalf("tree %+v", tr)
	}
	if fi, err := os.Stat(filepath.Join(unit, "holder", "agents", SharedName, "client")); err != nil || !fi.IsDir() || tr.Shared != filepath.Join(tr.Agents, SharedName) {
		t.Fatalf("no shared uncapped leaf: %v %+v", err, tr)
	}
	if got := read(t, filepath.Join(tr.Self, "cgroup.procs")); got != "4242" {
		t.Fatalf("the holder not moved into holder/self: %q", got)
	}
	if got := read(t, filepath.Join(tr.Self, "memory.max")); got != "2147483648" {
		t.Fatalf("holder/self memory.max %q", got)
	}
	for _, d := range []string{unit, filepath.Join(unit, "holder"), tr.Agents} {
		if got := read(t, filepath.Join(d, "cgroup.subtree_control")); got != "+memory +pids +cpu" {
			t.Fatalf("%s subtree_control %q", d, got)
		}
	}
	// holder_self_max off: no memory.max written.
	unit2 := fakeUnit(t)
	tr2, err := SetupHolder(unit2, 4242, "")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(tr2.Self, "memory.max")); err == nil {
		t.Fatal("memory.max written with no cap")
	}
}

// A unit that does not delegate memory, or whose subtree_control cannot be
// written, is no holder tree: the holder runs as before (scopes, §12.6).
func TestSetupHolderRefusesANonDelegatedUnit(t *testing.T) {
	unit := fakeUnit(t)
	os.WriteFile(filepath.Join(unit, "cgroup.controllers"), []byte("cpu pids\n"), 0o644)
	if _, err := SetupHolder(unit, 4242, ""); err == nil || !strings.Contains(err.Error(), "memory") {
		t.Fatalf("no memory controller: %v", err)
	}
	if _, err := os.Stat(filepath.Join(unit, "holder")); err == nil {
		t.Fatal("a tree made in a refused unit")
	}
	if _, err := SetupHolder(filepath.Join(t.TempDir(), "gone"), 4242, ""); err == nil {
		t.Fatal("a missing unit cgroup taken")
	}
	ro := fakeUnit(t) // subtree_control not writable: refused before anything moves
	os.Chmod(filepath.Join(ro, "cgroup.subtree_control"), 0o444)
	if _, err := SetupHolder(ro, 4242, ""); err == nil || !strings.Contains(err.Error(), "not writable") {
		t.Fatalf("read-only subtree_control: %v", err)
	}
	if _, err := os.Stat(filepath.Join(ro, "holder")); err == nil {
		t.Fatal("a tree made under a read-only subtree_control")
	}
}

func TestHolderTreeAgent(t *testing.T) {
	tr, err := SetupHolder(fakeUnit(t), 4242, "")
	if err != nil {
		t.Fatal(err)
	}
	a, err := tr.Agent("demo.coder.t1", "1073741824", "0")
	if err != nil {
		t.Fatal(err)
	}
	defer syscall.Close(a.FD)
	dir := filepath.Join(tr.Agents, "demo.coder.t1")
	if a.Dir != dir || a.Uncapped != "" {
		t.Fatalf("agent %+v", a)
	}
	if read(t, filepath.Join(dir, "memory.max")) != "1073741824" || read(t, filepath.Join(dir, "memory.swap.max")) != "0" {
		t.Fatal("cap B not written")
	}
	if got := read(t, filepath.Join(dir, "cgroup.subtree_control")); got != "+memory +pids +cpu" {
		t.Fatalf("the agent's subtree_control %q (cmd-/ci- children need it)", got)
	}
	var st syscall.Stat_t
	var want syscall.Stat_t
	if syscall.Fstat(a.FD, &st) != nil || syscall.Stat(filepath.Join(dir, "client"), &want) != nil || st.Ino != want.Ino {
		t.Fatal("the fd is not the client leaf's")
	}
	// The same name twice is refused: its counts would be another's.
	if _, err := tr.Agent("demo.coder.t1", "", ""); err == nil {
		t.Fatal("an existing agent cgroup reused")
	}
	for _, bad := range []string{"", ".", "..", "a/b", "self"} {
		if _, err := tr.Agent(bad, "", ""); err == nil || !strings.Contains(err.Error(), "invalid agent cgroup name") {
			t.Errorf("name %q: %v", bad, err)
		}
	}
	// No cap (limits off): no memory.max written, not "uncapped by failure".
	b, err := tr.Agent("demo.coder.t2", "", "")
	if err != nil {
		t.Fatal(err)
	}
	syscall.Close(b.FD)
	if _, err := os.Stat(filepath.Join(b.Dir, "memory.max")); err == nil || b.Uncapped != "" {
		t.Fatalf("limits off: %+v", b)
	}
}

// A cap that cannot be written sets none: both limits back to max, so what
// Uncapped says is what applies (reviewer-codex on 4d-1); the pane still
// gets its own client leaf, never holder/self.
func TestHolderTreeAgentUncappedWhenTheCapFails(t *testing.T) {
	tr, err := SetupHolder(fakeUnit(t), 4242, "")
	if err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(tr.Agents, "demo.coder.t3")
	tr.mkdir = func(p string) error { // memory.swap.max made a directory: its write fails as a refused cap would
		if err := os.Mkdir(p, 0o755); err != nil {
			return err
		}
		if p == dir {
			return os.Mkdir(filepath.Join(p, "memory.swap.max"), 0o755)
		}
		return nil
	}
	a, err := tr.Agent("demo.coder.t3", "1073741824", "0")
	if err != nil {
		t.Fatal(err)
	}
	defer syscall.Close(a.FD)
	if !strings.HasPrefix(a.Uncapped, "memory.swap.max:") {
		t.Fatalf("uncapped reason %q", a.Uncapped)
	}
	if got := read(t, filepath.Join(dir, "memory.max")); got != "max" {
		t.Fatalf("memory.max left %q after the swap cap failed: half a cap", got)
	}
	if !strings.Contains(a.Uncapped, "memory.swap.max could not go back to max") || strings.Contains(a.Uncapped, "memory.max could not") {
		t.Fatalf("what still applies, said: %q", a.Uncapped)
	}
	var st, want syscall.Stat_t
	if syscall.Fstat(a.FD, &st) != nil || syscall.Stat(filepath.Join(dir, "client"), &want) != nil || st.Ino != want.Ino {
		t.Fatal("the fd is not the agent's client leaf")
	}
	if got := read(t, filepath.Join(tr.Self, "cgroup.procs")); got != "4242" {
		t.Fatalf("holder/self holds %q: only the holder", got)
	}
	// The children's controllers refused: a note, the cap kept.
	cdir := filepath.Join(tr.Agents, "demo.coder.t4")
	tr.mkdir = func(p string) error {
		if err := os.Mkdir(p, 0o755); err != nil {
			return err
		}
		if p == cdir {
			return os.Mkdir(filepath.Join(p, "cgroup.subtree_control"), 0o755)
		}
		return nil
	}
	c, err := tr.Agent("demo.coder.t4", "1073741824", "")
	if err != nil {
		t.Fatal(err)
	}
	syscall.Close(c.FD)
	if c.Uncapped != "" || !strings.Contains(c.Note, "children's controllers") || read(t, filepath.Join(cdir, "memory.max")) != "1073741824" {
		t.Fatalf("a controllers refusal: %+v", c)
	}
}

// A cgroup that cannot be made leaves nothing behind (foureyes on 4d-1), and
// the shared uncapped leaf takes the pane: inside holder/agents.
func TestHolderTreeAgentFailsCleanAndTheSharedLeaf(t *testing.T) {
	tr, err := SetupHolder(fakeUnit(t), 4242, "")
	if err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(tr.Agents, "demo.coder.t5")
	tr.mkdir = func(p string) error {
		if strings.HasSuffix(p, "/client") {
			return syscall.EACCES
		}
		return os.Mkdir(p, 0o755)
	}
	tr.rmdir = os.RemoveAll
	if _, err := tr.Agent("demo.coder.t5", "1073741824", "0"); err == nil {
		t.Fatal("no client leaf, no error")
	}
	if _, err := os.Stat(dir); !os.IsNotExist(err) {
		t.Fatalf("the failed agent's cgroup left behind: %v", err)
	}
	sh, err := tr.SharedLeaf()
	if err != nil {
		t.Fatal(err)
	}
	defer syscall.Close(sh.FD)
	var st, want syscall.Stat_t
	if !sh.Shared || sh.Dir != filepath.Join(tr.Agents, SharedName) || syscall.Fstat(sh.FD, &st) != nil ||
		syscall.Stat(filepath.Join(tr.Agents, SharedName, "client"), &want) != nil || st.Ino != want.Ino {
		t.Fatalf("shared leaf %+v", sh)
	}
	if _, err := tr.Agent(SharedName, "", ""); err == nil || !strings.Contains(err.Error(), "invalid agent cgroup name") {
		t.Fatalf("a terminal took the shared leaf's name: %v", err)
	}
}

// A setup step that fails after the holder moved is undone in reverse: the
// controllers off, the holder back in its unit's root, the cgroups made
// removed (reviewer-codex on 4d-1).
func TestSetupHolderUndoesAPartialSetup(t *testing.T) {
	unit := fakeUnit(t)
	agents := filepath.Join(unit, "holder", "agents")
	old, oldRm := cgMkdir, cgRmdir
	t.Cleanup(func() { cgMkdir, cgRmdir = old, oldRm })
	cgMkdir = func(p string) error {
		if err := os.Mkdir(p, 0o755); err != nil {
			return err
		}
		if p == agents { // its subtree_control a directory: the last controllers write fails
			return os.Mkdir(filepath.Join(p, "cgroup.subtree_control"), 0o755)
		}
		return nil
	}
	cgRmdir = os.RemoveAll
	os.WriteFile(filepath.Join(unit, "cgroup.procs"), nil, 0o644) // the holder moved away from it
	_, err := SetupHolder(unit, 4242, "1G")
	if err == nil || !strings.Contains(err.Error(), "(undone)") {
		t.Fatalf("a failed step: %v", err)
	}
	if got := read(t, filepath.Join(unit, "cgroup.procs")); got != "4242" {
		t.Fatalf("the holder not moved back to its unit's root: %q", got)
	}
	if got := read(t, filepath.Join(unit, "cgroup.subtree_control")); got != "-memory -pids -cpu" {
		t.Fatalf("the unit's controllers left on: %q", got)
	}
	if _, err := os.Stat(filepath.Join(unit, "holder")); !os.IsNotExist(err) {
		t.Fatalf("the tree left behind: %v", err)
	}
	// Each controller is checked before anything moves.
	np := fakeUnit(t)
	os.WriteFile(filepath.Join(np, "cgroup.controllers"), []byte("cpu memory\n"), 0o644)
	if _, err := SetupHolder(np, 4242, ""); err == nil || !strings.Contains(err.Error(), "pids not delegated") {
		t.Fatalf("no pids: %v", err)
	}
	if _, err := os.Stat(filepath.Join(np, "holder")); err == nil {
		t.Fatal("a tree made without pids")
	}
}

// At a terminal's end its empty cgroups go, the client leaf first; a
// cgroup still holding a process is kept, and said.
func TestHolderTreeRemove(t *testing.T) {
	tr, err := SetupHolder(fakeUnit(t), 4242, "")
	if err != nil {
		t.Fatal(err)
	}
	a, err := tr.Agent("demo.coder.t1", "", "")
	if err != nil {
		t.Fatal(err)
	}
	syscall.Close(a.FD)
	tr.rmdir = func(p string) error { // the kernel's rmdir of a cgroup: its control files go with it
		ents, _ := os.ReadDir(p)
		for _, e := range ents {
			if !e.IsDir() {
				os.Remove(filepath.Join(p, e.Name()))
			}
		}
		return os.Remove(p)
	}
	os.Mkdir(filepath.Join(a.Dir, "cmd-77"), 0o755) // a run --cap child left empty
	if err := tr.Remove(a.Dir); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(a.Dir); !os.IsNotExist(err) {
		t.Fatalf("the agent's cgroup kept: %v", err)
	}
	// One still populated: kept, with the error.
	b, _ := tr.Agent("demo.coder.t2", "", "")
	syscall.Close(b.FD)
	tr.rmdir = func(p string) error {
		if strings.HasSuffix(p, "client") {
			return syscall.EBUSY
		}
		return os.Remove(p)
	}
	if err := tr.Remove(b.Dir); err == nil {
		t.Fatal("a busy cgroup removed silently")
	}
	// Outside holder/agents, or deeper than one agent: refused, nothing removed.
	if err := tr.Remove(tr.Self); err == nil {
		t.Fatal("holder/self removed")
	}
	if err := tr.Remove(filepath.Join(b.Dir, "client")); err == nil || !strings.Contains(err.Error(), "not an agent's cgroup") {
		t.Fatalf("a nested path removed: %v", err)
	}
	if err := tr.Remove(tr.Agents); err == nil {
		t.Fatal("holder/agents itself removed")
	}
	_ = strconv.Itoa
}

// The holder's own cgroup directory, from /proc/self/cgroup.
func TestOwnDir(t *testing.T) {
	fs := FS{Mount: "/sys/fs/cgroup", GOOS: "linux", ProcSelf: func() ([]byte, error) {
		return []byte("0::/user.slice/user-1000.slice/user@1000.service/agentbus.slice/agentbus-holder-demo-v1.service\n"), nil
	}}
	if d, err := fs.OwnDir(); err != nil || d != "/sys/fs/cgroup/user.slice/user-1000.slice/user@1000.service/agentbus.slice/agentbus-holder-demo-v1.service" {
		t.Fatalf("%q %v", d, err)
	}
	if _, err := (FS{GOOS: "darwin"}).OwnDir(); err == nil {
		t.Fatal("a cgroup dir on darwin")
	}
}

// RAM, as a percentage limit needs it.
func TestParseMemTotal(t *testing.T) {
	if n, err := parseMemTotal([]byte("MemTotal:       16301528 kB\nMemFree:  100 kB\n")); err != nil || n != 16301528*1024 {
		t.Fatalf("%d %v", n, err)
	}
	if _, err := parseMemTotal([]byte("MemFree: 1 kB\n")); err == nil {
		t.Fatal("no MemTotal taken")
	}
	if _, err := parseMemTotal([]byte("MemTotal: 16 MB\n")); err == nil {
		t.Fatal("a MemTotal in another unit taken")
	}
}
