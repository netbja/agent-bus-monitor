package termhost

import (
	"context"
	"errors"
	"fmt"
	"strings"
)

// Never two live clients for one role (spec
// docs/superpowers/specs/2026-12-22-dev-review-design.md, D.6). Two facts
// carry it: a holder refuses a Sole start of a role live in one of its own
// terminals, and a starter first takes the strict look at every holder of
// the project, where a holder that gives no answer is unknown, never empty.

var (
	// ErrRoleLive: the role has a live terminal; nothing was started. The
	// error is a *RoleLiveError, which names it.
	ErrRoleLive = errors.New("termhost: the role already has a live terminal")
	// ErrHoldersUnknown: a holder gave no answer, so which roles are live is
	// not known; nothing was started. A *HoldersUnknownError when the look
	// says which.
	ErrHoldersUnknown = errors.New("termhost: a holder gives no answer: which roles are live is unknown")
)

// RoleLiveError is ErrRoleLive with the live terminal.
type RoleLiveError struct {
	Role string
	ID   TermID
}

func (e *RoleLiveError) Error() string {
	return fmt.Sprintf("%s already runs in terminal %s", e.Role, e.ID)
}

func (e *RoleLiveError) Is(target error) bool { return target == ErrRoleLive }

// SilentHolder is a holder socket that is there and gave no answer: a hung
// holder, or one no key file names. What it hosts is unknown.
type SilentHolder struct {
	Socket string
	Key    string // its build key; "" when nothing valid names it
	Why    string
}

// HoldersUnknownError is ErrHoldersUnknown with the look that found a silent
// holder.
type HoldersUnknownError struct{ Look Look }

func (e *HoldersUnknownError) Error() string {
	var l []string
	for _, s := range e.Look.Silent {
		l = append(l, s.Socket+" ("+s.Why+")")
	}
	return "a holder gives no answer, so what runs there is unknown: " + strings.Join(l, ", ")
}

func (e *HoldersUnknownError) Is(target error) bool { return target == ErrHoldersUnknown }

// Look is the strict look at a project's holders: the terminals of each one
// that answered, and the sockets that did not. An empty Terms means "none
// live" only while Silent is empty too.
type Look struct {
	Terms    []Term
	Answered int // how many holders answered
	Silent   []SilentHolder
}

// Live is role's live terminal, when an answering holder has one.
func (l Look) Live(role string) (Term, bool) {
	for _, t := range l.Terms {
		if t.Alive && t.Name == role {
			return t, true
		}
	}
	return Term{}, false
}

// Unknown is a *HoldersUnknownError while a holder is silent, else nil.
func (l Look) Unknown() error {
	if len(l.Silent) == 0 {
		return nil
	}
	return &HoldersUnknownError{Look: l}
}

// Free is nil when no holder of the project has role live, judged on every
// holder: else a *RoleLiveError, or the look's Unknown.
func (l Look) Free(role string) error {
	if t, ok := l.Live(role); ok { // known, whatever the silent ones hold
		return &RoleLiveError{Role: role, ID: t.ID}
	}
	return l.Unknown()
}

// NotStarted reports whether err says that nothing was started because the
// role already runs, or because whether it does is unknown: no failed start,
// so an automatic starter counts none and judges again at its next pass.
func NotStarted(err error) bool {
	return errors.Is(err, ErrRoleLive) || errors.Is(err, ErrHoldersUnknown)
}

// SoleStarter is the part of a Host that StartSole needs.
type SoleStarter interface {
	Look(ctx context.Context) (Look, error)
	Start(ctx context.Context, spec Spec) (Term, error)
}

// StartSole is how every starter of a role but reload and swap starts it:
// the strict look, then a start its holder refuses when the role is live
// there. The error is ErrRoleLive or ErrHoldersUnknown when nothing was
// started for that reason.
func StartSole(ctx context.Context, h SoleStarter, s Spec) (Term, error) {
	l, err := h.Look(ctx)
	if err != nil {
		return Term{}, fmt.Errorf("%w: %v", ErrHoldersUnknown, err)
	}
	if err := l.Free(s.Name); err != nil {
		return Term{}, err
	}
	s.Sole = true
	return h.Start(ctx, s)
}
