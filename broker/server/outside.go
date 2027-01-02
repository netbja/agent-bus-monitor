package server

import (
	"context"
	"crypto/ed25519"
	"crypto/tls"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/netbja/agent-bus-monitor/broker"
	"github.com/netbja/agent-bus-monitor/broker/external"
	"github.com/netbja/agent-bus-monitor/broker/wire"
)

// What external agents may take of the broker, apart from the team's own.
const (
	outsideConns   = 32
	outsideEach    = 8               // for one agent
	outsideShake   = 5 * time.Second // to prove its key
	outsideRequest = 1 << 20
	outsideRetry   = 30 * time.Second // between two tries of a port that another program has
	outsideSay     = time.Minute      // between two lines of the log on one agent's refusals
)

// outside is the entry of the external agents: a port on 127.0.0.1, open only while the
// person lets one in.
type outside struct {
	mu      sync.Mutex
	book    external.Book
	trouble error // why nobody can connect: the book does not read, or the port is taken
	unread  bool  // it is the book: nothing is written over it
	ln      net.Listener
	retry   *time.Timer
	ended   bool
	conns   map[net.Conn]string // whose each one is, "" until it has proved its key
	seen    map[string]time.Time
	refused map[string]time.Time // the last line of the log on each one's refusals
}

func (s *Server) startOutside() {
	o := &s.outside
	o.mu.Lock()
	defer o.mu.Unlock()
	o.conns, o.seen, o.refused = map[net.Conn]string{}, map[string]time.Time{}, map[string]time.Time{}
	if o.book, o.trouble = external.ReadBook(external.BookPath(s.cfg.Dir)); o.trouble != nil {
		o.unread = true
		s.cfg.Log("no external agent is let in: %v", o.trouble)
		return
	}
	s.listenOutside()
}

// listenOutside opens the port if somebody is let in, or tries again later. o.mu is held.
func (s *Server) listenOutside() {
	o := &s.outside
	if o.ln != nil || o.ended || len(o.book.Agents) == 0 {
		return
	}
	ln, err := net.Listen("tcp4", fmt.Sprintf("127.0.0.1:%d", o.book.Port))
	if err != nil {
		if o.trouble == nil {
			s.cfg.Log("external agents cannot connect: %v; tried again every %v", err, outsideRetry)
		}
		o.trouble = err
		o.retry = time.AfterFunc(outsideRetry, func() {
			o.mu.Lock()
			defer o.mu.Unlock()
			s.listenOutside()
		})
		return
	}
	s.acceptOutside(ln)
}

// acceptOutside serves ln. o.mu is held.
func (s *Server) acceptOutside(ln net.Listener) {
	o := &s.outside
	o.ln, o.trouble = ln, nil
	if o.retry != nil {
		o.retry.Stop()
	}
	s.cfg.Log("external agents connect at %s", ln.Addr())
	s.serving.Add(1)
	go func() {
		defer s.serving.Done()
		for {
			c, err := ln.Accept()
			if errors.Is(err, net.ErrClosed) {
				return
			}
			if err != nil { // no descriptor left: some will be
				time.Sleep(100 * time.Millisecond)
				continue
			}
			o.mu.Lock()
			full := o.ended || len(o.conns) >= outsideConns
			if !full {
				o.conns[c] = ""
				s.serving.Add(1)
			}
			o.mu.Unlock()
			if full {
				c.Close()
				continue
			}
			go s.serveOutside(c)
		}
	}()
}

func (s *Server) stopOutside() {
	o := &s.outside
	o.mu.Lock()
	defer o.mu.Unlock()
	o.ended = true
	o.close()
	for c, name := range o.conns {
		if name == "" { // the others are told that the broker stops
			c.Close()
		}
	}
}

// close closes the port. o.mu is held.
func (o *outside) close() {
	if o.retry != nil {
		o.retry.Stop()
	}
	if o.ln != nil {
		o.ln.Close()
		o.ln = nil
	}
}

// serveOutside answers one external agent, once it has proved its key.
func (s *Server) serveOutside(raw net.Conn) {
	o := &s.outside
	defer s.serving.Done()
	defer raw.Close()
	defer func() {
		o.mu.Lock()
		delete(o.conns, raw)
		o.mu.Unlock()
	}()
	o.mu.Lock()
	conf, err := o.book.Server(func(k ed25519.PublicKey) bool {
		o.mu.Lock()
		defer o.mu.Unlock()
		_, ok := o.book.Of(k)
		return ok
	})
	o.mu.Unlock()
	if err != nil {
		s.cfg.Log("an external agent: %v", err)
		return
	}
	c := tls.Server(raw, conf)
	_ = raw.SetDeadline(time.Now().Add(outsideShake))
	if err := c.Handshake(); err != nil {
		if errors.Is(err, external.ErrNotAllowed) {
			s.sayRefused("", "a connection at %s: %v", o.address(), err)
			// What it sent after its key is read before the end: unread, it would
			// have the system drop the refusal on its way.
			_ = raw.(*net.TCPConn).CloseWrite()
			_, _ = io.CopyN(io.Discard, raw, outsideRequest)
		}
		return
	}
	_ = raw.SetDeadline(time.Time{})
	key := external.KeyOf(c.ConnectionState())
	o.mu.Lock()
	a, ok := o.book.Of(key) // again: it may have been removed meanwhile
	n := 0
	for _, name := range o.conns {
		if name == a.Name {
			n++
		}
	}
	if ok && n < outsideEach {
		o.conns[raw] = a.Name
	}
	o.mu.Unlock()
	switch {
	case !ok:
		return
	case n >= outsideEach:
		s.answer(c, wire.Answer{Error: &wire.Error{Kind: "failed", Text: fmt.Sprintf("broker: %s has %d connections already", a.Name, n)}})
		return
	}
	s.mu.Lock()
	s.conns[c] = true
	s.mu.Unlock()
	defer func() {
		s.mu.Lock()
		delete(s.conns, c)
		s.mu.Unlock()
	}()
	s.talk(c, caller{external: key, name: a.Name, most: outsideRequest})
}

func (o *outside) address() string {
	o.mu.Lock()
	defer o.mu.Unlock()
	return fmt.Sprintf("127.0.0.1:%d", o.book.Port)
}

// sayRefused logs a refusal, at most one a minute for each agent: it can be made to
// happen at will.
func (s *Server) sayRefused(name, format string, a ...any) {
	o := &s.outside
	o.mu.Lock()
	now := time.Now()
	quiet := now.Sub(o.refused[name]) < outsideSay
	if !quiet {
		o.refused[name] = now
	}
	o.mu.Unlock()
	if !quiet {
		s.cfg.Log("refused "+format, a...)
	}
}

// agentOf is who's agent as the person lets it in now.
func (s *Server) agentOf(who caller) (external.Agent, error) {
	o := &s.outside
	o.mu.Lock()
	defer o.mu.Unlock()
	a, ok := o.book.Of(who.external)
	if !ok {
		return a, &broker.Error{Kind: broker.ErrDenied, Text: fmt.Sprintf("broker: %s is no longer let in", who.name)}
	}
	o.seen[a.Name] = time.Now()
	return a, nil
}

// mayOpen refuses an external agent a project that is not among its own, and the
// projects as a whole.
func (s *Server) mayOpen(who caller, project string) error {
	if who.external == nil {
		return nil
	}
	a, err := s.agentOf(who)
	if err == nil && !slices.Contains(a.Projects, project) {
		err = &broker.Error{Kind: broker.ErrDenied, Text: fmt.Sprintf("broker: the person lets %s into %v, not %q", a.Name, a.Projects, project)}
	}
	return err
}

// checked is an external agent's request on project, or its refusal.
func (s *Server) checked(here context.Context, b broker.Broker, who caller, project string, r wire.Request) (wire.Request, error) {
	if err := s.mayOpen(who, project); err != nil {
		return r, err
	}
	a, err := s.agentOf(who)
	if err != nil {
		return r, err
	}
	out, err := external.Check(here, b, a, r)
	if errors.Is(err, broker.ErrDenied) {
		s.sayRefused(a.Name, "%s in %s: %v", a.Name, project, err)
	}
	return out, err
}

// externals makes the change, if any, and says who is let in. Who asks was checked (personal).
func (s *Server) externals(c wire.ExternalsChange) (*wire.Externals, error) {
	invalid := func(format string, a ...any) error {
		return &broker.Error{Kind: broker.ErrInvalid, Text: "broker: " + fmt.Sprintf(format, a...)}
	}
	if c.Allow != nil && c.Remove != "" {
		return nil, invalid("one change at a time")
	}
	if a := c.Allow; a != nil {
		if !s.cfg.ValidProject(a.Name) { // an agent's name follows the same rule
			return nil, invalid("invalid agent name %q", a.Name)
		}
		if r := external.Right(a.Right); r != external.Read && r != external.TakePart {
			return nil, invalid("a right is %q or %q, not %q", external.TakePart, external.Read, a.Right)
		}
		there, err := s.list()
		if err != nil {
			return nil, err
		}
		if len(a.Projects) == 0 {
			return nil, invalid("no project for %s", a.Name)
		}
		for _, p := range a.Projects {
			if !slices.ContainsFunc(there, func(w wire.Project) bool { return w.Name == p }) {
				return nil, noProject(p)
			}
		}
	}
	o := &s.outside
	o.mu.Lock()
	defer o.mu.Unlock()
	if o.ended {
		return nil, context.Canceled
	}
	if o.unread && (c.Allow != nil || c.Remove != "") {
		return nil, refused("%v", o.trouble)
	}
	if c.Allow != nil && !c.Replace {
		for _, a := range o.book.Agents {
			if a.Name == c.Allow.Name {
				return nil, invalid("%s is let in already (%s, in %s): external add --replace gives it a new pass, with the right and the projects of that command", a.Name, a.Right, strings.Join(a.Projects, ", "))
			}
		}
	}
	var out wire.Externals
	switch {
	case c.Allow != nil:
		pass, err := s.allow(external.Agent{Name: c.Allow.Name, Projects: c.Allow.Projects, Right: external.Right(c.Allow.Right)})
		if err != nil {
			return nil, refused("%v", err)
		}
		if out.Pass, err = json.Marshal(pass); err != nil {
			return nil, refused("%v", err)
		}
	case c.Remove != "":
		next, was := o.book.Remove(c.Remove)
		if !was {
			return nil, invalid("no external agent %q is let in", c.Remove)
		}
		if err := next.Write(external.BookPath(s.cfg.Dir)); err != nil {
			return nil, refused("%v", err)
		}
		o.book = next
		s.cut(c.Remove)
		s.cfg.Log("external agent %s is no longer let in", c.Remove)
		if len(next.Agents) == 0 {
			o.close()
			o.trouble = nil
		}
	}
	for _, a := range o.book.Agents {
		x := wire.ExternalAgent{Name: a.Name, Projects: a.Projects, Right: string(a.Right), Added: a.Added, Seen: o.seen[a.Name]}
		for _, name := range o.conns {
			if name == a.Name {
				x.Open++
			}
		}
		out.Agents = append(out.Agents, x)
	}
	if len(o.book.Agents) > 0 {
		out.Address = fmt.Sprintf("127.0.0.1:%d", o.book.Port)
	}
	if o.trouble != nil {
		out.Trouble = o.trouble.Error()
	}
	return &out, nil
}

// allow lets a in, and opens the port for the first one. The port is kept in the book:
// the passes name it. o.mu is held.
func (s *Server) allow(a external.Agent) (external.Pass, error) {
	o := &s.outside
	next := o.book
	var ln net.Listener
	if next.Port == 0 {
		var err error
		if ln, err = net.Listen("tcp4", "127.0.0.1:0"); err != nil {
			return external.Pass{}, err
		}
		next.Port = ln.Addr().(*net.TCPAddr).Port
	}
	next, pass, err := next.Allow(a.Name, a.Projects, a.Right, time.Now())
	if err == nil {
		err = next.Write(external.BookPath(s.cfg.Dir))
	}
	if err != nil {
		if ln != nil {
			ln.Close()
		}
		return external.Pass{}, err
	}
	o.book = next
	s.cut(a.Name) // those of its former key
	if ln != nil {
		s.acceptOutside(ln)
	} else {
		s.listenOutside()
	}
	s.cfg.Log("external agent %s is let into %v (%s)", a.Name, a.Projects, a.Right)
	return pass, nil
}

// cut ends the connections of an agent. o.mu is held.
func (s *Server) cut(name string) {
	for c, whose := range s.outside.conns {
		if whose == name {
			c.Close()
		}
	}
}
