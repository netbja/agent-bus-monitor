package holder

import (
	"context"
	"errors"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/netbja/agent-bus-monitor/termhost"
)

// stoppable is build's holder of project demo, served, with a grace long
// enough to look at it while it stops. served closes when Serve returned.
func stoppable(t *testing.T, build string, getenv func(string) string) (s *Server, cancel context.CancelFunc, served chan struct{}) {
	t.Helper()
	s, err := NewServer(Config{Project: "demo", Build: build, Socket: sockOf(t, build, getenv), Launch: testRoles(t), Grace: 1500 * time.Millisecond})
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Listen(); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	served = make(chan struct{})
	go func() { _ = s.Serve(ctx); close(served) }()
	t.Cleanup(func() { cancel(); s.Shutdown() })
	return s, cancel, served
}

// hupper starts a client that only the grace's SIGKILL ends, its trap set.
func hupper(t *testing.T, h *Host) termhost.TermID {
	t.Helper()
	ctx := context.Background()
	a, err := h.Start(ctx, termhost.Spec{Project: "demo", Name: "hupper"})
	if err != nil {
		t.Fatal(err)
	}
	if ok, err := h.WaitScreen(ctx, a.ID, "ready", 10*time.Second); err != nil || !ok {
		t.Fatalf("the client is not up: %v %v", ok, err)
	}
	return a.ID
}

func (s *Server) liveNow() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	_, live := s.liveRole("hupper")
	return live
}

// waitStopping waits until a stop began, and fails when it ended already.
func waitStopping(t *testing.T, s *Server) {
	t.Helper()
	select {
	case <-s.stop:
	case <-time.After(5 * time.Second):
		t.Fatal("the holder does not stop")
	}
	time.Sleep(100 * time.Millisecond) // what the stop does at once is done
	if !s.liveNow() {
		t.Fatal("the client ended before the look")
	}
}

// A holder that stops is no absent holder (drain-d1, foureyes): while a client
// of its still runs, no other build starts the role, however the stop came.
// Once it stopped, the role starts and nothing of it is left on disk.
func TestStoppingHolderIsNotAbsent(t *testing.T) {
	for name, stop := range map[string]func(s *Server, cancel func(), served chan struct{}){
		"Shutdown":         func(s *Server, _ func(), _ chan struct{}) { s.Shutdown() },
		"its context ends": func(_ *Server, cancel func(), served chan struct{}) { cancel(); <-served },
		"its accept failed": func(s *Server, _ func(), served chan struct{}) {
			_ = s.ln.SetDeadline(time.Now())
			<-served
			s.Shutdown()
		},
	} {
		t.Run(name, func(t *testing.T) {
			ctx := context.Background()
			rundir, getenv := shortRundir(t)
			s, cancel, served := stoppable(t, "old", getenv)
			serveIn(t, rundir, "new", testRoles(t))
			hupper(t, lookHost(t, "old", getenv))
			h := lookHost(t, "new", getenv)
			done := make(chan struct{})
			go func() { stop(s, cancel, served); close(done) }()
			waitStopping(t, s)
			b, err := termhost.StartSole(ctx, h, termhost.Spec{Project: "demo", Name: "hupper"})
			if live := s.liveNow(); !live {
				t.Fatal("the client ended during the look: nothing is proved")
			}
			if err == nil {
				t.Errorf("a second client, %s, beside the stopping holder's", b.ID)
			} else if !errors.Is(err, termhost.ErrRoleLive) && !errors.Is(err, termhost.ErrHoldersUnknown) {
				t.Errorf("refused for another reason: %v", err)
			}
			<-done
			if s.liveNow() {
				t.Error("the stop returned with a live client")
			}
			for _, p := range []string{s.cfg.Socket, keyOf(s.cfg.Socket)} {
				if _, err := os.Lstat(p); !os.IsNotExist(err) {
					t.Errorf("%s left: %v", p, err)
				}
			}
			if _, err := termhost.StartSole(ctx, h, termhost.Spec{Project: "demo", Name: "talker"}); err != nil {
				t.Errorf("the holder gone, a start is refused: %v", err)
			}
		})
	}
}

// While it stops it is read as before, and takes nothing new: no start, no
// line typed into a client that ends.
func TestStoppingHolderAnswers(t *testing.T) {
	ctx := context.Background()
	_, getenv := shortRundir(t)
	s, _, _ := stoppable(t, "old", getenv)
	h := lookHost(t, "old", getenv)
	id := hupper(t, h)
	before, err := DialContext(ctx, s.cfg.Socket, "old")
	if err != nil {
		t.Fatal(err)
	}
	defer before.Close()
	go s.Shutdown()
	waitStopping(t, s)
	if terms, err := h.List(ctx, "demo"); err != nil || len(terms) != 1 || !terms[0].Alive {
		t.Errorf("its terminals: %+v %v", terms, err)
	}
	if r, err := before.Call(List{}); err != nil || len(r.Terms) != 1 {
		t.Errorf("a connection open since before: %+v %v", r, err)
	}
	line, err := termhost.WakeLine("demo", "hupper", 1, "abc123")
	if err != nil {
		t.Fatal(err)
	}
	_, startErr := h.Start(ctx, termhost.Spec{Project: "demo", Name: "talker"})
	for what, err := range map[string]error{"start": startErr, "submit": h.Submit(ctx, id, line)} {
		var re *RemoteError
		if !errors.As(err, &re) || re.Code != CodeDraining || !strings.Contains(re.Msg, "the holder is stopping") {
			t.Errorf("%s: %v", what, err)
		}
	}
	if !s.liveNow() {
		t.Fatal("the client ended during the reads: nothing is proved")
	}
}

// The terminals end together, within one grace: a supervisor kills a holder
// 10 s after its SIGTERM.
func TestStopEndsTheTerminalsTogether(t *testing.T) {
	_, getenv := shortRundir(t)
	s, _, _ := stoppable(t, "old", getenv)
	for range 4 {
		hupper(t, lookHost(t, "old", getenv))
	}
	began := time.Now()
	s.Shutdown()
	if took := time.Since(began); took > 4*time.Second { // one after the other: 6 s
		t.Errorf("four terminals took %v", took)
	}
	if s.liveNow() {
		t.Error("a client lives on")
	}
}

// A second stop waits for the first: the command that serves returns only
// when every terminal has ended.
func TestSecondShutdownWaits(t *testing.T) {
	_, getenv := shortRundir(t)
	s, _, _ := stoppable(t, "old", getenv)
	hupper(t, lookHost(t, "old", getenv))
	go s.Shutdown()
	waitStopping(t, s)
	s.Shutdown()
	if s.liveNow() {
		t.Error("it returned with a live client")
	}
}

// A holder of the same build started meanwhile is refused, as beside a running
// one: the first one's end never takes the socket of the second.
func TestStoppingHolderKeepsItsSocket(t *testing.T) {
	_, getenv := shortRundir(t)
	s, _, _ := stoppable(t, "old", getenv)
	hupper(t, lookHost(t, "old", getenv))
	done := make(chan struct{})
	go func() { s.Shutdown(); close(done) }()
	waitStopping(t, s)
	next, err := NewServer(Config{Project: "demo", Build: "old", Socket: s.cfg.Socket, Launch: testRoles(t)})
	if err != nil {
		t.Fatal(err)
	}
	if err := next.Listen(); err == nil {
		t.Error("two holders on one socket")
	} else if !strings.Contains(err.Error(), "already answers") {
		t.Error(err)
	}
	<-done
	if next.ln == nil {
		if err := next.Listen(); err != nil {
			t.Fatal(err)
		}
	}
	t.Cleanup(next.Shutdown)
	for _, p := range []string{s.cfg.Socket, keyOf(s.cfg.Socket)} {
		if _, err := os.Lstat(p); err != nil {
			t.Errorf("the second holder's %s: %v", p, err)
		}
	}
}
