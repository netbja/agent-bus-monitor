//go:build linux

package caprun

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"

	"github.com/netbja/agent-bus-monitor/cgroot"
)

// resource-limits §6 first row, §12.7 (step 4c, spec
// docs/superpowers/specs/2026-11-25-agent-resource-limits-design.md): inside
// an agent's cgroup (a scope or holder/agents/<…>), agentbus run --cap makes
// cmd-<pid> beside the client leaf with the caps and starts the command in
// it; no RLIMIT_AS, never systemd-run.

// fakeRoot is a delegated root over a temp directory: Child makes the
// directory and writes the limit files, as cgroot does on a real tree.
type fakeRoot struct {
	dir   string
	fail  error
	child string // the name asked
	limit [3]string
}

func (f *fakeRoot) Mode() cgroot.Mode                      { return cgroot.ModeScope }
func (f *fakeRoot) Delegated() bool                        { return true }
func (f *fakeRoot) Kill() cgroot.KillMethod                { return cgroot.KillCgroup }
func (f *fakeRoot) Path() string                           { return f.dir }
func (f *fakeRoot) Reason() string                         { return "" }
func (f *fakeRoot) Usage() (uint64, uint64, uint64, error) { return 0, 0, 0, nil }
func (f *fakeRoot) Child(name, mem, high, swap string) (int, string, error) {
	if f.fail != nil {
		return -1, "", f.fail
	}
	f.child, f.limit = name, [3]string{mem, high, swap}
	p := filepath.Join(f.dir, name)
	if err := os.Mkdir(p, 0o755); err != nil {
		return -1, "", err
	}
	for file, v := range map[string]string{"memory.max": mem, "memory.swap.max": swap, "memory.events": "low 0\noom_kill 0\n", "cgroup.kill": ""} {
		if file == "memory.events" || file == "cgroup.kill" || v != "" {
			os.WriteFile(filepath.Join(p, file), []byte(v), 0o644)
		}
	}
	fd, err := syscall.Open(p, syscall.O_RDONLY|syscall.O_DIRECTORY|syscall.O_CLOEXEC, 0)
	return fd, p, err
}

// inCgroup replaces the clone into the cgroup (a temp dir is no cgroup):
// it records the fd the command would be born in, and what cgroup.kill
// held when the directory was removed.
func inCgroup(t *testing.T) (*int, *string) {
	t.Helper()
	got, killed := new(int), new(string)
	*got = -1
	old, oldRemove := cgroupAttr, removeDir
	cgroupAttr = func(fd int) *syscall.SysProcAttr { *got = fd; return &syscall.SysProcAttr{Setpgid: true} }
	removeDir = func(dir string) error {
		b, _ := os.ReadFile(filepath.Join(dir, "cgroup.kill"))
		*killed = string(b)
		return os.RemoveAll(dir)
	}
	t.Cleanup(func() { cgroupAttr, removeDir = old, oldRemove })
	return got, killed
}

const inScope = "0::/user.slice/user-1000.slice/user@1000.service/agentbus.slice/agentbus-demo-k.0123456789-coder-t1.scope/client\n"

func TestRunInTheAgentsCgroup(t *testing.T) {
	fd, killed := inCgroup(t)
	root := &fakeRoot{dir: t.TempDir()}
	d, out, errw := deps(t, inScope)
	d.Root = func() cgroot.Root { return root }
	t.Setenv("CG", filepath.Join(root.dir, "cmd-"+strconv.Itoa(os.Getpid())))
	code := Run(context.Background(), Limits{Mem: 256 << 20, MemText: "256M", CPU: 50}, []string{"sh", "-c", `ulimit -v; cat "$CG/cpu.max"`}, d)
	if code != 0 {
		t.Fatalf("exit %d: %s", code, errw)
	}
	if root.child != "cmd-"+strconv.Itoa(os.Getpid()) || root.limit != [3]string{strconv.Itoa(256 << 20), "", "0"} {
		t.Errorf("child %q, limits %q", root.child, root.limit)
	}
	if *fd < 0 {
		t.Error("the command was not started in the cgroup")
	}
	if got := strings.Split(strings.TrimSpace(out.String()), "\n"); len(got) != 2 || got[0] != parentAS(t) || got[1] != "50000 100000" {
		t.Errorf("ulimit -v and cpu.max = %q (want the parent's %s, no RLIMIT_AS beside the cgroup cap)", got, parentAS(t))
	}
	// It removes cmd-<pid> on exit, having killed what was left in it.
	if _, err := os.Stat(filepath.Join(root.dir, root.child)); !os.IsNotExist(err) {
		t.Errorf("cmd-<pid> left: %v", err)
	}
	if *killed != "1" {
		t.Errorf("cgroup.kill %q before the removal", *killed)
	}
}

// No --mem: the cgroup is made all the same (the command is charged to the
// agent and ended with it), with no limit of its own.
func TestRunInTheAgentsCgroupWithoutACap(t *testing.T) {
	_, _ = inCgroup(t)
	root := &fakeRoot{dir: t.TempDir()}
	d, _, errw := deps(t, inScope)
	d.Root = func() cgroot.Root { return root }
	t.Setenv("CG", filepath.Join(root.dir, "cmd-"+strconv.Itoa(os.Getpid())))
	if code := Run(context.Background(), Limits{}, []string{"sh", "-c", `test ! -e "$CG/cpu.max"`}, d); code != 0 {
		t.Fatalf("exit %d: %s", code, errw)
	}
	if root.child == "" || root.limit != [3]string{"", "", ""} {
		t.Errorf("child %q, limits %q", root.child, root.limit)
	}
}

// The cgroup's oom_kill rose: exact, the cgroup holds only this command.
func TestRunKilledAtTheMemoryCap(t *testing.T) {
	_, _ = inCgroup(t)
	root := &fakeRoot{dir: t.TempDir()}
	d, _, errw := deps(t, inScope)
	d.Root = func() cgroot.Root { return root }
	t.Setenv("EVENTS", filepath.Join(root.dir, "cmd-"+strconv.Itoa(os.Getpid()), "memory.events"))
	code := Run(context.Background(), Limits{Mem: 1 << 30, MemText: "1G"}, []string{"sh", "-c", `printf 'low 0\noom_kill 1\n' > "$EVENTS"; exit 1`}, d)
	if code != 137 || !strings.Contains(errw.String(), "agentbus run: killed at memory cap 1G") {
		t.Fatalf("exit %d, stderr %q", code, errw)
	}
}

// A cgroup that cannot be made: RLIMIT_AS, as without cap B, and said.
func TestRunCgroupRefusedFallsBackToRlimit(t *testing.T) {
	_, _ = inCgroup(t)
	root := &fakeRoot{dir: t.TempDir(), fail: errors.New("permission denied")}
	d, out, errw := deps(t, inScope)
	d.Root = func() cgroot.Root { return root }
	if code := Run(context.Background(), Limits{Mem: 64 << 20, MemText: "64M"}, []string{"sh", "-c", "ulimit -v"}, d); code != 0 {
		t.Fatalf("exit %d: %s", code, errw)
	}
	if got := strings.TrimSpace(out.String()); got != strconv.Itoa(64<<10) {
		t.Errorf("ulimit -v = %q, want RLIMIT_AS", got)
	}
	if !strings.Contains(errw.String(), "agentbus run: no cgroup for the command (permission denied): its memory cap is RLIMIT_AS") {
		t.Errorf("stderr %q", errw)
	}
}

// In an agent's scope whose memory is not delegated (soft), the run never
// escapes it with systemd-run: RLIMIT_AS.
func TestRunInASoftScopeNeverUsesSystemdRun(t *testing.T) {
	if Classify(inScope) != InHolder {
		t.Fatalf("an agent's scope is %v", Classify(inScope))
	}
	if Classify("0::/user.slice/user-1000.slice/user@1000.service/app.slice/app-ghostty-1.scope\n") != UserManager {
		t.Fatal("another scope is not the user manager's")
	}
}

// A soft root (memory not delegated, macOS) changes nothing: no cgroup, no
// line, RLIMIT_AS as before.
func TestRunWithASoftRoot(t *testing.T) {
	soft, _ := cgroot.FS{GOOS: "darwin"}.Self()
	d, out, errw := deps(t, inHolder)
	d.Root = func() cgroot.Root { return soft }
	if code := Run(context.Background(), Limits{Mem: 64 << 20, MemText: "64M"}, []string{"sh", "-c", "ulimit -v"}, d); code != 0 || errw.Len() != 0 {
		t.Fatalf("exit %d, stderr %q", code, errw)
	}
	if got := strings.TrimSpace(out.String()); got != strconv.Itoa(64<<10) {
		t.Errorf("ulimit -v = %q, want RLIMIT_AS", got)
	}
}
