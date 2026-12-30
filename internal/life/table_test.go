package life

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/redis/go-redis/v9"

	"github.com/netbja/agent-bus-monitor/bus"
	"github.com/netbja/agent-bus-monitor/internal/bustest"
	"github.com/netbja/agent-bus-monitor/service"
)

// world is one machine beside a project of the disposable broker.
func world(t *testing.T) (Here, *redis.Client, *bus.Bus) {
	t.Helper()
	b, c := bustest.Open(t)
	h := machine(t, b.Project())
	t.Cleanup(func() {
		ks, err := bus.ProjectKeys(context.Background(), bus.OnRedis(c), h.P)
		if err == nil && len(ks) > 0 {
			c.Del(context.Background(), ks...)
		}
	})
	return h, c, b
}

func busOf(t *testing.T, c *redis.Client, h Here) *bus.Bus {
	t.Helper()
	b, err := bus.Open(bus.OnRedis(c), h.P)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func set(t *testing.T, c *redis.Client, h Here, l bus.Life, keys bool) {
	t.Helper()
	ctx := context.Background()
	c.Del(ctx, bus.ProjectIDKey(h.P), bus.ProjectCopyKey(h.P), h.P+":board")
	for k, v := range map[string]string{bus.ProjectIDKey(h.P): l.ID, bus.ProjectCopyKey(h.P): l.Copy} {
		if v != "" {
			if err := c.Set(ctx, k, v, 0).Err(); err != nil {
				t.Fatal(err)
			}
		}
	}
	if keys {
		if err := c.HSet(ctx, h.P+":board", "task", "{}").Err(); err != nil {
			t.Fatal(err)
		}
	}
}

func lifeOf(t *testing.T, b *bus.Bus) bus.Life {
	t.Helper()
	l, err := b.Life(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	return l
}

func look(t *testing.T, h Here, c *redis.Client) Seen {
	t.Helper()
	s, err := h.Look(context.Background(), busOf(t, c, h))
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func idle() (string, error) { return "", nil }

// A command that takes, on a new name: the id, the copy and the mark, and the
// files whose life nobody knows set apart.
func TestTakeANewName(t *testing.T) {
	h, c, b := world(t)
	put(t, h.dir("run.json"), "whose?")
	s := look(t, h, c)
	if s.State != Free || s.Served() {
		t.Fatalf("%+v", s)
	}
	if err := s.Go(context.Background(), false, idle); err == nil {
		t.Error("a pop started on a free machine")
	}
	if l := lifeOf(t, b); l != (bus.Life{}) {
		t.Fatalf("a refusal wrote %+v", l)
	}
	if err := s.Go(context.Background(), true, idle); err != nil {
		t.Fatal(err)
	}
	l, m := lifeOf(t, b), markOf(t, h)
	if l.ID == "" || l.Copy == "" || m == nil || m.ID != l.ID || m.Copy.Copy != l.Copy || m.Pending || m.Broker == "" {
		t.Fatalf("the broker has %+v, the mark is %+v", l, m)
	}
	gone(t, h.dir("run.json"))
	if again := look(t, h, c); again.State != Ours || again.Go(context.Background(), true, idle) != nil || lifeOf(t, b) != l {
		t.Errorf("a second up: %+v", again)
	}
}

func TestTakeIsRefusedWhileSomethingRuns(t *testing.T) {
	for name, running := range map[string]Running{
		"it runs":           func() (string, error) { return "its dispatch service", nil },
		"it cannot be told": func() (string, error) { return "", errors.New("no answer") },
	} {
		h, c, b := world(t)
		put(t, h.dir("run.json"), "whose?")
		if err := look(t, h, c).Go(context.Background(), true, running); err == nil {
			t.Errorf("%s: taken", name)
		}
		has(t, h.dir("run.json"), "whose?")
		if l := lifeOf(t, b); l != (bus.Life{}) || markOf(t, h) != nil {
			t.Errorf("%s: written %+v", name, l)
		}
	}
}

// Another life here: nothing is written, moved or claimed, and the refusal
// says what to do.
func TestAnothersIsRefused(t *testing.T) {
	h, c, b := world(t)
	set(t, c, h, bus.Life{ID: idX, Copy: copyA}, true)
	was := Mark{Copy: Copy{idY, copyB, "b:1"}}
	marked(t, h, was)
	put(t, h.dir("run.json"), "Y's")
	for _, take := range []bool{true, false} {
		err := look(t, h, c).Go(context.Background(), take, idle)
		if err == nil || !strings.Contains(err.Error(), "past close "+idY[:8]) || !strings.Contains(err.Error(), "b:1") {
			t.Errorf("take %v: %v", take, err)
		}
	}
	if err := look(t, h, c).Take(context.Background(), idle); err == nil {
		t.Error("taken")
	}
	has(t, h.dir("run.json"), "Y's")
	if m := markOf(t, h); !same(*m, was) || lifeOf(t, b) != (bus.Life{ID: idX, Copy: copyA}) {
		t.Errorf("the mark is %+v", m)
	}
}

// Restored: the copy is drawn when there is none, the mark follows and keeps
// the earlier one; a pop goes on and writes nothing.
func TestMovedGoesOn(t *testing.T) {
	h, c, b := world(t)
	set(t, c, h, bus.Life{ID: idX}, true)
	marked(t, h, Mark{Copy: Copy{idX, copyA, "a:1"}})
	if err := look(t, h, c).Go(context.Background(), false, idle); err != nil {
		t.Fatal(err)
	}
	if l := lifeOf(t, b); l.Copy != "" || markOf(t, h).Copy.Copy != copyA {
		t.Fatalf("a pop wrote %+v", l)
	}
	if err := look(t, h, c).Go(context.Background(), true, idle); err != nil {
		t.Fatal(err)
	}
	l, m := lifeOf(t, b), markOf(t, h)
	if l.Copy == "" || m.Copy.Copy != l.Copy || !slices.Equal(m.Earlier, []Copy{{idX, copyA, "a:1"}}) {
		t.Errorf("%+v, the mark %+v", l, m)
	}
}

// A free machine that served this life keeps its files; an older project, keys
// and no id, is left to its dispatcher.
func TestAFreeMachineThatServed(t *testing.T) {
	h, c, _ := world(t)
	set(t, c, h, bus.Life{ID: idX, Copy: copyA}, true)
	put(t, h.dir("history", idX, "cmd.jsonl"), "talk")
	put(t, h.dir("run.json"), "run")
	running := func() (string, error) { return "its dispatch service", nil }
	if err := look(t, h, c).Go(context.Background(), true, running); err != nil {
		t.Fatal(err)
	}
	has(t, h.dir("run.json"), "run")
	if m := markOf(t, h); m == nil || m.ID != idX || m.Copy.Copy != copyA {
		t.Errorf("the mark is %+v", m)
	}

	h, c, b := world(t)
	set(t, c, h, bus.Life{}, true)
	put(t, h.dir("run.json"), "run")
	if err := look(t, h, c).Go(context.Background(), true, idle); err != nil {
		t.Fatal(err)
	}
	has(t, h.dir("run.json"), "run")
	if l := lifeOf(t, b); l != (bus.Life{}) || markOf(t, h) != nil {
		t.Errorf("an older project was claimed: %+v", l)
	}
	if err := look(t, h, c).Claim(context.Background()); err != nil { // a delete does
		t.Fatal(err)
	}
	if l := lifeOf(t, b); l.ID == "" || markOf(t, h).ID != l.ID {
		t.Errorf("a delete's claim: %+v", l)
	}
}

func TestClaimOnlyWhatServed(t *testing.T) {
	h, c, _ := world(t)
	set(t, c, h, bus.Life{ID: idX, Copy: copyA}, true)
	if err := look(t, h, c).Claim(context.Background()); err == nil || markOf(t, h) != nil {
		t.Errorf("claimed a life it never served: %v", err)
	}
}

// Two commands on one machine: the second sees that the first wrote its mark.
func TestTwoTakesOnOneMachine(t *testing.T) {
	h, c, b := world(t)
	one, two := look(t, h, c), look(t, h, c)
	if err := one.Take(context.Background(), idle); err != nil {
		t.Fatal(err)
	}
	m := markOf(t, h)
	if err := two.Take(context.Background(), idle); err == nil {
		t.Error("the second took it too")
	}
	if got := markOf(t, h); !same(*got, *m) || lifeOf(t, b).ID != m.ID {
		t.Errorf("the mark became %+v", got)
	}
}

// The broker, the mark or the archives unreadable: an error, never a state.
func TestLookFailsClosed(t *testing.T) {
	h, c, _ := world(t)
	ctx := context.Background()
	set(t, c, h, bus.Life{ID: idX, Copy: copyA}, true)
	c.Set(ctx, bus.ProjectCopyKey(h.P), "../../x", 0)
	if s, err := h.Look(ctx, busOf(t, c, h)); err == nil {
		t.Errorf("a malformed copy: %+v", s)
	}
	c.Set(ctx, bus.ProjectCopyKey(h.P), copyA, 0)
	put(t, h.dir(markFile), "{")
	if s, err := h.Look(ctx, busOf(t, c, h)); err == nil {
		t.Errorf("a malformed mark: %+v", s)
	}
	os.Remove(h.dir(markFile))
	put(t, h.dir("history"), "a file")
	if s, err := h.Look(ctx, busOf(t, c, h)); err == nil {
		t.Errorf("unreadable archives: %+v", s)
	}
	dead := redis.NewClient(&redis.Options{Network: "unix", Addr: filepath.Join(t.TempDir(), "none.sock"), MaxRetries: -1})
	defer dead.Close()
	if s, err := h.Look(ctx, busOf(t, dead, h)); err == nil {
		t.Errorf("no broker: %+v", s)
	}
}

// The files of one name are never read against another's life.
func TestLookRefusesAnothersBus(t *testing.T) {
	h, _, _ := world(t)
	_, _, b := world(t)
	if s, err := h.Look(context.Background(), b); err == nil {
		t.Errorf("%+v", s)
	}
}

func quiet(string, ...any) {}

func TestAServicesStart(t *testing.T) {
	x := bus.Life{ID: idX, Copy: copyA}
	for name, w := range map[string]struct {
		l      bus.Life
		m      *Mark
		served bool
		stops  bool
		mark   string // the copy marked after, "" for no mark, "drawn"
	}{
		"ours":                     {x, &Mark{Copy: Copy{idX, copyA, "a:1"}}, false, false, copyA},
		"restored":                 {x, &Mark{Copy: Copy{idX, copyB, "a:1"}}, false, false, copyA},
		"another's":                {x, &Mark{Copy: Copy{idY, copyB, "b:1"}}, false, true, copyB},
		"free, and never served":   {x, nil, false, true, ""},
		"free, and served":         {x, nil, true, false, copyA},
		"an older project":         {bus.Life{}, nil, false, false, ""},
		"a copy not drawn":         {bus.Life{ID: idX}, &Mark{Copy: Copy{idX, copyB, "a:1"}}, false, false, "drawn"},
		"its update wrote no copy": {x, &Mark{}, false, false, copyA},
		"waits, on another broker": {x, &Mark{Copy: Copy{Copy: copyB}}, false, true, copyB},
		"waits, on its own":        {x, &Mark{Copy: Copy{Copy: copyA}}, false, false, copyA},
	} {
		t.Run(name, func(t *testing.T) {
			h, c, b := world(t)
			set(t, c, h, w.l, true)
			if w.m != nil {
				marked(t, h, *w.m)
			}
			if w.served {
				put(t, h.dir("history", idX, "cmd.jsonl"), "talk")
			}
			watch, stop, err := h.Start(context.Background(), busOf(t, c, h), service.Dispatch, quiet)
			if err != nil || (stop != "") != w.stops || (watch == nil) != w.stops {
				t.Fatalf("%+v %q %v", watch, stop, err)
			}
			l, m := lifeOf(t, b), markOf(t, h)
			if w.stops && l != w.l {
				t.Errorf("one that stops wrote %+v", l)
			}
			got := ""
			if m != nil {
				got = m.Copy.Copy
			}
			if w.mark == "drawn" {
				if w.mark = l.Copy; l.Copy == "" {
					t.Error("no copy was drawn")
				}
			}
			if got != w.mark {
				t.Errorf("the mark is of %q, want %q", got, w.mark)
			}
			if n, _ := c.Exists(context.Background(), bus.DispatchKey(h.P)).Result(); n != 0 {
				t.Error("the lease is still held")
			}
		})
	}
}

// A dispatcher that runs has the lease: it draws the copy, not a service that starts.
func TestAStartBesideADispatcherDrawsNothing(t *testing.T) {
	h, c, b := world(t)
	set(t, c, h, bus.Life{ID: idX}, true)
	marked(t, h, Mark{Copy: Copy{idX, copyA, "a:1"}})
	c.Set(context.Background(), bus.DispatchKey(h.P), "another", 0)
	_, stop, err := h.Start(context.Background(), busOf(t, c, h), service.Missions, quiet)
	if err != nil || stop != "" || lifeOf(t, b).Copy != "" {
		t.Errorf("%q %v, the copy %q", stop, err, lifeOf(t, b).Copy)
	}
	if v, _ := c.Get(context.Background(), bus.DispatchKey(h.P)).Result(); v != "another" {
		t.Errorf("the lease became %q", v)
	}
}

func TestAServicesPass(t *testing.T) {
	ctx := context.Background()
	h, c, _ := world(t)
	set(t, c, h, bus.Life{}, true)
	start := func(kind string) *Watch {
		t.Helper()
		w, stop, err := h.Start(ctx, busOf(t, c, h), kind, quiet)
		if err != nil || stop != "" {
			t.Fatal(stop, err)
		}
		return w
	}
	d, m := start(service.Dispatch), start(service.Missions)
	if !d.Pass(ctx) || !m.Pass(ctx) || markOf(t, h) != nil {
		t.Fatal("with no id yet")
	}
	set(t, c, h, bus.Life{ID: idX, Copy: copyA}, true) // claimed since
	if !m.Pass(ctx) || markOf(t, h) != nil {
		t.Error("the conductor wrote the mark")
	}
	if !d.Pass(ctx) || markOf(t, h) == nil || markOf(t, h).ID != idX {
		t.Error("the dispatcher did not")
	}
	set(t, c, h, bus.Life{ID: idY, Copy: copyB}, true) // deleted and made again
	if d.Pass(ctx) || m.Pass(ctx) {
		t.Error("a service goes on for another life")
	}
	if markOf(t, h).ID != idX {
		t.Error("the mark followed another life")
	}
	c.Set(ctx, bus.ProjectIDKey(h.P), "unreadable", 0)
	if !d.Pass(ctx) {
		t.Error("a read that fails stopped the service")
	}
	c.Del(ctx, bus.ProjectIDKey(h.P), bus.ProjectCopyKey(h.P))
	if d.Pass(ctx) {
		t.Error("it goes on once its project is gone")
	}
}

func TestTheUpdate(t *testing.T) {
	ctx := context.Background()
	self := func(pid, unit int) bool { return pid == unit }
	on := service.State{Installed: true, Active: true, PID: os.Getpid()}
	x := bus.Life{ID: idX, Copy: copyA}
	other := Mark{Copy: Copy{idY, copyB, "b:1"}}
	run := func(h Here, c *redis.Client, st service.State) error {
		return h.Update(ctx, service.Dispatch, Unit{
			State:   func() (service.State, error) { return st, nil },
			Process: self,
			Open:    func(context.Context) (*bus.Bus, func(), error) { return busOf(t, c, h), func() {}, nil },
		})
	}
	t.Run("one that does not run", func(t *testing.T) {
		h, c, _ := world(t)
		set(t, c, h, x, true)
		if err := run(h, c, service.State{Installed: true}); err != nil || markOf(t, h) != nil {
			t.Errorf("%v, marked", err)
		}
	})
	t.Run("the first", func(t *testing.T) {
		h, c, b := world(t)
		set(t, c, h, bus.Life{ID: idX}, true)
		if err := run(h, c, on); err != nil {
			t.Fatal(err)
		}
		if l, m := lifeOf(t, b), markOf(t, h); l.Copy == "" || m == nil || m.ID != idX || m.Copy.Copy != l.Copy {
			t.Errorf("%+v %+v", l, m)
		}
	})
	t.Run("no id yet", func(t *testing.T) {
		h, c, b := world(t)
		set(t, c, h, bus.Life{}, true)
		if err := run(h, c, on); err != nil {
			t.Fatal(err)
		}
		if l, m := lifeOf(t, b), markOf(t, h); l.ID != "" || l.Copy == "" || m == nil || m.ID != "" || m.Copy.Copy != l.Copy {
			t.Errorf("%+v %+v", l, m)
		}
	})
	t.Run("a project that is gone", func(t *testing.T) {
		h, c, b := world(t)
		if err := run(h, c, on); err != nil {
			t.Fatal(err)
		}
		if l := lifeOf(t, b); l != (bus.Life{}) {
			t.Errorf("it came back: %+v", l)
		}
	})
	t.Run("after a rollback", func(t *testing.T) {
		h, c, _ := world(t)
		set(t, c, h, x, true)
		marked(t, h, other) // and no marks file: an older build runs
		if err := run(h, c, on); err != nil {
			t.Fatal(err)
		}
		if m := markOf(t, h); m.ID != idX || !slices.Equal(m.Earlier, []Copy{other.Copy}) {
			t.Errorf("%+v", m)
		}
	})
	t.Run("a build that keeps marks", func(t *testing.T) {
		h, c, _ := world(t)
		set(t, c, h, x, true)
		marked(t, h, other)
		if err := h.KeepsMarks(service.Dispatch); err != nil {
			t.Fatal(err)
		}
		if err := run(h, c, on); err != nil || !same(*markOf(t, h), other) {
			t.Errorf("%v, the mark %+v", err, markOf(t, h))
		}
		// The process that wrote it is not the unit's, or is of another boot.
		st := on
		st.PID = os.Getppid()
		if err := run(h, c, st); err != nil || markOf(t, h).ID != idX {
			t.Errorf("another process: %v %+v", err, markOf(t, h))
		}
	})
	t.Run("the process cannot be told", func(t *testing.T) {
		h, c, _ := world(t)
		set(t, c, h, x, true)
		marked(t, h, other)
		if err := run(h, c, service.State{Active: true}); err == nil || !same(*markOf(t, h), other) {
			t.Errorf("%v, the mark %+v", err, markOf(t, h))
		}
	})
	t.Run("no broker", func(t *testing.T) {
		h, _, _ := world(t)
		err := h.Update(ctx, service.Dispatch, Unit{State: func() (service.State, error) { return on, nil }, Process: self,
			Open: func(context.Context) (*bus.Bus, func(), error) { return nil, nil, errors.New("refused") }})
		if err == nil || markOf(t, h) != nil {
			t.Errorf("%v", err)
		}
	})
}

// A restore's close that stopped once the broker had the new life is finished,
// by the life.json that names it and by no other.
func TestInterrupted(t *testing.T) {
	ctx := context.Background()
	h, c, _ := world(t)
	set(t, c, h, bus.Life{ID: idY, Copy: copyB}, true)
	s := look(t, h, c)
	what := Copy{idX, copyA, s.Broker}
	marked(t, h, Mark{Copy: what})
	put(t, h.dir("run.json"), "X's")
	if did, err := look(t, h, c).Interrupted(ctx); did || err != nil {
		t.Fatalf("with no close begun: %v %v", did, err)
	}
	if _, err := h.Begin(ctx, what, nil, ""); err != nil { // a delete's, which names no next life
		t.Fatal(err)
	}
	if did, err := look(t, h, c).Interrupted(ctx); did || err != nil {
		t.Fatalf("a delete's close: %v %v", did, err)
	}
	if _, err := h.Begin(ctx, what, nil, idY); err != nil {
		t.Fatal(err)
	}
	if did, err := look(t, h, c).Interrupted(ctx); !did || err != nil {
		t.Fatalf("%v %v", did, err)
	}
	has(t, h.dir("past", idX, "run.json"), "X's")
	if look(t, h, c).State != Free {
		t.Error("the machine is not free")
	}
}

// §2.4: the delete of an older project, keys and no id, gives it one and still
// takes this machine's files: whose they are is settled when it looked.
func TestADeleteOfAnOlderProjectStaysItsOwner(t *testing.T) {
	h, c, _ := world(t)
	set(t, c, h, bus.Life{}, true)
	d := look(t, h, c).Deleting()
	if !d.Owns() {
		t.Fatal("this machine does not own an older project's files")
	}
	if err := d.Begin(context.Background()); err != nil {
		t.Fatal(err)
	}
	if !d.Owns() || d.Name() == "" {
		t.Errorf("once begun: owns %v, name %q", d.Owns(), d.Name())
	}
}

// Would refuses what Go refuses, for each state of the machine, and writes
// nothing.
func TestWouldIsGoThatWritesNothing(t *testing.T) {
	ctx := context.Background()
	runs := func() (string, error) { return "its dispatch service", nil }
	unknown := func() (string, error) { return "", errors.New("no answer") }
	for name, c := range map[string]struct {
		set     func(t *testing.T, h Here, c *redis.Client)
		running Running
	}{
		"a new name":                {func(*testing.T, Here, *redis.Client) {}, idle},
		"a new name that runs":      {func(*testing.T, Here, *redis.Client) {}, runs},
		"what runs is not known":    {func(*testing.T, Here, *redis.Client) {}, unknown},
		"an older project":          {func(t *testing.T, h Here, c *redis.Client) { set(t, c, h, bus.Life{}, true) }, runs},
		"a life of another's":       {func(t *testing.T, h Here, c *redis.Client) { set(t, c, h, bus.Life{ID: idX, Copy: copyA}, true) }, idle},
		"another's, and it runs":    {func(t *testing.T, h Here, c *redis.Client) { set(t, c, h, bus.Life{ID: idX, Copy: copyA}, true) }, runs},
		"another life here":         {func(t *testing.T, h Here, c *redis.Client) { marked(t, h, Mark{Copy: Copy{idX, copyA, "elsewhere:1"}}) }, idle},
		"ours":                      {func(t *testing.T, h Here, c *redis.Client) { _ = look(t, h, c).Go(ctx, true, idle) }, runs},
		"a close not finished":      {interruptedClose, idle},
		"a close not done, it runs": {interruptedClose, runs},
	} {
		t.Run(name, func(t *testing.T) {
			h, cl, b := world(t)
			c.set(t, h, cl)
			s, before, mark := look(t, h, cl), lifeOf(t, b), markOf(t, h)
			would := s.Would(ctx, c.running)
			if now := markOf(t, h); lifeOf(t, b) != before || (now == nil) != (mark == nil) || now != nil && !same(*now, *mark) {
				t.Errorf("Would wrote: %+v, %+v", lifeOf(t, b), now)
			}
			if did, err := s.Interrupted(ctx); err != nil {
				t.Fatal(err)
			} else if did {
				s = look(t, h, cl)
			}
			if goes := s.Go(ctx, true, c.running); (goes == nil) != (would == nil) || goes != nil && goes.Error() != would.Error() {
				t.Errorf("Would says %v, Go %v", would, goes)
			}
		})
	}
}

func interruptedClose(t *testing.T, h Here, c *redis.Client) {
	set(t, c, h, bus.Life{ID: idY, Copy: copyB}, true)
	what := Copy{idX, copyA, look(t, h, c).Broker}
	marked(t, h, Mark{Copy: what})
	if _, err := h.Begin(context.Background(), what, nil, idY); err != nil {
		t.Fatal(err)
	}
}

// Size is the project's own folder; of a folder that holds every project's
// files, only what is this project's.
func TestSize(t *testing.T) {
	h := machine(t, "demo")
	if n, err := h.Size(); n != 0 || err != nil {
		t.Errorf("no folder: %d, %v", n, err)
	}
	put(t, h.dir("run.json"), "123")
	put(t, h.dir("history", idX, "day.jsonl"), "12")
	put(t, h.dir("past", idY, "run.json"), "1")
	if n, err := h.Size(); n != 6 || err != nil {
		t.Errorf("%d, %v, want 6", n, err)
	}
	h = machine(t, "logs")
	put(t, h.dir("other-dispatch.log"), "another project's")
	put(t, h.dir("history", idX, "day.jsonl"), "12")
	put(t, h.dir("past", idY, "run.json"), "1")
	if n, err := h.Size(); n != 3 || err != nil {
		t.Errorf("a shared folder: %d, %v, want 3", n, err)
	}
}
