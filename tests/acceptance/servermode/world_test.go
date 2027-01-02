package servermode

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/netbja/agent-bus-monitor/broker"
	"github.com/netbja/agent-bus-monitor/broker/wire"
)

const (
	project = "demo"
	etc     = "/etc/agentbus"
	data    = "/var/lib/agentbus"
	socket  = "/run/agentbus/broker.sock"

	busGroup = 990 // agentbus, the group that opens the socket, in both modes

	insideEnv = "SERVERMODE_INSIDE" // the built agentbus, in the child that has the namespaces
	askEnv    = "SERVERMODE_ASK"    // this binary is the client of a socket
)

// account is who a process runs as. The numbers are this world's alone.
type account struct {
	name     string
	uid, gid int
	groups   []int
	home     string
}

var (
	root   = account{name: "root", home: "/root"}
	keeper = account{name: "agentbus", uid: 990, gid: 990, home: data}
	team   = account{name: "agentbus-team", uid: 988, gid: 988, groups: []int{990}, home: "/var/lib/agentbus-team"}
	ann    = account{name: "ann", uid: 1001, gid: 1001, groups: []int{990, 989}, home: "/home/ann"}
	// bob is known by LDAP: neither /etc/passwd nor /etc/group has heard of him.
	bob = account{name: "bob", uid: 20002, gid: 20002, groups: []int{990, 989}, home: "/home/bob"}
	// cat is in the groups and not in the list of people: the sockets open, nothing else.
	cat = account{name: "cat", uid: 1003, gid: 1003, groups: []int{990, 989}, home: "/home/cat"}
	eve = account{name: "eve", uid: 1004, gid: 1004, home: "/home/eve"} // a stranger
)

func TestMain(m *testing.M) {
	if os.Getenv(askEnv) != "" {
		ask(os.Getenv(askEnv))
		return
	}
	os.Exit(m.Run())
}

func repoRoot(t testing.TB) string {
	t.Helper()
	_, f, _, _ := runtime.Caller(0)
	return filepath.Join(filepath.Dir(f), "..", "..", "..")
}

// World is a machine of its own: its accounts, its /etc, /run, /var/lib and /home,
// and the processes started in it, which end with the test.
type World struct {
	t    *testing.T
	mode string // "simple", "secure", "" for classic
	// keeper is who runs the broker: agentbus in secure, the team in simple, where no
	// account agentbus exists (spec §4).
	keeper account
}

// inWorld runs f in a child of this test that has its own mounts, processes and control
// groups. Its processes see nobody above the child, whatever starts the tests: an agent,
// sshd. Nor do they see in which control group that is: an agent's, or that of
// agentbus run --cap, tells the broker that an agent asks.
func inWorld(t *testing.T, f func(t *testing.T)) {
	t.Helper()
	if os.Getenv(insideEnv) != "" {
		f(t)
		return
	}
	if runtime.GOOS != "linux" || os.Getuid() != 0 {
		if set, all := required(t); all || len(set) > 0 {
			t.Fatal("these tests need root on Linux: they run as several accounts")
		}
		t.Skip("needs root on Linux: it runs as several accounts")
	}
	bin := filepath.Join(t.TempDir(), "agentbus")
	c := exec.Command("go", "build", "-o", bin, "./cmd/agentbus")
	c.Dir = repoRoot(t)
	if out, err := c.CombinedOutput(); err != nil {
		t.Fatalf("build agentbus: %v\n%s", err, out)
	}
	c = exec.Command("/proc/self/exe", "-test.run", "^"+regexp.QuoteMeta(t.Name())+"$", "-test.v", "-test.timeout", "8m")
	c.Env = append(os.Environ(), insideEnv+"="+bin)
	namespaces(c)
	out, err := c.CombinedOutput()
	t.Logf("in its own namespaces:\n%s", out)
	if err != nil {
		t.Fatalf("%v", err)
	}
	if !bytes.Contains(out, []byte("--- PASS: "+t.Name())) {
		t.Fatal("the child ran nothing")
	}
}

func (w *World) must(err error) {
	w.t.Helper()
	if err != nil {
		w.t.Fatal(err)
	}
}

func (w *World) write(path, text string, mode os.FileMode) {
	w.t.Helper()
	w.must(os.MkdirAll(filepath.Dir(path), 0o755))
	w.must(os.WriteFile(path, []byte(text), mode))
	w.must(os.Chmod(path, mode))
}

func copyTo(from, to string) error {
	in, err := os.Open(from)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.OpenFile(to, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o755)
	if err != nil {
		return err
	}
	if _, err = io.Copy(out, in); err == nil {
		err = out.Close()
	}
	return err
}

// newWorld is the machine as `server install` leaves it in mode (spec §4), made by
// hand: the install is step S2's. With "" it has the accounts and nothing else.
func newWorld(t *testing.T, mode string) *World {
	t.Helper()
	w := &World{t: t, mode: mode, keeper: keeper}
	if mode == "simple" {
		w.keeper = team
	}
	mounts(t)
	// HOME is not the home of the account: agentbus keeps a test, which it knows by its
	// ancestors, off the broker of that one (internal/livebroker).
	passwd := "root:x:0:0::/root:/bin/sh\n"
	for _, a := range []account{keeper, team, ann, cat, eve} {
		if a.name == keeper.name && mode != "secure" {
			continue
		}
		passwd += fmt.Sprintf("%s:x:%d:%d::/home/live/%s:/bin/sh\n", a.name, a.uid, a.gid, a.name)
	}
	w.write("/etc/passwd", passwd, 0o644)
	w.write("/etc/group", "root:x:0:\nagentbus:x:990:agentbus-team,ann,cat\nagentbus-people:x:989:ann,cat\nagentbus-team:x:988:\nann:x:1001:\ncat:x:1003:\neve:x:1004:\n", 0o644)
	w.must(copyTo(os.Getenv(insideEnv), "/usr/local/bin/agentbus"))
	w.must(copyTo("/proc/self/exe", "/usr/local/bin/agentbus-ask"))
	for _, a := range []account{ann, bob, cat, eve} {
		w.must(os.MkdirAll(a.home, 0o700))
		w.must(os.Chown(a.home, a.uid, a.gid))
	}
	if mode == "" {
		return w
	}
	w.write(etc+"/config.toml", fmt.Sprintf("[server]\nmode = %q\nsocket = %q\nkeeper_uid = %d\nteam_uid = %d\n", mode, socket, w.keeper.uid, team.uid), 0o644)
	w.people(ann, bob)
	for dir, d := range map[string]struct {
		uid, gid int
		mode     os.FileMode
	}{data: {w.keeper.uid, w.keeper.gid, 0o700}, team.home: {team.uid, team.gid, 0o700}, filepath.Dir(socket): {w.keeper.uid, busGroup, 0o750}} {
		w.must(os.MkdirAll(dir, 0o700))
		w.must(os.Chown(dir, d.uid, d.gid))
		w.must(os.Chmod(dir, d.mode))
	}
	return w
}

// people writes who is a person, as `server people` does: in the place of the file.
func (w *World) people(as ...account) {
	w.t.Helper()
	var b strings.Builder
	for _, a := range as {
		fmt.Fprintf(&b, "%d %s\n", a.uid, a.name)
	}
	w.write(etc+"/people.new", b.String(), 0o644)
	w.must(os.Rename(etc+"/people.new", etc+"/people"))
}

// as is a command of a, with a's groups and nothing of this process's environment.
func (w *World) as(a account, argv ...string) *exec.Cmd {
	c := exec.Command(argv[0], argv[1:]...)
	c.Dir = "/"
	// AGENTBUS_TEST_LIVE_BROKER says that no home here is the live one of this account.
	c.Env = []string{"HOME=" + a.home, "USER=" + a.name, "PATH=/usr/local/bin:/usr/bin:/bin", "TERM=dumb", `AGENTBUS_TEST_LIVE_BROKER=["/nowhere"]`}
	if a.name == team.name || a.name == keeper.name {
		c.Env = append(c.Env, "AGENT_BUS_AGENT=coder")
	} else {
		c.Env = append(c.Env, "AGENT_BUS_HUMAN="+a.name)
	}
	groups := []uint32{}
	for _, g := range a.groups {
		groups = append(groups, uint32(g))
	}
	c.SysProcAttr = &syscall.SysProcAttr{Credential: &syscall.Credential{Uid: uint32(a.uid), Gid: uint32(a.gid), Groups: groups}}
	return c
}

// run is a command of a that ends: what it said, and its error.
func (w *World) run(a account, argv ...string) (string, error) {
	c := w.as(a, argv...)
	out, err := c.CombinedOutput()
	return string(out), err
}

// running is a process that serves until it is stopped.
type running struct {
	w   *World
	cmd *exec.Cmd
	log string
	end chan error
}

func (w *World) start(name string, c *exec.Cmd) *running {
	w.t.Helper()
	r := &running{w: w, cmd: c, log: filepath.Join(w.t.TempDir(), name), end: make(chan error, 1)}
	f, err := os.Create(r.log)
	w.must(err)
	defer f.Close()
	c.Stdout, c.Stderr = f, f
	w.must(c.Start())
	go func() { r.end <- c.Wait() }()
	w.t.Cleanup(r.stop)
	return r
}

func (r *running) said() string { b, _ := os.ReadFile(r.log); return string(b) }

func (r *running) stop() {
	_ = r.cmd.Process.Signal(syscall.SIGTERM)
	select {
	case err := <-r.end:
		r.end <- err
	case <-time.After(20 * time.Second):
		_ = r.cmd.Process.Kill()
		r.w.t.Errorf("%v did not end on SIGTERM:\n%s", r.cmd.Args, r.said())
	}
}

// broker starts the keeper as its unit does (spec §5) and waits for its socket.
func (w *World) broker() *running {
	w.t.Helper()
	c := w.as(w.keeper, "/usr/local/bin/agentbus", "broker", "run")
	c.SysProcAttr.Credential.Gid = busGroup // the unit's Group=: the socket's
	r := w.start("broker.log", c)
	w.until(10*time.Second, func() string {
		select {
		case err := <-r.end:
			r.end <- err
			w.t.Fatalf("the broker ended: %v\n%s", err, r.said())
		default:
		}
		k := w.asker(ann)
		defer k.close()
		if k.refused != "" {
			return "no answer at " + socket + ": " + k.refused + "\n" + r.said()
		}
		return ""
	})
	return r
}

// until waits for f to say nothing more.
func (w *World) until(most time.Duration, f func() string) {
	w.t.Helper()
	end := time.Now().Add(most)
	for {
		why := f()
		if why == "" {
			return
		}
		if time.Now().After(end) {
			w.t.Fatalf("after %v: %s", most, why)
		}
		time.Sleep(50 * time.Millisecond)
	}
}

// asker is a process of an account that holds one connection to the bus and sends
// what it is given, byte for byte: no rule of the command line stands in its way.
type asker struct {
	w       *World
	cmd     *exec.Cmd
	in      io.WriteCloser
	out     *bufio.Reader
	refused string // why it could not connect
	raw     []byte // the last answer, as it came
}

func (w *World) asker(a account) *asker {
	return w.askerBy(w.as(a, "/usr/local/bin/agentbus-ask"), socket)
}

// askerBy is an asker started by c, which ends up running this binary.
func (w *World) askerBy(c *exec.Cmd, at string) *asker {
	w.t.Helper()
	c.Env = append(c.Env, askEnv+"="+at)
	k := &asker{w: w, cmd: c}
	var err error
	k.in, err = c.StdinPipe()
	w.must(err)
	out, err := c.StdoutPipe()
	w.must(err)
	c.Stderr = os.Stderr
	w.must(c.Start())
	w.t.Cleanup(k.close)
	k.out = bufio.NewReaderSize(out, 1<<20)
	first, err := k.out.ReadString('\n')
	if err != nil {
		w.t.Fatalf("%v said nothing: %v", c.Args, err)
	}
	if first = strings.TrimSpace(first); first != "connected" {
		k.refused = first
	}
	return k
}

func (k *asker) close() {
	if k.in != nil {
		k.in.Close()
		_ = k.cmd.Wait()
		k.in = nil
	}
}

// do sends one request and gives its answer. A connection ended instead is an error
// of the kind "gone".
func (k *asker) do(r wire.Request) wire.Answer {
	k.w.t.Helper()
	gone := func(text string) wire.Answer { return wire.Answer{Error: &wire.Error{Kind: "gone", Text: text}} }
	if k.refused != "" {
		return gone(k.refused)
	}
	line, err := r.Line()
	k.w.must(err)
	if _, err := k.in.Write(line); err != nil {
		return gone(err.Error())
	}
	return k.next()
}

// next is the next answer, for a request that has several.
func (k *asker) next() wire.Answer {
	k.w.t.Helper()
	gone := func(text string) wire.Answer { return wire.Answer{Error: &wire.Error{Kind: "gone", Text: text}} }
	raw, err := k.out.ReadBytes('\n')
	if err != nil {
		return gone(err.Error())
	}
	k.raw = raw
	if bytes.HasPrefix(raw, []byte("gone")) {
		return gone(string(raw))
	}
	var a wire.Answer
	if err := json.Unmarshal(raw, &a); err != nil {
		k.w.t.Fatalf("%q: %v", raw, err)
	}
	return a
}

// hello binds the connection to p, "" for none.
func (k *asker) hello(p string) wire.Answer {
	k.w.t.Helper()
	return k.do(wire.Request{Op: wire.OpHello, Hello: &wire.Greeting{Protocol: broker.Protocol, Project: p, Build: "acceptance"}})
}

// open is a's connection to p, which must be given.
func (w *World) open(a account, p string) *asker {
	w.t.Helper()
	k := w.asker(a)
	if e := k.hello(p).Error; e != nil {
		w.t.Fatalf("%s says hello for %q: %s %s", a.name, p, e.Kind, e.Text)
	}
	return k
}

// create makes the project, as ann.
func (w *World) create(p string) {
	w.t.Helper()
	k := w.open(ann, "")
	defer k.close()
	if e := k.do(wire.Request{Op: wire.OpCreate, Create: &wire.Create{Project: p}}).Error; e != nil {
		w.t.Fatalf("create %s: %s %s", p, e.Kind, e.Text)
	}
}

func apply(ws ...broker.Write) wire.Request {
	return wire.Request{Op: wire.OpApply, Apply: &broker.Change{Writes: ws}}
}

func set(k broker.Key, v string) broker.Write { return broker.Set(k, broker.T(v), 0) }

func get(rs ...broker.Read) wire.Request { return wire.Request{Op: wire.OpGet, Get: rs} }

// ask is the client's side: the socket's lines to stdout, stdin's lines to it.
func ask(at string) {
	c, err := net.DialTimeout("unix", at, 5*time.Second)
	if err != nil {
		if errors.Is(err, os.ErrPermission) {
			fmt.Println("permission denied")
			return
		}
		fmt.Println("cannot connect:", err)
		return
	}
	fmt.Println("connected")
	go func() {
		_, _ = io.Copy(c, os.Stdin)
		os.Exit(0)
	}()
	_, err = io.Copy(os.Stdout, c)
	fmt.Println("gone", err)
	_, _ = io.Copy(io.Discard, os.Stdin)
}
