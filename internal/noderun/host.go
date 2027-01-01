package noderun

import (
	"bufio"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/netbja/agent-bus-monitor/internal/frames"
)

// NotRun is EX_TEMPFAIL, agentbus run's status for a command that did not
// run, or whose result is unknown: never the command's failure.
const NotRun = 75

// Node is one [nodes.<name>] table. Slots is the person's number of runs at
// once there, 0 for what the node computes.
type Node struct {
	Name, SSH, Dir string
	Slots          int
}

// Deps are a remote run's surroundings.
type Deps struct {
	Build          string
	Node           Node
	Dir            string // the folder the command was asked in
	HostID         string // tells this host's trees from another's on a shared node
	Control        string // a folder for ssh's shared connections, "" for none
	Stdout, Stderr io.Writer
	Link           *Link // to Node, from Pick; nil: Run opens one
}

func (d Deps) say(format string, v ...any) {
	fmt.Fprintf(d.Stderr, "agentbus run: "+format+"\n", v...)
}

// Run runs a on the node and returns the command's own status; NotRun when
// the node did not run it or its result is unknown, 2 when the worktree
// cannot be sent. The last line on stderr says where it ran.
func Run(ctx context.Context, d Deps, a Ask) int {
	code, why := Try(ctx, d, a)
	if why != "" {
		d.say("not run: %s", why)
	}
	return code
}

// Try is Run that leaves it to the caller to say why the node did not run
// the command (""  once it may have run, or when a signal stopped it): the
// caller may then run it elsewhere.
func Try(ctx context.Context, d Deps, a Ask) (code int, why string) {
	say := d.say
	// From the start: an interrupt while the tree is sent ends it too.
	sigs := make(chan os.Signal, 4)
	signal.Notify(sigs, syscall.SIGINT, syscall.SIGTERM, syscall.SIGHUP)
	defer signal.Stop(sigs)
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	l := d.Link
	if l != nil {
		defer l.close()
		// Opened before this call: a stop here must cut it too.
		defer context.AfterFunc(ctx, func() { _ = l.cmd.Process.Kill() })()
	}
	p := &stops{drop: cancel}
	go func() {
		for {
			select {
			case <-ctx.Done():
				return
			case s := <-sigs:
				p.on(s.(syscall.Signal))
			}
		}
	}()

	snap, err := Take(ctx, d.Dir)
	if err != nil {
		if c := p.code(); c != 0 {
			return c, ""
		}
		return 2, err.Error()
	}
	a.Snapshot, a.Prefix = snap.Commit, snap.Prefix

	if l == nil {
		if l, err = dial(ctx, d); err != nil {
			return NotRun, err.Error()
		}
		defer l.close()
	}
	sent, node, err := l.open(ctx, d, snap)
	if err != nil {
		if c := p.code(); c != 0 {
			return c, ""
		}
		var r refusal
		if errors.As(err, &r) { // the node's words, not the link's
			return NotRun, d.Node.Name + ": " + r.Error()
		}
		return NotRun, l.why(err).Error()
	}
	if err := p.start(l.s, a); err != nil {
		if c := p.code(); c != 0 {
			return c, ""
		}
		return NotRun, l.why(err).Error()
	}
	e, err := l.output(d)
	if err != nil {
		if c := p.code(); c != 0 {
			say("the link to %s was dropped: what ran there is killed", d.Node.Name)
			return c, ""
		}
		say("the link to %s was lost: result unknown (%v)", d.Node.Name, l.why(err))
		return NotRun, ""
	}
	if e.Refused != "" {
		if c := p.code(); c != 0 {
			say("not run: %s: %s", d.Node.Name, Visible(e.Refused))
			return c, ""
		}
		return e.Code, d.Node.Name + ": " + Visible(e.Refused)
	}
	if e.Changed > 0 {
		say("%d tracked file(s) changed on %s and stay there: a command that writes into the tree is run here", e.Changed, d.Node.Name)
	}
	if e.Code != 0 {
		if names, more := ignored(ctx, snap.Top); len(names) > 0 {
			rest := ""
			if more > 0 {
				rest = fmt.Sprintf(" and %d more", more)
			}
			say("ignored by git, so not sent: %s%s", Visible(strings.Join(names, ", ")), rest)
		}
	}
	what := []string{node.OS + "/" + node.Arch}
	if e.Go != "" {
		what = append(what, e.Go)
	}
	if node.Cores != "" {
		what = append(what, node.Cores+" cores")
	}
	say("on %s (%s), tree %s, waited %s, sent %s", d.Node.Name, Visible(strings.Join(what, ", ")), snap.Tree[:7],
		(time.Duration(e.Waited) * time.Millisecond).Round(time.Second), bytesText(sent))
	return e.Code, ""
}

// stops are the signals of a remote run. The first is the node's to pass on,
// once it has been told what to run; before that, or asked twice, the link is
// dropped, which ends what runs there.
type stops struct {
	mu     sync.Mutex
	first  syscall.Signal
	remote *sender // nil until the run is on its way
	drop   func()
}

func (p *stops) on(sig syscall.Signal) {
	p.mu.Lock()
	to := p.remote
	if p.first != 0 {
		to = nil
	} else {
		p.first = sig
	}
	p.mu.Unlock()
	if to == nil {
		p.drop()
		return
	}
	go func() { _ = to.json(frameSignal, signalFrame{int(sig)}) }() // a stalled link must not hold the second one
}

// errStopped: a signal came before the run was sent.
var errStopped = errors.New("stopped")

// start sends the run, then lets signals follow it: never one before it. A
// signal that came first wins: nothing is sent. One that comes during the
// write drops the link (the lock is not held then, or a stalled link would
// hold the signal too).
func (p *stops) start(s *sender, a Ask) error {
	if p.code() != 0 { // the drop has not closed the link yet
		return errStopped
	}
	if err := s.json(frameRun, a); err != nil {
		return err
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	p.remote = s
	return nil
}

// code is the status of a run that a signal ended, 0 if none did.
func (p *stops) code() int {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.first == 0 {
		return 0
	}
	return 128 + int(p.first)
}

// refusal is the node's word, not the link's.
type refusal string

func (r refusal) Error() string { return Visible(string(r)) }

// Link is one ssh with agentbus node serve at its end.
type Link struct {
	cmd  *exec.Cmd
	s    *sender
	in   io.Closer
	r    *bufio.Reader
	errs *tail
	node string
	once sync.Once
}

func dial(ctx context.Context, d Deps) (*Link, error) {
	c := exec.CommandContext(ctx, "ssh", sshArgs(d)...)
	// Its own group: an interrupt at the terminal reaches us, which pass it on.
	c.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	in, err := c.StdinPipe()
	if err != nil {
		return nil, err
	}
	out, err := c.StdoutPipe()
	if err != nil {
		return nil, err
	}
	l := &Link{cmd: c, s: &sender{w: in}, in: in, r: bufio.NewReaderSize(out, 64<<10), errs: &tail{}, node: d.Node.Name}
	c.Stderr = l.errs
	c.WaitDelay = time.Second // the shared connection left behind may keep its stderr
	if err := c.Start(); err != nil {
		if errors.Is(err, exec.ErrNotFound) {
			return nil, errors.New("ssh is not on PATH")
		}
		return nil, err
	}
	return l, nil
}

// sshArgs are ssh's own words: it never asks, forwards nothing and notices a
// dead link in 45 s. The rest is the person's ~/.ssh/config.
func sshArgs(d Deps) []string {
	o := []string{"BatchMode=yes", "ServerAliveInterval=15", "ServerAliveCountMax=3", "ConnectTimeout=10",
		"ClearAllForwardings=yes", "ForwardAgent=no", "ForwardX11=no", "PermitLocalCommand=no", "RemoteCommand=none", "LogLevel=ERROR"}
	if p := controlPath(d); p != "" {
		o = append(o, "ControlMaster=auto", "ControlPersist=60", "ControlPath="+p)
	} else {
		o = append(o, "ControlMaster=no", "ControlPath=none")
	}
	args := []string{"-T"}
	for _, v := range o {
		args = append(args, "-o", v)
	}
	return append(args, "--", d.Node.SSH, ServeLine)
}

// controlPath is the shared connection's socket, "" when its path would not
// fit (104 bytes on macOS, and ssh adds 17 while it makes it) or hold a
// character that ssh expands.
func controlPath(d Deps) string {
	if d.Control == "" || strings.ContainsAny(d.Control, "%$ \"'\\") {
		return ""
	}
	p := filepath.Join(d.Control, Key(d.Node.SSH))
	if len(p)+17 >= 104 || os.MkdirAll(d.Control, 0o700) != nil {
		return ""
	}
	return p
}

// Key is a short name for what parts name together.
func Key(parts ...string) string {
	h := sha256.Sum256([]byte(strings.Join(parts, "\x00")))
	return hex.EncodeToString(h[:])[:12]
}

// open says hello, and sends what the node lacks of snap.
func (l *Link) open(ctx context.Context, d Deps, snap Snapshot) (sent int64, node hello, err error) {
	err = l.s.json(frameHello, hello{Proto: Proto, Build: d.Build, Dir: d.Node.Dir, Format: snap.Format, Node: d.Node.Name, Host: Key(d.HostID), Ready: true,
		Repo: Key(d.HostID, snap.Common), Tree: Key(d.HostID, snap.Top)})
	// An error of the write is not the cause: ssh, or the node, said why.
	if rerr := l.next(frameHello, &node); rerr != nil {
		return 0, node, rerr
	}
	if err != nil {
		return 0, node, err
	}
	if node.Proto != Proto {
		return 0, node, protoRefusal(node, d)
	}
	var h have
	if err := l.next(frameHave, &h); err != nil {
		return 0, node, err
	}
	if sent, err = l.sendPack(ctx, snap, h.Snapshots); err == nil && node.Ready {
		err = l.next(frameReady, nil)
	}
	return sent, node, err
}

// ErrOtherProto is in the refusal of a node that speaks another protocol.
var ErrOtherProto = errors.New("another protocol")

func protoRefusal(n hello, d Deps) error {
	return otherProto{refusal(fmt.Sprintf("it speaks protocol %d (build %s), this agentbus %d (build %s): agentbus node check %s --update installs this one there", n.Proto, n.Build, Proto, d.Build, d.Node.Name))}
}

type otherProto struct{ refusal }

func (o otherProto) Unwrap() []error { return []error{o.refusal, ErrOtherProto} }

// next reads a frame of type typ, or the node's refusal.
func (l *Link) next(typ byte, v any) error {
	got, b, err := frames.Read(l.r)
	if err != nil {
		return err
	}
	if got == frameExit {
		var e exit
		if json.Unmarshal(b, &e) == nil && e.Refused != "" {
			return refusal(e.Refused)
		}
	}
	if got != typ {
		return errNotOurs
	}
	if v != nil && json.Unmarshal(b, v) != nil {
		return errNotOurs
	}
	return nil
}

var errNotOurs = errors.New("what answers is not agentbus node serve (does the account's shell print something at login?)")

// sendPack sends the objects of snap that none of the node's snapshots has.
func (l *Link) sendPack(ctx context.Context, snap Snapshot, held []string) (int64, error) {
	g := gitAt{snap.Top, repoEnv()}
	revs, same := snap.Commit+"\n", false
	for _, h := range held {
		if !oidRE.MatchString(h) {
			return 0, errNotOurs
		}
		same = same || h == snap.Commit
	}
	var sent int64
	if !same {
		// Those this repository still has: git may have pruned an old one.
		out, err := g.out(ctx, strings.NewReader(strings.Join(held, "\n")+"\n"), "cat-file", "--batch-check=%(objectname) %(objecttype)")
		if err != nil {
			return 0, err
		}
		for line := range strings.Lines(out) {
			if oid, ok := strings.CutSuffix(strings.TrimSpace(line), " commit"); ok {
				revs += "^" + oid + "\n"
			}
		}
		// --shallow: what a named snapshot holds is left out even though it is
		// no ancestor; git looks only at ancestors' trees otherwise.
		c := g.cmd(ctx, "pack-objects", "--thin", "--shallow", "--revs", "--stdout", "--delta-base-offset", "-q")
		var errw bytes.Buffer
		count := &counter{w: stream{l.s, framePack}}
		c.Stdin, c.Stdout, c.Stderr = strings.NewReader(revs), count, &errw
		if err := c.Run(); err != nil {
			if count.err != nil { // the link, not git
				return count.n, count.err
			}
			return count.n, gitErr("pack-objects", err, errw.String())
		}
		sent = count.n
	}
	return sent, l.s.raw(framePack, nil)
}

type counter struct {
	w   io.Writer
	n   int64
	err error
}

func (c *counter) Write(p []byte) (int, error) {
	n, err := c.w.Write(p)
	c.n += int64(n)
	if err != nil {
		c.err = err
	}
	return n, err
}

// output copies the command's output until the node's exit.
func (l *Link) output(d Deps) (exit, error) {
	out, errw := guard(d.Stdout), guard(d.Stderr)
	for {
		typ, b, err := frames.Read(l.r)
		if err != nil {
			return exit{}, err
		}
		switch typ {
		case frameOut:
			_, err = out.Write(b)
		case frameErr:
			_, err = errw.Write(b)
		case frameExit:
			var e exit
			if err := json.Unmarshal(b, &e); err != nil {
				return exit{}, err
			}
			return e, nil
		default:
			err = errNotOurs
		}
		if err != nil {
			return exit{}, err
		}
	}
}

// ErrNoAgentbus: ssh works, and finds no agentbus to run.
var ErrNoAgentbus = errors.New("agentbus is neither on the PATH of a command that ssh runs there nor in ~/.local/bin")

// why puts ssh's words on a link's end.
func (l *Link) why(err error) error {
	if errors.Is(err, errNotOurs) || l.cmd == nil {
		return err
	}
	l.close()
	said := Visible(l.errs.String())
	code := l.cmd.ProcessState.ExitCode()
	switch {
	case code == 127:
		return fmt.Errorf("%s: %w (%s)", l.node, ErrNoAgentbus, said)
	case strings.Contains(said, "Host key verification failed"):
		return fmt.Errorf("%s: its host key is not known here: connect once by hand, ssh %s (%s)", l.node, l.cmd.Args[len(l.cmd.Args)-2], said)
	case said != "":
		return fmt.Errorf("%s: %s", l.node, said)
	case errors.Is(err, io.EOF), errors.Is(err, io.ErrUnexpectedEOF), errors.Is(err, syscall.EPIPE):
		return fmt.Errorf("%s: the link ended", l.node)
	}
	return fmt.Errorf("%s: %w", l.node, err)
}

// close ends the link: the node sees its input end. ssh has a second to go.
func (l *Link) close() {
	l.once.Do(func() {
		l.in.Close()
		t := time.AfterFunc(time.Second, func() { _ = l.cmd.Process.Kill() })
		_, _ = io.Copy(io.Discard, l.r)
		_ = l.cmd.Wait()
		t.Stop()
	})
}

// tail keeps the end of what ssh says.
type tail struct {
	mu sync.Mutex
	b  []byte
}

func (t *tail) Write(p []byte) (int, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.b = append(t.b, p...)
	if over := len(t.b) - 2048; over > 0 {
		t.b = t.b[over:]
	}
	return len(p), nil
}

func (t *tail) String() string {
	t.mu.Lock()
	defer t.mu.Unlock()
	return strings.Join(strings.Fields(string(t.b)), " ")
}

func bytesText(n int64) string {
	switch {
	case n < 1000:
		return strconv.FormatInt(n, 10) + " B"
	case n < 1000*1000:
		return fmt.Sprintf("%.1f kB", float64(n)/1e3)
	}
	return fmt.Sprintf("%.1f MB", float64(n)/1e6)
}
