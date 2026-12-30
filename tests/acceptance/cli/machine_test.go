package cli

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/netbja/agent-bus-monitor/bus"
)

// Machine is a world whose commands may write and start things: no program of
// this host's that manages services or containers is on its PATH, its services
// run under agentbus's own supervisors (services.manager = none), and its role
// manifest has one agent, whose client is not real.
type Machine struct {
	*World
	root string // short: the holder's socket path is bounded
}

// hostOnly are never on a machine's PATH.
var hostOnly = []string{"systemctl", "systemd-run", "loginctl", "launchctl", "docker", "podman", "crontab", "notify-send",
	"agentbus", "busmon", "claude", "codex"}

const machineRoles = `schema_version = 2

[defaults]
profile = "fake"

[profiles.fake]
client = "claude-code"
provider = "anthropic"
model = "opus"
options = { permission = "manual" }

[roles.master]
tier = "boot"
`

// NewMachine is a machine for a test of step.
func NewMachine(t *testing.T, step string) *Machine {
	t.Helper()
	w := NewWorld(t, step)
	if runtime.GOOS != "linux" {
		t.Skip("these tests find a machine's processes in /proc")
	}
	root, err := os.MkdirTemp("/tmp", "cc")
	if err != nil {
		t.Fatal(err)
	}
	m := &Machine{World: w, root: root}
	t.Cleanup(m.close)
	w.Home = m.path("home")
	for _, d := range []string{"home", "run", "tools", "checkout/roles"} {
		if err := os.MkdirAll(m.path(d), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	for _, d := range filepath.SplitList(os.Getenv("PATH")) {
		if !filepath.IsAbs(d) {
			continue
		}
		ents, _ := os.ReadDir(d)
		for _, e := range ents {
			if !slices.Contains(hostOnly, e.Name()) {
				_ = os.Symlink(filepath.Join(d, e.Name()), m.path("tools", e.Name())) // the first on PATH wins
			}
		}
	}
	m.Write("bin/docker", "#!/bin/sh\necho \"$@\" >>"+m.path("docker-calls")+"\n", 0o700)
	m.Write("bin/claude", "#!/bin/sh\nexec \"$AGENTBUS_BIN\" fake-client claude \"$@\"\n", 0o700)
	m.Write("checkout/roles.toml", machineRoles, 0o600)
	m.Write("checkout/roles/master.md", "You are master.\n", 0o600)
	m.Write("home/.config/agentbus/config.toml", "[services]\nmanager = \"none\"\n\n[identity]\nas = \"pat\"\n", 0o600)
	m.sh("cp", "-r", filepath.Join(repoRoot(t), "scripts"), m.path("checkout/scripts"))
	m.sh("cp", filepath.Join(built.dir, "agentbus"), filepath.Join(built.dir, "busmon"), m.path("checkout"))
	return m
}

func (m *Machine) path(rel ...string) string {
	return filepath.Join(append([]string{m.root}, rel...)...)
}

func (m *Machine) Write(rel, body string, mode os.FileMode) {
	m.t.Helper()
	if err := os.MkdirAll(filepath.Dir(m.path(rel)), 0o700); err != nil {
		m.t.Fatal(err)
	}
	if err := os.WriteFile(m.path(rel), []byte(body), mode); err != nil {
		m.t.Fatal(err)
	}
}

func (m *Machine) sh(argv ...string) {
	m.t.Helper()
	c := exec.Command(argv[0], argv[1:]...)
	c.Env = append(os.Environ(), "GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_SYSTEM=/dev/null")
	if out, err := c.CombinedOutput(); err != nil {
		m.t.Fatalf("setup: %s: %v\n%s", strings.Join(argv, " "), err, out)
	}
}

// Repo makes a folder with a repository, and returns its path.
func (m *Machine) Repo(name string) string {
	m.t.Helper()
	dir := m.path("work", name)
	m.sh("git", "init", "-q", "-b", "main", dir)
	m.sh("git", "-C", dir, "-c", "user.name=t", "-c", "user.email=t@t", "commit", "-q", "--allow-empty", "-m", "start")
	return dir
}

// Env is the person's shell on the machine, on the disposable broker.
func (m *Machine) Env(more ...string) []string {
	return append(append(m.Real(), person...), append([]string{
		"PATH=" + m.path("bin") + string(os.PathListSeparator) + m.path("tools"), "XDG_RUNTIME_DIR=" + m.path("run"),
		"AGENTBUS_REPO=" + m.path("checkout"), "AGENTBUS_BIN=" + m.path("checkout/agentbus"), "AGENT_BUS_NO_UPDATE_CHECK=1"}, more...)...)
}

// Do runs agentbus as the person on the machine, from its own checkout.
func (m *Machine) Do(args ...string) Run { m.t.Helper(); return m.With(nil, args...) }

// With is Do with changes to the environment.
func (m *Machine) With(env []string, args ...string) Run {
	m.t.Helper()
	return m.In(m.Home, env, args...)
}

// In is With from the folder dir.
func (m *Machine) In(dir string, env []string, args ...string) Run {
	m.t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	c := exec.CommandContext(ctx, m.path("checkout/agentbus"), args...)
	c.Env, c.Dir = m.World.Env(m.Env(env...)...), dir
	c.WaitDelay = time.Second // a detached supervisor may hold the output open
	var out, errb bytes.Buffer
	c.Stdout, c.Stderr = &out, &errb
	err := c.Run()
	r := Run{Line: "agentbus " + strings.Join(args, " "), Out: out.String(), Err: errb.String()}
	if ctx.Err() != nil {
		m.t.Fatalf("%s did not end in a minute\n%s%s", r.Line, r.Out, r.Err)
	}
	if c.ProcessState == nil {
		m.t.Fatal(err)
	}
	r.Code = c.ProcessState.ExitCode()
	return r
}

// Must fails the test unless r ended with 0.
func (m *Machine) Must(r Run) Run {
	m.t.Helper()
	if r.Code != 0 {
		m.t.Fatalf("%s: exit %d\nstdout: %s\nstderr: %s", r.Line, r.Code, r.Out, r.Err)
	}
	return r
}

func (m *Machine) template(p string) string {
	return m.path("home/.config/agentbus/projects", p+".toml")
}

// Template is p's template, "" with none.
func (m *Machine) Template(p string) string {
	b, _ := os.ReadFile(m.template(p))
	return string(b)
}

// ID is the life that has the name p on the broker, "" with none.
func (m *Machine) ID(p string) string {
	m.t.Helper()
	b, err := bus.Open(bus.OnRedis(m.R), p)
	if err != nil {
		m.t.Fatal(err)
	}
	id, err := b.ProjectID(context.Background())
	if err != nil {
		m.t.Fatal(err)
	}
	return id
}

// Seen is all that a command could have changed: the keys of the projects and
// what each holds, and the files below the home.
func (m *Machine) Seen(projects ...string) map[string]string {
	m.t.Helper()
	ctx, out := context.Background(), map[string]string{}
	for _, p := range projects {
		keys, err := m.R.Keys(ctx, p+":*").Result()
		if err != nil {
			m.t.Fatal(err)
		}
		for _, k := range keys {
			out[k] = m.R.Dump(ctx, k).Val()
		}
	}
	_ = filepath.WalkDir(m.Home, func(p string, e os.DirEntry, err error) error {
		if err == nil && e.Type().IsRegular() && !strings.HasSuffix(p, ".lock") {
			b, _ := os.ReadFile(p)
			out[p] = string(b)
		}
		return nil
	})
	return out
}

// Unchanged fails the test unless all is as it was in before.
func (m *Machine) Unchanged(what string, before map[string]string, projects ...string) {
	m.t.Helper()
	now := m.Seen(projects...)
	for k, v := range before {
		if n, ok := now[k]; !ok {
			m.t.Errorf("%s: %s is gone", what, k)
		} else if n != v {
			m.t.Errorf("%s: %s changed", what, k)
		}
	}
	for k := range now {
		if _, ok := before[k]; !ok {
			m.t.Errorf("%s: %s is new", what, k)
		}
	}
}

// Procs are the machine's processes whose command line has each of words, told
// by the runtime folder in their environment: never one of this host's.
func (m *Machine) Procs(words ...string) []int {
	dirs, _ := filepath.Glob("/proc/[0-9]*")
	var out []int
	for _, d := range dirs {
		env, err := os.ReadFile(d + "/environ")
		if err != nil || !bytes.Contains(env, []byte("XDG_RUNTIME_DIR="+m.path("run")+"\x00")) {
			continue
		}
		cmd, _ := os.ReadFile(d + "/cmdline")
		argv := strings.Split(strings.TrimRight(string(cmd), "\x00"), "\x00")
		if pid, err := strconv.Atoi(filepath.Base(d)); err == nil && !slices.ContainsFunc(words, func(w string) bool { return !slices.Contains(argv, w) }) {
			out = append(out, pid)
		}
	}
	slices.Sort(out)
	return out
}

// Dispatcher is the pid of p's dispatcher that says on the broker that it
// runs, 0 with none.
func (m *Machine) Dispatcher(p string) int {
	m.t.Helper()
	b, err := bus.Open(bus.OnRedis(m.R), p)
	if err != nil {
		m.t.Fatal(err)
	}
	_, recs, err := b.ServiceStates(context.Background())
	if err != nil {
		m.t.Fatal(err)
	}
	r := recs["dispatch"]
	if r.PID == 0 || r.State == "starting" || syscall.Kill(r.PID, 0) != nil {
		return 0
	}
	return r.PID
}

// Until waits for cond.
func (m *Machine) Until(what string, cond func() bool) {
	m.t.Helper()
	for end := time.Now().Add(30 * time.Second); !cond(); time.Sleep(50 * time.Millisecond) {
		if time.Now().After(end) {
			m.t.Fatalf("not within 30 s: %s", what)
		}
	}
}

func (m *Machine) close() {
	if m.t.Failed() {
		logs, _ := filepath.Glob(m.path("home/.local/state/agentbus/*/*.log"))
		for _, l := range logs {
			b, _ := os.ReadFile(l)
			m.t.Logf("%s:\n%s", l, b[max(0, len(b)-2000):])
		}
	}
	for range 100 { // a supervisor starts its service again: until none is left
		ps := m.Procs()
		if len(ps) == 0 {
			break
		}
		for _, pid := range ps {
			_ = syscall.Kill(pid, syscall.SIGKILL)
		}
		time.Sleep(20 * time.Millisecond)
	}
	if err := os.RemoveAll(m.root); err != nil {
		m.t.Errorf("cleanup: %v", err)
	}
}

// Known gives the machine a project that both the disk and the broker know.
func (m *Machine) Known(p string) {
	m.t.Helper()
	m.Write("home/.config/agentbus/projects/"+p+".toml", fmt.Sprintf("working_dir = %q\n", m.Repo(p)), 0o600)
	m.Seed(p)
}

// Asleep says that p is suspended.
func (m *Machine) Asleep(p string) bool {
	m.t.Helper()
	b, err := bus.Open(bus.OnRedis(m.R), p)
	if err != nil {
		m.t.Fatal(err)
	}
	rec, err := b.Pause(context.Background())
	if err != nil {
		m.t.Fatal(err)
	}
	return rec != nil && rec.Suspended()
}
