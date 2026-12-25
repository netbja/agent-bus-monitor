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
