package server

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/netbja/agent-bus-monitor/broker"
	"github.com/netbja/agent-bus-monitor/broker/sqlitebroker"
	"github.com/netbja/agent-bus-monitor/broker/wire"
)

// admin is a connection whose hello named no project. Its requests are about the
// projects themselves.
type admin struct {
	s        *Server
	who      caller
	received *os.File  // the parts of a file, for a restore
	told     time.Time // of the last changes
}

// changesEvery is the least time between two answers to one who watches: what
// changes meanwhile is told once.
const changesEvery = time.Second

func (s *Server) newAdmin(who caller) *admin { return &admin{s: s, who: who} }

func (a *admin) end() {
	if a.received != nil {
		a.received.Close()
		_ = os.Remove(a.received.Name())
		a.received = nil
	}
}

func refused(format string, args ...any) error {
	return &broker.Error{Kind: broker.ErrFailed, Text: "broker: " + fmt.Sprintf(format, args...)}
}

func (a *admin) do(here context.Context, r wire.Request) (out wire.Answer, err error) {
	invalid := func(format string, args ...any) error {
		return &broker.Error{Kind: broker.ErrInvalid, Text: "broker: " + fmt.Sprintf(format, args...)}
	}
	named := func(name string) error {
		if !a.s.cfg.ValidProject(name) {
			return invalid("invalid project name %q", name)
		}
		return nil
	}
	switch r.Op {
	case wire.OpProjects:
		out.Projects, err = a.s.list()
	case wire.OpCreate:
		if r.Create == nil {
			return out, invalid("an empty create")
		}
		if err = named(r.Create.Project); err == nil {
			err = a.s.personal(here, a.who, r.Create.First)
		}
		if err == nil {
			err = a.s.create(r.Create)
		}
	case wire.OpDelete:
		if r.Delete == nil {
			return out, invalid("an empty delete")
		}
		if err = named(r.Delete.Project); err == nil {
			err = a.s.delete(here, r.Delete)
		}
	case wire.OpPart:
		err = a.receive(r.Part)
	case wire.OpRestore:
		defer a.end()
		if r.Restore == nil || a.received == nil {
			return out, invalid("a restore with no file before it")
		}
		if err = named(r.Restore.Project); err == nil { // it may hold any record
			err = a.s.person(here, a.who, "a whole project")
		}
		if err == nil {
			err = a.s.restore(here, r.Restore, a.received)
		}
	case wire.OpInspect:
		if err = named(r.Inspect); err == nil {
			out.Inspected, err = a.s.inspect(here, r.Inspect)
		}
	case wire.OpWatch:
		if r.Watch == nil {
			return out, invalid("an empty watch")
		}
		out.Changes, err = a.watch(here, *r.Watch)
	case wire.OpExternals:
		if r.Externals == nil {
			return out, invalid("an empty externals")
		}
		out.Externals, err = a.s.externals(here, a.who, *r.Externals)
	default:
		err = invalid("%q needs a hello that names a project", r.Op)
	}
	return out, err
}

func (a *admin) receive(part []byte) error {
	if len(part) == 0 || len(part) > wire.MaxPart {
		return &broker.Error{Kind: broker.ErrInvalid, Text: fmt.Sprintf("broker: a part has 1 to %d bytes", wire.MaxPart)}
	}
	if a.received == nil {
		f, err := os.CreateTemp(a.s.cfg.Dir, sqlitebroker.TemporaryPrefix+"*")
		if err != nil {
			return refused("%v", err)
		}
		a.received = f
	}
	if _, err := a.received.Write(part); err != nil {
		a.end() // a part of it is worth nothing
		return refused("%v", err)
	}
	return nil
}

// list is every project of the directory, open or not.
func (s *Server) list() (out []wire.Project, err error) {
	files, err := os.ReadDir(s.cfg.Dir)
	if err != nil {
		return nil, refused("%v", err)
	}
	for _, f := range files {
		name, ok := strings.CutSuffix(f.Name(), ".db")
		if !ok || !s.cfg.ValidProject(name) {
			continue
		}
		p := wire.Project{Name: name}
		p.Bytes, p.Kept = sqlitebroker.Size(ProjectFile(s.cfg.Dir, name))
		out = append(out, p)
	}
	return out, nil
}

// alone runs f with name's file closed. Whoever uses the project waits, then goes
// on with what f left.
func (s *Server) alone(name string, f func(path string) error) error {
	p := s.hold(name)
	defer s.leave(name, p)
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.store != nil {
		b := p.store
		p.store = nil
		if err := b.Close(); err != nil {
			s.cfg.Log("%s: closing: %v", name, err)
		}
	}
	if err := f(ProjectFile(s.cfg.Dir, name)); err != nil {
		s.cfg.Log("%s: %v", name, err)
		return refused("%s: %v", name, err)
	}
	s.changes.add(name)
	return nil
}

func there(path string) (bool, error) {
	_, err := os.Lstat(path)
	if errors.Is(err, fs.ErrNotExist) {
		return false, nil
	}
	return err == nil, err
}

func (s *Server) create(r *wire.Create) error {
	if err := (broker.Change{Writes: r.First}).Check(); err != nil {
		return err
	}
	if yes, err := there(ProjectFile(s.cfg.Dir, r.Project)); err != nil {
		return refused("%v", err)
	} else if yes { // its users are not disturbed
		return refused("%s is there already", r.Project)
	}
	return s.alone(r.Project, func(path string) error {
		err := sqlitebroker.Create(path, r.Project, r.First...)
		if err == nil {
			s.cfg.Log("%s created", r.Project)
		}
		return err
	})
}

func (s *Server) delete(here context.Context, r *wire.Delete) error {
	name := r.Project
	if yes, err := there(ProjectFile(s.cfg.Dir, name)); err != nil {
		return refused("%v", err)
	} else if !yes {
		return noProject(name)
	}
	var left []broker.Record
	gone := false
	err := s.alone(name, func(path string) (err error) {
		yes, err := there(path)
		if gone = err == nil && !yes; gone || err != nil { // deleted while this one waited
			return err
		}
		if r.Empty {
			if left, err = records(here, path, name); err != nil || len(left) > 0 {
				return err
			}
		}
		if err = sqlitebroker.Discard(path); err == nil {
			s.cfg.Log("%s deleted", name)
		}
		return err
	})
	if gone {
		return noProject(name)
	}
	if len(left) > 0 {
		return &broker.Conflict{} // that it is empty did not hold
	}
	return err
}

// records are those of the project whose file, at path, nobody has open.
func records(ctx context.Context, path, name string) ([]broker.Record, error) {
	b, err := sqlitebroker.Open(path, name)
	if err != nil {
		return nil, err
	}
	rs, err := b.List(ctx, "")
	return rs, errors.Join(err, b.Close())
}

func (s *Server) restore(here context.Context, r *wire.Restore, f *os.File) error {
	if at, err := f.Seek(0, 1); err != nil || at != r.Bytes {
		return refused("%d bytes of %d were received", at, r.Bytes)
	}
	if err := f.Close(); err != nil {
		return refused("%v", err)
	}
	defer sqlitebroker.Discard(f.Name()) // with what SQLite may have put beside it
	if err := sqlitebroker.Accept(f.Name(), r.Project); err != nil {
		return refused("the file received: %v", err)
	}
	return s.alone(r.Project, func(path string) error {
		if yes, err := there(path); err != nil {
			return err
		} else if yes && !r.Replace {
			return errors.New("it is there already")
		}
		// Who has gone, and looks at the project to know, must not see it change later.
		if err := here.Err(); err != nil {
			return err
		}
		if err := sqlitebroker.Replace(path, f.Name()); err != nil {
			return err
		}
		s.cfg.Log("%s restored", r.Project)
		return nil
	})
}

func (s *Server) inspect(here context.Context, name string) (*wire.Inspected, error) {
	p := s.hold(name)
	defer s.leave(name, p)
	for {
		b, err := s.open(name, p)
		if errors.Is(err, broker.ErrNoProject) {
			return nil, err
		}
		if err != nil { // none of its records can be had: that is what to say of the file
			out := wire.Inspected{Damage: "it does not open: " + err.Error()}
			out.Bytes, out.Kept = sqlitebroker.Size(ProjectFile(s.cfg.Dir, name))
			return &out, nil
		}
		out, err := b.Inspect(here)
		if !errors.Is(err, sqlitebroker.ErrClosed) { // else it was just replaced or deleted
			return &out, err
		}
	}
}

func (a *admin) watch(here context.Context, w wire.Watch) (*wire.Changes, error) {
	ctx, end := a.s.waiting(here, w.Wait)
	defer end()
	over := time.NewTimer(w.Wait)
	defer over.Stop()
	if w.Wait > 0 { // what changes at once is told at once, then no more than each second
		select {
		case <-time.After(min(changesEvery-time.Since(a.told), w.Wait)):
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
	defer func() { a.told = time.Now() }()
	for {
		names, until, more := a.s.changes.since(w.Since)
		if w.Since < a.s.changes.start || w.Since > until { // the broker does not know what changed before it
			list, err := a.s.list()
			if err != nil {
				return nil, err
			}
			names = nil // one deleted meanwhile is not there
			for _, p := range list {
				names = append(names, p.Name)
			}
			return &wire.Changes{Projects: names, Until: until}, nil
		}
		if len(names) > 0 || w.Wait <= 0 {
			return &wire.Changes{Projects: names, Until: until}, nil
		}
		select {
		case <-more:
		case <-over.C:
			return &wire.Changes{Until: until}, nil
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
}

// changes knows which project changed last, and when: a count that begins past
// any an earlier broker of this machine reached, so that its Until reads as old.
type changes struct {
	start int64

	mu   sync.Mutex
	last int64
	of   map[string]int64 // each project's last change
	more chan struct{}    // closed at the next one
}

func newChanges() changes {
	now := time.Now().UnixMicro()
	return changes{start: now, last: now, of: map[string]int64{}, more: make(chan struct{})}
}

func (c *changes) add(project string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.last++
	c.of[project] = c.last
	close(c.more)
	c.more = make(chan struct{})
}

// since is what changed after a count, the count now, and a channel closed at the
// next change.
func (c *changes) since(count int64) (names []string, until int64, more <-chan struct{}) {
	c.mu.Lock()
	defer c.mu.Unlock()
	for name, at := range c.of {
		if at > count {
			names = append(names, name)
		}
	}
	slices.Sort(names)
	return names, c.last, c.more
}
