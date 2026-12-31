package undelivered

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/redis/go-redis/v9"

	"github.com/netbja/agent-bus-monitor/bus"
	"github.com/netbja/agent-bus-monitor/config"
)

const person = "alice"

// The two builds of every world: an update replaces the first by the second.
const (
	oldBuild = "v9.0.1"
	newBuild = "v9.0.2"
)

// built is what every world shares: this tree's agentbus stamped as each build,
// and tools, the host's commands without the ones a test must not reach.
var built struct {
	once  sync.Once
	dir   string
	err   error
	tools string
}

func TestMain(m *testing.M) {
	code := m.Run()
	if built.dir != "" {
		os.RemoveAll(built.dir)
	}
	os.Exit(code)
}

// hostOnly are never on a world's PATH: a service manager or a container of
// this machine, its notifications, its crontab, and the installed clients. A
// stub would not do: the holder puts its terminals in scopes when it finds
// systemd-run.
var hostOnly = map[string]bool{"systemctl": true, "systemd-run": true, "loginctl": true, "launchctl": true,
	"docker": true, "podman": true, "gh": true, "crontab": true, "notify-send": true, "agentbus": true, "busmon": true, "claude": true, "codex": true}

func repoRoot(t testing.TB) string {
	t.Helper()
	_, file, _, ok := runtime.Caller(0)
	if !ok {
		t.Fatal("no caller")
	}
	return filepath.Clean(filepath.Join(filepath.Dir(file), "..", "..", ".."))
}

func buildAll(root string) error {
	dir, err := os.MkdirTemp("", "acceptance-undelivered-")
	if err != nil {
		return err
	}
	built.dir, built.tools = dir, filepath.Join(dir, "tools")
	if err := os.Mkdir(built.tools, 0o755); err != nil {
		return err
	}
	for _, d := range filepath.SplitList(os.Getenv("PATH")) {
		if !filepath.IsAbs(d) {
			continue
		}
		ents, _ := os.ReadDir(d)
		for _, e := range ents {
			if !hostOnly[e.Name()] {
				_ = os.Symlink(filepath.Join(d, e.Name()), filepath.Join(built.tools, e.Name())) // the first on PATH wins
			}
		}
	}
	for _, v := range []string{oldBuild, newBuild} {
		if err := build(root, v, "agentbus"); err != nil {
			return err
		}
	}
	return nil
}

// build builds agentbus stamped as version, into a file named after it.
func build(root, version, name string) error {
	c := exec.Command("go", "build", "-ldflags", "-X github.com/netbja/agent-bus-monitor/buildinfo.Version="+version,
		"-o", filepath.Join(built.dir, version), "./cmd/"+name)
	c.Dir = root
	if out, err := c.CombinedOutput(); err != nil {
		return fmt.Errorf("go build ./cmd/%s (%s): %v\n%s", name, version, err, out)
	}
	return nil
}

// manifest is the world's team: every role on agentbus fake-client, as claude.
const manifest = `schema_version = 2

[defaults]
profile = "fake"

[profiles.fake]
client = "claude-code"
provider = "anthropic"
model = "opus"
options = { permission = "manual" }

[roles.master]
tier = "boot"

[roles.coder]
tier = "boot"

[roles.docs]
tier = "pop"
auto_pop = "any"

[roles.security]
tier = "pop"
auto_pop = "any"

[roles.sentinel]
tier = "pop"
`

// shim is the world's claude: it records its start, then becomes the fake client.
//
// A test steers a role's next clients by files under the root: while fail/<role>
// is there, each ends at once; while hold/<role> is there, each is alive and
// proves nothing. A claude run with no agent is a version probe.
const shim = `#!/bin/sh
W=@W@
case " $* " in *" --help "*|*" --version "*) role= ;; *) role=$AGENT_BUS_AGENT ;; esac
if [ -n "$role" ]; then
  echo "$role $$" >> $W/starts
  [ ! -e $W/fail/$role ] || exit 1
  while [ -e $W/hold/$role ]; do sleep 0.05; done
fi
exec "$AGENTBUS_BIN" fake-client claude "$@"
`

// World is one project on a machine of its own: its HOME, its run directory,
// its checkout with the agentbus installed there, no service manager
// (services.manager = none: the holder and the services run under agentbus's own
// supervisors), and its own broker, where each process logs in as its own user.
type World struct {
	t       *testing.T
	Root    string
	Project string
	dir     string        // its directory, under Root
	Bus     *bus.Bus      // as the broker's admin
	R       *redis.Client // the same
	server  *exec.Cmd
}

// worlds bounds how many run at once: each has a broker, a holder and services,
// and with some fourteen of them commands miss the broker's deadline.
var worlds = make(chan struct{}, 6)

// NewWorld opens a world for step's tests with oldBuild installed. Worlds share
// nothing, so its test runs beside the others.
func NewWorld(t *testing.T, step string) *World {
	t.Helper()
	isRequired := forStep(t, step)
	server, err := exec.LookPath("redis-server")
	switch {
	case runtime.GOOS != "linux":
		t.Skip("these tests read the services' processes in /proc")
	case os.Getenv("AGENTBUS_TEST_REDIS_URL") != "" && err == nil:
	case isRequired:
		t.Fatal("this step's acceptance tests are required: they need AGENTBUS_TEST_REDIS_URL set and a redis-server on PATH")
	default:
		t.Skip("acceptance test: set AGENTBUS_TEST_REDIS_URL (it starts its own redis-server, which must be on PATH)")
	}
	t.Parallel()
	worlds <- struct{}{}
	t.Cleanup(func() { <-worlds })
	built.once.Do(func() { built.err = buildAll(repoRoot(t)) })
	if built.err != nil {
		t.Fatal(built.err)
	}
	root, err := os.MkdirTemp("/tmp", "ur") // short: the sockets' paths are bounded
	if err != nil {
		t.Fatal(err)
	}
	w := &World{t: t, Root: root, dir: "work", Project: "acc" + strconv.FormatInt(time.Now().UnixNano(), 36)}
	t.Cleanup(w.close)
	for _, d := range []string{"run", "home", "state", "cache", "work", "other", "bin", "claude", "broker", "fail", "hold", "checkout/roles"} {
		if err := os.MkdirAll(w.path(d), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	w.broker(server)
	w.write("bin/claude", strings.ReplaceAll(shim, "@W@", root), 0o700)
	w.write("bin/docker", "#!/bin/sh\nexit 0\n", 0o700) // bootstrap starts the broker with it: this one runs already
	w.write("checkout/roles.toml", manifest, 0o600)
	for _, r := range []string{"master", "coder", "docs", "security", "sentinel"} {
		w.write("checkout/roles/"+r+".md", "You are "+r+".\n", 0o600)
	}
	w.Settings("")
	trusted := map[string]bool{"hasTrustDialogAccepted": true}
	trust, _ := json.Marshal(map[string]any{"projects": map[string]any{w.path("work"): trusted, w.path("other"): trusted}})
	w.write("claude/.claude.json", string(trust), 0o600)
	w.copy(filepath.Join(repoRoot(t), "scripts"), "checkout/scripts")
	w.Install(oldBuild)
	return w
}

// broker starts the world's redis-server with the users and the rules that
// ./setup.sh acl on writes, the default user off, and their password files.
func (w *World) broker(server string) {
	w.t.Helper()
	pw := map[string]string{}
	for _, u := range bus.ACLRoles {
		pw[u] = "pw-" + u
		w.write("config/agentbus/redis-"+u+".env", "REDIS_PASSWORD=pw-"+u+"\n", 0o600)
	}
	acl, err := bus.ACLFile(pw)
	if err != nil {
		w.t.Fatal(err)
	}
	w.write("broker/users.acl", string(acl), 0o600)
	w.server = exec.Command(server, "--port", "0", "--unixsocket", w.path("broker/r.sock"), "--unixsocketperm", "700",
		"--save", "", "--appendonly", "no", "--dir", w.path("broker"), "--aclfile", w.path("broker/users.acl"))
	if err := w.server.Start(); err != nil {
		w.t.Fatal(err)
	}
	w.R = redis.NewClient(&redis.Options{Network: "unix", Addr: w.path("broker/r.sock"), Username: bus.ACLAdmin, Password: pw[bus.ACLAdmin]})
	w.Until(10*time.Second, "the broker answers", func() bool { return w.R.Ping(context.Background()).Err() == nil })
	w.As(w.Project)
}

// As makes project the one that the world's helpers speak of.
func (w *World) As(project string) {
	w.t.Helper()
	b, err := bus.Open(bus.OnRedis(w.R), project)
	if err != nil {
		w.t.Fatal(err)
	}
	w.Project, w.Bus = project, b
}

// Other makes a second project, still to start, in a directory of its own. The
// clients known until now are the first one's: no helper finds them any more.
func (w *World) Other() {
	w.t.Helper()
	w.dir = "other"
	w.As(w.Project + "b")
	w.remove("starts")
}

// Settings writes the machine's config.toml: no service manager, and dispatch,
// lines of its [dispatch] table.
func (w *World) Settings(dispatch string) {
	w.t.Helper()
	w.write("config/agentbus/config.toml", "[services]\nmanager = \"none\"\n\n[dispatch]\n"+dispatch+"\n", 0o600)
}

func (w *World) path(rel string) string { return filepath.Join(w.Root, rel) }

func (w *World) write(rel, body string, mode os.FileMode) {
	w.t.Helper()
	p := w.path(rel)
	if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
		w.t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(body), mode); err != nil {
		w.t.Fatal(err)
	}
}

// Install puts build's agentbus in the checkout, as an update does: a new file
// renamed over the old one, which a running process keeps.
func (w *World) Install(build string) {
	w.t.Helper()
	w.install(build, 0)
}

// install is Install dated age ago.
func (w *World) install(build string, age time.Duration) {
	w.t.Helper()
	w.copy(filepath.Join(built.dir, build), "checkout/agentbus.new")
	w.replace(age)
}

// Wrap installs a program that answers as build except where cases, lines of a
// shell "case", say otherwise.
func (w *World) Wrap(build, cases string) {
	w.t.Helper()
	w.write("checkout/agentbus.new", "#!/bin/bash\ncase \"$*\" in\n"+cases+"\nesac\nexec -a \"$0\" "+filepath.Join(built.dir, build)+" \"$@\"\n", 0o700)
	w.replace(0)
}

func (w *World) replace(age time.Duration) {
	w.t.Helper()
	at := time.Now().Add(-age)
	if err := os.Chtimes(w.path("checkout/agentbus.new"), at, at); err != nil {
		w.t.Fatal(err)
	}
	if err := os.Rename(w.path("checkout/agentbus.new"), w.path("checkout/agentbus")); err != nil {
		w.t.Fatal(err)
	}
}

// copy copies from to rel with cp: written by this process, a program could
// still be open in a child another test forks meanwhile, and would not run
// ("text file busy").
func (w *World) copy(from, rel string) {
	w.t.Helper()
	if out, err := exec.Command("cp", "-r", from, w.path(rel)).CombinedOutput(); err != nil {
		w.t.Fatalf("cp %s: %v\n%s", from, err, out)
	}
}

func (w *World) env(as string) []string {
	return []string{
		"HOME=" + w.path("home"), "XDG_CONFIG_HOME=" + w.path("config"), "XDG_STATE_HOME=" + w.path("state"),
		"XDG_CACHE_HOME=" + w.path("cache"), "XDG_RUNTIME_DIR=" + w.path("run"), "CLAUDE_CONFIG_DIR=" + w.path("claude"),
		"PATH=" + w.path("bin") + string(os.PathListSeparator) + built.tools,
		"TERM=xterm-256color", "LANG=C.UTF-8", "REDIS_URL=unix://" + w.path("broker/r.sock"), config.EnvName("broker.acl") + "=on",
		"AGENT_BUS_NO_UPDATE_CHECK=1", "AGENTBUS_REPO=" + w.path("checkout"), "AGENTBUS_BIN=" + w.path("checkout/agentbus"), as,
	}
}

// Result is one finished command.
type Result struct {
	Args string
	Code int
	Out  string // stdout and stderr
}

func (r Result) String() string { return fmt.Sprintf("%s: exit %d\n%s", r.Args, r.Code, r.Out) }

// commandLimit bounds every command. The longest wait of one is the update's, 60 s
// for a restarted service; one killed here reads exit -1.
const commandLimit = 100 * time.Second

func (w *World) exec(as string, argv ...string) Result {
	ctx, cancel := context.WithTimeout(context.Background(), commandLimit)
	defer cancel()
	c := exec.CommandContext(ctx, argv[0], argv[1:]...)
	c.Dir, c.Env = w.path(w.dir), w.env(as)
	c.WaitDelay = time.Second // a detached supervisor may hold the output open
	out, err := c.CombinedOutput()
	r := Result{Args: strings.Join(argv, " "), Out: string(out)}
	var ee *exec.ExitError
	switch {
	case errors.As(err, &ee):
		r.Code = ee.ExitCode()
	case err != nil && !errors.Is(err, exec.ErrWaitDelay):
		r.Code, r.Out = -1, r.Out+err.Error()
	}
	return r
}

// Run runs the installed agentbus on the project as the person.
func (w *World) Run(args ...string) Result {
	return w.exec("AGENT_BUS_HUMAN="+person, append([]string{w.path("checkout/agentbus"), "--project", w.Project}, args...)...)
}

// RunAs is Run as an agent.
func (w *World) RunAs(agent string, args ...string) Result {
	return w.exec("AGENT_BUS_AGENT="+agent, append([]string{w.path("checkout/agentbus"), "--project", w.Project}, args...)...)
}

// Up is the person's agentbus up: the installed build's holder and services, then
// master and coder where they do not run.
func (w *World) Up(more ...string) Result {
	args := append([]string{w.path("checkout/agentbus"), "up", w.Project, w.path(w.dir), "--yes", "--roles", "master,coder"}, more...)
	return w.exec("AGENT_BUS_HUMAN="+person, args...)
}

const (
	noDispatch = "--no-dispatch"
	noMissions = "--no-missions"
)

// Must fails the test unless r succeeded.
func (w *World) Must(r Result) Result {
	w.t.Helper()
	if r.Code != 0 {
		w.t.Fatalf("setup: %s", r)
	}
	return r
}

// Online waits until each role's client published its proved identity.
func (w *World) Online(roles ...string) {
	w.t.Helper()
	for _, role := range roles {
		w.Until(20*time.Second, role+" is online", func() bool {
			snaps, err := w.Bus.Agents(context.Background())
			live := w.Live(role)
			s := snaps[role] // IdentSession is the client's own word; a launcher records the rest before it
			return err == nil && len(live) == 1 && s.PID == live[0] && s.State == "idle" && s.IdentSession != ""
		})
	}
}

// Until fails the test when cond is not true within d.
func (w *World) Until(d time.Duration, what string, cond func() bool) {
	w.t.Helper()
	for end := time.Now().Add(d); !cond(); time.Sleep(50 * time.Millisecond) {
		if time.Now().After(end) {
			w.t.Fatalf("not within %v: %s", d, what)
		}
	}
}

// Never fails the test when cond becomes true within d.
func (w *World) Never(d time.Duration, what string, cond func() bool) {
	w.t.Helper()
	for end := time.Now().Add(d); time.Now().Before(end); time.Sleep(50 * time.Millisecond) {
		if cond() {
			w.t.Fatalf("%s", what)
		}
	}
}

// Starts are the pids of every client role ever had, oldest first.
func (w *World) Starts(role string) []int {
	b, _ := os.ReadFile(w.path("starts"))
	var out []int
	for _, l := range strings.Split(string(b), "\n") {
		if r, p, ok := strings.Cut(l, " "); ok && r == role {
			if pid, err := strconv.Atoi(p); err == nil {
				out = append(out, pid)
			}
		}
	}
	return out
}

var clientArgv = regexp.MustCompile(`bin/claude|fake-client`)

// Live are role's clients alive now.
func (w *World) Live(role string) []int {
	var out []int
	for _, pid := range w.Starts(role) {
		if clientArgv.MatchString(argvOf(pid)) {
			out = append(out, pid)
		}
	}
	return out
}

// OnlyClient is role's one live client; none or two fail the test.
func (w *World) OnlyClient(role string) int {
	w.t.Helper()
	live := w.Live(role)
	if len(live) != 1 {
		w.t.Fatalf("%s has %d live clients %v, want 1", role, len(live), live)
	}
	return live[0]
}

func argvOf(pid int) string {
	b, _ := os.ReadFile(fmt.Sprintf("/proc/%d/cmdline", pid))
	return strings.ReplaceAll(string(b), "\x00", " ")
}

// procs are the world's processes, told by its own run directory in their
// environment: never one of this machine's.
func (w *World) procs() []int {
	dirs, _ := filepath.Glob("/proc/[0-9]*")
	var out []int
	for _, d := range dirs {
		b, err := os.ReadFile(d + "/environ")
		if err != nil || !slices.Contains(strings.Split(string(b), "\x00"), "XDG_RUNTIME_DIR="+w.path("run")) {
			continue
		}
		if pid, err := strconv.Atoi(filepath.Base(d)); err == nil {
			out = append(out, pid)
		}
	}
	return out
}

// close ends every process of the world, supervisors first so that none starts
// another, then its broker, and removes its files.
func (w *World) close() {
	if w.t.Failed() {
		files, _ := filepath.Glob(w.path("state/agentbus/logs/*.log"))
		for _, f := range append([]string{w.path("starts")}, files...) {
			if b, err := os.ReadFile(f); err == nil {
				w.t.Logf("%s:\n%s", filepath.Base(f), b[max(0, len(b)-3000):])
			}
		}
	}
	for range 100 {
		ps := w.procs()
		if len(ps) == 0 {
			break
		}
		for _, supervisors := range []bool{true, false} {
			for _, pid := range ps {
				if strings.Contains(argvOf(pid), " service supervise ") == supervisors {
					_ = syscall.Kill(pid, syscall.SIGKILL)
				}
			}
		}
		time.Sleep(20 * time.Millisecond)
	}
	if w.server != nil {
		_ = w.R.Close()
		_ = w.server.Process.Kill()
		_ = w.server.Wait()
	}
	if err := os.RemoveAll(w.Root); err != nil {
		w.t.Errorf("cleanup: %v", err)
	}
}
