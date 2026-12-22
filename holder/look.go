package holder

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"net"
	"os"
	"sync"
	"syscall"
	"time"

	"github.com/netbja/agent-bus-monitor/termhost"
)

// defaultLookWait bounds the look at one holder: its connection, its welcome
// and its list.
const defaultLookWait = 3 * time.Second

// Look is the strict look (dev-review D.6): every holder socket file of the
// project, all at once, each within lookWait. A refused connection, or a
// file gone since the listing, means no holder is there (a crashed one
// leaves its file); a holder that answered gives its terminals; anything
// else is unknown and named in Silent, a socket no key file names included
// (its terminals could be given no id). The error is a look that could not
// be taken at all.
func (h *Host) Look(ctx context.Context) (termhost.Look, error) {
	files, err := h.files()
	if err != nil {
		return termhost.Look{}, err
	}
	type seen struct {
		terms    []TermInfo
		answered bool
		why      string
	}
	each := make([]seen, len(files))
	var wg sync.WaitGroup
	for i, f := range files {
		wg.Go(func() { each[i].terms, each[i].answered, each[i].why = h.lookAt(ctx, f) })
	}
	wg.Wait()
	if err := ctx.Err(); err != nil {
		return termhost.Look{}, err
	}
	var l termhost.Look
	for i, f := range files {
		switch s := each[i]; {
		case s.why != "":
			l.Silent = append(l.Silent, termhost.SilentHolder{Socket: f.path, Key: f.key, Why: s.why})
		case s.answered:
			l.Answered++
			for _, t := range s.terms {
				l.Terms = append(l.Terms, h.term(f.key, t))
			}
		}
	}
	return l, nil
}

// lookAt is the look at one socket file: its terminals when it answered; why
// it is unknown, "" when it answered or no holder is there.
func (h *Host) lookAt(ctx context.Context, f socketFile) (terms []TermInfo, answered bool, why string) {
	wait := h.lookWait
	if wait <= 0 {
		wait = defaultLookWait
	}
	ctx, cancel := context.WithTimeout(ctx, wait)
	defer cancel()
	var err error
	if f.key == "" {
		var c net.Conn
		if c, err = new(net.Dialer).DialContext(ctx, "unix", f.path); err == nil {
			c.Close()
			return nil, false, "something listens there, and no valid key file names its build"
		}
	} else {
		var r Reply
		if r, err = h.callAt(ctx, f.path, List{}); err == nil {
			return r.Terms, true, ""
		}
	}
	switch {
	case errors.Is(err, syscall.ECONNREFUSED), errors.Is(err, fs.ErrNotExist):
		return nil, false, ""
	case errors.Is(err, context.DeadlineExceeded), errors.Is(err, os.ErrDeadlineExceeded): // ours, or the socket's own
		return nil, false, fmt.Sprintf("no answer within %v", wait)
	}
	return nil, false, err.Error()
}
