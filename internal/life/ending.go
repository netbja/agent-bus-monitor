package life

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/netbja/agent-bus-monitor/bus"
)

// Owns: this machine's files are the broker's life's, or it served that life
// and nothing here is another's. Only then does a delete take them (§2.4).
func (s Seen) Owns() bool { return s.State == Ours || s.State == Free && s.Served() }

// Ending begins the close here of the life that the broker names, whose files
// this machine owns, once its mark says exactly that life and copy. next is the
// life that a restore puts in its place.
func (s Seen) Ending(ctx context.Context, next string) (*Close, error) {
	if !s.Owns() {
		return nil, errors.New("this machine's files are not that life's")
	}
	if s.State == Free {
		if err := s.Claim(ctx); err != nil {
			return nil, err
		}
	} else if err := s.Go(ctx, false, nil); err != nil { // a mark that waits, or is pending
		return nil, err
	}
	m, err := s.Mark()
	if err != nil {
		return nil, err
	}
	if m == nil || s.ID != "" && m.ID != s.ID || s.Copy != "" && m.Copy.Copy != s.Copy {
		return nil, fmt.Errorf("the life of %s changed meanwhile: try again", s.P)
	}
	return s.Begin(ctx, m.Copy, m.Earlier, next)
}

// Restoring is a restore's part of §2.3's table, in two steps: what it
// replaces ends here as by a delete, what it writes is taken as by up. When
// the second would be refused nothing is done.
type Restoring struct {
	s      Seen
	b      *bus.Bus
	id     string // the life the backup holds, or the one it is given; "" for none
	closes bool
	close  *Close
}

// Restoring looks at both steps and refuses. dry: it changes nothing here.
func (h Here) Restoring(ctx context.Context, b *bus.Bus, id string, dry bool, running Running) (*Restoring, error) {
	s, err := h.Look(ctx, b)
	if err != nil {
		return nil, err
	}
	if !dry {
		if done, err := s.Interrupted(ctx); err != nil {
			return nil, err
		} else if done {
			if s, err = h.Look(ctx, b); err != nil {
				return nil, err
			}
		}
	}
	r := &Restoring{s: s, b: b, id: id}
	// Keys with neither id nor copy, which agents still write after the broker
	// lost its data, end nothing.
	r.closes = s.Owns() && s.ID != id && (s.ID != "" || s.State == Ours)
	after := s
	after.Life = bus.Life{ID: id, Copy: "its own"}
	if r.closes {
		after.M = nil
		after.Lives = slices.DeleteFunc(slices.Clone(s.Lives), func(l string) bool { return l == s.ID })
	}
	if after.State = state(after.Life, after.M, after.Lives); after.State == Anothers {
		return nil, after.Refusal()
	}
	if r.closes || after.State == Free && !slices.Contains(after.Lives, id) {
		if err := s.stopped(running); err != nil {
			return nil, err
		}
	}
	return r, nil
}

// Says is what the person must know before a yes, "" for nothing.
func (r *Restoring) Says() string {
	if !r.closes {
		return ""
	}
	name := short(r.s.ID)
	if name == "" {
		name = "that has no id yet"
	}
	line := fmt.Sprintf("the life %s, which it replaces, ends on this machine too: its files go to %s, and no backup of it is made", name, r.s.dir("past"))
	if m := r.s.M; m != nil && len(m.Earlier) > 0 {
		line += "; it may still be alive on " + Brokers(m.Earlier)
	}
	return line
}

// Brokers names where earlier copies may be alive.
func Brokers(cs []Copy) string {
	var out []string
	for _, c := range cs {
		b := c.Broker
		if b == "" {
			b = "a broker nobody noted"
		}
		if !slices.Contains(out, b) {
			out = append(out, b)
		}
	}
	return strings.Join(out, ", ")
}

// Begin notes the close, before the broker changes.
func (r *Restoring) Begin(ctx context.Context) error {
	if !r.closes {
		return nil
	}
	c, err := r.s.Ending(ctx, r.id)
	if err != nil {
		return err
	}
	r.close = c
	return c.KeepEnv()
}

// Undo is a restore that the broker refused.
func (r *Restoring) Undo() error {
	if r.close == nil {
		return nil
	}
	return r.close.Undo()
}

// Taken is once the broker has the restored life: the one replaced ends here,
// units removing its services' files, and this machine is marked. aside, when
// not nil, keeps a file that the restore is about to replace: an earlier copy
// may still need it, one that this restore makes included.
func (r *Restoring) Taken(ctx context.Context, units func() error) (aside func(path string) (string, error), err error) {
	h := r.s.Here
	folder := ""
	if r.close != nil {
		if err := units(); err != nil {
			return nil, err
		}
		if err := r.close.End(ctx, true); err != nil {
			return nil, err
		}
		if len(r.close.Earlier) > 0 {
			folder = r.close.folder()
		}
	}
	now, err := h.Look(ctx, r.b)
	if err != nil {
		return nil, err
	}
	if err := now.Go(ctx, true, func() (string, error) { return "", nil }); err != nil { // Restoring asked what runs
		return nil, err
	}
	if r.s.Copy != "" { // the restore has just deleted it
		if err := h.Forget(ctx, r.s.Copy); err != nil {
			return nil, err
		}
	}
	m, err := h.Mark()
	if err != nil {
		return nil, err
	}
	if m != nil {
		if err := h.reopened(ctx, m.ID); err != nil {
			return nil, err
		}
		if folder == "" && len(m.Earlier) > 0 {
			folder = m.ID
		}
	}
	if folder == "" {
		return nil, nil
	}
	return func(path string) (string, error) { return h.SetAside(folder, path) }, nil
}

// reopened: a life that is back is not being deleted any more.
func (h Here) reopened(ctx context.Context, id string) error {
	return h.locked(ctx, func() error {
		ds, err := h.pasts()
		if err != nil {
			return err
		}
		for _, d := range ds {
			c, err := h.readClose(d)
			if err != nil {
				return err
			}
			if c != nil && c.Ended == nil && c.ID == id && id != "" {
				if err := c.dropNote(); err != nil {
					return err
				}
			}
		}
		return nil
	})
}

// Deleting is a delete's part of §2.3's table on this machine: the keys and
// its files when it owns them, else the keys alone.
type Deleting struct {
	s     Seen
	owns  bool // as it was seen: Begin gives an older project an id, whose archive is not here
	close *Close
}

// Deleting looks once more, just before the delete.
func (s Seen) Deleting() *Deleting { return &Deleting{s: s, owns: s.Owns()} }

// Owns: the delete takes this machine's files too.
func (d *Deleting) Owns() bool { return d.owns }

// Stays: what is the person's, the template, the settings, the worktrees of the
// checkout and the backups, stays whatever the settings say: another copy of
// the life may need it, or it is not this life's.
func (d *Deleting) Stays() bool { return !d.Owns() || d.s.M != nil && len(d.s.M.Earlier) > 0 }

// Says is what the person must know of this machine's files, before the yes
// and after the delete; "" when they are simply this life's.
func (d *Deleting) Says() string {
	s := d.s
	switch {
	case s.State == Moved:
		return fmt.Sprintf("this machine's files are of the copy of %s on %s: they stay, its template, settings and backups too", s.P, s.M.Broker)
	case s.State == Anothers:
		id, name := s.Other()
		if s.ID == "" && !s.Keys { // a deletion that is finished: its id went first
			return fmt.Sprintf("the broker no longer says which life of %s this is. This machine keeps the files of %s; if it is that one: agentbus -p %[1]s past close %[3]s", s.P, id, name)
		}
		return fmt.Sprintf("this machine's files are of another life of %s, %s: they stay, its template, settings and backups too", s.P, id)
	case !d.Owns():
		return fmt.Sprintf("this machine has not served this life of %s: what it has under that name stays", s.P)
	case d.Stays():
		return fmt.Sprintf("%s may still be alive on %s: its template, settings, worktrees and backups stay, and this machine's files go to %s, nothing erased", s.P, Brokers(s.M.Earlier), s.dir("past"))
	case s.State == Free:
		return fmt.Sprintf("no mark proves that this machine's files under the name %s are this life's: its archive is here, or it has no id yet, so they go with it, to %s", s.P, s.dir("past"))
	}
	return ""
}

// Begin notes the close, and keeps the services' settings, before the units go.
func (d *Deleting) Begin(ctx context.Context) error {
	if !d.Owns() {
		return nil
	}
	c, err := d.s.Ending(ctx, "")
	if err != nil {
		return err
	}
	d.close = c
	if d.s.ID == "" { // the claim may have named it since
		d.s.ID = c.ID
	}
	return c.KeepEnv()
}

// Undo is a delete that the broker refused: the life is still there.
func (d *Deleting) Undo() error {
	if d.close == nil {
		return nil
	}
	return d.close.Undo()
}

// Gone is once every key is gone.
func (d *Deleting) Gone(ctx context.Context) error {
	if d.close != nil {
		return d.close.End(ctx, true)
	}
	if d.s.Copy == "" {
		return nil
	}
	return d.s.Forget(ctx, d.s.Copy)
}

// Name is what `past close` calls the life, on a machine that served it.
func (d *Deleting) Name() string {
	if d.s.ID != "" {
		return short(d.s.ID)
	}
	return short(d.s.Copy)
}
