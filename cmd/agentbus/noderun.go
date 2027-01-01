package main

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/netbja/agent-bus-monitor/buildinfo"
	"github.com/netbja/agent-bus-monitor/config"
	"github.com/netbja/agent-bus-monitor/internal/caprun"
	"github.com/netbja/agent-bus-monitor/internal/hostsize"
	"github.com/netbja/agent-bus-monitor/internal/noderun"
	"github.com/netbja/agent-bus-monitor/internal/runslot"
	"github.com/netbja/agent-bus-monitor/notify"
)

// agentbus run --cap --on <node> and its other end, agentbus node serve
// (remote-nodes §4, step R1).

// takeOn removes --on <node> from the flags before "--". A --on without its
// node is left for capLimits to refuse.
func takeOn(args []string) (rest []string, node string, found bool) {
	for i, a := range args {
		if a == "--" {
			break
		}
		if a == "--on" && i+1 < len(args) && args[i+1] != "--" {
			return slices.Concat(args[:i], args[i+2:]), args[i+1], true
		}
	}
	return args, "", false
}

// runEnv are the variables a node is given: what changes a build or a text,
// never an agentbus variable, a path or a token.
var runEnv = []string{"LANG", "GOFLAGS", "CGO_ENABLED", "AGENTBUS_RELEASE_GATE"}

// remoteRun is a capped command that a node may run. limits is this machine's
// reading of the flags in args.
type remoteRun struct {
	args, argv     []string
	limits         caprun.Limits
	testBroker     bool
	getenv         func(string) string
	stdout, stderr io.Writer
}

func (c remoteRun) say(format string, v ...any) {
	fmt.Fprintf(c.stderr, "agentbus run: "+format+"\n", v...)
}

// on runs the command on the node called name, --on's.
func (c remoteRun) on(name string) int {
	r := config.Machine(c.getenv)
	n, err := nodeNamed(r, name)
	if err != nil {
		c.say("%v", err)
		return 2
	}
	d, a, err := c.ask(r)
	if err != nil {
		c.say("%v", err)
		return 2
	}
	d.Node = n
	a.Slots = n.Slots
	return noderun.Run(context.Background(), d, a)
}

// nodeNamed is the person's node name, or why there is none.
func nodeNamed(r config.Resolver, name string) (noderun.Node, error) {
	nodes := nodesOf(r)
	var names []string
	for _, n := range nodes {
		if n.Name == name {
			return n, nil
		}
		names = append(names, n.Name)
	}
	known := "none is configured"
	if len(names) > 0 {
		known = "known: " + strings.Join(names, ", ")
	}
	why := fmt.Sprintf("no node %q (%s): the person adds one with agentbus node add", name, known)
	for _, w := range r.Warnings() {
		if strings.HasPrefix(w.Key, "nodes.") {
			why += "\n" + w.String()
		}
	}
	return noderun.Node{}, errors.New(why)
}

func nodesOf(r config.Resolver) []noderun.Node {
	var out []noderun.Node
	for _, n := range r.Nodes() {
		out = append(out, noderun.Node{Name: n.Name, SSH: n.SSH, Dir: n.Dir, Slots: n.Slots})
	}
	return out
}

// nodeDeps are a link's surroundings; the node is the caller's to set.
func nodeDeps(getenv func(string) string, stdout, stderr io.Writer) noderun.Deps {
	d := noderun.Deps{Build: buildinfo.ID(), HostID: hostID(getenv), Stdout: stdout, Stderr: stderr}
	if dir := notify.StateDir(getenv); dir != "" {
		d.Control = filepath.Join(dir, "ssh")
	}
	return d
}

// ask is the command as a node is asked to run it: a cap that the person or a
// flag set goes with it, one that auto computed for this machine does not.
func (c remoteRun) ask(r config.Resolver) (noderun.Deps, noderun.Ask, error) {
	l := c.limits
	a := noderun.Ask{Argv: c.argv, TestBroker: c.testBroker, Env: map[string]string{}}
	flags := c.args[:slices.Index(c.args, "--")]
	switch {
	case l.Asked > 0: // lowered for this machine, not for the node
		a.Mem = l.AskedText
	case l.Mem > 0 && (l.Soft == 0 || slices.Contains(flags, "--mem")):
		a.Mem = strconv.FormatInt(l.Mem, 10)
	}
	if l.Time > 0 {
		a.Time = l.Time.String()
	}
	if slices.Contains(flags, "--cpu") || r.Int("limits.command_cpu") > 0 {
		a.CPU = l.CPU
	}
	names := append(strings.Split(r.String("run.env"), ","), runEnv...)
	for _, kv := range os.Environ() {
		if k, v, _ := strings.Cut(kv, "="); slices.Contains(names, k) || strings.HasPrefix(k, "LC_") {
			a.Env[k] = v
		}
	}
	d := nodeDeps(c.getenv, c.stdout, c.stderr)
	var err error
	d.Dir, err = os.Getwd()
	return d, a, err
}

// askAgainAfter is how long a node that did not answer is left alone.
const askAgainAfter = time.Minute

// place decides where a command without --on runs (remote-nodes §4.1,
// run.place). done says that a node ran it, or may have; else it runs here,
// with the slot that here then holds if one was free. placed says that
// run.place had a say, so that the end of the run tells where it was. Only
// what surely did not run on a node runs here.
func (c remoteRun) place(here *cappedRun) (code int, placed, done bool) {
	r := config.Machine(c.getenv)
	where, nodes := r.String("run.place"), nodesOf(r)
	if where == "local" || len(nodes) == 0 || c.getenv(runslot.Env) != "" { // a run inside a run stays in it
		return 0, false, false
	}
	if where == "auto" {
		if slot, err := takeRunSlot(context.Background(), c.getenv, 0, c.stderr); err == nil {
			here.slot = &slot
			return 0, true, false
		}
	}
	down := downNodes{notify.StateDir(c.getenv)}
	nodes = slices.DeleteFunc(nodes, func(n noderun.Node) bool { return down.since(n.Name) < askAgainAfter })
	if len(nodes) == 0 {
		return 0, true, false
	}
	d, a, err := c.ask(r)
	if err != nil {
		c.say("%v", err)
		return 0, true, false
	}
	link, n, left := noderun.Pick(context.Background(), d, nodes, r.Bool("run.any_platform"))
	for _, l := range left {
		if l.Down {
			down.mark(l.Node.Name, l.Why)
			c.say("%s left out for %s: %s", l.Node.Name, askAgainAfter, strings.TrimPrefix(l.Why, l.Node.Name+": "))
		}
	}
	if link == nil {
		return 0, true, false
	}
	down.clear(n.Name)
	d.Node, d.Link = n, link
	a.Slots, a.NoWait = n.Slots, true // a slot taken meanwhile: here, not a wait there
	code, why := noderun.Try(context.Background(), d, a)
	if why == "" {
		return code, true, true
	}
	c.say("not run there, so here: %s", why)
	return 0, true, false
}

// downNodes are the nodes that did not answer, a file each.
type downNodes struct{ state string }

func (d downNodes) path(name string) string { return filepath.Join(d.state, "nodes", name+".down") }

// since is how long ago name did not answer; a very long time if it did.
func (d downNodes) since(name string) time.Duration {
	st, err := os.Stat(d.path(name))
	if d.state == "" || err != nil {
		return 1<<63 - 1
	}
	return max(0, time.Since(st.ModTime()))
}

func (d downNodes) mark(name, why string) {
	if d.state != "" && os.MkdirAll(filepath.Dir(d.path(name)), 0o700) == nil {
		_ = os.WriteFile(d.path(name), []byte(why+"\n"), 0o600)
	}
}

func (d downNodes) clear(name string) {
	if d.state != "" {
		_ = os.Remove(d.path(name))
	}
}

// hostID tells this host's copies from another's on a node they share: a
// random name made once, else what the system gives.
func hostID(getenv func(string) string) string {
	if dir := notify.StateDir(getenv); dir != "" {
		path := filepath.Join(dir, "node-host-id")
		read := func() string { b, _ := os.ReadFile(path); return strings.TrimSpace(string(b)) }
		if id := read(); id != "" {
			return id
		}
		b := make([]byte, 16)
		_, _ = rand.Read(b)
		id := hex.EncodeToString(b)
		tmp := path + "." + id
		if os.MkdirAll(dir, 0o700) == nil && os.WriteFile(tmp, []byte(id+"\n"), 0o600) == nil {
			_ = os.Link(tmp, path) // whole or not at all; another's stays
			_ = os.Remove(tmp)
			if id := read(); id != "" {
				return id
			}
		}
	}
	h, _ := os.Hostname()
	return h + ":" + strconv.Itoa(os.Getuid())
}

// runServe is agentbus node serve.
func runServe(getenv func(string) string, stdin io.Reader, stdout, stderr io.Writer) int {
	// A key's forced command is run whatever was asked: only its own is.
	if asked := getenv("SSH_ORIGINAL_COMMAND"); asked != "" && asked != noderun.ServeCommand && asked != noderun.ServeLine {
		fmt.Fprintln(stderr, "this key runs only: "+noderun.ServeCommand)
		return 2
	}
	// sshd's PATH is the system's: a person's own tools are where their shell
	// would have looked, after it.
	home := getenv("HOME")
	for _, dir := range []string{"/usr/local/go/bin", home + "/.local/bin", home + "/go/bin", home + "/bin", "/opt/homebrew/bin"} {
		if st, err := os.Stat(dir); err == nil && st.IsDir() && !slices.Contains(filepath.SplitList(os.Getenv("PATH")), dir) {
			os.Setenv("PATH", os.Getenv("PATH")+string(os.PathListSeparator)+dir)
		}
	}
	return noderun.Serve(noderun.ServeDeps{Build: buildinfo.ID(), Cores: trimFloat(hostsize.Read().Cores),
		Home: home, Data: config.DataHome(getenv), In: stdin, Out: stdout, Now: time.Now, Timeout: 30 * time.Second,
		State:  func(slots int) (int, int) { return slotState(getenv, slots) },
		Report: func(slots int) noderun.Report { return nodeReport(getenv, slots) },
		Run: func(ctx context.Context, a noderun.Ask, h noderun.RunIO) noderun.Done {
			return serveRun(ctx, a, h, getenv)
		}})
}

// slotState is how many runs this machine takes at once and how many more it
// would take now. Without a limit it says what auto gives, and where the
// system does not tell what is going, that all are free: a run that finds
// none is refused at once, and goes elsewhere.
func slotState(getenv func(string) string, asked int) (most, free int) {
	r := config.Machine(getenv)
	if most = slotsOf(r, asked); most == 0 {
		a, _ := autoSize(r)
		most = max(1, a.Slots)
	}
	dir := notify.StateDir(getenv)
	if dir == "" {
		return most, most
	}
	held, waiting, ok, err := runslot.Going(filepath.Join(dir, "slots"))
	if err != nil || !ok {
		return most, most
	}
	if waiting > 0 {
		return most, 0
	}
	return most, max(0, most-held)
}

// nodeReport is what agentbus node check shows of this machine.
func nodeReport(getenv func(string) string, slots int) noderun.Report {
	rep := noderun.Report{Tools: map[string]string{}}
	rep.Self, _ = os.Executable()
	for _, t := range []string{"git", "go", "redis-server"} {
		rep.Tools[t], _ = exec.LookPath(t)
	}
	if l, _, err := capLimitsFor([]string{"--", "true"}, getenv, slots); err == nil {
		rep.Mem = cmpDash(l.MemText)
	}
	switch caprun.Classify(sshCgroup()) {
	case caprun.Outside:
		rep.Cap = "RLIMIT_AS (no user manager for this account)"
	default:
		rep.Cap = "a cgroup"
	}
	if rep.Tools["go"] != "" {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		c := exec.CommandContext(ctx, rep.Tools["go"], "env", "GOCACHE")
		c.Env = append(os.Environ(), "GOTOOLCHAIN=local")
		if out, err := c.Output(); err == nil {
			rep.GoCache = strings.TrimSpace(string(out))
			rep.CacheRAM = inMemory(rep.GoCache)
		}
	}
	return rep
}

// serveRun is one run on a node: this machine's own caps and slots, each
// narrowed by what the host asked.
func serveRun(ctx context.Context, a noderun.Ask, h noderun.RunIO, getenv func(string) string) noderun.Done {
	l, said, err := nodeLimits(a, getenv)
	if err != nil {
		return noderun.Done{Code: 2, NotRun: err.Error()}
	}
	if said != "" {
		fmt.Fprintln(h.Stderr, "agentbus run: "+said)
	}
	null, err := os.Open(os.DevNull)
	if err != nil {
		return noderun.Done{Code: 2, NotRun: err.Error()}
	}
	defer null.Close()
	code, waited, why := runCapped(ctx, cappedRun{limits: l, argv: a.Argv, testBroker: a.TestBroker, getenv: getenv, cgroup: sshCgroup,
		signals: h.Signals, stdin: null, stdout: h.Stdout, stderr: h.Stderr, slotSay: nodeSays{h.Stderr}, slots: a.Slots, noWait: a.NoWait})
	return noderun.Done{Code: code, NotRun: strings.TrimPrefix(why, "not run: "), Waited: waited}
}

// nodeSays is a node's word about its slots, read on another machine.
type nodeSays struct{ w io.Writer }

func (n nodeSays) Write(p []byte) (int, error) {
	_, err := io.WriteString(n.w, strings.ReplaceAll(string(p), "on this machine", "on the node"))
	return len(p), err
}

// nodeLimits are this machine's caps with the host's where they are smaller.
func nodeLimits(a noderun.Ask, getenv func(string) string) (l caprun.Limits, said string, err error) {
	if l, _, err = capLimitsFor([]string{"--", a.Argv[0]}, getenv, a.Slots); err != nil {
		return l, "", err
	}
	if a.Mem != "" {
		n, err := config.ParseSize(a.Mem)
		if err != nil {
			return l, "", fmt.Errorf("the memory cap %q: %v", a.Mem, err)
		}
		text := a.Mem
		if n%(1<<20) == 0 {
			text = caprun.SizeText(n)
		}
		if l.Mem == 0 || n <= l.Mem {
			l.Mem, l.MemText = n, text
		} else {
			said = fmt.Sprintf("the memory cap is the node's own, %s, not %s", l.MemText, text)
		}
		if l.Soft > 0 {
			l.Soft = min(l.Soft, n)
		}
	}
	if a.Time != "" {
		t, err := time.ParseDuration(a.Time)
		if err != nil || t <= 0 {
			return l, "", fmt.Errorf("the time cap %q: not a duration", a.Time)
		}
		if l.Time == 0 || t < l.Time {
			l.Time = t
		}
	}
	if a.CPU < 0 {
		return l, "", errors.New("a CPU cap below 0")
	}
	if a.CPU > 0 && (l.CPU == 0 || a.CPU < l.CPU) {
		l.CPU = a.CPU
	}
	return l, said, nil
}

// sshCgroup is this process's cgroup, or the user manager's when it can take
// the command: sshd's session is outside it, and RLIMIT_AS would be the
// command's only memory cap. Asked once: it starts a unit to know.
var sshCgroup = sync.OnceValue(func() string {
	own := ownCgroup()
	if caprun.Classify(own) != caprun.Outside || os.Getenv("XDG_RUNTIME_DIR") == "" {
		return own
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if exec.CommandContext(ctx, "systemd-run", "--user", "--scope", "--quiet", "--collect", "--", "true").Run() != nil {
		return own
	}
	return "0::/user.slice/user@" + strconv.Itoa(os.Getuid()) + ".service/agentbus-node\n"
})
