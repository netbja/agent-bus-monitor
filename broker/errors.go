package broker

import (
	"context"
	"errors"
	"fmt"
	"math/rand/v2"
	"time"
)

var (
	// ErrConflict: a guard did not hold; nothing was written. Read again.
	ErrConflict = errors.New("broker: a guard did not hold")
	// ErrContended: Retry gave up, every try met a conflict.
	ErrContended = errors.New("broker: too many concurrent changes, try again")
	// ErrWrongType: a record holds another type than the operation needs.
	ErrWrongType = errors.New("broker: wrong record type")
	// ErrDenied: the broker refuses this caller.
	ErrDenied = errors.New("broker: permission denied")
	// ErrInvalid: the request itself is wrong; no broker would run it.
	ErrInvalid = errors.New("broker: invalid request")
	// ErrNotNumber: Add on a field that holds no whole number.
	ErrNotNumber = errors.New("broker: the field holds no whole number")
	// ErrNotPending: Ack of an entry the reader has not pending: never handed
	// out, or acknowledged already. Nothing was written; trying again changes
	// nothing.
	ErrNotPending = errors.New("broker: the entry is not pending")
	// ErrFailed: the broker answered with an error of its own.
	ErrFailed = errors.New("broker: the broker failed")
	// ErrNoProject: the broker has no such project. Asking for one never makes it.
	ErrNoProject = errors.New("broker: no such project")
	// ErrUnknown: the broker stopped, or its disk failed, while it wrote: the
	// change was done or was not, and only a read can tell. Trying again blindly
	// could do it twice, so Retry does not.
	ErrUnknown = errors.New("broker: the change may or may not have been done")
)

// Error is a broker's refusal: Kind is one of the errors above (errors.Is),
// Text what the broker said.
type Error struct {
	Kind error
	Text string
}

func (e *Error) Error() string { return e.Text }

// Is makes errors.Is(err, ErrDenied) and the like work.
func (e *Error) Is(target error) bool { return e.Kind == target }

// Conflict is an ErrConflict that says which guard of the Change failed first.
type Conflict struct{ Guard int }

func (c *Conflict) Error() string        { return fmt.Sprintf("%v (guard %d)", ErrConflict, c.Guard) }
func (c *Conflict) Is(target error) bool { return target == ErrConflict }

// retryTries bounds Retry. Each round of n callers on one record lets at least
// one through, so it is also about how many can compete before one gives up.
const retryTries = 64

// Retry runs try, a read, a decision and an Apply, again while its Apply meets
// a conflict: after a short random wait, at most retryTries times, then
// ErrContended. Any other error, or none, ends it.
func Retry(ctx context.Context, try func() error) error {
	for i := 0; i < retryTries; i++ {
		err := try()
		if !errors.Is(err, ErrConflict) {
			return err
		}
		wait := time.Duration(rand.Int64N(int64(min(i+1, 10)) * int64(time.Millisecond)))
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(wait):
		}
	}
	return ErrContended
}
