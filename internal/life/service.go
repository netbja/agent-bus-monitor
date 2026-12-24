package life

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"time"

	"github.com/redis/go-redis/v9"

	"github.com/netbja/agent-bus-monitor/bus"
	"github.com/netbja/agent-bus-monitor/dispatch"
	"github.com/netbja/agent-bus-monitor/internal/files"
	"github.com/netbja/agent-bus-monitor/service"
)

// The two services' part of §2.3. A service that finds another's life ends for
// good and writes nothing on the broker, where its record would replace the
// live one of another machine.

// proc names one process on one boot.
type proc struct {
	PID   int    `json:"pid"`
	Start uint64 `json:"start"`
	Boot  string `json:"boot"`
}

func procOf(pid int) (proc, error) {
	start, err := dispatch.ProcStart(pid)
	if err != nil {
		return proc{}, err
	}
	boot, err := dispatch.BootID()
	return proc{pid, start, boot}, err
}

func (h Here) marksFile(kind string) string { return h.dir("marks-" + kind) }

// KeepsMarks notes, before the service calls its broker, that its build keeps
// marks: one that waits for a late broker must not read as an older build.
func (h Here) KeepsMarks(kind string) error {
	p, err := procOf(os.Getpid())
	if err != nil {
		return err
	}
	b, err := json.Marshal(p)
	if err != nil {
		return err
	}
	return files.WriteAtomic(h.marksFile(kind), append(b, '\n'))
}

// Watch is a running service's look at its life, at its start and each pass.
type Watch struct {
	h      Here
	c      *redis.Client
	kind   string
	id     string // the life it serves, "" until the broker names one
	marked bool   // this machine's mark says so
	logf   func(format string, a ...any)
	said   string
}

// Start is a service's look before it serves. stop, when not "", says why it
// must not: the service ends with 0, so that no manager starts it again. A
// broker that cannot be read is an error: the service fails and comes back.
func (h Here) Start(ctx context.Context, c *redis.Client, kind string, logf func(format string, a ...any)) (w *Watch, stop string, err error) {
	s, err := h.Look(ctx, c)
	if err != nil {
		return nil, "", err
	}
	w = &Watch{h: h, c: c, kind: kind, logf: logf}
	if !s.serves() {
		return nil, w.stops(s), nil
	}
	if s.ID != "" && s.Copy == "" { // whoever comes next draws it, before the table is read
		w.draw(ctx, s)
		if s, err = h.Look(ctx, c); err != nil {
			return nil, "", err
		}
		if !s.serves() {
			return nil, w.stops(s), nil
		}
	}
	w.id = s.ID
	return w, "", w.mark(ctx, s)
}

// serves is the second table's row of the services. A bare mark was left by
// this unit's own update, for its own services alone (§2.3).
func (s Seen) serves() bool {
	switch s.State {
	case Ours, Moved:
		return true
	case Free:
		return s.Served()
	}
	return s.M.bareMark()
}

func (m *Mark) bareMark() bool { return m != nil && m.bare() }

func (w *Watch) stops(s Seen) string {
	what := "it has not served the life that the broker names"
	if s.State == Anothers {
		id, _ := s.Other()
		what = "its files are of another life, " + id
	}
	return fmt.Sprintf("this machine does not serve %s: %s; nothing done, and not started again: agentbus up %s says what to do, or takes it", w.h.P, what, w.h.P)
}

// drawTTL bounds the lease a service takes to draw a copy at its start, before
// its dispatcher runs.
const drawTTL = 10 * time.Second

// draw gives the life its copy under the dispatch lease, held for that write
// alone. Another dispatcher that has the lease draws it itself; a broker that
// refuses the write, before `acl sync` has run, is no reason to stop.
func (w *Watch) draw(ctx context.Context, s Seen) {
	token := bus.NewProjectID()
	ok, err := s.b.AcquireDispatch(ctx, token, drawTTL)
	if err == nil && !ok {
		return
	}
	if err == nil {
		_, err = s.b.DrawCopy(ctx, token, s.ID, bus.NewProjectID())
		rctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
		defer cancel()
		_ = s.b.ReleaseDispatch(rctx, token) // else it expires
	}
	if err != nil {
		w.say(fmt.Sprintf("the copy of %s could not be written (%v): served all the same, and tried again", w.h.P, err))
	}
}

func (w *Watch) say(line string) {
	if line != w.said {
		w.said = line
		w.logf("%s", line)
	}
}

// mark writes this machine's mark once the broker has an id and a copy.
func (w *Watch) mark(ctx context.Context, s Seen) error {
	if s.ID == "" || s.Copy == "" {
		return nil
	}
	if err := w.h.follow(ctx, s.Life, s.Broker); err != nil {
		return err
	}
	w.marked = true
	return nil
}

// Pass is at each heartbeat: false when the service must stop, the broker
// naming another life. A read that fails says nothing. Meanwhile the dispatcher
// marks the life whose id or copy came after its start; the conductor takes
// that mark.
func (w *Watch) Pass(ctx context.Context) bool {
	b, err := bus.Open(w.c, w.h.P)
	if err != nil {
		return true
	}
	l, err := b.Life(ctx)
	if err != nil {
		return true
	}
	if w.id != "" && l.ID != w.id {
		return false
	}
	if w.marked || l.ID == "" {
		return true
	}
	if w.kind != service.Dispatch {
		w.id = l.ID
		return true
	}
	if l.Copy == "" { // the dispatcher draws it once it leads (dispatch/history.go)
		w.id = l.ID
		return true
	}
	s, err := w.h.Look(ctx, w.c)
	if err != nil {
		w.say(err.Error())
		return true
	}
	if s.State == Anothers && !s.M.bareMark() {
		return false
	}
	if w.id != "" && s.ID != w.id {
		return false
	}
	if err := w.mark(ctx, s); err != nil {
		w.say(fmt.Sprintf("the mark of %s could not be written (%v): tried again", w.h.P, err))
		return true
	}
	w.id = s.ID
	return true
}

// Unit is what an update must know of the service it restarts.
type Unit struct {
	State   func() (service.State, error)
	Process func(pid, unit int) bool // whether pid is the process of the unit whose pid is unit
	Connect func(ctx context.Context) (*redis.Client, error)
}

// Update is `service restart`'s part (§2.3, the update that brings the mark):
// the build that was here before keeps no mark, so this one writes it from the
// broker of the unit's own settings, before the restart. What runs now is what
// the person uses. A unit whose running build keeps marks is left to the table.
func (h Here) Update(ctx context.Context, kind string, u Unit) error {
	st, err := u.State()
	if err != nil || !st.Active {
		return err
	}
	if m, err := h.Mark(); err != nil {
		return err
	} else if m != nil {
		// Between two starts a manager gives no process: read again until there
		// is one.
		for i := 0; st.PID == 0 && st.Active && i < 100; i++ {
			time.Sleep(50 * time.Millisecond)
			if st, err = u.State(); err != nil {
				return err
			}
		}
		if !st.Active || st.PID == 0 {
			return fmt.Errorf("the process of %s's %s service cannot be told, so its build cannot: try again", h.P, kind)
		}
		if keeps, err := h.keepsMarks(kind, st.PID, u.Process); err != nil || keeps {
			return err
		}
	}
	c, err := u.Connect(ctx)
	if err != nil {
		return fmt.Errorf("the broker of its settings does not answer, so its life cannot be marked: %w", err)
	}
	defer c.Close()
	s, err := h.Look(ctx, c)
	if err != nil {
		return err
	}
	l := s.Life
	if l.Copy == "" && (s.Keys || l.ID != "") {
		drawn, err := s.b.DrawCopy(ctx, "", l.ID, bus.NewProjectID())
		if errors.Is(err, bus.ErrOtherProject) { // claimed since the look
			return fmt.Errorf("%s was claimed meanwhile: try again", h.P)
		}
		if err == nil {
			l.Copy = drawn
		} // else the mark waits with no copy, for this unit's own services alone
	}
	return h.locked(ctx, func() error {
		m, err := h.Mark()
		if err != nil {
			return err
		}
		if n := updated(m, l, s.Broker); m == nil || !same(*m, n) {
			return h.write(n)
		}
		return nil
	})
}

// updated is the mark an update writes over m, which protects nothing any more:
// an older build ran since, and may have made the project again.
func updated(m *Mark, l bus.Life, broker string) Mark {
	if l.Copy == "" {
		l.ID = "" // a mark names a copy, or waits with none
	}
	n := Mark{Copy: Copy{l.ID, l.Copy, broker}}
	if m == nil {
		return n
	}
	if m.Copy.Copy == l.Copy && (m.ID == l.ID || m.waits()) {
		n.Earlier = m.Earlier
		return n
	}
	if !m.Pending {
		n.Earlier = add(n.Earlier, l.Copy, m.Copy)
	}
	n.Earlier = add(n.Earlier, l.Copy, m.Earlier...)
	return n
}

// keepsMarks reports whether the unit's running process is the one that noted
// that its build keeps marks.
func (h Here) keepsMarks(kind string, unit int, process func(pid, unit int) bool) (bool, error) {
	b, err := os.ReadFile(h.marksFile(kind))
	if errors.Is(err, fs.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	var p proc
	if err := json.Unmarshal(b, &p); err != nil || p.PID <= 0 {
		return false, nil // no service of this build wrote it
	}
	now, err := procOf(p.PID)
	return err == nil && now == p && process(p.PID, unit), nil
}
