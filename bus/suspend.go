package bus

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/netbja/agent-bus-monitor/broker"
)

// A suspend (spec docs/superpowers/specs/2026-11-03-suspend-resume-design.md)
// is a pause of kind "suspend": the project sleeps until a person resumes it.
// It has no deadline in meaning; its Until is far ahead only so that a
// dispatcher of an older release, which does not know the kind, never ends it.

// PauseKindSuspend is PauseRecord.Kind for a suspend.
const PauseKindSuspend = "suspend"

// suspendHorizon is a suspend's Until, counted from its At.
const suspendHorizon = 365 * 24 * time.Hour

var (
	// ErrSuspended: a timed pause or its end was asked of a suspended project.
	ErrSuspended = errors.New("project suspended: agentbus resume brings it back")
	// ErrNotSuspended: a suspend's end was asked of a record that is not one.
	ErrNotSuspended = errors.New("the project is not suspended")
	// ErrPauseChanged: the pause record changed since it was read.
	ErrPauseChanged = errors.New("the pause record changed since it was read")
	// ErrPaused: no wake is reserved while the project is paused.
	ErrPaused = errors.New("the project is paused")
)

// Suspended reports whether the record is a suspend.
func (p PauseRecord) Suspended() bool { return p.Kind == PauseKindSuspend }

// SuspendSpec is what the person's suspend writes: who, whom the resume
// directive goes to, why, the host and its boot, and the services' state read
// before anything is stopped.
type SuspendSpec struct {
	By, Notify, Reason, Host, Boot string
	Services                       map[string]bool
}

// suspendRecord is a suspend as written: its prev as the pause it replaced was
// stored, members this build does not know included.
type suspendRecord struct {
	PauseRecord
	Prev json.RawMessage `json:"prev,omitempty"`
}

// suspend writes s, in a change that apply makes: a suspend already there is left
// and returned (already), a timed pause becomes its prev. raw is the record as
// stored.
func (b *Bus) suspend(ctx context.Context, s SuspendSpec, apply func(broker.Change) error) (p PauseRecord, raw string, already bool, err error) {
	if !ValidName(s.By) || !ValidName(s.Notify) {
		return p, "", false, fmt.Errorf("invalid name %q or %q", s.By, s.Notify)
	}
	if err := ValidateText(s.Reason, CmdMaxRunes); err != nil {
		return p, "", false, err
	}
	err = broker.Retry(ctx, func() error {
		got, err := b.k.Get(ctx, broker.Value(pauseKey))
		if err != nil {
			return err
		}
		was := got.Found[0]
		c := broker.Change{Guards: []broker.Guard{broker.ValueWas(pauseKey, was)}}
		if raw, already = was.Value, suspended(was); !already {
			r := suspendRecord{PauseRecord: PauseRecord{Kind: PauseKindSuspend, By: s.By, Notify: s.Notify, Reason: s.Reason, Host: s.Host,
				Boot: s.Boot, Services: s.Services, At: got.Time.UnixMilli(), Until: got.Time.Add(suspendHorizon).UnixMilli()}}
			if _, err := broker.ParseObject(was.Value); err == nil {
				r.Prev = json.RawMessage(was.Value)
			}
			out, err := json.Marshal(r)
			if err != nil {
				return err
			}
			raw = string(out)
			c.Writes = []broker.Write{broker.Set(pauseKey, broker.T(raw), 0)}
		}
		return apply(c)
	})
	if err != nil {
		return p, "", false, err
	}
	if err := json.Unmarshal([]byte(raw), &p); err != nil {
		return PauseRecord{}, raw, false, fmt.Errorf("%s: %w", PauseKey(b.project), err)
	}
	return p, raw, already, nil
}

// Suspend puts the project to sleep. It returns the stored record and its raw
// text (what Unsuspend and SuspendCancel compare against), and whether a
// suspend was already there, in which case nothing was written.
func (b *Bus) Suspend(ctx context.Context, s SuspendSpec) (PauseRecord, string, bool, error) {
	p, raw, already, err := b.suspend(ctx, s, func(c broker.Change) error {
		_, err := b.k.Apply(ctx, c)
		return err
	})
	if err != nil {
		return p, raw, false, err
	}
	// the audit line (audit step 2): the suspend begun, or refused, one already in place
	if already {
		b.AuditAfter(ctx, AuditEntry{Action: "suspend", Actor: s.By, Target: b.project, Outcome: AuditRefused, Detail: "a suspend is already in place"})
	} else {
		b.AuditAfter(ctx, AuditEntry{Action: "suspend", Actor: s.By, Target: b.project, Outcome: AuditOK, Detail: "the project paused, its services to stop"})
	}
	return p, raw, already, nil
}

// Unsuspend ends the suspend whose record was read as raw, from the person by:
// its previous timed pause comes back when it is still due (restored, and no
// directive), else the pause is gone and the record's notify target gets the
// resume directive with message, as a person's (human=yes) waking entry.
func (b *Bus) Unsuspend(ctx context.Context, raw, by, message string) (restored bool, id string, err error) {
	return b.unsuspend(ctx, raw, by, func(p PauseRecord) string {
		s := "Project resumed after a suspend"
		if p.Reason != "" {
			s += " (" + p.Reason + ")"
		}
		s += ". Resume the team's work."
		if message != "" {
			s += " " + message
		}
		return s
	})
}

// SuspendCancel ends a suspend that did not complete (its wait ran out, or it
// was interrupted), the same way as Unsuspend, with why in the directive.
func (b *Bus) SuspendCancel(ctx context.Context, raw, by, why string) (restored bool, id string, err error) {
	return b.unsuspend(ctx, raw, by, func(PauseRecord) string {
		s := "The suspend was cancelled"
		if why != "" {
			s += " (" + why + ")"
		}
		return s + ": the project runs again. Resume the team's work."
	})
}

func (b *Bus) unsuspend(ctx context.Context, raw, by string, text func(PauseRecord) string) (bool, string, error) {
	if !ValidName(by) {
		return false, "", fmt.Errorf("invalid sender %q", by)
	}
	var p PauseRecord
	if err := json.Unmarshal([]byte(raw), &p); err != nil || !p.Suspended() {
		return false, "", ErrNotSuspended
	}
	ended := func() {
		b.AuditAfter(ctx, AuditEntry{Action: "resume", Actor: by, Target: b.project, Outcome: AuditOK, Detail: "the suspend ended"})
	}
	asRead := broker.ValueIs(pauseKey, raw)
	stored, _ := broker.ParseObject(raw)
	if prev := stored.Obj("prev"); prev.Int("until") > 0 {
		_, err := b.k.Apply(ctx, broker.Change{
			Guards: []broker.Guard{asRead, broker.NotAfter(time.UnixMilli(prev.Int("until") - 1))},
			Writes: []broker.Write{broker.Set(pauseKey, prev.JSON(), 0)},
		})
		switch {
		case err == nil:
			ended()
			return true, "", nil
		case failed(err, 0):
			return false, "", ErrPauseChanged
		case !failed(err, 1): // else it is over, and stays so
			return false, "", err
		}
	}
	c := broker.Change{Guards: []broker.Guard{asRead}, Writes: []broker.Write{broker.Drop(pauseKey)}}
	told := ValidName(p.Notify)
	if told {
		d := resumeDirective(by, p.Notify, fitDirective(text(p)))
		d.Entry = append(d.Entry, broker.F("human", "yes"))
		c.Writes = append(c.Writes, d)
	}
	done, err := b.k.Apply(ctx, c)
	if errors.Is(err, broker.ErrConflict) {
		return false, "", ErrPauseChanged
	}
	if err != nil {
		return false, "", err
	}
	ended()
	if !told {
		return false, "", nil
	}
	return false, done.Results[1], nil
}

// directiveCut ends a resume directive cut to the bus's limit.
const directiveCut = " … (cut)"

// fitDirective makes the resume directive publishable whatever went into it
// (reviewer-codex): a reason accepted at the limit, a summary of any length.
// Formatting must never stop a suspend from being lifted, so the text is made
// valid UTF-8 and cut to CmdMaxRunes, the cut said at its end.
func fitDirective(s string) string {
	s = strings.ToValidUTF8(s, "?")
	if utf8.RuneCountInString(s) <= CmdMaxRunes {
		return s
	}
	keep := CmdMaxRunes - utf8.RuneCountInString(directiveCut)
	return string([]rune(s)[:keep]) + directiveCut
}
