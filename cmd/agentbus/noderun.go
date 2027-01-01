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

// runOnNode runs argv on a node. l is this machine's reading of the flags in
// args: a cap the person or the flag set goes with the command, one that auto
// computed for this machine does not.
func runOnNode(name string, args, argv []string, l caprun.Limits, testBroker bool, getenv func(string) string, stdout, stderr io.Writer) int {
	r := config.Machine(getenv)
	nodes := r.Nodes()
	i := slices.IndexFunc(nodes, func(n config.Node) bool { return n.Name == name })
	if i < 0 {
		var names []string
		for _, n := range nodes {
			names = append(names, n.Name)
		}
		known := "none is configured"
		if len(names) > 0 {
			known = "known: " + strings.Join(names, ", ")
		}
		fmt.Fprintf(stderr, "agentbus run: no node %q (%s): [nodes.<name>] with ssh = \"user@host\" in config.toml, the person's\n", name, known)
		for _, w := range r.Warnings() {
			if strings.HasPrefix(w.Key, "nodes.") {
				fmt.Fprintln(stderr, "agentbus run:", w)
			}
		}
		return 2
	}
	wd, err := os.Getwd()
	if err != nil {
		fmt.Fprintln(stderr, "agentbus run:", err)
		return 2
	}
	a := noderun.Ask{Argv: argv, TestBroker: testBroker, Env: map[string]string{}}
	flags := args[:slices.Index(args, "--")]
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
	for _, kv := range os.Environ() {
		if k, v, _ := strings.Cut(kv, "="); slices.Contains(runEnv, k) || strings.HasPrefix(k, "LC_") {
			a.Env[k] = v
		}
	}
	d := noderun.Deps{Build: buildinfo.ID(), Node: noderun.Node{Name: nodes[i].Name, SSH: nodes[i].SSH, Dir: nodes[i].Dir}, Dir: wd,
		HostID: hostID(getenv), Stdout: stdout, Stderr: stderr}
	if dir := notify.StateDir(getenv); dir != "" {
		d.Control = filepath.Join(dir, "ssh")
	}
	return noderun.Run(context.Background(), d, a)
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

// runNode is agentbus node.
func runNode(args []string, getenv func(string) string, stdin io.Reader, stdout, stderr io.Writer) int {
	if len(args) != 1 || args[0] != "serve" {
		fmt.Fprintln(stderr, "usage: agentbus node serve (what ssh runs on a node, for agentbus run --cap --on)")
		return 2
	}
	// A key's forced command is run whatever was asked: only its own is.
	if asked := getenv("SSH_ORIGINAL_COMMAND"); asked != "" && asked != noderun.ServeCommand {
		fmt.Fprintln(stderr, "this key runs only: "+noderun.ServeCommand)
		return 2
	}
	return noderun.Serve(noderun.ServeDeps{Build: buildinfo.ID(), Cores: trimFloat(hostsize.Read().Cores),
		Home: getenv("HOME"), Data: config.DataHome(getenv), In: stdin, Out: stdout, Now: time.Now, Timeout: 30 * time.Second,
		Run: func(ctx context.Context, a noderun.Ask, h noderun.RunIO) noderun.Done {
			return serveRun(ctx, a, h, getenv)
		}})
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
		signals: h.Signals, stdin: null, stdout: h.Stdout, stderr: h.Stderr, slotSay: nodeSays{h.Stderr}})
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
	if l, _, err = capLimits([]string{"--", a.Argv[0]}, getenv); err != nil {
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
