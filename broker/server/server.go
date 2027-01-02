// Package server is the native broker: one process that owns every project's file
// and answers over a unix socket. The design is
// docs/superpowers/specs/2026-12-23-native-broker-design.md.
package server

import (
	"bufio"
	"bytes"
	"context"
	"crypto/ed25519"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net"
	"os"
	"sync"
	"time"

	"github.com/netbja/agent-bus-monitor/broker"
	"github.com/netbja/agent-bus-monitor/broker/sqlitebroker"
	"github.com/netbja/agent-bus-monitor/broker/wire"
	"github.com/netbja/agent-bus-monitor/internal/livebroker"
	"github.com/netbja/agent-bus-monitor/internal/unixpeer"
)

// Config is what a Server is given.
type Config struct {
	Dir   string // where its socket, its lock and the projects' files are
	Build string // this program's, told to who says hello
	// ValidProject is whether a name can be a project's: it becomes a file's.
	ValidProject func(name string) bool
	// ProcStart is when a process started, which tells it from a later one of the
	// same pid.
	ProcStart func(pid int) (uint64, error)
	Log       func(format string, a ...any)
	// Person guards what is the person's alone to write; nil: anybody writes it.
	Person *Person

	// For the tests; 0 is the default.
	Idle     time.Duration // how long a project nobody uses stays open
	Slow     time.Duration // how long a client may take to say hello, or to read an answer
	MaxConns int
}

// Person is the rule of the records that the person alone writes.
type Person struct {
	Only func(broker.Key) bool // whether the record is one
	// Check is nil when the process is the person's own. Its error says why it is
	// not, or cannot be told to be. each calls f with every project there is.
	Check func(ctx context.Context, pid int, start uint64, each func(f func(project string, b broker.Broker) error) error) error
}

// Server answers the clients of one directory's projects.
type Server struct {
	cfg  Config
	lock *os.File
	ln   *net.UnixListener

	stopping context.Context // done when no more is accepted: whoever waits is let go
	stop     context.CancelFunc
	serving  sync.WaitGroup

	mu       sync.Mutex
	conns    map[net.Conn]bool
	projects map[string]*project

	changes changes
	outside outside // the external agents
}

// project is one that somebody uses, or did a moment ago.
type project struct {
	users int         // under Server.mu
	timer *time.Timer // to its closing, while nobody uses it

	mu    sync.Mutex          // held while the file is opened, closed or replaced
	store *sqlitebroker.Store // nil: closed
}

// Listen takes the directory and listens. When it returns, a client can connect.
func Listen(cfg Config) (*Server, error) {
	if cfg.Idle == 0 {
		cfg.Idle = 10 * time.Minute
	}
	if cfg.Slow == 0 {
		cfg.Slow = 10 * time.Second
	}
	if cfg.MaxConns == 0 {
		cfg.MaxConns = 256
	}
	if err := livebroker.Refuse(cfg.Dir); err != nil {
		return nil, err
	}
	if err := prepare(cfg.Dir); err != nil {
		return nil, err
	}
	l, err := lock(cfg.Dir)
	if err != nil {
		return nil, err
	}
	if err := tidy(cfg.Dir); err != nil {
		l.Close()
		return nil, err
	}
	// Whoever left a socket there is dead: this process has the lock.
	path := wire.Socket(cfg.Dir)
	if err := os.Remove(path); err != nil && !errors.Is(err, fs.ErrNotExist) {
		l.Close()
		return nil, err
	}
	ln, err := net.ListenUnix("unix", &net.UnixAddr{Name: path, Net: "unix"})
	if err == nil {
		if err = os.Chmod(path, 0o600); err != nil {
			ln.Close()
		}
	}
	if err != nil {
		l.Close()
		return nil, err
	}
	s := &Server{cfg: cfg, lock: l, ln: ln, conns: map[net.Conn]bool{}, projects: map[string]*project{}, changes: newChanges()}
	s.stopping, s.stop = context.WithCancel(context.Background())
	return s, nil
}

// Serve answers until ctx ends. Then it accepts nobody, answers every request it
// has read, tells each client that it did nothing else (they ask the next broker),
// closes the files and gives the directory back.
func (s *Server) Serve(ctx context.Context) error {
	defer context.AfterFunc(ctx, func() { s.ln.Close() })()
	s.startOutside()
	var err error
	for {
		var c *net.UnixConn
		if c, err = s.ln.AcceptUnix(); err != nil {
			var temporary interface{ Temporary() bool }
			if ctx.Err() == nil && errors.As(err, &temporary) && temporary.Temporary() { // no descriptor left: some will be
				s.cfg.Log("accept: %v", err)
				time.Sleep(100 * time.Millisecond)
				continue
			}
			break
		}
		s.serving.Add(1)
		go s.serve(c)
	}
	s.stop()
	s.stopOutside()
	s.mu.Lock()
	for c := range s.conns {
		_ = c.SetReadDeadline(time.Now())
	}
	s.mu.Unlock()
	s.serving.Wait()
	s.mu.Lock()
	defer s.mu.Unlock()
	for name, p := range s.projects {
		if p.timer != nil {
			p.timer.Stop()
		}
		s.closeStore(name, p)
	}
	s.lock.Close()
	if ctx.Err() != nil {
		return nil
	}
	return err
}

// serve answers one client, one request after the other.
func (s *Server) serve(c *net.UnixConn) {
	defer s.serving.Done()
	defer c.Close()
	peer, err := unixpeer.Of(c)
	if err != nil || peer.UID != os.Getuid() {
		s.cfg.Log("refused a connection: pid %d, uid %d, %v", peer.PID, peer.UID, err)
		return
	}
	who := caller{pid: peer.PID, most: wire.MaxRequest}
	who.start, who.err = s.cfg.ProcStart(peer.PID) // now: its pid may be another's later
	s.mu.Lock()
	full := len(s.conns) >= s.cfg.MaxConns
	if !full {
		s.conns[c] = true
	}
	s.mu.Unlock()
	if full {
		s.cfg.Log("refused pid %d: %d connections already", peer.PID, s.cfg.MaxConns)
		s.answer(c, wire.Answer{Error: &wire.Error{Kind: "failed", Text: fmt.Sprintf("broker: it has %d connections already", s.cfg.MaxConns)}})
		return
	}
	defer func() {
		s.mu.Lock()
		delete(s.conns, c)
		s.mu.Unlock()
	}()
	s.talk(c, who)
}

// talk answers who's requests on c until one of the two goes.
func (s *Server) talk(c net.Conn, who caller) {
	// The lines are read apart, so that a client that goes is seen while its
	// request waits.
	here, gone := context.WithCancel(context.Background())
	defer gone()
	lines := make(chan []byte)
	var broken error // why the lines ended, once they have
	s.readUntil(c, time.Now().Add(s.cfg.Slow))
	go func() {
		defer close(lines)
		in := bufio.NewScanner(c)
		in.Buffer(nil, who.most)
		in.Split(whole)
		for in.Scan() {
			select {
			case lines <- bytes.Clone(in.Bytes()):
			case <-here.Done():
				return
			}
		}
		broken = in.Err()
		if s.stopping.Err() == nil {
			gone()
		}
	}()

	var name string // the project, once hello was said
	var p *project
	var admin *admin // once a hello named none
	for line := range lines {
		r, err := wire.Parse(line)
		var a wire.Answer
		switch {
		case err != nil:
		case r.Op == wire.OpHello:
			if err = s.greet(r.Hello, name, p != nil || admin != nil); err != nil {
				break
			}
			if p == nil && admin == nil {
				if err = s.mayOpen(who, r.Hello.Project); err != nil {
					break
				}
				if r.Hello.Project == "" {
					admin = s.newAdmin()
					defer admin.end()
				} else if p, err = s.use(r.Hello.Project); err != nil {
					break
				} else {
					name = r.Hello.Project
					defer s.leave(name, p)
				}
				s.readUntil(c, time.Time{})
			}
			a = wire.Answer{Hello: &broker.Hello{Protocol: broker.Protocol, Project: name, Time: time.Now(), Caller: who.String(), PersonOnly: s.cfg.Person != nil, Agent: who.agent()}, Build: s.cfg.Build}
		case admin != nil:
			if err = s.personal(here, who, r); err != nil {
				admin.end()
				break
			}
			a, err = admin.do(here, r)
		case p == nil:
			err = &broker.Error{Kind: broker.ErrInvalid, Text: "broker: hello comes first"}
		default:
			if err = s.personal(here, who, r); err != nil {
				break
			}
			a, err = s.ask(here, c, who, name, p, r)
		}
		if err != nil {
			// Nobody is there to be told, or the wait is to be asked of the next broker.
			if errors.Is(err, context.Canceled) {
				if here.Err() == nil {
					s.answer(c, wire.Answer{Closing: true})
				}
				return
			}
			a = wire.Answer{Error: wire.ErrorOf(err)}
		}
		if !s.answer(c, a) || p == nil && admin == nil {
			return
		}
	}
	if errors.Is(broken, bufio.ErrTooLong) {
		s.answer(c, wire.Answer{Error: wire.ErrorOf(wire.TooLong(who.most))})
	} else if s.stopping.Err() != nil && here.Err() == nil {
		s.answer(c, wire.Answer{Closing: true})
	}
}

// readUntil sets how long c may stay silent, which a stop ends at once.
func (s *Server) readUntil(c net.Conn, at time.Time) {
	_ = c.SetReadDeadline(at)
	if s.stopping.Err() != nil { // Serve may have set its own just before
		_ = c.SetReadDeadline(time.Now())
	}
}

// whole splits lines. A last one with no end was cut short: it is no request.
func whole(data []byte, atEOF bool) (int, []byte, error) {
	if i := bytes.IndexByte(data, '\n'); i >= 0 {
		return i + 1, data[:i], nil
	}
	if atEOF {
		return len(data), nil, nil
	}
	return 0, nil, nil
}

// answer sends a, false when the client is gone or does not read it in time.
func (s *Server) answer(c net.Conn, a wire.Answer) bool {
	line, err := json.Marshal(a)
	if err != nil {
		line, _ = json.Marshal(wire.Answer{Error: wire.ErrorOf(err)})
	}
	_ = c.SetWriteDeadline(time.Now().Add(s.cfg.Slow))
	_, err = c.Write(append(line, '\n'))
	if errors.Is(err, os.ErrDeadlineExceeded) {
		s.cfg.Log("a client did not read its answer in %v: disconnected", s.cfg.Slow)
	}
	return err == nil
}

// caller is the process at the other end, as it was when it connected.
type caller struct {
	pid   int
	start uint64
	err   error // its start is not known
	most  int   // the longest request it may send

	external ed25519.PublicKey // an external agent's, which has no process here
	name     string            // that agent's
}

// agent is the external agent's name, "" for a process.
func (c caller) agent() string { return c.name }

func (c caller) String() string {
	if c.external != nil {
		return "external:" + c.name
	}
	if c.err != nil {
		return fmt.Sprintf("pid:%d", c.pid)
	}
	return fmt.Sprintf("pid:%d:%d", c.pid, c.start)
}

// personal refuses r when it writes a record that is the person's alone, or puts a
// whole project, which may hold one, unless who is the person's own process. Every
// request goes through it.
func (s *Server) personal(here context.Context, who caller, r wire.Request) error {
	if s.cfg.Person == nil {
		return nil
	}
	if r.Op == wire.OpRestore {
		replaced := ""
		if r.Restore != nil {
			replaced = r.Restore.Project
		}
		return s.person(here, who, "a whole project", replaced)
	}
	if x := r.Externals; x != nil && (x.Allow != nil || x.Remove != "") {
		return s.person(here, who, "the list of external agents", "")
	}
	for _, w := range r.Writes() {
		if s.cfg.Person.Only(w.Key) {
			return s.person(here, who, string(w.Key), "")
		}
	}
	return nil
}

// person refuses who to write what, unless it is the person's own process. replaced is
// the project that a restore puts, "" for none: when its file is damaged nobody can say
// which agents it had, and it does not stand in the way of what repairs it. Who asks is
// judged on all else, and on the agents of every other project.
func (s *Server) person(here context.Context, who caller, what, replaced string) error {
	if who.external != nil {
		return &broker.Error{Kind: broker.ErrDenied, Text: fmt.Sprintf("broker: only the person writes %s, and %s is an external agent", what, who.name)}
	}
	err := who.err
	if err == nil {
		err = s.cfg.Person.Check(here, who.pid, who.start, func(f func(string, broker.Broker) error) error { return s.each(replaced, f) })
	}
	if err == nil {
		return nil
	}
	if here.Err() != nil {
		return context.Canceled
	}
	s.cfg.Log("refused pid %d to write %s: %v", who.pid, what, err)
	return &broker.Error{Kind: broker.ErrDenied, Text: fmt.Sprintf("broker: only the person writes %s, and %v", what, err)}
}

// each calls f with every project there is, but replaced when its file is damaged.
func (s *Server) each(replaced string, f func(project string, b broker.Broker) error) error {
	all, err := s.list()
	if err != nil {
		return err
	}
	for _, one := range all {
		err := s.with(one.Name, f)
		switch {
		case err == nil, errors.Is(err, broker.ErrNoProject): // deleted meanwhile
		case one.Name == replaced && sqlitebroker.Damaged(err):
			s.cfg.Log("%s is damaged, and a restore replaces it: which agents it had is not known", one.Name)
		default:
			return fmt.Errorf("%s: %w", one.Name, err)
		}
	}
	return nil
}

// with calls f with the project name.
func (s *Server) with(name string, f func(project string, b broker.Broker) error) error {
	p, err := s.use(name)
	if err != nil {
		return err
	}
	defer s.leave(name, p)
	for {
		b, err := s.open(name, p)
		if err == nil {
			err = f(name, b)
		}
		if !errors.Is(err, sqlitebroker.ErrClosed) { // else replaced meanwhile: again
			return err
		}
	}
}

// greet checks a hello. now is the project the connection has once it was greeted,
// "" for none.
func (s *Server) greet(g *wire.Greeting, now string, greeted bool) error {
	switch {
	case g == nil:
		return &broker.Error{Kind: broker.ErrInvalid, Text: "broker: an empty hello"}
	case g.Protocol != broker.Protocol:
		return &broker.Error{Kind: broker.ErrFailed, Text: fmt.Sprintf("broker: this one (build %s) speaks protocol %d, agentbus %s protocol %d", s.cfg.Build, broker.Protocol, g.Build, g.Protocol)}
	case g.Project != "" && !s.cfg.ValidProject(g.Project):
		return &broker.Error{Kind: broker.ErrInvalid, Text: fmt.Sprintf("broker: invalid project name %q", g.Project)}
	case greeted && now != g.Project:
		whose := now + "'s"
		if now == "" {
			whose = "for no project"
		}
		return &broker.Error{Kind: broker.ErrInvalid, Text: "broker: this connection is " + whose}
	}
	return nil
}

// ask runs a request on the project's file as it is now. One that found the file
// just closed, to be replaced or deleted, was not done: it is asked again.
func (s *Server) ask(here context.Context, c net.Conn, who caller, name string, p *project, r wire.Request) (a wire.Answer, err error) {
	began, asked := time.Now(), r
	for {
		b, err := s.open(name, p)
		if err != nil {
			return a, err
		}
		if who.external != nil { // judged on the file as it is now
			if r, err = s.checked(here, b, who, name, asked); errors.Is(err, sqlitebroker.ErrClosed) {
				continue
			} else if err != nil {
				return a, err
			}
		}
		// Opening may have waited for a restore: the wait ends when it was to, and
		// one that is over still looks once.
		left := func(wait time.Duration) time.Duration {
			if wait <= 0 {
				return wait
			}
			return max(wait-time.Since(began), 0)
		}
		if asked.Read != nil {
			now := *asked.Read
			now.Wait = left(now.Wait)
			r.Read = &now
		}
		if asked.Take != nil {
			now := *asked.Take
			now.Wait = left(now.Wait)
			r.Take = &now
		}
		if r.Op == wire.OpSave {
			a, err = s.save(here, c, b)
		} else {
			a, err = s.do(here, b, r)
		}
		if !errors.Is(err, sqlitebroker.ErrClosed) {
			return a, err
		}
	}
}

// save sends the project's whole file, part by part.
func (s *Server) save(here context.Context, c net.Conn, b *sqlitebroker.Store) (wire.Answer, error) {
	out := &parts{send: func(p []byte) bool {
		sent := s.answer(c, wire.Answer{Part: p})
		if !sent {
			c.Close() // a line may be cut: nothing can follow it
		}
		return sent
	}}
	w := bufio.NewWriterSize(out, wire.MaxPart)
	err := b.SaveTo(here, struct{ io.Writer }{w}) // not its ReadFrom, whose parts are smaller
	if err == nil {
		err = w.Flush()
	}
	if err != nil && out.bytes > 0 && !errors.Is(err, context.Canceled) {
		s.cfg.Log("a copy was cut short: %v", err)
	}
	return wire.Answer{Saved: &wire.Saved{Bytes: out.bytes}}, err
}

type parts struct {
	send  func([]byte) bool
	bytes int64
}

func (p *parts) Write(b []byte) (int, error) {
	if !p.send(b) {
		return 0, context.Canceled // nobody is there
	}
	p.bytes += int64(len(b))
	return len(b), nil
}

// do runs a request. here ends when the client goes; a wait ends too when the
// broker stops.
func (s *Server) do(here context.Context, b broker.Broker, r wire.Request) (a wire.Answer, err error) {
	missing := func() error {
		return &broker.Error{Kind: broker.ErrInvalid, Text: fmt.Sprintf("broker: an empty %s", r.Op)}
	}
	switch r.Op {
	case wire.OpGet:
		var out broker.Snapshot
		out, err = b.Get(here, r.Get...)
		a.Snapshot = &out
	case wire.OpList:
		a.Records, err = b.List(here, r.List)
	case wire.OpRead:
		if r.Read == nil {
			return a, missing()
		}
		ctx, end := s.waiting(here, r.Read.Wait)
		defer end()
		a.Entries, err = b.Read(ctx, *r.Read)
	case wire.OpApply:
		if r.Apply == nil {
			return a, missing()
		}
		var out broker.Applied
		out, err = b.Apply(here, *r.Apply)
		a.Applied = &out
	case wire.OpTake:
		if r.Take == nil {
			return a, missing()
		}
		ctx, end := s.waiting(here, r.Take.Wait)
		defer end()
		a.Taken, err = b.Take(ctx, *r.Take)
	case wire.OpAck:
		if r.Ack == nil {
			return a, missing()
		}
		err = b.Ack(here, *r.Ack)
	case wire.OpExport:
		var out broker.Copy
		out, err = b.Export(here)
		a.Copy = &out
	default:
		err = &broker.Error{Kind: broker.ErrInvalid, Text: fmt.Sprintf("broker: unknown operation %q", r.Op)}
	}
	return a, err
}

// waiting is here for a request that waits: it ends too when the broker stops.
func (s *Server) waiting(here context.Context, wait time.Duration) (context.Context, func()) {
	if wait <= 0 {
		return here, func() {}
	}
	ctx, cancel := context.WithCancel(here)
	stop := context.AfterFunc(s.stopping, cancel)
	return ctx, func() { stop(); cancel() }
}

// use gives the project, its file open, until leave.
func (s *Server) use(name string) (*project, error) {
	p := s.hold(name)
	if _, err := s.open(name, p); err != nil {
		s.leave(name, p)
		return nil, err
	}
	return p, nil
}

// hold gives the project, there or not, until leave.
func (s *Server) hold(name string) *project {
	s.mu.Lock()
	defer s.mu.Unlock()
	p := s.projects[name]
	if p == nil {
		p = &project{}
		s.projects[name] = p
	}
	p.users++
	if p.timer != nil {
		p.timer.Stop()
	}
	return p
}

func noProject(name string) error {
	return &broker.Error{Kind: broker.ErrNoProject, Text: fmt.Sprintf("broker: there is no project %s", name)}
}

// open gives p's file, opened if it is not. p is held.
func (s *Server) open(name string, p *project) (*sqlitebroker.Store, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.store != nil {
		return p.store, nil
	}
	path := ProjectFile(s.cfg.Dir, name)
	_, err := os.Stat(path)
	if errors.Is(err, fs.ErrNotExist) {
		err = noProject(name)
	} else if err == nil {
		var b *sqlitebroker.Store
		if b, err = sqlitebroker.Open(path, name); err != nil {
			s.cfg.Log("%s does not open: %v", name, err)
		} else {
			b.OnCommit(func() { s.changes.add(name) })
			p.store = b
			if err := sqlitebroker.Forget(path); err != nil {
				s.cfg.Log("%s: the file that a restore replaced: %v", name, err)
			}
		}
	}
	if err != nil {
		return nil, err
	}
	s.cfg.Log("%s opened", name)
	return p.store, nil
}

// leave ends a use. The file is closed when nobody has used it for a while.
func (s *Server) leave(name string, p *project) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if p.users--; p.users > 0 {
		return
	}
	p.timer = time.AfterFunc(s.cfg.Idle, func() {
		s.mu.Lock()
		defer s.mu.Unlock()
		if p.users == 0 && s.projects[name] == p {
			s.closeStore(name, p)
		}
	})
}

// closeStore closes a project nobody uses and forgets it. s.mu is held, so that
// nobody opens the file meanwhile.
func (s *Server) closeStore(name string, p *project) {
	delete(s.projects, name)
	if p.store == nil {
		return
	}
	if err := p.store.Close(); err != nil {
		s.cfg.Log("%s: closing: %v", name, err)
		return
	}
	s.cfg.Log("%s closed", name)
}
