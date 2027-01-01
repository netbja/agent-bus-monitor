// Package client is a project on the native broker, through its socket.
package client

import (
	"bufio"
	"cmp"
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"sync"
	"syscall"
	"time"

	"golang.org/x/sys/unix"

	"github.com/netbja/agent-bus-monitor/broker"
	"github.com/netbja/agent-bus-monitor/broker/external"
	"github.com/netbja/agent-bus-monitor/broker/wire"
	"github.com/netbja/agent-bus-monitor/internal/livebroker"
	"github.com/netbja/agent-bus-monitor/internal/unixpeer"
)

const (
	maxIdle    = 8                     // connections kept for the next call
	retryEvery = 25 * time.Millisecond // between two tries to connect
	maxTries   = 3
	maxWait    = 365 * 24 * time.Hour // of silence allowed, so that no sum overflows
	grace      = 2 * time.Second      // for the answer to a change whose caller has gone
	sendIn     = 30 * time.Second     // for the broker to read a whole request
	answerIn   = 30 * time.Second     // past the wait asked, a broker that says nothing is stuck
	shakeIn    = 10 * time.Second     // for the program at a pass's address to prove its key
	fileIn     = 10 * time.Minute     // the same, for one that works on a whole file
)

// reconnect is how long a lost broker is looked for: a restart fits in it.
var reconnect = 5 * time.Second

// Client is a project on the broker that listens at a socket. It connects when
// it is first used, and again when the broker restarts.
type Client struct {
	socket, project, build string
	pass                   *external.Pass // then socket is its address

	mu     sync.Mutex
	idle   []*conn
	closed bool
}

var _ broker.Broker = (*Client)(nil)

type conn struct {
	net.Conn
	r     *bufio.Reader
	build string // the broker's
}

// Open is project on the broker at socket. build is this program's, for the
// broker's messages.
func Open(socket, project, build string) *Client {
	return &Client{socket: socket, project: project, build: build}
}

// OpenPass is project on the broker that the pass is for, as its external agent.
func OpenPass(p external.Pass, project, build string) *Client {
	return &Client{socket: p.Address, project: project, build: build, pass: &p}
}

// Close closes the connections that no call holds; the others end with theirs.
func (c *Client) Close() error {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.closed = true
	for _, o := range c.idle {
		o.Close()
	}
	c.idle = nil
	return nil
}

func failed(format string, a ...any) error {
	return &broker.Error{Kind: broker.ErrFailed, Text: "broker: " + fmt.Sprintf(format, a...)}
}

// Hello says who answers.
func (c *Client) Hello(ctx context.Context) (broker.Hello, error) {
	a, err := c.call(ctx, true, 0, func(time.Duration) wire.Request { return c.greeting() })
	if err != nil {
		return broker.Hello{}, err
	}
	return deref(a.Hello), nil
}

func (c *Client) greeting() wire.Request {
	return wire.Request{Op: wire.OpHello, Hello: &wire.Greeting{Protocol: broker.Protocol, Project: c.project, Build: c.build}}
}

// Get reads records at one instant.
func (c *Client) Get(ctx context.Context, reads ...broker.Read) (broker.Snapshot, error) {
	a, err := c.call(ctx, true, 0, func(time.Duration) wire.Request { return wire.Request{Op: wire.OpGet, Get: reads} })
	if err != nil {
		return broker.Snapshot{}, err
	}
	return deref(a.Snapshot), nil
}

// List names the project's records.
func (c *Client) List(ctx context.Context, prefix string) ([]broker.Record, error) {
	a, err := c.call(ctx, true, 0, func(time.Duration) wire.Request { return wire.Request{Op: wire.OpList, List: prefix} })
	return a.Records, err
}

// Read reads journal entries, waiting for one if asked.
func (c *Client) Read(ctx context.Context, r broker.ReadRequest) ([]broker.Entry, error) {
	a, err := c.call(ctx, true, r.Wait, func(left time.Duration) wire.Request {
		r.Wait = left
		return wire.Request{Op: wire.OpRead, Read: &r}
	})
	return a.Entries, err
}

// Apply does a change. When the connection is lost before its answer, the change
// is not sent again: it may have been done, and the error is broker.ErrUnknown.
func (c *Client) Apply(ctx context.Context, ch broker.Change) (broker.Applied, error) {
	if err := ch.Check(); err != nil {
		return broker.Applied{}, err
	}
	a, err := c.call(ctx, false, 0, func(time.Duration) wire.Request { return wire.Request{Op: wire.OpApply, Apply: &ch} })
	if err != nil {
		return broker.Applied{}, err
	}
	return deref(a.Applied), nil
}

// Take hands a reader its next entry. An entry handed out on a connection that
// was lost is pending, and comes again with its next Attempt.
func (c *Client) Take(ctx context.Context, r broker.TakeRequest) (*broker.Taken, error) {
	a, err := c.call(ctx, true, r.Wait, func(left time.Duration) wire.Request {
		r.Wait = left
		return wire.Request{Op: wire.OpTake, Take: &r}
	})
	return a.Taken, err
}

// Ack confirms a taken entry; a lost connection is told as for Apply.
func (c *Client) Ack(ctx context.Context, r broker.AckRequest) error {
	if err := r.Change.Check(); err != nil {
		return err
	}
	_, err := c.call(ctx, false, 0, func(time.Duration) wire.Request { return wire.Request{Op: wire.OpAck, Ack: &r} })
	return err
}

// Export copies the project's records.
func (c *Client) Export(ctx context.Context) (broker.Copy, error) {
	a, err := c.call(ctx, true, 0, func(time.Duration) wire.Request { return wire.Request{Op: wire.OpExport} })
	if err != nil {
		return broker.Copy{}, err
	}
	return deref(a.Copy), nil
}

func deref[T any](p *T) T {
	if p == nil {
		var none T
		return none
	}
	return *p
}

// call sends the request and gives its answer. again says that it may be sent
// twice; ask gives it for what is left of wait.
func (c *Client) call(ctx context.Context, again bool, wait time.Duration, ask func(left time.Duration) wire.Request) (wire.Answer, error) {
	over := time.Now().Add(wait)
	lost := time.Now() // since when the broker is looked for
	tries := 0         // in a row, that ended with the broker gone
	for {
		if err := ctx.Err(); err != nil {
			return wire.Answer{}, err
		}
		left := wait
		line, err := ask(left).Line() // before the broker is looked for: it may be refused here
		if err != nil {
			return wire.Answer{}, err
		}
		o, err := c.connect(ctx, lost.Add(reconnect))
		if err != nil {
			return wire.Answer{}, err
		}
		if wait > 0 { // what connecting took is no longer to be waited
			left = max(time.Until(over), 0)
			if line, err = ask(left).Line(); err != nil {
				o.Close()
				return wire.Answer{}, err
			}
		}
		// A line cut short is no request: nothing was done, whatever it asked.
		if err := o.send(ctx, line); err != nil {
			o.Close()
			if ctx.Err() != nil {
				return wire.Answer{}, ctx.Err()
			}
			if errors.Is(err, os.ErrDeadlineExceeded) || time.Since(lost) >= reconnect {
				return wire.Answer{}, failed("%s: %v", c.socket, err)
			}
			continue
		}
		most := min(max(left, 0), maxWait) + answerIn
		a, err := o.answer(ctx, again, most)
		if err == nil && !a.Closing {
			if ctx.Err() == nil { // else its end may still set o's deadline
				c.keep(o)
			} else {
				o.Close()
			}
			return a, a.Error.Err()
		}
		o.Close()
		switch stuck := errors.Is(err, os.ErrDeadlineExceeded); {
		case a.Closing && ctx.Err() == nil: // the request was not read: the next broker is asked
		case !again && !a.Closing:
			text := broker.ErrUnknown.Error() + ": " + err.Error()
			return wire.Answer{}, errors.Join(&broker.Error{Kind: broker.ErrUnknown, Text: text}, ctx.Err())
		case ctx.Err() != nil:
			return wire.Answer{}, ctx.Err()
		case stuck:
			return wire.Answer{}, failed("%s: no answer in %v", c.socket, most)
		}
		lost = time.Now()
		if tries++; tries > maxTries { // it may be this request that stops it
			return wire.Answer{}, failed("%s: the broker stopped %d times before it answered", c.socket, tries)
		}
	}
}

// send writes a line, until ctx ends or the broker has read nothing for too long.
// After an error the line was not whole, and o is good for nothing else.
func (o *conn) send(ctx context.Context, line []byte) error {
	if err := o.SetWriteDeadline(time.Now().Add(sendIn)); err != nil {
		return err
	}
	defer context.AfterFunc(ctx, func() { _ = o.SetWriteDeadline(time.Now()) })()
	_, err := o.Write(line)
	return err
}

// answer reads the next line. When ctx ends first the wait ends with it, but for
// a change (not again) which the broker may be doing: its answer is worth grace.
func (o *conn) answer(ctx context.Context, again bool, most time.Duration) (a wire.Answer, err error) {
	if err := o.SetReadDeadline(time.Now().Add(most)); err != nil {
		return a, err
	}
	stop := context.AfterFunc(ctx, func() {
		end := time.Now()
		if !again {
			end = end.Add(grace)
		}
		_ = o.SetReadDeadline(end)
	})
	defer stop()
	line, err := o.r.ReadBytes('\n')
	if err != nil {
		return a, err
	}
	if err := json.Unmarshal(line, &a); err != nil {
		return wire.Answer{}, err
	}
	// It is what lets a change be sent again: anything beside it says otherwise.
	if a.Closing && string(line) != wire.ClosingLine {
		return wire.Answer{}, errors.New("an answer that is also a closing")
	}
	return a, nil
}

// keep holds o for the next call.
func (c *Client) keep(o *conn) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.closed || len(c.idle) >= maxIdle || o.SetDeadline(time.Time{}) != nil {
		o.Close()
		return
	}
	c.idle = append(c.idle, o)
}

// connect gives a connection that has said hello: an idle one, else a new one,
// tried until the broker is there or the time is over.
func (c *Client) connect(ctx context.Context, until time.Time) (*conn, error) {
	for {
		c.mu.Lock()
		if c.closed {
			c.mu.Unlock()
			return nil, failed("the client is closed")
		}
		var o *conn
		if n := len(c.idle); n > 0 {
			o, c.idle = c.idle[n-1], c.idle[:n-1]
		}
		c.mu.Unlock()
		if o == nil {
			break
		}
		if o.alive() {
			return o, nil
		}
		o.Close()
	}
	for {
		o, final, err := c.dial(ctx)
		if err == nil {
			return o, nil
		}
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		if final {
			return nil, err
		}
		if !time.Now().Before(until) {
			return nil, failed("no broker answers at %s: %v", c.socket, err)
		}
		select {
		case <-ctx.Done():
		case <-time.After(retryEvery):
		}
	}
}

// alive is whether the broker still holds o. One that has gone, or restarted, has
// closed it: a change sent there would be told as unknown for nothing.
func (o *conn) alive() (yes bool) {
	c := o.Conn
	if t, ok := c.(*tls.Conn); ok { // the broker sends nothing that was not asked for
		c = t.NetConn()
	}
	raw, err := c.(syscall.Conn).SyscallConn()
	if err != nil {
		return false
	}
	err = raw.Read(func(fd uintptr) bool {
		_, _, err := unix.Recvfrom(int(fd), make([]byte, 1), unix.MSG_PEEK|unix.MSG_DONTWAIT)
		yes = err == unix.EAGAIN
		return true
	})
	return yes && err == nil
}

// dial connects and says hello. final is a refusal that trying again would not change.
func (c *Client) dial(ctx context.Context) (o *conn, final bool, err error) {
	n, final, err := c.reach(ctx)
	if err != nil {
		return nil, final, err
	}
	o = &conn{Conn: n, r: bufio.NewReader(n)}
	defer func() {
		if err != nil {
			n.Close()
		}
	}()
	line, err := c.greeting().Line()
	if err != nil {
		return nil, true, err
	}
	if err := o.send(ctx, line); err != nil {
		return nil, errors.Is(err, os.ErrDeadlineExceeded), err
	}
	a, err := o.answer(ctx, true, answerIn)
	if err != nil {
		if alert := new(net.OpError); c.pass != nil && errors.As(err, &alert) && alert.Op == "remote error" { // crypto/tls: the other side ended the handshake
			return nil, true, denied("the broker at %s does not know the pass of %s. Its person, in their own terminal: agentbus external add %s", c.socket, c.pass.Agent, c.pass.Agent)
		}
		return nil, false, err
	}
	if a.Closing {
		return nil, false, errors.New("the broker is stopping")
	}
	if err := a.Error.Err(); err != nil {
		return nil, true, err
	}
	if a.Hello == nil || a.Hello.Protocol != broker.Protocol || a.Hello.Project != c.project {
		return nil, true, failed("%s (build %s) does not speak protocol %d for %q", c.socket, a.Build, broker.Protocol, c.project)
	}
	o.build = a.Build
	return o, false, nil
}

func denied(format string, a ...any) error {
	return &broker.Error{Kind: broker.ErrDenied, Text: "broker: " + fmt.Sprintf(format, a...)}
}

// reach connects to the broker, and to no other program: it has the pass's key, or it
// runs as this user.
func (c *Client) reach(ctx context.Context) (n net.Conn, final bool, err error) {
	var d net.Dialer
	if c.pass != nil {
		conf, err := c.pass.Client()
		if err != nil {
			return nil, true, err
		}
		ctx, stop := context.WithTimeout(ctx, shakeIn)
		defer stop()
		n, err := (&tls.Dialer{NetDialer: &d, Config: conf}).DialContext(ctx, "tcp", c.socket)
		if errors.Is(err, external.ErrImpostor) {
			return nil, true, denied("%s: %v", c.socket, external.ErrImpostor)
		}
		return n, false, err
	}
	if err := livebroker.Refuse(c.socket); err != nil {
		return nil, true, denied("%v", err)
	}
	n, err = d.DialContext(ctx, "unix", c.socket)
	if err != nil {
		if errors.Is(err, syscall.EACCES) || errors.Is(err, syscall.EPERM) || errors.Is(err, syscall.EAFNOSUPPORT) {
			return nil, true, &broker.Error{Kind: broker.ErrDenied, Text: fmt.Sprintf("broker: this process may not open %s: %v. If its sandbox refuses Unix sockets, the person lets it in from their own terminal: agentbus external add %s", c.socket, err, cmp.Or(os.Getenv("AGENT_BUS_AGENT"), "<agent>"))}
		}
		return nil, errors.Is(err, syscall.EINVAL), err
	}
	p, err := unixpeer.Of(n.(*net.UnixConn))
	if err == nil && p.UID != os.Getuid() {
		err = denied("%s is served by another user (uid %d)", c.socket, p.UID)
	}
	if err != nil {
		n.Close()
		return nil, true, err
	}
	return n, false, nil
}

// SaveTo writes the project's whole file on w, as it is at one instant. After an
// error, what w has is worth nothing.
func (c *Client) SaveTo(ctx context.Context, w io.Writer) error {
	line, err := wire.Request{Op: wire.OpSave}.Line()
	if err != nil {
		return err
	}
	o, err := c.connect(ctx, time.Now().Add(reconnect))
	if err != nil {
		return err
	}
	defer o.Close() // it may be left in the middle of a file
	if err := o.send(ctx, line); err != nil {
		return lost(ctx, c.socket, err)
	}
	var n int64
	for {
		a, err := o.answer(ctx, true, fileIn)
		switch {
		case err != nil:
			return lost(ctx, c.socket, err)
		case a.Closing:
			return failed("%s: the broker stopped before the end of the copy", c.socket)
		case a.Error != nil:
			return a.Error.Err()
		case a.Saved != nil:
			if a.Saved.Bytes != n {
				return failed("%d bytes of a copy were received, %d were sent", n, a.Saved.Bytes)
			}
			return nil
		case len(a.Part) == 0:
			return failed("%s: an empty part of a copy", c.socket)
		}
		if _, err := w.Write(a.Part); err != nil {
			return err
		}
		n += int64(len(a.Part))
	}
}

// lost is the error of a connection that ended, or its caller's end.
func lost(ctx context.Context, socket string, err error) error {
	if ctx.Err() != nil {
		return ctx.Err()
	}
	return failed("%s: %v", socket, err)
}

// Answering is a broker that answers.
type Answering struct {
	Build string
	PID   int
}

// Ping asks once who listens at socket. Unlike a Client it does not wait for a
// broker that is not there.
func Ping(ctx context.Context, socket, build string) (Answering, error) {
	o, _, err := Open(socket, "", build).dial(ctx)
	if err != nil {
		return Answering{}, err
	}
	defer o.Close()
	p, err := unixpeer.Of(o.Conn.(*net.UnixConn))
	return Answering{Build: o.build, PID: p.PID}, err
}
