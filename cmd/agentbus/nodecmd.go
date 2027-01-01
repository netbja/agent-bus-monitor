package main

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"runtime"
	"strconv"
	"strings"
	"text/tabwriter"
	"time"

	"github.com/netbja/agent-bus-monitor/buildinfo"
	"github.com/netbja/agent-bus-monitor/config"
	"github.com/netbja/agent-bus-monitor/internal/agentcaller"
	"github.com/netbja/agent-bus-monitor/internal/noderun"
	"github.com/netbja/agent-bus-monitor/notify"
)

// agentbus node add, check, list and remove (remote-nodes §4.4): the machines
// that run --cap may use. Adding, updating and removing one is the person's.

const nodeUsage = `usage: agentbus node list
       agentbus node check <name> [--update]
       agentbus node add <name> <user@host> [--slots <n>] [--dir <folder>] [--binary <file>]
       agentbus node remove <name>
       agentbus node serve (what ssh runs on a node)`

type nodeCmdDeps struct {
	Getenv   func(string) string
	Ancestor func(context.Context) (string, error)
	Above    func(command string) string // agentcaller.UnderHolder; nil: not checked
	In       io.Reader
	Out, Err io.Writer
}

// runNode is agentbus node.
func runNode(args []string, d nodeCmdDeps) int {
	ctx := context.Background()
	usage := func() int { fmt.Fprintln(d.Err, nodeUsage); return 2 }
	fail := func(err error) int { fmt.Fprintln(d.Err, "agentbus node:", err); return 1 }
	if len(args) == 0 {
		return usage()
	}
	verb, rest := args[0], args[1:]
	person := func() error {
		if why := agentcaller.Refuse(ctx, d.Getenv, d.Ancestor, "changing the nodes", "agentbus node "+verb); why != "" {
			return errors.New(why)
		}
		if d.Above != nil {
			if why := d.Above("agentbus node " + verb); why != "" {
				return errors.New(why)
			}
		}
		return nil
	}
	switch verb {
	case "serve":
		if len(rest) != 0 {
			return usage()
		}
		return runServe(d.Getenv, d.In, d.Out, d.Err)
	case "list":
		if len(rest) != 0 {
			return usage()
		}
		return listNodes(d)
	case "check":
		rest, update := extractBool(rest, "--update")
		rest, binary := extractFlag(rest, "--binary")
		if len(rest) != 1 {
			return usage()
		}
		n, err := nodeNamed(config.Machine(d.Getenv), rest[0])
		if err != nil {
			return fail(err)
		}
		if update {
			if err := person(); err != nil {
				return fail(err)
			}
			if err := installOn(ctx, d, n, binary); err != nil {
				return fail(err)
			}
		}
		if !checkNode(ctx, d, n) {
			return 1
		}
		return 0
	case "add":
		rest, slots := extractFlag(rest, "--slots")
		rest, dir := extractFlag(rest, "--dir")
		rest, binary := extractFlag(rest, "--binary")
		if len(rest) != 2 {
			return usage()
		}
		if err := person(); err != nil {
			return fail(err)
		}
		if err := addNode(ctx, d, noderun.Node{Name: rest[0], SSH: rest[1], Dir: dir}, slots, binary); err != nil {
			return fail(err)
		}
		return 0
	case "remove":
		if len(rest) != 1 {
			return usage()
		}
		if err := person(); err != nil {
			return fail(err)
		}
		if err := removeNode(ctx, d, rest[0]); err != nil {
			return fail(err)
		}
		return 0
	}
	return usage()
}

// listNodes shows the configuration and what the last runs learnt; it
// connects to nothing.
func listNodes(d nodeCmdDeps) int {
	r := config.Machine(d.Getenv)
	nodes := nodesOf(r)
	for _, w := range r.Warnings() {
		if strings.HasPrefix(w.Key, "nodes.") || strings.HasPrefix(w.Key, "run.") {
			fmt.Fprintln(d.Err, w)
		}
	}
	if len(nodes) == 0 {
		fmt.Fprintln(d.Out, "no node: agentbus node add <name> <user@host>")
		return 0
	}
	tw := tabwriter.NewWriter(d.Out, 0, 0, 2, ' ', 0)
	fmt.Fprintln(tw, "NODE\tSSH\tSLOTS\tFOLDER\tLAST TROUBLE")
	down := downNodes{notify.StateDir(d.Getenv)}
	for _, n := range nodes {
		slots, dir, trouble := config.Auto, n.Dir, "-"
		if n.Slots > 0 {
			slots = strconv.Itoa(n.Slots)
		}
		if dir == "" {
			dir = "(default)"
		}
		if b, err := os.ReadFile(down.path(n.Name)); down.state != "" && err == nil {
			trouble = shortDuration(down.since(n.Name).Round(time.Second)) + " ago: " + strings.TrimSpace(string(b))
		}
		fmt.Fprintf(tw, "%s\t%s\t%s\t%s\t%s\n", n.Name, n.SSH, slots, dir, trouble)
	}
	_ = tw.Flush()
	fmt.Fprintf(d.Out, "\nrun.place = %q: %s\n", r.String("run.place"), map[string]string{
		"local": "a capped command runs here unless --on names a node",
		"auto":  "here when a slot is free, else a node with a free one, else here",
		"node":  "a node with a free slot first, else here"}[r.String("run.place")])
	return 0
}

func (d nodeCmdDeps) node(n noderun.Node) noderun.Deps {
	nd := nodeDeps(d.Getenv, d.Out, d.Err)
	nd.Node = n
	return nd
}

// checkNode asks the node what it is and shows it; false when it cannot run a
// command.
func checkNode(ctx context.Context, d nodeCmdDeps, n noderun.Node) bool {
	st, err := noderun.Check(ctx, d.node(n))
	if err != nil {
		fmt.Fprintf(d.Out, "%s (%s): not usable\n  %s\n", n.Name, n.SSH, strings.TrimPrefix(err.Error(), n.Name+": "))
		return false
	}
	downNodes{notify.StateDir(d.Getenv)}.clear(n.Name)
	return showNode(d, n, st)
}

func showNode(d nodeCmdDeps, n noderun.Node, st noderun.State) bool {
	s := noderun.Visible // what a node says may not drive the terminal
	line := func(format string, v ...any) { fmt.Fprintf(d.Out, "  "+format+"\n", v...) }
	r := st.Report
	if r == nil || st.Most == 0 {
		fmt.Fprintf(d.Out, "%s (%s): an older agentbus, build %s\n", n.Name, n.SSH, s(st.Build))
		line("run --cap --on %s works; run.place does not use it until agentbus node check %s --update", n.Name, n.Name)
		return false
	}
	fmt.Fprintf(d.Out, "%s (%s): answers in %s\n", n.Name, n.SSH, st.Took.Round(time.Millisecond))
	line("system     %s/%s, %s cores", s(st.OS), s(st.Arch), s(st.Cores))
	same := "the same as here"
	if st.Build != buildinfo.ID() {
		same = "here: " + buildinfo.ID()
	}
	line("agentbus   %s, build %s (%s)", s(r.Self), s(st.Build), same)
	line("runs       %d at once, %d free now; %s of memory each, by %s", st.Most, st.Free, s(r.Mem), s(r.Cap))
	line("folder     %s, %s free", s(r.Dir), gibText(r.Free))
	ok := true
	for _, t := range []struct{ name, lack string }{
		{"git", "needed: nothing can be sent without it"},
		{"go", "a Go command is not run there"},
		{"redis-server", "--test-broker is not run there"},
	} {
		if p := r.Tools[t.name]; p != "" {
			line("%-10s %s", t.name, s(p))
			continue
		}
		line("%-10s not found: %s", t.name, t.lack)
		ok = ok && t.name != "git"
	}
	if r.CacheRAM {
		line("warning    Go's cache %s is in memory: it takes that machine's RAM, and is empty after a reboot", s(r.GoCache))
	}
	if off := time.Since(time.Unix(r.Unix, 0)).Abs(); off > time.Minute {
		line("note       its clock is %s off; the runs do not depend on it", off.Round(time.Second))
	}
	if st.OS != runtime.GOOS || st.Arch != runtime.GOARCH {
		line("note       another system than this one (%s/%s): run.place uses it only with run.any_platform = true", runtime.GOOS, runtime.GOARCH)
	}
	return ok
}

// addNode checks the node from end to end, then writes its table.
func addNode(ctx context.Context, d nodeCmdDeps, n noderun.Node, slots, binary string) error {
	if !config.ValidNodeName(n.Name) {
		return fmt.Errorf("%q is not a node's name: small letters, digits, - and _, and not %q", n.Name, config.LocalNode)
	}
	if !config.ValidSSH(n.SSH) {
		return fmt.Errorf("%q is not what ssh takes as a host: user@host, or a name of ~/.ssh/config", n.SSH)
	}
	if n.Dir != "" && !config.ValidNodeDir(n.Dir) {
		return fmt.Errorf("--dir %q: want an absolute folder on the node, or one under ~/ (quote it: this shell would expand it)", n.Dir)
	}
	if slots != "" && slots != config.Auto {
		v, err := strconv.Atoi(slots)
		if err != nil || v < 1 {
			return fmt.Errorf("--slots %s: want auto or a whole number above 0", slots)
		}
		n.Slots = v
	}
	if _, err := nodeNamed(config.Machine(d.Getenv), n.Name); err == nil {
		return fmt.Errorf("%s is already a node: agentbus node remove %s first", n.Name, n.Name)
	}
	// By hand first: ssh may ask about the host's key, a passphrase or a
	// password, which a run never lets it do.
	sys, err := systemOf(ctx, d, n)
	if err != nil {
		return err
	}
	fmt.Fprintf(d.Out, "%s is %s\n", n.SSH, sys)
	st, err := noderun.Check(ctx, d.node(n))
	older := errors.Is(err, noderun.ErrOtherProto) || err == nil && st.Most == 0
	if older {
		fmt.Fprintf(d.Out, "its agentbus is not one this agentbus can use (build %s)\n", noderun.Visible(cmpDash(st.Build)))
	}
	if older || errors.Is(err, noderun.ErrNoAgentbus) {
		if err := installOn(ctx, d, n, binary); err != nil {
			return err
		}
		st, err = noderun.Check(ctx, d.node(n))
	}
	if older && (errors.Is(err, noderun.ErrOtherProto) || err == nil && st.Most == 0) {
		return errors.New("nothing was added: that machine finds an older agentbus before ~/.local/bin/agentbus, on the PATH of a command that ssh runs: update it there, or remove it")
	}
	if err != nil {
		return fmt.Errorf("%w\nnothing was added. A run connects without asking: the key needs ssh-agent, or no passphrase", err)
	}
	if !showNode(d, n, st) {
		return fmt.Errorf("nothing was added: %s is not ready", n.Name)
	}
	if err := config.AddNode(config.Path(d.Getenv), config.Node{Name: n.Name, SSH: n.SSH, Dir: n.Dir, Slots: n.Slots}); err != nil {
		return err
	}
	fmt.Fprintf(d.Out, `
[nodes.%s] is in config.toml. Try it:  agentbus run --cap --on %s -- <command>
To let agentbus choose where a command runs:  [run] place = "auto" in config.toml

That machine now runs what your agents run, as the account you gave. Best is an account of its own,
without sudo nor docker, and a key of its own that opens nothing else, this line in its authorized_keys:
  restrict,command="%s node serve" <the public key>
`, n.Name, n.Name, noderun.Visible(st.Report.Self))
	return nil
}

// byHand is ssh in the person's own terminal: it may ask, and shares no
// connection, which would hide from the check what a run cannot answer.
func byHand(ctx context.Context, n noderun.Node, script string) *exec.Cmd {
	return exec.CommandContext(ctx, "ssh", "-T", "-o", "ControlMaster=no", "-o", "ControlPath=none", "-o", "ClearAllForwardings=yes",
		"-o", "ForwardAgent=no", "-o", "RemoteCommand=none", "--", n.SSH, "sh -c '"+script+"'")
}

// systemOf is the node's system as Go names it ("linux/amd64").
func systemOf(ctx context.Context, d nodeCmdDeps, n noderun.Node) (string, error) {
	c := byHand(ctx, n, "uname -s; uname -m")
	c.Stderr = d.Err
	out, err := c.Output()
	if err != nil {
		return "", fmt.Errorf("ssh %s: %w (a key that runs agentbus node serve alone can do nothing else: use one of yours)", n.SSH, err)
	}
	f := strings.Fields(string(out))
	if len(f) < 2 {
		return "", fmt.Errorf("ssh %s does not say its system: does the key run one command only?", n.SSH)
	}
	f = f[len(f)-2:] // after what the account's shell may print at login
	arch := map[string]string{"x86_64": "amd64", "aarch64": "arm64"}[f[1]]
	if arch == "" {
		arch = f[1]
	}
	return noderun.Visible(strings.ToLower(f[0]) + "/" + arch), nil
}

// installOn copies an agentbus into the node's ~/.local/bin: this one for the
// same system, else the person's --binary. It replaces the one there whole or
// not at all; one elsewhere on the PATH is not touched.
func installOn(ctx context.Context, d nodeCmdDeps, n noderun.Node, binary string) error {
	sys, err := systemOf(ctx, d, n)
	if err != nil {
		return err
	}
	if binary == "" {
		if here := runtime.GOOS + "/" + runtime.GOARCH; sys != here {
			goos, arch, _ := strings.Cut(sys, "/")
			return fmt.Errorf("%s is %s and this agentbus is for %s. In agentbus's own folder:\n  CGO_ENABLED=0 GOOS=%s GOARCH=%s go build -o /tmp/agentbus-%s ./cmd/agentbus\nthen the same command with --binary /tmp/agentbus-%s",
				n.Name, sys, here, goos, arch, n.Name, n.Name)
		}
		if binary, err = os.Executable(); err != nil {
			return err
		}
	}
	b, err := os.ReadFile(binary)
	if err != nil {
		return err
	}
	fmt.Fprintf(d.Out, "copying %s (%.0f MB) to ~/.local/bin/agentbus on %s\n", binary, float64(len(b))/1e6, n.Name)
	c := byHand(ctx, n, fmt.Sprintf(`d="$HOME/.local/bin"; f="$d/.agentbus.$$"; mkdir -p "$d" && cat > "$f" && test "$(wc -c < "$f")" -eq %d && chmod 755 "$f" && mv -f "$f" "$d/agentbus" || { rm -f "$f"; exit 1; }`, len(b)))
	c.Stdin = bytes.NewReader(b)
	c.Stdout, c.Stderr = d.Out, d.Err
	if err := c.Run(); err != nil {
		return fmt.Errorf("the copy to %s failed: %w", n.Name, err)
	}
	return nil
}

// removeNode shows what this machine left on the node, and removes it and the
// node's table once the person says yes.
func removeNode(ctx context.Context, d nodeCmdDeps, name string) error {
	n, err := nodeNamed(config.Machine(d.Getenv), name)
	if err != nil {
		return err
	}
	dir := n.Dir
	if dir == "" {
		dir = "~/.local/share/agentbus/node"
	}
	mine, cerr := noderun.OwnCopies(ctx, d.node(n), false)
	if cerr != nil {
		fmt.Fprintf(d.Out, "%v\nwhat this machine left in %s there stays.\n", cerr, dir)
	} else {
		fmt.Fprintf(d.Out, "on %s, in %s: %d repositories of this machine, %.1f MB\n", name, noderun.Visible(mine.Dir), mine.Repos, float64(mine.Bytes)/1e6)
	}
	fmt.Fprintf(d.Out, "Remove %s[nodes.%s] from config.toml? Type yes: ", map[bool]string{true: "them, and "}[cerr == nil && mine.Repos > 0], name)
	line, _ := bufio.NewReader(d.In).ReadString('\n')
	if strings.TrimSpace(line) != "yes" {
		fmt.Fprintln(d.Out, "nothing was removed")
		return nil
	}
	if cerr == nil && mine.Repos > 0 {
		left, err := noderun.OwnCopies(ctx, d.node(n), true)
		if err != nil {
			return err
		}
		if left.Busy > 0 {
			return fmt.Errorf("%d in use by a run there, or not removable: try again later. config.toml is unchanged", left.Busy)
		}
	}
	if err := config.RemoveNode(config.Path(d.Getenv), name); err != nil {
		return err
	}
	downNodes{notify.StateDir(d.Getenv)}.clear(name)
	fmt.Fprintf(d.Out, "%s is removed. Its agentbus, and the key's line in authorized_keys, stay on that machine: remove them there.\n", name)
	return nil
}
