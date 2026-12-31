// Package runslot limits how many capped commands run at once on a machine
// (spec docs/superpowers/specs/2026-12-31-remote-nodes-design.md §3): a slot
// is a locked file. The kernel frees it when the last process that holds it
// ends, however it ends, so there is no count to repair and no daemon, and a
// run that waits sleeps in the kernel.
package runslot

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"syscall"
	"time"
)

// Env marks the environment of a command that holds a slot: a run inside it
// takes none, or it would wait for itself. Advisory, as cap C is.
const Env = "AGENTBUS_RUN_SLOT"

// ErrBusy: no slot came free within the wait.
var ErrBusy = errors.New("no slot came free")

// Slot is one held slot.
type Slot struct{ f *os.File }

// File is the lock, for the command to inherit: it then holds the slot with
// its runner, so a runner killed with SIGKILL frees nothing its command still
// uses.
func (s *Slot) File() *os.File { return s.f }

// Release frees the slot, even while something the command left behind still
// has the file open.
func (s *Slot) Release() {
	_ = flock(s.f, syscall.LOCK_UN)
	_ = s.f.Close()
}

// Take takes one of n slots in dir, waiting at most wait for one; waiting is
// called once when it has to (nil: not told). The run at the head of the
// queue lock alone blocks on every slot, one goroutine each; the others wait
// for the queue. ErrBusy after wait, or when ctx ends.
func Take(ctx context.Context, dir string, n int, wait time.Duration, waiting func()) (*Slot, error) {
	if n < 1 {
		return nil, fmt.Errorf("%d slots", n)
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	for i := range n {
		f, err := open(dir, strconv.Itoa(i))
		if err != nil {
			return nil, err
		}
		err = flock(f, syscall.LOCK_EX|syscall.LOCK_NB)
		if err == nil {
			return &Slot{f}, nil
		}
		f.Close()
		if !errors.Is(err, syscall.EWOULDBLOCK) {
			return nil, fmt.Errorf("lock %s: %w", f.Name(), err)
		}
	}
	if wait <= 0 {
		return nil, ErrBusy
	}
	if waiting != nil {
		waiting()
	}
	ctx, cancel := context.WithTimeout(ctx, wait)
	defer cancel()
	queue, err := first(ctx, dir, "queue")
	if err != nil {
		return nil, err
	}
	defer func() { _ = flock(queue, syscall.LOCK_UN); queue.Close() }()
	names := make([]string, n)
	for i := range names {
		names[i] = strconv.Itoa(i)
	}
	f, err := first(ctx, dir, names...)
	if err != nil {
		return nil, err
	}
	return &Slot{f}, nil
}

// Going counts the slots of dir that are held, whatever their number is set to
// now, and says whether a run waits for one. It tries each lock, shared, and
// gives it back at once: a run that starts in that instant only queues.
func Going(dir string) (held int, waiting bool, err error) {
	ents, err := os.ReadDir(dir)
	if errors.Is(err, os.ErrNotExist) {
		return 0, false, nil // no run yet
	}
	if err != nil {
		return 0, false, err
	}
	for _, e := range ents {
		_, notSlot := strconv.Atoi(e.Name())
		if notSlot != nil && e.Name() != "queue" {
			continue
		}
		f, err := os.Open(filepath.Join(dir, e.Name()))
		if err != nil {
			return 0, false, err
		}
		err = flock(f, syscall.LOCK_SH|syscall.LOCK_NB)
		f.Close()
		switch {
		case err == nil:
		case !errors.Is(err, syscall.EWOULDBLOCK):
			return 0, false, fmt.Errorf("lock %s: %w", f.Name(), err)
		case notSlot != nil:
			waiting = true
		default:
			held++
		}
	}
	return held, waiting, nil
}

// first locks the first of dir's files to come free. A goroutine blocked in
// flock cannot be called back: one that gets its lock too late gives it up
// at once.
func first(ctx context.Context, dir string, names ...string) (*os.File, error) {
	files := make([]*os.File, 0, len(names))
	for _, name := range names {
		f, err := open(dir, name)
		if err != nil {
			for _, f := range files {
				f.Close()
			}
			return nil, err
		}
		files = append(files, f)
	}
	type got struct {
		f   *os.File
		err error
	}
	won, done := make(chan got), make(chan struct{})
	defer close(done)
	for _, f := range files {
		go func() {
			err := flock(f, syscall.LOCK_EX)
			select {
			case won <- got{f, err}:
			case <-done:
				f.Close()
			}
		}()
	}
	select {
	case g := <-won:
		if g.err != nil {
			g.f.Close()
			return nil, fmt.Errorf("lock %s: %w", g.f.Name(), g.err)
		}
		return g.f, nil
	case <-ctx.Done():
		return nil, ErrBusy
	}
}

func open(dir, name string) (*os.File, error) {
	return os.OpenFile(filepath.Join(dir, name), os.O_CREATE|os.O_RDWR, 0o600)
}

// flock is flock(2), again after a signal.
func flock(f *os.File, how int) error {
	for {
		if err := syscall.Flock(int(f.Fd()), how); err != syscall.EINTR {
			return err
		}
	}
}
