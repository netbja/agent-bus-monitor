package client

import (
	"context"
	"errors"
	"io"
	"time"

	"github.com/netbja/agent-bus-monitor/broker"
	"github.com/netbja/agent-bus-monitor/broker/wire"
)

// Admin is the projects of a broker, taken from outside: it names one at each
// call. Close it as a Client.
type Admin struct{ c *Client }

// OpenAdmin is the broker at socket. build is this program's.
func OpenAdmin(socket, build string) *Admin { return &Admin{Open(socket, "", build)} }

// Close closes its connections.
func (a *Admin) Close() error { return a.c.Close() }

// Projects lists them, by name.
func (a *Admin) Projects(ctx context.Context) ([]wire.Project, error) {
	out, err := a.c.call(ctx, true, 0, func(time.Duration) wire.Request { return wire.Request{Op: wire.OpProjects} })
	return out.Projects, err
}

// Create makes project, which must not be there, with first already in it: all of
// it or nothing. As for every change here, a connection lost before the answer is
// broker.ErrUnknown.
func (a *Admin) Create(ctx context.Context, project string, first ...broker.Write) error {
	_, err := a.c.call(ctx, false, 0, func(time.Duration) wire.Request {
		return wire.Request{Op: wire.OpCreate, Create: &wire.Create{Project: project, First: first}}
	})
	return err
}

// Delete deletes project and what a restore had replaced. Nothing brings it back.
func (a *Admin) Delete(ctx context.Context, project string) error {
	return a.delete(ctx, wire.Delete{Project: project})
}

// DeleteEmpty is Delete for a project that has no record left; one that has is left
// as it is, and that is broker.ErrConflict. Nobody can write between the two.
func (a *Admin) DeleteEmpty(ctx context.Context, project string) error {
	return a.delete(ctx, wire.Delete{Project: project, Empty: true})
}

func (a *Admin) delete(ctx context.Context, d wire.Delete) error {
	_, err := a.c.call(ctx, false, 0, func(time.Duration) wire.Request { return wire.Request{Op: wire.OpDelete, Delete: &d} })
	return err
}

// Inspect reads the whole of project's file: its size, its largest records and
// what is wrong in it.
func (a *Admin) Inspect(ctx context.Context, project string) (wire.Inspected, error) {
	out, err := a.c.call(ctx, true, fileIn, func(time.Duration) wire.Request { return wire.Request{Op: wire.OpInspect, Inspect: project} })
	if err != nil {
		return wire.Inspected{}, err
	}
	return deref(out.Inspected), nil
}

// Watch gives the projects changed after since, a Changes' Until, waiting for one
// if none did; with 0, every project, at once.
func (a *Admin) Watch(ctx context.Context, since int64, wait time.Duration) (wire.Changes, error) {
	out, err := a.c.call(ctx, true, wait, func(left time.Duration) wire.Request {
		return wire.Request{Op: wire.OpWatch, Watch: &wire.Watch{Since: since, Wait: left}}
	})
	if err != nil {
		return wire.Changes{}, err
	}
	return deref(out.Changes), nil
}

// Externals are the agents that agentbus did not start and that the person lets in,
// after the change, which may be none. Only the person changes them.
func (a *Admin) Externals(ctx context.Context, c wire.ExternalsChange) (wire.Externals, error) {
	out, err := a.c.call(ctx, c.Allow == nil && c.Remove == "", 0, func(time.Duration) wire.Request {
		return wire.Request{Op: wire.OpExternals, Externals: &c}
	})
	if err != nil {
		return wire.Externals{}, err
	}
	return deref(out.Externals), nil
}

// Restore puts the file read from r, one that SaveTo wrote, in the place of
// project's, which the broker keeps for a while. replace allows it on a project
// that is there. Nothing changes before the broker has the whole file and has
// checked it.
func (a *Admin) Restore(ctx context.Context, project string, r io.Reader, replace bool) error {
	o, err := a.c.connect(ctx, time.Now().Add(reconnect))
	if err != nil {
		return err
	}
	defer o.Close()
	ask := func(req wire.Request, again bool, most time.Duration) (wire.Answer, error) {
		line, err := req.Line()
		if err != nil {
			return wire.Answer{}, err
		}
		if err := o.send(ctx, line); err != nil {
			return wire.Answer{}, lost(ctx, a.c.socket, err)
		}
		out, err := o.answer(ctx, again, most)
		switch {
		case err != nil && !again:
			return out, errors.Join(&broker.Error{Kind: broker.ErrUnknown, Text: broker.ErrUnknown.Error() + ": " + err.Error()}, ctx.Err())
		case err != nil:
			return out, lost(ctx, a.c.socket, err)
		case out.Closing:
			return out, failed("%s: the broker stopped, %s was not restored", a.c.socket, project)
		}
		return out, out.Error.Err()
	}
	var sent int64
	for part := make([]byte, wire.MaxPart); ; {
		n, err := io.ReadFull(r, part)
		if n > 0 {
			if _, err := ask(wire.Request{Op: wire.OpPart, Part: part[:n]}, true, answerIn); err != nil {
				return err
			}
			sent += int64(n)
		}
		if err == io.EOF || err == io.ErrUnexpectedEOF {
			break
		}
		if err != nil {
			return err
		}
	}
	_, err = ask(wire.Request{Op: wire.OpRestore, Restore: &wire.Restore{Project: project, Bytes: sent, Replace: replace}}, false, fileIn)
	return err
}
