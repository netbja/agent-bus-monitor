package holder

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/creack/pty"

	"github.com/netbja/agent-bus-monitor/agentstate"
	"github.com/netbja/agent-bus-monitor/bus"
	"github.com/netbja/agent-bus-monitor/cgroot"
	"github.com/netbja/agent-bus-monitor/dispatch"
	"github.com/netbja/agent-bus-monitor/screen"
	"github.com/netbja/agent-bus-monitor/service"
)

// Config is a holder's: one project (spec 4.4, Q4), its build, its socket
// (SocketPath), how a Start frame becomes a command (TemplateLaunch.Command
// in production), the screens' scrollback and the close grace.
type Config struct {
	Project     string
	Build       string
	Socket      string
	Launch      func(Start) (Command, error)
	Scrollback  int           // holder.scrollback, default 5000
	Grace       time.Duration // SIGHUP to SIGKILL, default 5 s
	OSC52       bool          // attach.osc52: pass OSC 52 to viewers (default off, spec 4.6)
	SubmitWait  time.Duration // dispatch.submit_wait, default 2 s
	PersonQuiet time.Duration // dispatch.person_quiet, default 3 s
	// Pgids is the record of the terminals' process groups (PgidsPath), for
	// a supervisor without a cgroup (spec 4.4b); "" keeps none.
	Pgids string
	// TermsFile records the last terminal number given, so a holder that
	// restarts (a crash, an upgrade's restart, a reboot) numbers on and a
	// pane id ("<key>/t<n>") never names two terminals: self-repair proves
	// a relaunched agent by its new pane. "" numbers from t1 in each process.
	TermsFile string
	// Scopes runs each terminal in its own systemd scope (resource-limits
	// §12.5); nil, none.
	Scopes *Scopes
	// Cgroups is a delegated holder's own tree (§12.6): set up at Listen,
	// it is used in place of Scopes; nil, none.
	Cgroups *Cgroups
	// Journal is journald's native socket (JournalSocket), where the lines
	// about one terminal go with AGENT and PROJECT (§12.6); "" or absent,
	// stderr.
	Journal string

	// ancestors is dispatch.Ancestors; procStart dispatch.ProcStart (tests
	// replace them).
	ancestors func(int) []dispatch.ProcID
	procStart func(int) (uint64, error)
	peerOf    func(*net.UnixConn) (Peer, error)
	kill      func(pid int, sig syscall.Signal) error // nil: syscall.Kill (tests record the signals)
	others    func(pgid int) bool                     // nil: othersInGroup (a test makes the scan miss)
	escWait   time.Duration                           // 0: escWait (a test sets it long)
	monoNow   func() (int64, error)                   // nil: termhost.MonoMillis (a test counts the reads)
	holdMax   int                                     // 0: holdMax (a test sets it small)
	// afterCheck runs between submit's step 1 and its step-3 recheck
	// (tests: a dialog opening in that window).
	afterCheck func(t *terminal)
	// afterAttachReply runs right after an Attach is answered, before its
	// stream starts (tests: the viewer must be registered by then).
	afterAttachReply func()
	// newScreen replaces the emulator (tests: injected pauses and panics);
	// stuckAfter the stuck threshold (0: stuckAfter).
	newScreen  func(cols, rows, scrollback int) screen.Screen
	stuckAfter time.Duration
	checkWait  time.Duration // 0: checkWait (a test sets it short)
}

// Defaults.
const (
	DefaultScrollback = 5000
	DefaultGrace      = 5 * time.Second
	defaultCols       = 120
	defaultRows       = 40
)

// Server is a holder: it owns its terminals' PTYs and is their parent.
type Server struct {
	cfg    Config
	self   dispatch.ProcID
	stderr io.Writer // nil: os.Stderr

	mu    sync.Mutex
	terms map[string]*terminal
	order []string
	next  int
	ln    *net.UnixListener
	stop  chan struct{} // closed when Shutdown begins
	// stopped closes when it is done.
	stopped chan struct{}
	conns   map[*net.UnixConn]bool
	// scopeStops are the terminals' scope stops and cgroup ends under way
	// (Shutdown waits).
	scopeStops sync.WaitGroup
	// tree is the delegated holder's cgroup tree (Cgroups), nil when none.
	tree CgroupTree
}

// NewServer checks cfg and becomes a subreaper (Linux). A terminal signal
// this process was started with ignored is taken back first, so the
// programs it starts never inherit it (UnignoreTermSignals).
func NewServer(cfg Config) (*Server, error) {
	UnignoreTermSignals()
	if !bus.ValidName(cfg.Project) {
		return nil, fmt.Errorf("holder: invalid project %q", cfg.Project)
	}
	if err := validBuild(cfg.Build); err != nil {
		return nil, err
	}
	if cfg.Launch == nil || cfg.Socket == "" {
		return nil, errors.New("holder: a launch and a socket are required")
	}
	if cfg.Scrollback <= 0 {
		cfg.Scrollback = DefaultScrollback
	}
	if cfg.escWait <= 0 {
		cfg.escWait = escWait
	}
	if cfg.holdMax <= 0 {
		cfg.holdMax = holdMax
	}
	if cfg.Grace <= 0 {
		cfg.Grace = DefaultGrace
	}
	if cfg.SubmitWait <= 0 {
		cfg.SubmitWait = DefaultSubmitWait
	}
	if cfg.PersonQuiet <= 0 {
		cfg.PersonQuiet = DefaultPersonQuiet
	}
	if cfg.ancestors == nil {
		cfg.ancestors = dispatch.Ancestors
	}
	if cfg.procStart == nil {
		cfg.procStart = dispatch.ProcStart
	}
	if cfg.peerOf == nil {
		cfg.peerOf = PeerOf
	}
	start, err := cfg.procStart(os.Getpid())
	if err != nil {
		return nil, fmt.Errorf("holder: its own start time: %w", err)
	}
	if err := becomeSubreaper(); err != nil {
		return nil, fmt.Errorf("holder: subreaper: %w", err)
	}
	return &Server{cfg: cfg, self: dispatch.ProcID{PID: os.Getpid(), Start: start}, next: readTermsFile(cfg.TermsFile),
		terms: map[string]*terminal{}, stop: make(chan struct{}), stopped: make(chan struct{}), conns: map[*net.UnixConn]bool{}}, nil
}

// Listen opens the socket, mode 0600. A socket that still answers is
// another holder of this build: refused. A stale one is removed.
func (s *Server) Listen() error {
	if c, err := net.DialTimeout("unix", s.cfg.Socket, time.Second); err == nil {
		c.Close()
		return fmt.Errorf("holder: %s already answers: another holder of this build runs", s.cfg.Socket)
	}
	_ = os.Remove(s.cfg.Socket)
	// Beside a bounded name, the key file names this build (P0-2 B), written
	// before the socket so a reader that finds the socket finds its key.
	if kf := s.keyFile(); kf != "" {
		if err := WriteKeyFile(kf, service.BuildKey(s.cfg.Build)); err != nil {
			return fmt.Errorf("holder: its key file: %w", err)
		}
	}
	ln, err := net.ListenUnix("unix", &net.UnixAddr{Name: s.cfg.Socket, Net: "unix"})
	if err != nil {
		return err
	}
	if err := os.Chmod(s.cfg.Socket, 0o600); err != nil {
		ln.Close()
		return err
	}
	s.ln = ln
	startReaper()
	s.setupCgroups()         // the only holder of its build now: it may take its unit's cgroup (§12.6)
	if s.cfg.Scopes != nil { // the only holder of its build now: what scopes are left are stale
		s.sweepScopes(false)
	}
	return nil
}

// The subreaper is the process's, not one server's: every terminal program
// of every server in the process is tracked in one registry, and one reaper
// reads it (a server's reaper knowing only its own terminals would reap
// another's program and take its exit status).
var (
	trackMu    sync.Mutex
	trackedSet = map[int]bool{}
	reaperOnce sync.Once
)

func track(pid int, on bool) {
	trackMu.Lock()
	defer trackMu.Unlock()
	if on {
		trackedSet[pid] = true
	} else {
		delete(trackedSet, pid)
	}
}

// tracked: pid is a terminal's program (its own Wait reaps it).
func tracked(pid int) bool {
	trackMu.Lock()
	defer trackMu.Unlock()
	return trackedSet[pid]
}

func startReaper() { reaperOnce.Do(func() { go reapLoop(nil, tracked) }) }

// Serve accepts connections until Shutdown, which ctx's end begins, has ended
// every terminal: a holder that stops answers until then, or a start on
// another build would read it as gone and give a role a second client
// (drain-d1-followup).
func (s *Server) Serve(ctx context.Context) error {
	defer context.AfterFunc(ctx, s.Shutdown)()
	for {
		c, err := s.ln.AcceptUnix()
		if err != nil {
			s.mu.Lock()
			stopping := s.stopping()
			s.mu.Unlock()
			if stopping {
				return nil
			}
			return err
		}
		go s.serveConn(c)
	}
}

// Shutdown ends every terminal, all at once, then stops listening (tests; a
// holder in service exits only when its last terminal ended, spec 4.4). From
// its first moment nothing new starts and no line is submitted. It returns
// when all of it is done, the second call too.
func (s *Server) Shutdown() {
	s.mu.Lock()
	if s.stopping() {
		s.mu.Unlock()
		<-s.stopped
		return
	}
	close(s.stop)
	terms := make([]*terminal, 0, len(s.terms))
	for _, t := range s.terms {
		terms = append(terms, t)
	}
	s.mu.Unlock()
	defer close(s.stopped)
	var wg sync.WaitGroup
	for _, t := range terms {
		wg.Go(func() { t.close(s.cfg.Grace) })
	}
	wg.Wait()
	s.scopeStops.Wait()      // the terminals' scope stops and cgroup ends, scopes or not (reviewer-codex on 4d-1)
	if s.cfg.Scopes != nil { // every scope of its build, a stale one too (§12.5)
		s.sweepScopes(true)
	}
	// The key file first, the socket last, by the listener's own close: once
	// the socket is gone the next holder of this build may listen, and what
	// was removed after that would be its files.
	if s.ln != nil {
		if kf := s.keyFile(); kf != "" {
			_ = os.Remove(kf)
		}
		s.ln.Close()
	}
	s.mu.Lock()
	for c := range s.conns {
		c.Close()
	}
	s.mu.Unlock()
}

// keyFile is the key file beside the socket, "" for a socket not named
// h-<id>.sock (a legacy name holds its key itself).
func (s *Server) keyFile() string {
	dir, name := filepath.Split(s.cfg.Socket)
	id, ok := strings.CutPrefix(name, "h-")
	if id, ok = strings.CutSuffix(id, ".sock"); !ok || id == "" {
		return ""
	}
	return filepath.Join(dir, "h-"+id+".key")
}

// serveConn is one client: same uid only (S6), then hello and welcome,
// then one reply per control frame. A peer inside a terminal (in-tree,
// S2b) may read but never start, close, submit or attach to type.
func (s *Server) serveConn(c *net.UnixConn) {
	defer c.Close()
	s.mu.Lock()
	s.conns[c] = true
	s.mu.Unlock()
	defer func() {
		s.mu.Lock()
		delete(s.conns, c)
		s.mu.Unlock()
	}()
	peer, err := s.cfg.peerOf(c)
	if err != nil || CheckSameUser(peer) != nil {
		return
	}
	inTree := InTree(peer.PID, s.self, s.cfg.ancestors)
	typ, body, err := ReadFrame(c)
	if err != nil || typ != FrameControl {
		return
	}
	v, err := DecodeControl(body)
	hello, ok := v.(Hello)
	if err != nil || !ok {
		_ = WriteFrame(c, FrameControl, errReply(CodeBadFrame, "the first frame is hello").encode())
		return
	}
	if hello.Proto != Proto {
		_ = WriteFrame(c, FrameControl, errReply(CodeBadFrame, "protocol %d is not served (this holder speaks %d)", hello.Proto, Proto).encode())
		return
	}
	w, _ := EncodeControl(Welcome{Proto: Proto, Build: s.cfg.Build})
	if err := WriteFrame(c, FrameControl, w); err != nil {
		return
	}
	for {
		typ, body, err := ReadFrame(c)
		if err != nil {
			return
		}
		var r Reply
		if typ != FrameControl {
			r = errReply(CodeBadFrame, "a data frame outside an attach")
		} else if v, err := DecodeControl(body); err != nil {
			r = errReply(CodeBadFrame, "%v", err)
		} else if a, ok := v.(Attach); ok && (!inTree || a.Observe) {
			t, found := s.term(a.Term)
			if !found {
				r = errReply(CodeUnknown, "no terminal %s", a.Term)
			} else {
				s.attach(c, t, a) // the connection is the viewer's until it ends
				return
			}
		} else {
			r = s.handle(v, inTree)
		}
		if err := WriteFrame(c, FrameControl, r.encode()); err != nil {
			return
		}
	}
}

// handle answers one decoded frame.
func (s *Server) handle(v any, inTree bool) Reply {
	refuseInTree := func(what string) Reply {
		return errReply(CodeInTree, "%s refused from inside an agent's terminal: run it from your own shell, or through the dispatcher", what)
	}
	switch f := v.(type) {
	case Ping:
		return Reply{}
	case Describe:
		s.mu.Lock()
		n := len(s.terms)
		s.mu.Unlock()
		return Reply{Info: &Info{Project: s.cfg.Project, Build: s.cfg.Build, Proto: Proto, Terms: n, Socket: s.cfg.Socket, PID: s.self.PID, Start: s.self.Start, Memory: ownUnitMemory()}}
	case List:
		s.mu.Lock()
		terms := make([]*terminal, 0, len(s.order))
		for _, id := range s.order {
			terms = append(terms, s.terms[id])
		}
		s.mu.Unlock()
		out := make([]TermInfo, 0, len(terms))
		for _, t := range terms {
			out = append(out, t.info(s.cfg.Build))
		}
		return Reply{Terms: out}
	case Start:
		if inTree {
			return refuseInTree("start")
		}
		return s.start(f)
	case Check: // it runs a program, so it has start's own limits
		if inTree {
			return refuseInTree("check")
		}
		return s.check(Start(f))
	case Close:
		if inTree {
			return refuseInTree("close")
		}
		t, ok := s.term(f.Term)
		if !ok {
			return errReply(CodeUnknown, "no terminal %s", f.Term)
		}
		t.close(s.cfg.Grace)
		info := t.info(s.cfg.Build)
		return Reply{Term: &info}
	case ScreenReq:
		t, ok := s.term(f.Term)
		if !ok {
			return errReply(CodeUnknown, "no terminal %s", f.Term)
		}
		info, st := t.screenInfo(f.Lines)
		if st != ScreenOK {
			return errReply(CodeScreen, "terminal %s's screen is %s: read it unknown", f.Term, st)
		}
		return Reply{Screen: info}
	case ActivityReq:
		t, ok := s.term(f.Term)
		if !ok {
			return errReply(CodeUnknown, "no terminal %s", f.Term)
		}
		return Reply{Activity: t.activity()}
	case Processes:
		t, ok := s.term(f.Term)
		if !ok {
			return errReply(CodeUnknown, "no terminal %s", f.Term)
		}
		if !t.info(s.cfg.Build).Alive {
			return Reply{}
		}
		return Reply{Procs: processTree(t.pid)}
	case Submit:
		if inTree {
			return refuseInTree("submit")
		}
		t, ok := s.term(f.Term)
		if !ok {
			return errReply(CodeUnknown, "no terminal %s", f.Term)
		}
		s.mu.Lock()
		stopping := s.stopping()
		s.mu.Unlock()
		if stopping { // its client ends: a wake typed now would be lost
			return errReply(CodeDraining, "the holder is stopping")
		}
		return s.submit(t, f)
	case Attach: // served by serveConn; here only when refused
		return refuseInTree("an attach that types")
	case Focus, Resize, Detach:
		return errReply(CodeBadFrame, "not attached")
	}
	return errReply(CodeBadFrame, "%T is not a request", v)
}

func (s *Server) term(id string) (*terminal, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	t, ok := s.terms[id]
	return t, ok
}

// hostProjectRole: the concierge runs in its host project, and that project
// runs nothing else (concierge §5.1): one per host, popped there alone.
func hostProjectRole(project, role string) error {
	switch {
	case role == bus.ConciergeAgent && project != bus.ConciergeProject:
		return fmt.Errorf("the %s role runs in its host project %s, not in %s", role, bus.ConciergeProject, project)
	case project == bus.ConciergeProject && role != bus.ConciergeAgent:
		return fmt.Errorf("the host project %s runs the %s role alone, not %s", project, bus.ConciergeAgent, role)
	}
	return nil
}

// launch is f's command and its terminal's size: what start and check do
// first. A refusal is a Reply.
func (s *Server) launch(f Start) (Command, *pty.Winsize, *Reply) {
	refused := func(format string, a ...any) (Command, *pty.Winsize, *Reply) {
		r := errReply(CodeRefused, format, a...)
		return Command{}, nil, &r
	}
	if err := hostProjectRole(s.cfg.Project, f.Role); err != nil {
		return refused("%v", err)
	}
	cmd, err := s.cfg.Launch(f)
	if err != nil {
		return refused("%v", err)
	}
	if len(cmd.Argv) == 0 {
		return refused("no command for role %s", f.Role)
	}
	cols, rows := f.Cols, f.Rows
	if cols == 0 {
		cols, rows = defaultCols, defaultRows
	}
	return cmd, &pty.Winsize{Cols: uint16(cols), Rows: uint16(rows)}, nil
}

// stopping: Shutdown began. Its caller holds s.mu.
func (s *Server) stopping() bool {
	select {
	case <-s.stop:
		return true
	default:
		return false
	}
}

// number takes the next terminal number, never given twice. Its caller holds
// s.mu.
func (s *Server) number() string {
	s.next++
	writeTermsFile(s.cfg.TermsFile, s.next)
	return "t" + strconv.Itoa(s.next)
}

// liveRole is role's live terminal in this holder. Its caller holds s.mu, so
// no start registers one meanwhile.
func (s *Server) liveRole(role string) (TermInfo, bool) {
	for _, id := range s.order {
		if t := s.terms[id]; t.role == role {
			if info := t.info(s.cfg.Build); info.Alive {
				return info, true
			}
		}
	}
	return TermInfo{}, false
}

// program is a program started on a new PTY, tracked (the reaper leaves it
// to its own Wait), and what holds it: a scope, a cgroup, or neither.
type program struct {
	cmd           *exec.Cmd
	pty           *os.File
	scope, cgroup string
}

// spawn runs cmd on a new PTY of size ws, in the containment this holder
// gives a terminal: the pane's own cgroup in a delegated holder, else its
// scope, else none. id and role name it there and in the log; env is added
// to the program's environment last. The path is start's and check's.
func (s *Server) spawn(id, role string, cmd Command, ws *pty.Winsize, env ...string) (program, error) {
	c := exec.Command(cmd.Argv[0], cmd.Argv[1:]...)
	c.Dir = cmd.Dir
	// The terminal is x/vt, an xterm with 256 colours and truecolor: the
	// program is told so whatever the holder inherited (a service runs with
	// TERM=dumb, and Claude Code then drew its dim text unstyled, which its
	// ready signature read as typed: vt-osc-title). A role's own env wins.
	c.Env = append(append(append(os.Environ(), "TERM=xterm-256color", "COLORTERM=truecolor"), cmd.Env...), env...)
	if s.tree != nil { // a delegated holder: the pane born in its own cgroup, never holder/self (§12.6)
		mem, swap, why := s.cfg.Cgroups.Limits()
		if why != "" {
			s.termLog(s.cgroupW(), id, role, "no cap B: %s", why)
		}
		name := s.cfg.Project + "." + role + "." + id
		cg, err := s.tree.Agent(name, mem, swap)
		if err != nil && (mem != "" || swap != "") { // its own cgroup again, uncapped: still its own, killed and removed at its end (§12.6; reviewer-codex on 4d-1)
			first := err
			if cg, err = s.tree.Agent(name, "", ""); err == nil {
				s.termLog(s.cgroupW(), id, role, "no cap B: its cgroup with cap B (%v): uncapped", first)
			} else {
				err = fmt.Errorf("%v; uncapped: %w", first, err)
			}
		}
		if err != nil { // no cgroup of its own at all: refused, never born in holder/self
			return program{}, fmt.Errorf("no cgroup for terminal %s (%v): not started, never in holder/self", id, err)
		}
		if cg.Uncapped != "" {
			s.termLog(s.cgroupW(), id, role, "no cap B: %s", cg.Uncapped)
		}
		if cg.Note != "" {
			s.termLog(s.cgroupW(), id, role, "%s", cg.Note)
		}
		trackMu.Lock()
		f, err := pty.StartWithAttrs(c, ws, cgroupAttr(cg.FD))
		closeFD(cg.FD)
		if err != nil {
			trackMu.Unlock()
			if rerr := s.tree.Remove(cg.Dir); rerr != nil {
				s.termLog(s.cgroupW(), id, role, "%v", rerr)
			}
			return program{}, err
		}
		trackedSet[c.Process.Pid] = true
		trackMu.Unlock()
		return program{cmd: c, pty: f, cgroup: cg.Dir}, nil
	}
	if sc := s.cfg.Scopes; sc != nil && sc.Argv != nil {
		unit := cgroot.ScopeUnit(s.cfg.Project, s.ownKey(), role, id)
		argv := sc.Argv(unit, cmd.Argv)
		sx := exec.Command(argv[0], argv[1:]...)
		sx.Dir, sx.Env = c.Dir, slices.Clone(c.Env)
		f, err := s.startScoped(sx, id, role, ws)
		if err == nil {
			return program{cmd: sx, pty: f, scope: unit}, nil
		}
		s.termLog(s.scopeW(), id, role, "no scope (%v): it starts without its cap", err)
	}
	// The registry's lock is held from the fork until the pid is tracked,
	// so the reaper never takes the new program for an orphan.
	trackMu.Lock()
	defer trackMu.Unlock()
	f, err := pty.StartWithSize(c, ws)
	if err != nil {
		return program{}, err
	}
	trackedSet[c.Process.Pid] = true
	return program{cmd: c, pty: f}, nil
}

// endHold ends what is left in a program's scope or cgroup once it ended,
// off its pty's group (§12.5, §12.6). Shutdown waits for it.
func (s *Server) endHold(id, role, scope, cgroup string) {
	if scope != "" {
		s.scopeStops.Add(1)
		go func() { defer s.scopeStops.Done(); s.stopTermScope(id, role, scope) }()
	}
	if cgroup != "" {
		s.scopeStops.Add(1)
		go func() { defer s.scopeStops.Done(); s.endCgroup(id, role, cgroup) }()
	}
}

// start runs a role's launch on a new PTY (never reusing a terminal). The
// lock is held from the fork until the pid is recorded, so the reaper never
// takes a new terminal's program for an orphan, and from the sole judgement
// until the terminal is registered, so of two sole starts of a role at once
// the second one sees the first. With a scope the lock stays held while
// agent-enter's word is awaited (at most EnterWait, milliseconds as a rule).
func (s *Server) start(f Start) Reply {
	cmd, ws, refused := s.launch(f)
	if refused != nil {
		return *refused
	}
	s.mu.Lock()
	if s.stopping() {
		s.mu.Unlock()
		return errReply(CodeDraining, "the holder is stopping")
	}
	if f.Sole {
		if live, ok := s.liveRole(f.Role); ok {
			s.mu.Unlock()
			r := errReply(CodeRoleLive, "%s already runs in terminal %s", f.Role, live.ID)
			r.Term = &live
			return r
		}
	}
	id, role := s.number(), f.Role
	p, err := s.spawn(id, role, cmd, ws, "AGENTBUS_TERM_ID="+id, "AGENTBUS_HOST="+s.cfg.Socket)
	if err != nil {
		s.mu.Unlock()
		return errReply(CodeFailed, "start %s: %v", role, err)
	}
	cols, rows := int(ws.Cols), int(ws.Rows)
	t := &terminal{id: id, role: role, logf: func(format string, a ...any) { s.termLog(nil, id, role, format, a...) }, scope: p.scope, cgroup: p.cgroup, profile: clientProfiles[cmd.Client], pid: p.cmd.Process.Pid, cmd: p.cmd, pty: p.pty, alive: true, cols: cols, rows: rows, grace: s.cfg.Grace, kill: s.cfg.kill, others: s.cfg.others, escWait: s.cfg.escWait, monoNow: s.cfg.monoNow,
		scr: s.newScreen(cols, rows), done: make(chan struct{}), outDone: make(chan struct{}), holdState: holdState{holdMax: s.cfg.holdMax},
		emuState: newEmuState(s.cfg.stuckAfter)}
	t.start, _ = s.cfg.procStart(t.pid)
	s.terms[id] = t
	s.order = append(s.order, id)
	s.mu.Unlock()
	go t.readLoop()
	go t.emuLoop()
	go t.replyLoop()
	sig, sigOK := agentstate.Signatures()[t.profile]
	go t.leftBehindLoop(sig, sigOK)
	t.onEnd = func() {
		s.recordGroups()
		s.endHold(t.id, t.role, t.scope, t.cgroup)
	}
	go t.waitLoop()
	s.recordGroups()
	info := t.info(s.cfg.Build)
	return Reply{Term: &info}
}

// screenInfo is the screen, with up to lines of scrollback above it.
// It is given only for a caught-up screen the holder vouches for (holder
// hardening G1); else the state says why not.
func (t *terminal) screenInfo(lines int) (*ScreenInfo, string) {
	var snap screen.Snapshot
	var m screen.Modes
	if st := t.view(lagWait, func(s screen.Screen) { snap, m = s.Snapshot(lines), s.Modes() }); st != ScreenOK {
		return nil, st
	}
	plain := snap.Plain()
	var out []string
	if plain != "" {
		out = splitLines(plain)
	}
	return &ScreenInfo{Lines: out, Styled: snap.ANSI(), CursorRow: snap.CursorY, CursorCol: snap.CursorX,
		BracketedPaste: m.BracketedPaste, AltScreen: m.AltScreen, Cols: snap.Cols, Rows: snap.Rows}, ScreenOK
}

func splitLines(s string) []string {
	var out []string
	start := 0
	for i := 0; i < len(s); i++ {
		if s[i] == '\n' {
			out = append(out, s[start:i])
			start = i + 1
		}
	}
	return append(out, s[start:])
}

// readTermsFile is the last terminal number a previous holder gave (Config.
// TermsFile); 0 when there is none or it cannot be read.
func readTermsFile(path string) int {
	if path == "" {
		return 0
	}
	b, err := os.ReadFile(path)
	if err != nil {
		return 0
	}
	n, err := strconv.Atoi(strings.TrimSpace(string(b)))
	if err != nil || n < 0 {
		return 0
	}
	return n
}

// writeTermsFile records n, replacing the file whole (best effort: a holder
// that cannot write it still numbers on within its own process).
func writeTermsFile(path string, n int) {
	if path == "" {
		return
	}
	if os.MkdirAll(filepath.Dir(path), 0o700) != nil {
		return
	}
	tmp := path + ".tmp"
	if os.WriteFile(tmp, []byte(strconv.Itoa(n)+"\n"), 0o600) != nil {
		return
	}
	_ = os.Rename(tmp, path)
}

func (s *Server) newScreen(cols, rows int) screen.Screen {
	if s.cfg.newScreen != nil {
		return s.cfg.newScreen(cols, rows, s.cfg.Scrollback)
	}
	return screen.New(cols, rows, s.cfg.Scrollback)
}
