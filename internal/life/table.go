package life

import (
	"context"
	"errors"
	"fmt"
	"slices"

	"github.com/netbja/agent-bus-monitor/bus"
)

// Seen is one look: the broker first, then this machine.
type Seen struct {
	Here
	bus.Life
	State  State
	M      *Mark
	Broker string // its address, no password
	Keys   bool   // a life with no id has other keys; not read for one that has
	Lives  []string
	b      *bus.Bus
}

// Look reads the broker, then the mark and the archives. It writes nothing: a
// life with no copy yet reads as in a new one, whatever copy the mark has.
func (h Here) Look(ctx context.Context, b *bus.Bus) (Seen, error) {
	if b.Project() != h.P {
		return Seen{}, fmt.Errorf("the bus of %s cannot say which life %s is", b.Project(), h.P)
	}
	s := Seen{Here: h, Broker: b.Address(), b: b}
	var err error
	if s.Life, err = b.Life(ctx); err == nil && s.ID == "" { // a scan, which a reviewer's user may not run
		s.Keys, err = b.HasKeysBesidesDispatch(ctx)
	}
	if err != nil {
		return Seen{}, fmt.Errorf("the broker cannot say which life %s is: %w", h.P, err)
	}
	if s.M, err = h.Mark(); err != nil {
		return Seen{}, err
	}
	if s.Lives, err = h.lives(); err != nil {
		return Seen{}, err
	}
	s.State = state(s.Life, s.M, s.Lives)
	return s, nil
}

// Served says of a free machine that it has served this life: its archive is
// here, or the project is an older one, whose dispatcher claims (§2.3).
func (s Seen) Served() bool {
	if s.ID == "" {
		return s.Keys
	}
	return slices.Contains(s.Lives, s.ID)
}

// Other names the life that is here when it is another's: its id, or its copy
// or "waiting" for a mark that waits; and what `past close` calls it.
func (s Seen) Other() (id, close string) {
	if m := s.M; m != nil && !m.Pending {
		switch {
		case m.ID != "":
			return m.ID, short(m.ID)
		case m.Copy.Copy != "":
			return "of the copy " + m.Copy.Copy, short(m.Copy.Copy)
		}
		return "waiting for its id", waiting
	}
	for _, id := range s.Lives {
		if id != s.ID {
			return id, short(id)
		}
	}
	return "", ""
}

// Refusal is what a command says on a machine that holds another life.
func (s Seen) Refusal() error {
	id, name := s.Other()
	at := "a broker that nobody noted"
	if s.M != nil && !s.M.Pending && s.M.Broker != "" {
		at = "the broker " + s.M.Broker
	}
	return fmt.Errorf("this machine holds the files of another life of %s, %s, served from %s; nothing done. "+
		"Use that broker; if it lost its data, agentbus restore that life's backup first; if that life is over, agentbus -p %s past close %s",
		s.P, id, at, s.P, name)
}

// Running says what of the project runs on this machine, "" for nothing.
type Running func() (string, error)

// Go is what a command that starts something of the project does first (§2.3's
// second table). take: it may make a free machine this project's (up, start,
// resume, init); the others are refused there.
func (s Seen) Go(ctx context.Context, take bool, running Running) error {
	switch s.State {
	case Ours:
		if s.ID == "" || !s.M.Pending && !s.M.waits() {
			return nil
		}
		return s.follow(ctx, s.Life, s.Broker)
	case Moved:
		if !take { // it may be an agent, who writes no copy
			return nil
		}
		return s.settle(ctx, "")
	case Free:
		if take {
			return s.Take(ctx, running)
		}
		return fmt.Errorf("%s is not started on this machine: agentbus up %s first; nothing done", s.P, s.P)
	}
	return s.Refusal()
}

// Would is Go with take, for a dry run: its refusals, and nothing written.
func (s Seen) Would(ctx context.Context, running Running) error {
	switch {
	case s.State == Anothers:
		c, err := s.interrupted()
		if err != nil {
			return err
		}
		if c == nil {
			return s.Refusal()
		}
		// Go is asked once that close is finished: the machine is then free.
	case s.State != Free:
		return nil
	}
	if s.Served() {
		return nil
	}
	return s.stopped(running)
}

// settle draws the copy of a life that has none, under lease when a service
// asks, then marks this machine with it.
func (s Seen) settle(ctx context.Context, lease string) error {
	l := s.Life
	if l.Copy == "" {
		c, err := s.b.DrawCopy(ctx, lease, l.ID, bus.NewProjectID())
		if err != nil {
			return fmt.Errorf("the copy of %s could not be written: %w", s.P, err)
		}
		l.Copy = c
	}
	return s.follow(ctx, l, s.Broker)
}

// Take makes a free machine this life's: files of the name whose life nobody
// knows are set apart, unless it served this one, and a name with no key is
// claimed. An older project, keys and no id, is left to its dispatcher, which
// claims, then marks.
func (s Seen) Take(ctx context.Context, running Running) error {
	if s.State != Free {
		return errors.New("only a free machine is taken")
	}
	if s.ID == "" && s.Keys {
		return nil
	}
	if !s.Served() {
		if err := s.stopped(running); err != nil {
			return err
		}
	}
	return s.claim(ctx, !s.Served())
}

// stopped is an error while something of the project runs here: its files are
// about to move.
func (s Seen) stopped(running Running) error {
	switch why, err := running(); {
	case err != nil:
		return fmt.Errorf("cannot tell whether something of %s runs here: %w; nothing done", s.P, err)
	case why != "":
		return fmt.Errorf("%s runs here (%s): agentbus down %s first; nothing done", s.P, why, s.P)
	}
	return nil
}

// Claim is Take for a delete of an older project: it names the life it ends.
func (s Seen) Claim(ctx context.Context) error {
	if s.State != Free || !s.Served() {
		return errors.New("this machine has not served that life")
	}
	return s.claim(ctx, false)
}

func (s Seen) claim(ctx context.Context, apart bool) error {
	return s.locked(ctx, func() error {
		// Another command may have taken it since the look.
		m, err := s.Mark()
		if err != nil {
			return err
		}
		if m != nil && (s.M == nil || !same(*m, *s.M)) {
			return fmt.Errorf("another command of %s has just written its mark: try again", s.P)
		}
		if apart {
			if err := s.setApart(); err != nil {
				return err
			}
		}
		l := s.Life
		if l.ID == "" {
			l.ID = bus.NewProjectID()
		}
		if l.Copy == "" {
			l.Copy = bus.NewProjectID()
		}
		if err := s.write(Mark{Copy: Copy{l.ID, l.Copy, s.Broker}, Pending: true}); err != nil {
			return err
		}
		if s.ID == "" {
			if l.ID, err = s.b.ClaimLife(ctx, l.ID); err != nil {
				return fmt.Errorf("claiming %s: %w", s.P, err)
			}
		}
		if l.Copy, err = s.b.DrawCopy(ctx, "", l.ID, l.Copy); err != nil {
			return fmt.Errorf("the copy of %s could not be written: %w", s.P, err)
		}
		return s.write(Mark{Copy: Copy{l.ID, l.Copy, s.Broker}})
	})
}
