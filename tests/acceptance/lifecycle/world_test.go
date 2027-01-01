package lifecycle

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"net"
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

const (
	person = "alice"
	demo   = "demo"
)

// built is what every world shares: this tree's two binaries, and tools, the
// host's commands without the ones a test must not reach.
var built struct {
	once  sync.Once
	dir   string
	tools string
	err   error
}

func TestMain(m *testing.M) {
	code := m.Run()
	if built.dir != "" {
		os.RemoveAll(built.dir)
	}
	os.Exit(code)
}

// hostOnly are never on a machine's PATH: this host's service manager,
// container engine, notifications and crontab, and the installed clients.
var hostOnly = []string{"systemctl", "systemd-run", "loginctl", "launchctl", "docker", "podman", "crontab", "notify-send",
	"agentbus", "busmon", "claude", "codex"}

func repoRoot(t testing.TB) string {
	t.Helper()
	_, file, _, ok := runtime.Caller(0)
	if !ok {
		t.Fatal("no caller")
	}
	return filepath.Clean(filepath.Join(filepath.Dir(file), "..", "..", ".."))
}

func buildAll(root string) error {
	dir, err := os.MkdirTemp("", "acceptance-life-")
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
			if !slices.Contains(hostOnly, e.Name()) {
				_ = os.Symlink(filepath.Join(d, e.Name()), filepath.Join(built.tools, e.Name())) // the first on PATH wins
			}
		}
	}
	c := exec.Command("go", "build", "-o", dir+string(filepath.Separator), "./cmd/agentbus", "./cmd/busmon")
	c.Dir = root
	if out, err := c.CombinedOutput(); err != nil {
		return fmt.Errorf("go build: %v\n%s", err, out)
	}
	return nil
}

// dbs are the disposable broker's databases, lent to one world at a time: a
// world's brokers are its own, whatever the names in them.
var dbs = func() chan int {
	c := make(chan int, 16)
	for i := 1; i < 16; i++ { // 0 is the other packages'
		c <- i
	}
	return c
}()

// World is some machines and brokers that share nothing with another world.
type World struct {
	t        *testing.T
	root     string
	up       *redis.Options // the disposable broker
	A, B     *Broker
	brokers  []*Broker
	machines []*Machine
}

func NewWorld(t *testing.T, step string) *World {
	t.Helper()
	isRequired := forStep(t, step)
	if runtime.GOOS != "linux" {
		t.Skip("these tests find a machine's processes in /proc")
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
	up, err := redis.ParseURL(url)
	if err != nil {
		t.Fatal(err)
	}
	root, err := os.MkdirTemp("/tmp", "lc") // short: the holder's socket path is bounded
	if err != nil {
		t.Fatal(err)
	}
	w := &World{t: t, root: root, up: up}
	t.Cleanup(w.close)
	w.A, w.B = w.broker("a"), w.broker("b")
	return w
}

func (w *World) close() {
	if w.t.Failed() {
		for _, m := range w.machines {
			for _, l := range []string{"dispatch.log", "missions.log"} {
				if b, err := os.ReadFile(m.path("state/agentbus/demo", l)); err == nil {
					w.t.Logf("%s, %s:\n%s", m.name, l, tail(string(b), 25))
				}
			}
		}
	}
	for range 100 { // a supervisor starts its service again: until none is left
		ps := w.procs()
		if len(ps) == 0 {
			break
		}
		for _, pid := range ps {
			_ = syscall.Kill(pid, syscall.SIGKILL)
		}
		time.Sleep(20 * time.Millisecond)
	}
	for _, b := range w.brokers {
		b.close()
	}
	if err := os.RemoveAll(w.root); err != nil {
		w.t.Errorf("cleanup: %v", err)
	}
}

// procs are the world's processes, told by its root in their environment:
// never one of this host's.
func (w *World) procs() []int {
	dirs, _ := filepath.Glob("/proc/[0-9]*")
	var out []int
	for _, d := range dirs {
		if b, err := os.ReadFile(d + "/environ"); err == nil && bytes.Contains(b, []byte("XDG_RUNTIME_DIR="+w.root+"/")) {
			if pid, err := strconv.Atoi(filepath.Base(d)); err == nil {
				out = append(out, pid)
			}
		}
	}
	return out
}

func tail(s string, n int) string {
	l := strings.Split(strings.TrimRight(s, "\n"), "\n")
	return strings.Join(l[max(0, len(l)-n):], "\n")
}

// Until waits for cond.
func (w *World) Until(d time.Duration, what string, cond func() bool) {
	w.t.Helper()
	for end := time.Now().Add(d); !cond(); time.Sleep(30 * time.Millisecond) {
		if time.Now().After(end) {
			w.t.Fatalf("not within %v: %s", d, what)
		}
	}
}

// Broker is one Redis, to those who use it: a database of the disposable one,
// behind a socket of its own that a test can take away.
type Broker struct {
	w     *World
	Name  string
	URL   string // as a person gives it, with a password
	R     *redis.Client
	db    int
	sock  string
	mu    sync.Mutex
	ln    net.Listener
	conns map[net.Conn]bool
	hook  func(sent []byte) // sees what a client sends, before the broker does
	// refused ends the connection that sends it.
	refused string
}

func (b *Broker) password() string { return "pw-of-" + b.Name + "-0123456789" }

func (w *World) broker(name string) *Broker {
	w.t.Helper()
	b := &Broker{w: w, Name: name, db: <-dbs, sock: filepath.Join(w.root, name+".sock"), conns: map[net.Conn]bool{}}
	b.URL = fmt.Sprintf("unix://:%s@%s?db=%d", b.password(), b.sock, b.db)
	o := *w.up
	o.DB = b.db
	b.R = redis.NewClient(&o)
	if err := b.R.FlushDB(context.Background()).Err(); err != nil {
		w.t.Fatal(err)
	}
	b.Back()
	w.brokers = append(w.brokers, b)
	return b
}

func (b *Broker) close() {
	b.Cut()
	_ = b.R.FlushDB(context.Background()).Err()
	_ = b.R.Close()
	dbs <- b.db
}

// Back makes the broker answer.
func (b *Broker) Back() {
	ln, err := net.Listen("unix", b.sock)
	if err != nil {
		b.w.t.Fatal(err)
	}
	b.mu.Lock()
	b.ln = ln
	b.mu.Unlock()
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			u, err := net.Dial(b.w.up.Network, b.w.up.Addr)
			if err != nil {
				c.Close()
				continue
			}
			b.mu.Lock()
			if b.ln != ln {
				b.mu.Unlock()
				c.Close()
				u.Close()
				return
			}
			b.conns[c], b.conns[u] = true, true
			b.mu.Unlock()
			for _, p := range [][2]net.Conn{{c, u}, {u, c}} {
				go func() {
					from := io.Reader(p[1])
					if p[1] == c {
						from = &watched{c, b}
					}
					_, _ = io.Copy(p[0], from)
					c.Close()
					u.Close()
					b.mu.Lock()
					delete(b.conns, c)
					delete(b.conns, u)
					b.mu.Unlock()
				}()
			}
		}
	}()
}

// watched is a client's side of a connection, read through the broker's hook.
type watched struct {
	net.Conn
	b *Broker
}

func (c *watched) Read(p []byte) (int, error) {
	n, err := c.Conn.Read(p)
	c.b.mu.Lock()
	h, no := c.b.hook, c.b.refused
	c.b.mu.Unlock()
	if sent := p[:n]; no != "" && bytes.Contains(sent, []byte(no)) && !readOnly(sent) {
		return 0, io.ErrUnexpectedEOF // which ends this connection
	}
	if h != nil && n > 0 {
		h(p[:n])
	}
	return n, err
}

// Before calls f with each piece that a client sends, before the broker has it;
// nil ends that.
func (b *Broker) Before(f func(sent []byte)) {
	b.mu.Lock()
	b.hook = f
	b.mu.Unlock()
}

// readOnly says that what a client sent holds commands that read alone.
func readOnly(sent []byte) bool {
	for _, m := range command.FindAllSubmatch(sent, -1) {
		if !slices.Contains([]string{"get", "mget", "exists", "type", "strlen", "getrange", "scan", "keys", "ttl", "pttl", "dump", "watch",
			"unwatch", "multi", "exec", "ping", "hello", "auth", "select", "client", "time"}, strings.ToLower(string(m[1]))) {
			return false
		}
	}
	return true
}

var command = regexp.MustCompile(`(?:^|\r\n)\*[0-9]+\r\n\$[0-9]+\r\n([^\r]*)`)

// Refuse ends every connection that sends a command with text which is not one
// of readOnly's, before the broker has it: text is read and never written. The
// others go on. "" ends that.
func (b *Broker) Refuse(text string) {
	b.mu.Lock()
	b.refused = text
	b.mu.Unlock()
}

// Cut is a broker that is down: no socket, every connection ended.
func (b *Broker) Cut() {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.ln != nil {
		b.ln.Close() // which removes the socket
		b.ln = nil
	}
	for c := range b.conns {
		c.Close()
	}
}

// Lose is a broker that comes back without its data.
func (b *Broker) Lose() {
	b.w.t.Helper()
	if err := b.R.FlushDB(context.Background()).Err(); err != nil {
		b.w.t.Fatal(err)
	}
}

// Get is the string at p's key kind; "" for none.
func (b *Broker) Get(p, kind string) string {
	b.w.t.Helper()
	v, err := b.R.Get(context.Background(), p+":"+kind).Result()
	if err != nil && !errors.Is(err, redis.Nil) {
		b.w.t.Fatal(err)
	}
	return v
}

// ID is the life that has the name p here, Copy its copy (§2.1, §2.3).
func (b *Broker) ID(p string) string   { b.w.t.Helper(); return b.Get(p, "project-id") }
func (b *Broker) Copy(p string) string { b.w.t.Helper(); return b.Get(p, "project-copy") }

// Life is the id and the copy; the test fails when the name has none.
func (b *Broker) Life(p string) (id, copy string) {
	b.w.t.Helper()
	if id, copy = b.ID(p), b.Copy(p); id == "" || copy == "" || id == copy {
		b.w.t.Fatalf("%s on %s has the id %q and the copy %q: want one of each", p, b.Name, id, copy)
	}
	return id, copy
}

// Keys are p's keys and what each holds.
func (b *Broker) Keys(p string) map[string]string {
	b.w.t.Helper()
	ctx, out := context.Background(), map[string]string{}
	keys, err := b.R.Keys(ctx, p+":*").Result()
	if err != nil {
		b.w.t.Fatal(err)
	}
	for _, k := range keys {
		v, err := b.R.Dump(ctx, k).Result()
		if err == nil {
			out[k] = v
		} else if !errors.Is(err, redis.Nil) { // one that expired since
			b.w.t.Fatal(err)
		}
	}
	return out
}

func (b *Broker) Bus(p string) *bus.Bus {
	b.w.t.Helper()
	x, err := bus.Open(bus.OnRedis(b.R), p)
	if err != nil {
		b.w.t.Fatal(err)
	}
	return x
}

// Machine is one computer: a home, a checkout with the two binaries, no service
// manager (services.manager = none: agentbus's own supervisors run the
// services), and no agent in the project's template; one can be popped, on
// agentbus fake-client.
type Machine struct {
	w    *World
	name string
	root string
}

func (w *World) Machine(name string) *Machine {
	w.t.Helper()
	m := &Machine{w: w, name: name, root: filepath.Join(w.root, name)}
	w.machines = append(w.machines, m)
	for _, d := range []string{"run", "home", "state", "cache", "data", "codex/rules", "bin", "checkout/roles"} {
		if err := os.MkdirAll(m.path(d), 0o700); err != nil {
			w.t.Fatal(err)
		}
	}
	m.write("bin/docker", "#!/bin/sh\nexit 0\n", 0o700) // bootstrap starts the broker with it: this one runs already
	m.write("config/agentbus/config.toml", "[services]\nmanager = \"none\"\n", 0o600)
	m.write("checkout/roles.toml", manifest, 0o600)
	m.write("checkout/roles/master.md", "You are master.\n", 0o600)
	m.write("checkout/roles/helper.md", "You are helper.\n", 0o600)
	m.write("bin/claude", "#!/bin/sh\nexec \"$AGENTBUS_BIN\" fake-client claude \"$@\"\n", 0o700)
	m.sh("cp", "-r", filepath.Join(repoRoot(w.t), "scripts"), m.path("checkout/scripts"))
	m.sh("cp", filepath.Join(built.dir, "agentbus"), filepath.Join(built.dir, "busmon"), m.path("checkout"))
	m.Project(demo)
	return m
}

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

[roles.helper]
tier = "pop"
`

// Project makes p's repository and its template, which has no agent.
func (m *Machine) Project(p string) {
	m.w.t.Helper()
	repo := m.path("work", p)
	m.sh("git", "init", "-q", "-b", "main", repo)
	m.write("work/"+p+"/README.md", p+"\n", 0o600)
	m.git(p, "add", "-A")
	m.git(p, "commit", "-qm", "start")
	m.write("claude/.claude.json", fmt.Sprintf(`{"projects":{%q:{"hasTrustDialogAccepted":true}}}`, m.path("work", demo)), 0o600)
	m.write("config/agentbus/projects/"+p+".toml", fmt.Sprintf("working_dir = %q\n", repo), 0o600)
}

func (m *Machine) path(rel ...string) string {
	return filepath.Join(append([]string{m.root}, rel...)...)
}

// state is a path of p's folder, §5's <state>/agentbus/<p>/.
func (m *Machine) state(p string, rel ...string) string {
	return m.path(append([]string{"state/agentbus", p}, rel...)...)
}

func (m *Machine) write(rel, body string, mode os.FileMode) {
	m.w.t.Helper()
	p := m.path(rel)
	if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
		m.w.t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(body), mode); err != nil {
		m.w.t.Fatal(err)
	}
}

func (m *Machine) read(path string) string {
	b, _ := os.ReadFile(path)
	return string(b)
}

func (m *Machine) sh(argv ...string) string {
	m.w.t.Helper()
	c := exec.Command(argv[0], argv[1:]...)
	c.Env = append(os.Environ(), "GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_SYSTEM=/dev/null")
	out, err := c.CombinedOutput()
	if err != nil {
		m.w.t.Fatalf("setup: %s: %v\n%s", strings.Join(argv, " "), err, out)
	}
	return string(out)
}

func (m *Machine) git(p string, args ...string) string {
	m.w.t.Helper()
	return m.sh(append([]string{"git", "-C", m.path("work", p), "-c", "user.name=t", "-c", "user.email=t@t"}, args...)...)
}

// At is a shell of the person's on m, with b as its broker and p its project.
type Shell struct {
	m *Machine
	b *Broker
	p string
}

func (m *Machine) At(b *Broker) Shell { return Shell{m, b, demo} }

func (s Shell) For(p string) Shell { s.p = p; return s }

// base is the environment every program of a machine has; a unit started at
// login has no more.
func (m *Machine) base() []string {
	return []string{"HOME=" + m.path("home"), "XDG_RUNTIME_DIR=" + m.path("run"), "CODEX_HOME=" + m.path("codex"), "CLAUDE_CONFIG_DIR=" + m.path("claude"),
		"PATH=" + m.path("bin") + string(os.PathListSeparator) + built.tools, "LANG=C.UTF-8", "TERM=xterm-256color"}
}

func (s Shell) env(as string) []string {
	return append(s.m.base(), "XDG_CONFIG_HOME="+s.m.path("config"), "XDG_STATE_HOME="+s.m.path("state"),
		"XDG_CACHE_HOME="+s.m.path("cache"), "XDG_DATA_HOME="+s.m.path("data"), "REDIS_URL="+s.b.URL,
		config.EnvName("broker.acl")+"=off", config.EnvName("broker.new_projects")+"=redis", "AGENT_BUS_NO_UPDATE_CHECK=1", "AGENTBUS_REPO="+s.m.path("checkout"),
		"AGENTBUS_BIN="+s.m.path("checkout/agentbus"), as)
}

// Result is one finished command.
type Result struct {
	Args string
	Code int
	Out  string // stdout and stderr
}

func (r Result) String() string { return fmt.Sprintf("%s: exit %d\n%s", r.Args, r.Code, r.Out) }

// commandLimit bounds every command; one killed here reads exit -1.
const commandLimit = 60 * time.Second

// command is a program of the machine, not started.
func (s Shell) command(ctx context.Context, as, stdin string, argv ...string) *exec.Cmd {
	c := exec.CommandContext(ctx, argv[0], argv[1:]...)
	c.Dir, c.Env = s.m.path("work", demo), s.env(as)
	c.WaitDelay = time.Second // a detached supervisor may hold the output open
	c.Stdin = strings.NewReader(stdin)
	return c
}

func (s Shell) exec(as, stdin string, argv ...string) Result {
	ctx, cancel := context.WithTimeout(context.Background(), commandLimit)
	defer cancel()
	out, err := s.command(ctx, as, stdin, argv...).CombinedOutput()
	return result(argv, out, err)
}

func result(argv []string, out []byte, err error) Result {
	r := Result{Args: filepath.Base(argv[0]) + " " + strings.Join(argv[1:], " "), Out: string(out)}
	var ee *exec.ExitError
	switch {
	case errors.As(err, &ee):
		r.Code = ee.ExitCode()
	case err != nil && !errors.Is(err, exec.ErrWaitDelay):
		r.Code, r.Out = -1, r.Out+err.Error()
	}
	return r
}

const asPerson = "AGENT_BUS_HUMAN=" + person

func (s Shell) agentbus(args ...string) []string {
	return append([]string{s.m.path("checkout/agentbus")}, args...)
}

// Run is agentbus --project <p> <args> by the person.
func (s Shell) Run(args ...string) Result { return s.Type("", args...) }

// Type is Run with text typed at its questions.
func (s Shell) Type(stdin string, args ...string) Result {
	return s.exec(asPerson, stdin, s.agentbus(append([]string{"--project", s.p}, args...)...)...)
}

// upArgv starts the project with its dispatcher alone.
func (s Shell) upArgv(more ...string) []string {
	return s.agentbus(append([]string{"up", s.p, s.m.path("work", s.p), "--yes", "--no-missions"}, more...)...)
}

// Up is run once more when the broker did not answer its one ping of 2 s before
// it marks the services: a limit of before L1 (waitBroker, cmd/agentbus/up.go),
// missed about once in some hundred ups on a loaded machine. Nothing else is.
func (s Shell) Up(more ...string) Result {
	r := s.exec(asPerson, "", s.upArgv(more...)...)
	if r.Code != 0 && strings.Contains(r.Out, ":services: the broker did not answer: context deadline exceeded") {
		s.m.w.t.Logf("up is run again: %s", r)
		r = s.exec(asPerson, "", s.upArgv(more...)...)
	}
	return r
}

func (s Shell) Down() Result { return s.exec(asPerson, "", s.agentbus("down", s.p)...) }

// deleteArgv is today's delete, busmon's, its question answered.
func (s Shell) deleteArgv() []string {
	return []string{s.m.path("checkout/busmon"), "--delete", s.p, "--yes"}
}

func (s Shell) Delete() Result { return s.exec(asPerson, "", s.deleteArgv()...) }

// Must fails the test unless r succeeded.
func (w *World) Must(r Result) Result {
	w.t.Helper()
	if r.Code != 0 {
		w.t.Fatalf("setup: %s", r)
	}
	return r
}

// Refused fails the test unless r ended with an error that says each of want.
func (w *World) Refused(r Result, want ...string) {
	w.t.Helper()
	if r.Code <= 0 {
		w.t.Errorf("not refused: %s", r)
		return
	}
	w.says(r.String(), want...)
}

func (w *World) says(text string, want ...string) {
	w.t.Helper()
	for _, x := range want {
		if !regexp.MustCompile(`(?is)` + x).MatchString(text) {
			w.t.Errorf("%q is not said in:\n%s", x, text)
		}
	}
}

// Live is a life that the shell's machine serves: up, one message in its
// archive.
func (s Shell) Live(message string) (id string) {
	s.m.w.t.Helper()
	s.m.w.Must(s.Up())
	id, _ = s.b.Life(s.p)
	s.Say(message)
	return id
}

// Say sends message and waits until the archive of the life has it. A dispatcher
// archives when it starts, then once a minute: it is started again.
func (s Shell) Say(message string) {
	s.m.w.t.Helper()
	s.m.w.Must(s.Run("cmd", "master", message))
	s.m.w.Must(s.Run("service", "restart", "dispatch"))
	dir := s.m.state(s.p, "history", s.b.ID(s.p))
	s.m.w.Until(waitLong, message+" is archived in "+dir, func() bool { return holds(dir, message) })
}

// holds says that a file below dir has text.
func holds(dir, text string) bool {
	found := false
	_ = filepath.WalkDir(dir, func(p string, e fs.DirEntry, err error) error {
		if err == nil && e.Type().IsRegular() && !found {
			b, _ := os.ReadFile(p)
			found = bytes.Contains(b, []byte(text))
		}
		return nil
	})
	return found
}

// Where are the files of m that have text, but for the repositories, the
// installed programs and the backups.
func (m *Machine) Where(text string) []string {
	var out []string
	for _, d := range []string{"state", "config", "cache", "codex", "run"} {
		_ = filepath.WalkDir(m.path(d), func(p string, e fs.DirEntry, err error) error {
			if err == nil && e.Type().IsRegular() {
				if b, _ := os.ReadFile(p); bytes.Contains(b, []byte(text)) {
					rel, _ := filepath.Rel(m.root, p)
					out = append(out, rel)
				}
			}
			return nil
		})
	}
	return out
}

// Files are m's files and what each holds. Locks, caches of other programs and
// what the start and the stop of a service write are not told.
func (m *Machine) Files() map[string]string {
	out := map[string]string{}
	for _, d := range []string{"state", "config", "cache", "codex"} {
		_ = filepath.WalkDir(m.path(d), func(p string, e fs.DirEntry, err error) error {
			rel, _ := filepath.Rel(m.root, p)
			if err != nil || !e.Type().IsRegular() || volatile.MatchString(rel) {
				return nil
			}
			b, _ := os.ReadFile(p)
			out[rel] = string(b)
			return nil
		})
	}
	return out
}

var volatile = regexp.MustCompile(`\.lock$|^config/go/|^cache/agentbus/[^/]*\.json$|\.(log|restarts)$|/marks-[a-z]+$`)

// Seen is everything a command could have changed.
type Seen struct {
	keys  map[*Broker]map[string]string
	files map[*Machine]map[string]string
}

func (w *World) See(p string) Seen {
	w.t.Helper()
	s := Seen{map[*Broker]map[string]string{}, map[*Machine]map[string]string{}}
	for _, b := range w.brokers {
		s.keys[b] = b.Keys(p)
	}
	for _, m := range w.machines {
		s.files[m] = m.Files()
	}
	return s
}

// Unchanged fails the test unless p's keys and every file are as they were.
func (w *World) Unchanged(before Seen, p, after string) {
	w.t.Helper()
	now := w.See(p)
	for b := range before.keys {
		w.same(after+": the broker "+b.Name, before.keys[b], now.keys[b])
	}
	for m := range before.files {
		w.same(after+": the machine "+m.name, before.files[m], now.files[m])
	}
}

func (w *World) same(where string, before, now map[string]string) {
	w.t.Helper()
	for _, k := range slices.Sorted(maps.Keys(before)) {
		if v, ok := now[k]; !ok {
			w.t.Errorf("%s: %s is gone", where, k)
		} else if v != before[k] {
			w.t.Errorf("%s: %s changed", where, k)
		}
	}
	for _, k := range slices.Sorted(maps.Keys(now)) {
		if _, ok := before[k]; !ok {
			w.t.Errorf("%s: %s is new", where, k)
		}
	}
}

// Mark is what m's mark for p holds, "" with none (§2.3).
func (m *Machine) Mark(p string) string { return m.read(m.state(p, "life")) }

// Marked fails the test unless m's mark for p names the life p has on b, in the
// copy it has there.
func (m *Machine) Marked(p string, b *Broker) {
	m.w.t.Helper()
	id, copy := b.Life(p)
	if mark := m.Mark(p); !strings.Contains(mark, id) || !strings.Contains(mark, copy) {
		m.w.t.Errorf("%s: the mark of %s is %q: want the id %s and the copy %s", m.name, p, mark, id, copy)
	} else if strings.Count(mark, copy) > 1 {
		m.w.t.Errorf("%s: the mark of %s has its own copy among the earlier ones: %s", m.name, p, mark)
	}
}

// Unmark makes m a machine of before the mark.
func (m *Machine) Unmark(p string) {
	m.w.t.Helper()
	if err := os.RemoveAll(m.state(p, "life")); err != nil {
		m.w.t.Fatal(err)
	}
}

// Service is one service started as at login, by its unit's own line.
type Service struct {
	m    *Machine
	p    string
	kind string
	cmd  *exec.Cmd
	out  bytes.Buffer
	done chan struct{}
}

// Login starts p's service as the person's login does: the broker, the
// repository, all it knows is what the last up wrote.
func (m *Machine) Login(p, kind string) *Service {
	m.w.t.Helper()
	argv := []string{"--project", p, "service", "run", kind, "--env", m.path("config/agentbus/services", p+".env"), "--stderr"}
	if kind == "missions" {
		argv = append(argv, "--repo", m.path("work", p))
	}
	s := &Service{m: m, p: p, kind: kind, cmd: exec.Command(m.path("checkout/agentbus"), argv...), done: make(chan struct{})}
	s.cmd.Dir, s.cmd.Env = m.path("work", p), m.base()
	s.cmd.Stdout, s.cmd.Stderr = &s.out, &s.out
	if err := s.cmd.Start(); err != nil {
		m.w.t.Fatal(err)
	}
	go func() { _ = s.cmd.Wait(); close(s.done) }()
	return s
}

// Stopped fails the test unless the service ended by itself, for good (exit 0:
// no manager starts it again), and said each of want.
func (s *Service) Stopped(want ...string) {
	s.m.w.t.Helper()
	select {
	case <-s.done:
	case <-time.After(20 * time.Second):
		s.m.w.t.Errorf("%s: %s still runs: it was to stop", s.m.name, s.kind)
		s.Stop()
		return
	}
	if c := s.cmd.ProcessState.ExitCode(); c != 0 {
		s.m.w.t.Errorf("%s: %s ended with %d: a manager would start it again", s.m.name, s.kind, c)
	}
	s.m.w.says(s.out.String()+s.m.read(s.m.state(s.p, s.kind+".log")), want...)
}

// Serves waits until the service's own record is on b, then stops it.
func (s *Service) Serves(b *Broker) {
	s.m.w.t.Helper()
	s.m.w.Until(20*time.Second, s.m.name+": "+s.kind+" serves", func() bool {
		select {
		case <-s.done:
			s.m.w.t.Fatalf("%s: %s ended: %s", s.m.name, s.kind, s.out.String())
		default:
		}
		return s.serving(b)
	})
	s.Stop()
}

// Marks waits until the service, which claims the id itself, has marked the
// machine with it, then stops it.
func (s *Service) Marks(b *Broker) {
	s.m.w.t.Helper()
	s.m.w.Until(waitLong, s.m.name+": "+s.kind+" marks", func() bool {
		id, mark := b.ID(s.p), s.m.Mark(s.p)
		return id != "" && strings.Contains(mark, id) && strings.Contains(mark, b.Copy(s.p))
	})
	s.Stop()
}

// waitLong bounds a wait for a service.
const waitLong = 30 * time.Second

func (s *Service) pid() string { return strconv.Itoa(s.cmd.Process.Pid) }

// serving says that the service's own record is on b.
func (s *Service) serving(b *Broker) bool {
	_, recs, err := b.Bus(s.p).ServiceStates(context.Background())
	return err == nil && recs[s.kind].PID == s.cmd.Process.Pid && recs[s.kind].State != "starting"
}

func (s *Service) Stop() {
	_ = s.cmd.Process.Signal(syscall.SIGTERM)
	select {
	case <-s.done:
	case <-time.After(15 * time.Second):
		_ = s.cmd.Process.Kill()
		<-s.done
	}
}

// Backup is p's backup, taken now.
func (s Shell) Backup() string {
	s.m.w.t.Helper()
	dir := s.m.path("data/agentbus/backups")
	before, _ := filepath.Glob(dir + "/*.zst")
	r := s.exec(asPerson, "", s.agentbus("backup", "--project", s.p)...)
	if strings.Contains(r.Out, "already exists (no archive written)") { // named by its second, and the dispatcher makes some
		time.Sleep(1100 * time.Millisecond)
		before, _ = filepath.Glob(dir + "/*.zst")
		r = s.exec(asPerson, "", s.agentbus("backup", "--project", s.p)...)
	}
	s.m.w.Must(r)
	after, _ := filepath.Glob(dir + "/*.zst")
	for _, a := range after {
		if !slices.Contains(before, a) {
			return a
		}
	}
	s.m.w.t.Fatalf("setup: no new backup in %s", dir)
	return ""
}

func (s Shell) restoreArgv(archive string, more ...string) []string {
	return s.agentbus(append([]string{"restore", archive, "--project", s.p}, more...)...)
}

func (s Shell) Restore(archive string, more ...string) Result {
	return s.exec(asPerson, "", s.restoreArgv(archive, more...)...)
}
