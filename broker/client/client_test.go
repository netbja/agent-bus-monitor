package client

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"net"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	. "github.com/netbja/agent-bus-monitor/broker"
	"github.com/netbja/agent-bus-monitor/broker/wire"
)

// fake is a broker that answers hello, then leaves the connection to then.
func fake(t *testing.T, socket string, then func(c net.Conn, r *bufio.Reader)) {
	t.Helper()
	ln, err := net.Listen("unix", socket)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ln.Close() })
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			go func() {
				defer c.Close()
				r := bufio.NewReader(c)
				if _, err := r.ReadBytes('\n'); err != nil {
					return
				}
				say(c, wire.Answer{Hello: &Hello{Protocol: Protocol, Project: "demo"}})
				then(c, r)
			}()
		}
	}()
}

func say(c net.Conn, a wire.Answer) {
	line, _ := json.Marshal(a)
	c.Write(append(line, '\n'))
}

func socket(t *testing.T) string {
	t.Helper()
	d, err := os.MkdirTemp("", "ab") // a socket's path is short
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(d) })
	return filepath.Join(d, "s")
}

// A broker that reads nothing does not hold a caller whose time is over, and
// what was not sent whole was not done.
func TestABrokerThatReadsNothing(t *testing.T) {
	s := socket(t)
	end := make(chan struct{})
	defer close(end)
	fake(t, s, func(net.Conn, *bufio.Reader) { <-end })
	c := Open(s, "demo", "test")
	defer c.Close()
	for value, unknown := range map[string]bool{strings.Repeat("x", 8<<20): false, "x": true} {
		ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
		began := time.Now()
		_, err := c.Apply(ctx, Change{Writes: []Write{Put("m", T("f"), T(value))}})
		cancel()
		if !errors.Is(err, context.DeadlineExceeded) || errors.Is(err, ErrUnknown) != unknown {
			t.Errorf("%d bytes: %v, unknown is to be %v", len(value), err, unknown)
		}
		if d := time.Since(began); d > 200*time.Millisecond+grace+time.Second {
			t.Errorf("%d bytes: after %v", len(value), d)
		}
	}
}

// A request that the broker never survives is given up, however long each try took.
func TestABrokerThatAlwaysStops(t *testing.T) {
	was := reconnect
	reconnect = 50 * time.Millisecond
	defer func() { reconnect = was }()
	s := socket(t)
	var tries atomic.Int32
	fake(t, s, func(_ net.Conn, r *bufio.Reader) {
		if _, err := r.ReadBytes('\n'); err == nil {
			tries.Add(1)
			time.Sleep(100 * time.Millisecond) // longer than reconnect
		}
	})
	c := Open(s, "demo", "test")
	defer c.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if _, err := c.Get(ctx, All("m")); !errors.Is(err, ErrFailed) || tries.Load() != maxTries+1 {
		t.Errorf("%v after %d tries", err, tries.Load())
	}
}

// The time spent finding the broker is taken from the wait.
func TestAWaitIsNotLongerForARestart(t *testing.T) {
	s := socket(t)
	asked := make(chan wire.Request, 2)
	start := func() {
		fake(t, s, func(c net.Conn, r *bufio.Reader) {
			for {
				line, err := r.ReadBytes('\n')
				if err != nil {
					return
				}
				q, _ := wire.Parse(line)
				asked <- q
				say(c, wire.Answer{})
			}
		})
	}
	c := Open(s, "demo", "test")
	defer c.Close()
	time.AfterFunc(400*time.Millisecond, start)
	if _, err := c.Read(context.Background(), ReadRequest{After: []From{{Journal: "j"}}, Wait: time.Second}); err != nil {
		t.Fatal(err)
	}
	if q := <-asked; q.Read.Wait <= 0 || q.Read.Wait > 600*time.Millisecond {
		t.Errorf("a read waits %v more", q.Read.Wait)
	}

	c2 := Open(s+"2", "demo", "test") // and Take, whose broker comes when the wait is over
	defer c2.Close()
	s += "2"
	time.AfterFunc(400*time.Millisecond, start)
	if _, err := c2.Take(context.Background(), TakeRequest{Journal: "j", Reader: "r", Consumer: "c", Wait: 100 * time.Millisecond}); err != nil {
		t.Fatal(err)
	}
	if q := <-asked; q.Take.Wait != 0 {
		t.Errorf("a take waits %v more", q.Take.Wait)
	}
}

// change is a small change.
var change = Change{Writes: []Write{Put("m", T("f"), T("v"))}}

// A change that a stopping broker says it did not read is asked of the next.
func TestAClosingBroker(t *testing.T) {
	s := socket(t)
	var tries atomic.Int32
	fake(t, s, func(c net.Conn, r *bufio.Reader) {
		if _, err := r.ReadBytes('\n'); err != nil {
			return
		}
		if tries.Add(1) == 1 {
			say(c, wire.Answer{Closing: true})
			return
		}
		say(c, wire.Answer{Applied: &Applied{Results: []string{"done"}}})
	})
	c := Open(s, "demo", "test")
	defer c.Close()
	a, err := c.Apply(context.Background(), change)
	if err != nil || len(a.Results) != 1 || a.Results[0] != "done" || tries.Load() != 2 {
		t.Errorf("%v %v after %d tries", a, err, tries.Load())
	}
}

// A closing that is anything more proves nothing: the change is not sent again.
func TestAClosingThatIsNotAlone(t *testing.T) {
	for _, line := range []string{`{"closing":true,"applied":1}`, `{"closing":true,"applied":{"results":["x"]}}`,
		`{"closing":true,"later":1}`, `{"closing":true} {}`, `{"closing":true`} {
		s := socket(t)
		var tries atomic.Int32
		fake(t, s, func(c net.Conn, r *bufio.Reader) {
			if _, err := r.ReadBytes('\n'); err == nil {
				tries.Add(1)
				c.Write([]byte(line + "\n"))
			}
		})
		c := Open(s, "demo", "test")
		if _, err := c.Apply(context.Background(), change); !errors.Is(err, ErrUnknown) || tries.Load() != 1 {
			t.Errorf("%s: %v after %d tries", line, err, tries.Load())
		}
		c.Close()
	}
}

// A connection the broker closed while nobody used it is not given a change: the
// change would be told as unknown for nothing.
func TestAnIdleConnectionThatDied(t *testing.T) {
	s := socket(t)
	closed := make(chan struct{}, 2)
	fake(t, s, func(c net.Conn, r *bufio.Reader) {
		if _, err := r.ReadBytes('\n'); err == nil {
			say(c, wire.Answer{Applied: &Applied{}})
		}
		c.Close()
		closed <- struct{}{}
	})
	c := Open(s, "demo", "test")
	defer c.Close()
	for range 2 {
		if _, err := c.Apply(context.Background(), change); err != nil {
			t.Fatal(err)
		}
		<-closed
	}
	// Such a connection is seen as dead even where a write to it would tell.
	if n := len(c.idle); n != 1 || c.idle[0].alive() {
		t.Errorf("%d kept, the dead one is alive", n)
	}
}

// The answer to a change that comes just after its caller's time is over is
// worth more than not knowing.
func TestAnAnswerJustTooLate(t *testing.T) {
	s := socket(t)
	fake(t, s, func(c net.Conn, r *bufio.Reader) {
		if _, err := r.ReadBytes('\n'); err == nil {
			time.Sleep(300 * time.Millisecond)
			say(c, wire.Answer{Applied: &Applied{Results: []string{"done"}}})
		}
	})
	c := Open(s, "demo", "test")
	defer c.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer cancel()
	if a, err := c.Apply(ctx, change); err != nil || len(a.Results) != 1 {
		t.Errorf("%v %v", a, err)
	}
	if len(c.idle) != 0 {
		t.Error("a connection whose deadline was moved is kept")
	}
}
