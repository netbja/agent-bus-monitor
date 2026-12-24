package codeintel

// The backends (code-intel §3, §5): one per worktree, each a child of the
// relay under its watchdog, a language server the relay speaks LSP to on its
// stdio (§3.1, lsp.go). The relay sends only the methods compiled into it
// (lspMethods); nothing a setting names can add one. A backend stops with the relay, when its
// worktree leaves the project's list, after code_intel.idle_stop unused, and
// when one more would pass code_intel.max_backends (the least recently used
// first).

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/netbja/agent-bus-monitor/dispatch"
)

// §9's defaults; the settings themselves are the launcher step's.
const (
	DefaultIdleStop    = 15 * time.Minute
	DefaultMaxBackends = 2
	// SweepEvery is §4's re-read of the project's worktrees.
	SweepEvery = 30 * time.Second
)

var (
	startTimeout = 30 * time.Second // the backend's initialize
	callTimeout  = 2 * time.Minute  // one forwarded call
	stopWait     = 2 * time.Second  // SIGTERM to SIGKILL
)

// maxBackendLine bounds one message from a backend; a longer one ends it.
const maxBackendLine = 16 << 20

// Server is one entry of the server table (§3; code, not a setting): the markers that
// select it at a worktree's root, its argv, and its protocol, "lsp", the
// only one the relay speaks (§3.1, r13). Which methods it is sent is
// compiled into the relay, never part of an entry.
type Server struct {
	Name     string
	Protocol string
	Markers  []string
	Argv     []string
	// Pinned: Argv[0] is a binary of codeintel/pins.toml, checked against
	// SHA256 (this platform's pin, "" none) before each start (§10).
	Pinned bool
	SHA256 string
}

// ProtocolLSP is the one protocol a server entry may name.
const ProtocolLSP = "lsp"

// Pool is one relay's backends, by worktree.
type Pool struct {
	Servers []Server
	// Env is the backend's whole environment, GOTOOLCHAIN=local added (§4):
	// nothing else is inherited, so the caller gives PATH and HOME.
	Env []string
	// GitEnv is the environment of the relay's own git, which reads what
	// changed on disk (§3.1) and what a rename may write; nil: Env.
	GitEnv []string
	// Command builds a backend's process, in cgroup when one is given (a
	// hard mode, §6); WatchCommand is the real one.
	Command  func(s Server, w Worktree, env []string, cgroup string) (*exec.Cmd, error)
	IdleStop time.Duration // 0: DefaultIdleStop
	Max      int           // 0: DefaultMaxBackends
	// Limits, when set, are the person's settings (code-intel §9), read at
	// each backend start and each sweep: they replace IdleStop, Max and
	// Memory's Budget and SoftOK then.
	Limits func() Limits
	Now    func() time.Time
	// Memory is §6's guard; nil starts no backend.
	Memory *Memory
	// OnChange, when set, gets the pool's state after each backend start,
	// stop, death, phase change (dev-review §E1) and refused start (§8: the
	// relay records it in {p}:helpers). One call at a time.
	OnChange func(PoolState)

	mu      sync.Mutex
	running map[string]*backend // by the worktree's resolved path
	killed  map[string]string   // a worktree whose backend the soft watch killed: why
	ci      int                 // the last ci-<n> tried
	closed  bool

	nmu  sync.Mutex // one OnChange report at a time, in order
	told *PoolState // the last one (nmu held)

	// What the pool's state is read from, under a lock of its own: a start
	// holds p.mu for its whole handshake. Taken last, but for a backend's pmu.
	smu       sync.Mutex
	shown     []*backend // each from its process's start to its stop or its end (forget)
	reason    string     // why the last start was refused (Reason*), "" once one's process started
	why       string     // that refusal, in full
	dirty     bool       // a change not told yet
	reporting bool       // tellAll runs

	quiet atomic.Bool // Close: nothing more is told
}

type backend struct {
	tree, server string
	branch, head string    // the worktree's, as listed when it started (§8)
	started      time.Time // its process's start, by the pool's clock
	budget       int64     // §6: reserved at its start
	cgroup       string    // its ci-<n> in a hard mode, removed once it is reaped
	cmd          *exec.Cmd
	in           io.WriteCloser
	wmu          sync.Mutex    // one message at a time into in
	sendWait     time.Duration // a write's bound: callTimeout, as it started
	answers      chan message  // the backend's answers; closed at its stdout's end or a bad frame
	asked        chan message  // its own requests, for answerer; closed with answers
	done         chan struct{} // closed once it is reaped
	quit         chan struct{} // closed by stop: the reader delivers nothing more
	quitOnce     sync.Once
	call         sync.Mutex // one tool's whole sequence in flight (§3.1)
	next         int
	used         time.Time
	caps         serverCaps // what the server said it offers at initialize
	disk         *diskState // what was last reported of the worktree's files (§3.1)
	noted        bool       // its first answer said what is not reported

	pmu     sync.Mutex   // guards up and work
	up      bool         // initialized is sent
	work    map[any]bool // the progress tokens begun and not ended
	changed func()       // the pool's: its state is told again
	forget  func()       // the pool's: it is out of the pool's state
}

// WatchCommand starts each backend under the watchdog (§5): prefix is the
// relay's own binary and its watch subcommand, and the relay's (pid, start)
// is read now; the watchdog starts the backend in cgroup when one is given.
func WatchCommand(prefix []string) func(Server, Worktree, []string, string) (*exec.Cmd, error) {
	return func(s Server, w Worktree, env []string, cgroup string) (*exec.Cmd, error) {
		pid := os.Getpid()
		start, err := dispatch.ProcStart(pid)
		if err != nil {
			return nil, fmt.Errorf("the relay's start time: %w", err)
		}
		argv := watchArgv(prefix, pid, start, cgroup, s.Argv)
		c := exec.Command(argv[0], argv[1:]...)
		c.Env = env
		return c, nil
	}
}

// watchArgv is prefix --parent <pid>:<start> [--cgroup <dir>] -- argv.
func watchArgv(prefix []string, pid int, start uint64, cgroup string, argv []string) []string {
	out := slices.Clone(prefix)
	out = append(out, "--parent", fmt.Sprintf("%d:%d", pid, start))
	if cgroup != "" {
		out = append(out, "--cgroup", cgroup)
	}
	return append(append(out, "--"), argv...)
}

func (p *Pool) now() time.Time {
	if p.Now != nil {
		return p.Now()
	}
	return time.Now()
}

// serverFor is the first server whose marker is a file at the worktree's
// root.
func (p *Pool) serverFor(tree string) (Server, bool) {
	for _, s := range p.Servers {
		for _, m := range s.Markers {
			if fi, err := os.Stat(filepath.Join(tree, m)); err == nil && !fi.IsDir() {
				return s, true
			}
		}
	}
	return Server{}, false
}

func (p *Pool) markers() string {
	var ms []string
	for _, s := range p.Servers {
		ms = append(ms, s.Markers...)
	}
	if len(ms) == 0 {
		return "none configured"
	}
	return strings.Join(ms, ", ")
}

// Call answers one relay tool on w's backend, started when none runs (§3.1).
// A position is checked against the file on disk before any backend starts:
// a refusal there sends nothing.
func (p *Pool) Call(ctx context.Context, w Worktree, tool string, c Call) result {
	s, ok := p.serverFor(w.Path)
	if !ok {
		return refuseAs("no-backend", fmt.Sprintf("no code-intel backend for this worktree (markers: %s): use grep and the files", p.markers()))
	}
	if s.Protocol != ProtocolLSP {
		return refuseAs("no-backend", fmt.Sprintf("code-intel: the %s backend's protocol %q is not %s: use grep and the files", s.Name, s.Protocol, ProtocolLSP))
	}
	q, err := prepare(tool, c)
	var r refusal
	if errors.As(err, &r) {
		return refuseAs("position", string(r))
	}
	b, fresh, err := p.get(ctx, s, w)
	if fresh || err != nil {
		p.tell(err != nil)
	}
	if errors.As(err, &r) {
		return refuseAs("memory", string(r))
	}
	if err != nil {
		return refuseAs("start", fmt.Sprintf("code-intel: the %s backend for %s did not start: %v; use grep and the files", s.Name, w.Path, err))
	}
	cctx, cancel := context.WithTimeout(ctx, callTimeout)
	defer cancel()
	b.call.Lock()
	res, err := p.session(cctx, b, s, w, q)
	b.call.Unlock()
	var none noSymbol
	if errors.As(err, &none) {
		return result{Content: []content{{"text", string(none)}}, IsError: true, outcome: OutcomeNoSymbol}
	}
	if errors.As(err, &r) {
		return refuseAs("query", string(r))
	}
	var se *serverError
	if errors.As(err, &se) && b.alive() { // the server answered: it is not broken
		return refuseAs("backend", fmt.Sprintf("code-intel: the %s backend answered %v; use grep and the files", s.Name, se))
	}
	if err != nil {
		p.drop(b)
		p.tell(false)
		return refuseAs("backend", fmt.Sprintf("code-intel: the %s backend for %s failed: %v; use grep and the files", s.Name, w.Path, err))
	}
	if res.outcome == "" {
		res.outcome = OutcomeAnswered
		if res.IsError {
			res.outcome = OutcomeRefused + "query"
		}
	}
	return res
}

// Limits are the pool's settings: code_intel.idle_stop, max_backends,
// backend_memory (bytes) and soft_memory_ok.
type Limits struct {
	IdleStop time.Duration
	Max      int
	Budget   int64
	SoftOK   bool
}

// live takes Limits' values (p.mu held).
func (p *Pool) live() {
	if p.Limits == nil {
		return
	}
	l := p.Limits()
	p.IdleStop, p.Max = l.IdleStop, l.Max
	if p.Memory != nil {
		p.Memory.Budget, p.Memory.SoftOK = l.Budget, l.SoftOK
	}
}

// get is w's running backend for s, or a new one (fresh), the least
// recently used stopped first when the pool is full. A refused or failed
// start is recorded for the pool's state (§8), the next one clears it (show).
func (p *Pool) get(ctx context.Context, s Server, w Worktree) (*backend, bool, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.live()
	if p.closed {
		return nil, false, errors.New("the relay is ending")
	}
	if p.running == nil {
		p.running = map[string]*backend{}
	}
	if why := p.killed[w.Path]; why != "" {
		return nil, false, refusal(why)
	}
	if b := p.running[w.Path]; b != nil {
		if b.alive() && b.server == s.Name {
			b.used = p.now()
			return b, false, nil
		}
		b.stop()
		delete(p.running, w.Path)
	}
	max := p.Max
	if max <= 0 {
		max = DefaultMaxBackends
	}
	for len(p.running) >= max {
		var lru *backend
		for _, b := range p.running {
			if lru == nil || b.used.Before(lru.used) {
				lru = b
			}
		}
		lru.stop()
		delete(p.running, lru.tree)
	}
	b, err := p.start(ctx, s, w)
	var r refusal
	switch {
	case errors.As(err, &r) && strings.HasPrefix(string(r), "memory cap reached"):
		p.refused(ReasonCap, err)
	case errors.As(err, &r) && strings.Contains(string(r), "no hard memory bound"):
		p.refused(ReasonSoft, err)
	case err != nil:
		p.refused(ReasonStart, fmt.Errorf("code-intel: the %s backend for %s did not start: %w", s.Name, w.Path, err))
	}
	if err != nil {
		return nil, true, err
	}
	b.used = p.now()
	p.running[w.Path] = b
	return b, true, nil
}

// start runs s in w and completes LSP's handshake (§3.1).
func (p *Pool) start(ctx context.Context, s Server, w Worktree) (*backend, error) {
	if p.Command == nil || len(s.Argv) == 0 {
		return nil, errors.New("no backend command")
	}
	// A pinned server is the pin's binary or does not start (§10, security
	// F1): its checksum read again here, not only at install. A same-uid
	// swap between this read and the exec is outside what it closes.
	if s.Pinned {
		if s.SHA256 == "" {
			return nil, fmt.Errorf("%s has no pin for this platform: nothing to run", s.Argv[0])
		}
		switch st, why := checkFile(s.Argv[0], s.SHA256); st {
		case PinMissing:
			return nil, fmt.Errorf("%s is not installed: the person runs agentbus code-intel install", s.Argv[0])
		case PinWrong:
			return nil, fmt.Errorf("%s is not the pinned binary (%s): the person runs agentbus code-intel install", s.Argv[0], why)
		}
	}
	cgroup, limits, err := p.admit()
	if err != nil {
		return nil, err
	}
	started := false
	defer func() {
		if !started && cgroup != "" {
			os.Remove(cgroup)
		}
	}()
	env := append(append(slices.Clone(p.Env), "GOTOOLCHAIN=local"), limits...)
	cmd, err := p.Command(s, w, env, cgroup)
	if err != nil {
		return nil, err
	}
	cmd.Dir = w.Path
	in, err := cmd.StdinPipe()
	if err != nil {
		return nil, err
	}
	out, err := cmd.StdoutPipe()
	if err != nil {
		return nil, err
	}
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	started = true
	b := &backend{tree: w.Path, server: s.Name, branch: w.Branch, head: w.Head, started: p.now(), budget: p.Memory.budget(), cgroup: cgroup, cmd: cmd, in: in,
		answers: make(chan message, 16), asked: make(chan message, 16), done: make(chan struct{}), quit: make(chan struct{}), work: map[any]bool{}, changed: p.changed, sendWait: callTimeout}
	b.forget = func() { p.forget(b) }
	p.show(b) // from here on, not from the handshake's end (dev-review §E1)
	go b.read(out)
	go b.answerer()
	b.disk = p.scan(ctx, w) // the server reads the disk as it starts: changes count from here
	hctx, cancel := context.WithTimeout(ctx, startTimeout)
	defer cancel()
	if err := b.handshake(hctx, w); err != nil {
		b.stop()
		return nil, err
	}
	return b, nil
}

// read delivers the backend's messages, to the end whatever comes, so the
// backend is always reaped (reviewer-codex): an answer to the call, a request
// of its own to answerer, a notification to progress, never queued. A frame it
// cannot read (a Content-Length past maxBackendLine, a header without one)
// ends the backend: nothing after it can be trusted to be framed.
func (b *backend) read(out io.Reader) {
	br := bufio.NewReaderSize(out, 64<<10)
	for {
		body, err := readFrame(br)
		if err != nil {
			if !errors.Is(err, io.EOF) && !errors.Is(err, io.ErrUnexpectedEOF) {
				_ = b.cmd.Process.Signal(syscall.SIGTERM) // its watchdog kills its group
				kill := time.AfterFunc(stopWait, func() { _ = b.cmd.Process.Kill() })
				defer kill.Stop()
			}
			break
		}
		var m message
		if json.Unmarshal(body, &m) != nil {
			continue // not a message: skipped
		}
		to := b.answers
		if m.Method != "" {
			if len(m.ID) == 0 || string(m.ID) == "null" { // a notification: nothing waits for one
				b.progress(m)
				continue
			}
			to = b.asked
		}
		select {
		case to <- m:
		case <-b.quit: // stopping: read on to EOF, deliver nothing
		}
	}
	close(b.answers)
	close(b.asked)
	_, _ = io.Copy(io.Discard, out) // to EOF, the backend ending
	b.cmd.Wait()                    // after the last read: Wait closes the pipe
	if b.cgroup != "" {
		os.Remove(b.cgroup) // emptied by the watchdog before it exits
	}
	b.forget()
	close(b.done)
	b.changed() // it ended, by itself or stopped: out of the pool's state at once
}

// answerer replies to the server's own requests with §3.1's answers
// (serverReply), never an action, a call in flight or not: a server that
// reports its progress waits for the answer to window/workDoneProgress/create
// before it works. Not in read, which a server deaf to its stdin would hold.
func (b *backend) answerer() {
	for m := range b.asked {
		_ = b.send(serverReply(m.ID, m.Method, m.Params))
	}
}

// serverError is the server's own error answer to a request: a refusal the
// agent reads, the backend kept.
type serverError struct{ method, message string }

func (e *serverError) Error() string { return e.method + ": " + e.message }

func (b *backend) alive() bool {
	select {
	case <-b.done:
		return false
	default:
		return true
	}
}

// send writes one message. A server that does not read its stdin ends the
// write, and its stdin, after sendWait: no call waits on it for ever.
func (b *backend) send(v any) error {
	body, err := json.Marshal(v)
	if err != nil {
		return err
	}
	stuck := time.AfterFunc(b.sendWait, func() { b.in.Close() })
	defer stuck.Stop()
	b.wmu.Lock()
	defer b.wmu.Unlock()
	return writeFrame(b.in, body)
}

// notify sends one notification of §3.1's list.
func (b *backend) notify(method string, params any) error {
	if !slices.Contains(lspMethods, method) {
		return fmt.Errorf("code-intel: %s is not a method the relay sends", method)
	}
	return b.send(map[string]any{"jsonrpc": "2.0", "method": method, "params": params})
}

// request sends one request of §3.1's list and waits for its answer; the
// caller holds b.call.
func (b *backend) request(ctx context.Context, method string, params any) (json.RawMessage, error) {
	if !slices.Contains(lspMethods, method) {
		return nil, fmt.Errorf("code-intel: %s is not a method the relay sends", method)
	}
	b.next++
	id := b.next
	if err := b.send(map[string]any{"jsonrpc": "2.0", "id": id, "method": method, "params": params}); err != nil {
		return nil, fmt.Errorf("the backend's stdin: %w", err)
	}
	for {
		var m message
		select {
		case a, open := <-b.answers:
			if !open {
				return nil, errors.New("the backend ended")
			}
			m = a
		case <-ctx.Done():
			return nil, fmt.Errorf("no answer: %w", ctx.Err())
		}
		if string(m.ID) != fmt.Sprint(id) {
			continue // a late answer to an abandoned request
		}
		if m.Error != nil {
			return nil, &serverError{method, m.Error.Message}
		}
		return m.Result, nil
	}
}

// stop ends the backend: shutdown and exit when no call holds it (§3.1),
// then its stdin closed and its process (the watchdog,
// which kills the backend's group and cgroup) terminated, then killed after
// stopWait.
func (b *backend) stop() {
	exited := b.shutdown()
	b.quitOnce.Do(func() { close(b.quit) })
	b.forget() // here too: a stop that gives up never sees its end
	b.in.Close()
	if exited { // told to exit: a moment to do so before the signals
		select {
		case <-b.done:
		case <-time.After(shutdownWait):
		}
	}
	if !b.alive() {
		return
	}
	_ = b.cmd.Process.Signal(syscall.SIGTERM)
	select {
	case <-b.done:
		return
	case <-time.After(stopWait):
	}
	_ = b.cmd.Process.Kill()
	select {
	case <-b.done:
	case <-time.After(stopWait):
	}
}

// drop stops b if it still holds its worktree.
func (p *Pool) drop(b *backend) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.running[b.tree] == b {
		delete(p.running, b.tree)
	}
	b.stop()
}

// Sweep stops every backend that ended, sat unused past idle_stop, or whose
// worktree trees no longer lists (§5); with trees nil (unreadable) none is
// stopped for its worktree.
func (p *Pool) Sweep(trees *Trees) {
	stopped := false
	defer func() { // registered first, so it runs after the unlock: OnChange may take long
		if stopped {
			p.tell(false)
		}
	}()
	p.mu.Lock()
	defer p.mu.Unlock()
	p.live()
	idle := p.IdleStop
	if idle <= 0 {
		idle = DefaultIdleStop
	}
	now := p.now()
	for tree, b := range p.running {
		gone := trees != nil && !slices.ContainsFunc(trees.List, func(w Worktree) bool { return w.Path == tree })
		if gone || !b.alive() || now.Sub(b.used) > idle {
			b.stop()
			delete(p.running, tree)
			stopped = true
		}
	}
}

// Close stops every backend; the pool starts none after, and tells nothing.
func (p *Pool) Close() {
	p.quiet.Store(true)
	p.mu.Lock()
	defer p.mu.Unlock()
	p.closed = true
	for tree, b := range p.running {
		b.stop()
		delete(p.running, tree)
	}
}

// Running is the worktrees with a backend, sorted.
func (p *Pool) Running() []string {
	p.mu.Lock()
	defer p.mu.Unlock()
	var out []string
	for t := range p.running {
		out = append(out, t)
	}
	slices.Sort(out)
	return out
}
