// Package server is the native broker: one process that owns every project's file
// and answers over a unix socket. The design is
// docs/superpowers/specs/2026-12-23-native-broker-design.md.
package server

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"net"
	"os"
	"sync"
	"time"

	"github.com/netbja/agent-bus-monitor/broker"
	"github.com/netbja/agent-bus-monitor/broker/sqlitebroker"
	"github.com/netbja/agent-bus-monitor/broker/wire"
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

	// For the tests; 0 is the default.
	Idle     time.Duration // how long a project nobody uses stays open
	Slow     time.Duration // how long a client may take to say hello, or to read an answer
	MaxConns int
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
	conns    map[*net.UnixConn]bool
	projects map[string]*project
}

// project is one that somebody uses, or did a moment ago.
type project struct {
	users int         // under Server.mu
	timer *time.Timer // to its closing, while nobody uses it

	mu    sync.Mutex // held while the file is opened or closed
	store *sqlitebroker.Store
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
	if err := prepare(cfg.Dir); err != nil {
		return nil, err
	}
	l, err := lock(cfg.Dir)
	if err != nil {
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
	s := &Server{cfg: cfg, lock: l, ln: ln, conns: map[*net.UnixConn]bool{}, projects: map[string]*project{}}
	s.stopping, s.stop = context.WithCancel(context.Background())
	return s, nil
}

// Serve answers until ctx ends. Then it accepts nobody, answers every request it
// has read, tells each client that it did nothing else (they ask the next broker),
// closes the files and gives the directory back.
func (s *Server) Serve(ctx context.Context) error {
	defer context.AfterFunc(ctx, func() { s.ln.Close() })()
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
		in.Buffer(nil, wire.MaxRequest)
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
	for line := range lines {
		r, err := wire.Parse(line)
		var a wire.Answer
		switch {
		case err != nil:
		case r.Op == wire.OpHello:
			if err = s.greet(r.Hello, name); err == nil && r.Hello.Project == "" { // who only asks who answers
				a = wire.Answer{Hello: &broker.Hello{Protocol: broker.Protocol, Time: time.Now(), Caller: s.caller(peer.PID)}, Build: s.cfg.Build}
				break
			}
			if err == nil && p == nil {
				if p, err = s.use(r.Hello.Project); err == nil {
					name = r.Hello.Project
					defer s.leave(name, p)
					s.readUntil(c, time.Time{})
				}
			}
			if err == nil {
				var h broker.Hello
				if h, err = p.store.Hello(here); err == nil {
					h.Caller = s.caller(peer.PID)
					a = wire.Answer{Hello: &h, Build: s.cfg.Build}
				}
			}
		case p == nil:
			err = &broker.Error{Kind: broker.ErrInvalid, Text: "broker: hello comes first"}
		default:
			a, err = s.do(here, p.store, r)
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
		if !s.answer(c, a) || p == nil {
			return
		}
	}
	if errors.Is(broken, bufio.ErrTooLong) {
		s.answer(c, wire.Answer{Error: wire.ErrorOf(wire.TooLong())})
	} else if s.stopping.Err() != nil && here.Err() == nil {
		s.answer(c, wire.Answer{Closing: true})
	}
}

// readUntil sets how long c may stay silent, which a stop ends at once.
func (s *Server) readUntil(c *net.UnixConn, at time.Time) {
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
func (s *Server) answer(c *net.UnixConn, a wire.Answer) bool {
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

// caller names the process at the other end. It is reported, and decides nothing.
func (s *Server) caller(pid int) string {
	start, err := s.cfg.ProcStart(pid)
	if err != nil {
		return fmt.Sprintf("pid:%d", pid)
	}
	return fmt.Sprintf("pid:%d:%d", pid, start)
}

// greet checks a hello. now is the project the connection has, "" before the first.
func (s *Server) greet(g *wire.Greeting, now string) error {
	switch {
	case g == nil:
		return &broker.Error{Kind: broker.ErrInvalid, Text: "broker: an empty hello"}
	case g.Protocol != broker.Protocol:
		return &broker.Error{Kind: broker.ErrFailed, Text: fmt.Sprintf("broker: this one (build %s) speaks protocol %d, agentbus %s protocol %d", s.cfg.Build, broker.Protocol, g.Build, g.Protocol)}
	case g.Project != "" && !s.cfg.ValidProject(g.Project):
		return &broker.Error{Kind: broker.ErrInvalid, Text: fmt.Sprintf("broker: invalid project name %q", g.Project)}
	case now != "" && now != g.Project:
		return &broker.Error{Kind: broker.ErrInvalid, Text: fmt.Sprintf("broker: this connection is %s's", now)}
	}
	return nil
}

// do runs a request. here ends when the client goes; a wait ends too when the
// broker stops.
func (s *Server) do(here context.Context, b broker.Broker, r wire.Request) (a wire.Answer, err error) {
	missing := func() error {
		return &broker.Error{Kind: broker.ErrInvalid, Text: fmt.Sprintf("broker: an empty %s", r.Op)}
	}
	waiting := func(wait time.Duration) (context.Context, func()) {
		if wait <= 0 {
			return here, func() {}
		}
		ctx, cancel := context.WithCancel(here)
		stop := context.AfterFunc(s.stopping, cancel)
		return ctx, func() { stop(); cancel() }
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
		ctx, end := waiting(r.Read.Wait)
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
		ctx, end := waiting(r.Take.Wait)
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

// use gives the project, its file open, until leave.
func (s *Server) use(name string) (*project, error) {
	s.mu.Lock()
	p := s.projects[name]
	if p == nil {
		p = &project{}
		s.projects[name] = p
	}
	p.users++
	if p.timer != nil {
		p.timer.Stop()
	}
	s.mu.Unlock()
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.store != nil {
		return p, nil
	}
	path := ProjectFile(s.cfg.Dir, name)
	_, err := os.Stat(path)
	if errors.Is(err, fs.ErrNotExist) {
		err = &broker.Error{Kind: broker.ErrNoProject, Text: fmt.Sprintf("broker: there is no project %s", name)}
	} else if err == nil {
		if p.store, err = sqlitebroker.Open(path, name); err != nil {
			s.cfg.Log("%s does not open: %v", name, err)
		}
	}
	if err != nil {
		s.leave(name, p)
		return nil, err
	}
	s.cfg.Log("%s opened", name)
	return p, nil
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
