package holderdrain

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
	if os.Getenv(listenerEnv) != "" {
		os.Exit(listener())
	}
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
	"docker": true, "podman": true, "crontab": true, "notify-send": true, "agentbus": true, "busmon": true, "claude": true, "codex": true}

func repoRoot(t testing.TB) string {
	t.Helper()
	_, file, _, ok := runtime.Caller(0)
	if !ok {
		t.Fatal("no caller")
	}
	return filepath.Clean(filepath.Join(filepath.Dir(file), "..", "..", ".."))
}

func buildAll(root string) error {
	dir, err := os.MkdirTemp("", "acceptance-drain-")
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

// build builds cmd/name stamped as version: agentbus into a file named after
// the version, any other command into its own name.
func build(root, version, name string) error {
	out := filepath.Join(built.dir, name)
	if name == "agentbus" {
		out = filepath.Join(built.dir, version)
	}
	c := exec.Command("go", "build", "-ldflags", "-X github.com/netbja/agent-bus-monitor/buildinfo.Version="+version,
		"-o", out, "./cmd/"+name)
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

[profiles.other]
client = "claude-code"
provider = "anthropic"
model = "sonnet"
options = { permission = "manual" }

[roles.master]
tier = "boot"

[roles.coder]
tier = "boot"

[roles.docs]
tier = "pop"
auto_pop = "any"
alt_profiles = ["other"]

[roles.sentinel]
tier = "pop"
`

// shim is the world's claude. Before it becomes the fake client, it records its
// start, then each client of the same role still alive at that moment: two are
// alive together only if one of them starts while the other is, so no overlap,
// however short, escapes it. A claude run with no agent is a version probe.
//
// A test steers a role's next clients by files under the root: fail/<role>
// holds how many of them end at once; inside/<role> is a program each runs
// before anything else, in its terminal; while hold/<role> is there, they are
// alive and prove nothing.
const shim = `#!/bin/sh
W=@W@
case " $* " in *" --help "*|*" --version "*) role= ;; *) role=$AGENT_BUS_AGENT ;; esac
if [ -n "$role" ]; then
  echo "$role $$" >> $W/starts
  while read -r r p; do
    [ "$r" = "$role" ] && [ "$p" != $$ ] || continue
    if tr '\0' ' ' < /proc/$p/cmdline 2>/dev/null | grep -qE 'bin/claude|fake-client'; then
      echo "$role: $$ started while $p was alive" >> $W/overlaps
    fi
  done < $W/starts
  if n=$(cat $W/fail/$role 2>/dev/null) && [ "$n" -gt 0 ]; then
    echo $((n - 1)) > $W/fail/$role
    exit 1
  fi
  [ ! -x $W/inside/$role ] || $W/inside/$role
  while [ -e $W/hold/$role ]; do sleep 0.05; done
fi
exec "$AGENTBUS_BIN" fake-client claude "$@"
`

// World is one project on a machine of its own: its HOME, its run directory,
// its checkout with the agentbus installed there, no service manager
// (services.manager = none: the holder and the dispatcher run under agentbus's
// own supervisors), and the test broker.
type World struct {
	t       *testing.T
	Root    string
	Project string
	Bus     *bus.Bus
	R       *redis.Client
	url     string
}

// NewWorld opens a world for step's tests with oldBuild installed. Worlds share
// nothing, so its test runs beside the others.
func NewWorld(t *testing.T, step string) *World {
	t.Helper()
	isRequired := forStep(t, step)
	if runtime.GOOS != "linux" {
		t.Skip("these tests read the clients' processes in /proc")
	}
	url := os.Getenv("AGENTBUS_TEST_REDIS_URL")
	if url == "" {
		if isRequired {
			t.Fatal("AGENTBUS_TEST_REDIS_URL must name an isolated disposable broker: this step's acceptance tests are required")
		}
		t.Skip("acceptance test: set AGENTBUS_TEST_REDIS_URL to an isolated disposable broker")
	}
	t.Parallel()
	built.once.Do(func() { built.err = buildAll(repoRoot(t)) })
	if built.err != nil {
		t.Fatal(built.err)
	}
	opt, err := redis.ParseURL(url)
	if err != nil {
		t.Fatal(err)
	}
	root, err := os.MkdirTemp("/tmp", "hd") // short: the holder's socket path is bounded
	if err != nil {
		t.Fatal(err)
	}
	w := &World{t: t, Root: root, Project: "acc" + strconv.FormatInt(time.Now().UnixNano(), 36), R: redis.NewClient(opt), url: url}
	t.Cleanup(w.close)
	if w.Bus, err = bus.Open(bus.OnRedis(w.R), w.Project); err != nil {
		t.Fatal(err)
	}
	for _, d := range []string{"run", "home", "state", "cache", "work", "bin", "claude", "checkout/roles"} {
		if err := os.MkdirAll(w.path(d), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	w.write("bin/claude", strings.ReplaceAll(shim, "@W@", root), 0o700)
	w.write("bin/docker", "#!/bin/sh\nexit 0\n", 0o700) // bootstrap starts the broker with it: this one runs already
	w.write("checkout/roles.toml", manifest, 0o600)
	for _, r := range []string{"master", "coder", "docs", "sentinel"} {
		w.write("checkout/roles/"+r+".md", "You are "+r+".\n", 0o600)
	}
	w.write("config/agentbus/config.toml", "[services]\nmanager = \"none\"\n", 0o600)
	trust, _ := json.Marshal(map[string]any{"projects": map[string]any{w.path("work"): map[string]bool{"hasTrustDialogAccepted": true}}})
	w.write("claude/.claude.json", string(trust), 0o600)
	w.copy(filepath.Join(repoRoot(t), "scripts"), "checkout/scripts")
	w.Install(oldBuild)
	return w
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
	w.copy(filepath.Join(built.dir, build), "checkout/agentbus.new")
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
		"TERM=xterm-256color", "LANG=C.UTF-8", "REDIS_URL=" + w.url, config.EnvName("broker.acl") + "=off",
		config.EnvName("broker.new_projects") + "=redis", // what they read is there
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

// commandLimit bounds every command. None waits longer than a silent holder's
// deadline, some seconds; one killed here reads exit -1.
const commandLimit = 40 * time.Second

func (w *World) exec(as string, argv ...string) Result {
	ctx, cancel := context.WithTimeout(context.Background(), commandLimit)
	defer cancel()
	c := exec.CommandContext(ctx, argv[0], argv[1:]...)
	c.Dir, c.Env = w.path("work"), w.env(as)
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

// Up is the person's agentbus up: the installed build's holder, then master and
// coder where they do not run.
func (w *World) Up(more ...string) Result {
	args := append([]string{w.path("checkout/agentbus"), "up", w.Project, w.path("work"), "--yes", "--no-missions", "--roles", "master,coder"}, more...)
	return w.exec("AGENT_BUS_HUMAN="+person, args...)
}

const noDispatch = "--no-dispatch"

// Must fails the test unless r succeeded.
func (w *World) Must(r Result) Result {
	w.t.Helper()
	if r.Code != 0 {
		w.t.Fatalf("setup: %s", r)
	}
	return r
}

// Updated is a team on the old build's holder, each of roles started there and
// proved, then the new build installed with its holder up: what `agentbus
// update` leaves. more goes to that last up.
func (w *World) Updated(roles []string, more ...string) {
	w.t.Helper()
	w.Must(w.Up(noDispatch))
	w.Online("master", "coder")
	for _, r := range roles {
		if r != "master" && r != "coder" {
			pop := []string{"pop", r}
			if r == "docs" { // not its role's own profile: a move keeps it
				pop = append(pop, "--profile", "other")
			}
			w.Must(w.Run(pop...))
			w.Online(r)
		}
	}
	w.Install(newBuild)
	w.Must(w.Up(more...))
	for _, r := range roles {
		w.OnlyClient(r)
	}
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

// NeverTwo fails the test when two clients of one role were ever alive together.
func (w *World) NeverTwo() {
	w.t.Helper()
	if b, err := os.ReadFile(w.path("overlaps")); err == nil {
		w.t.Fatalf("two clients of one role were alive at once:\n%s", b)
	}
}

var modelArg = regexp.MustCompile(`--model (\S+)`)

// Model is what role's one client runs on: its profile's own.
func (w *World) Model(role string) string {
	w.t.Helper()
	argv := argvOf(w.OnlyClient(role))
	m := modelArg.FindStringSubmatch(argv)
	if m == nil {
		w.t.Fatalf("%s names no model: %s", role, argv)
	}
	return m[1]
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

// Holder is the old build's holder: its process, its supervisor's, its socket.
type Holder struct {
	w               *World
	PID, Supervisor int
	Socket          string
}

// OldHolder finds the old build's holder.
func (w *World) OldHolder() Holder {
	w.t.Helper()
	h := Holder{w: w}
	for _, pid := range w.procs() {
		switch argv := argvOf(pid); {
		case !strings.Contains(argv, "/holder/"+oldBuild): // the holder runs its build's own copy
		case strings.Contains(argv, " service supervise holder "):
			h.Supervisor = pid
		case strings.Contains(argv, " holder --env "):
			h.PID = pid
		}
	}
	keys, _ := filepath.Glob(w.path("run/agentbus/" + w.Project + "/*.key"))
	for _, k := range keys {
		if b, _ := os.ReadFile(k); strings.HasPrefix(string(b), oldBuild) {
			h.Socket = strings.TrimSuffix(k, ".key") + ".sock"
		}
	}
	if h.PID == 0 || h.Supervisor == 0 || h.Socket == "" {
		w.t.Fatalf("setup: the old build's holder: pid %d, supervisor %d, socket %q", h.PID, h.Supervisor, h.Socket)
	}
	return h
}

// Silence stops the holder's process: its socket still accepts, nothing answers.
func (h Holder) Silence() { h.signal(h.PID, syscall.SIGSTOP) }

// Crash kills the supervisor, then the holder: the socket file stays, with
// nothing behind it and nothing to bring it back.
func (h Holder) Crash() {
	h.signal(h.Supervisor, syscall.SIGKILL)
	h.signal(h.PID, syscall.SIGKILL)
}

// LoseKey removes the file that names the holder's build.
func (h Holder) LoseKey() {
	h.w.t.Helper()
	if err := os.Remove(strings.TrimSuffix(h.Socket, ".sock") + ".key"); err != nil {
		h.w.t.Fatal(err)
	}
}

func (h Holder) signal(pid int, s syscall.Signal) {
	h.w.t.Helper()
	if err := syscall.Kill(pid, s); err != nil {
		h.w.t.Fatalf("setup: signal %v to %d: %v", s, pid, err)
	}
}

// close ends every process of the world, supervisors first so that none starts
// another, then removes its keys and its files.
func (w *World) close() {
	if w.t.Failed() {
		files, _ := filepath.Glob(w.path("state/agentbus/logs/*.log"))
		for _, f := range append([]string{w.path("starts"), w.path("overlaps")}, files...) {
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
	_, _ = bus.DeleteProject(context.Background(), bus.OnRedis(w.R), w.Project)
	_ = w.R.Close()
	if err := os.RemoveAll(w.Root); err != nil {
		w.t.Errorf("cleanup: %v", err)
	}
}
