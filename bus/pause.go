package bus

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/netbja/agent-bus-monitor/broker"
)

// A project pause (v0.12.5): nobody is woken until a deadline, then the
// dispatcher sends one resume directive. It exists for quota windows: agents
// stop, and the resume is a fact on the bus that busmon can show, instead of
// a sleep inside one agent's session.

// PauseKey is the {p}:pause string (a JSON PauseRecord); absent = not paused.
func PauseKey(project string) string { return project + ":pause" }

const pauseKey broker.Key = "pause"

// PauseRecord is a pause: until (Unix ms, from Redis TIME), why, who set it,
// and who receives the resume directive.
type PauseRecord struct {
	Until  int64  `json:"until"`
	Reason string `json:"reason,omitempty"`
	By     string `json:"by"`
	Notify string `json:"notify"`
	At     int64  `json:"at"`
	// A suspend's fields (suspend.go): additive, so an older reader still
	// decodes the record as a pause.
	Kind     string          `json:"kind,omitempty"`     // "" = a timed pause; PauseKindSuspend
	Services map[string]bool `json:"services,omitempty"` // service kind -> was active before the suspend
	Prev     *PauseRecord    `json:"prev,omitempty"`     // the timed pause the suspend replaced
	Host     string          `json:"host,omitempty"`     // the suspend's host
	Boot     string          `json:"boot,omitempty"`     // that host's boot when it suspended
}

// UntilTime is the deadline as a time.
func (p PauseRecord) UntilTime() time.Time { return time.UnixMilli(p.Until) }

// suspended is whether the pause as stored is a suspend; one that is no JSON
// object is not.
func suspended(stored broker.Found) bool { return pauseKind(stored) == PauseKindSuspend }

func pauseKind(stored broker.Found) string {
	p, _ := broker.ParseObject(stored.Value)
	return p.Str("kind")
}

// setPauseRecord makes p the pause, its times those it holds.
func setPauseRecord(p PauseRecord) broker.Write {
	raw, _ := json.Marshal(p)
	return broker.Set(pauseKey, broker.T(string(raw)), 0)
}

// SetPause pauses the project until the deadline. A later call replaces it,
// but never a suspend (ErrSuspended).
func (b *Bus) SetPause(ctx context.Context, by, notify, reason string, until time.Time) (PauseRecord, error) {
	if !ValidName(by) || !ValidName(notify) {
		return PauseRecord{}, fmt.Errorf("invalid name %q or %q", by, notify)
	}
	if err := ValidateText(reason, CmdMaxRunes); err != nil {
		return PauseRecord{}, err
	}
	p := PauseRecord{Until: until.UnixMilli(), Reason: reason, By: by, Notify: notify}
	err := broker.Retry(ctx, func() error {
		got, err := b.k.Get(ctx, broker.Value(pauseKey))
		if err != nil {
			return err
		}
		if !until.After(got.Time) {
			return fmt.Errorf("the pause must end in the future (server time %s)", got.Time.Format(time.RFC3339))
		}
		if suspended(got.Found[0]) {
			return ErrSuspended
		}
		p.At = got.Time.UnixMilli()
		_, err = b.k.Apply(ctx, broker.Change{
			Guards: []broker.Guard{broker.ValueWas(pauseKey, got.Found[0])},
			Writes: []broker.Write{setPauseRecord(p)},
		})
		return err
	})
	if errors.Is(err, ErrSuspended) { // the audit line (audit step 2): refused, fixed parts only
		b.AuditAfter(ctx, AuditEntry{Action: "pause", Actor: by, Target: b.project, Outcome: AuditRefused, Detail: "the project is suspended"})
	}
	if err != nil {
		return PauseRecord{}, err
	}
	b.AuditAfter(ctx, AuditEntry{Action: "pause", Actor: by, Target: b.project, Outcome: AuditOK, Detail: "until " + until.UTC().Format(time.RFC3339)})
	return p, nil
}

// Pause reads the project's pause; nil when it is not paused.
func (b *Bus) Pause(ctx context.Context) (*PauseRecord, error) {
	raw, err := b.PauseRaw(ctx)
	if err != nil {
		return nil, err
	}
	return pauseOf(b.project, raw)
}

func pauseOf(project, raw string) (*PauseRecord, error) {
	if raw == "" {
		return nil, nil
	}
	var p PauseRecord
	if err := json.Unmarshal([]byte(raw), &p); err != nil {
		return nil, fmt.Errorf("%s: %w", PauseKey(project), err)
	}
	return &p, nil
}

// PauseRaw is the pause record as stored, "" when there is none: what a
// compare-and-swap (Unsuspend, SuspendCancel) is given.
func (b *Bus) PauseRaw(ctx context.Context) (string, error) {
	got, err := b.k.Get(ctx, broker.Value(pauseKey))
	if err != nil {
		return "", err
	}
	return got.Found[0].Value, nil
}

// Resume ends a pause now: it deletes the record and sends its notify target
// the resume directive, from by. It reports false when nothing was paused, and
// ErrSuspended for a suspend, which only the full resume ends (Unsuspend).
func (b *Bus) Resume(ctx context.Context, by, message string) (bool, error) {
	if !ValidName(by) {
		return false, fmt.Errorf("invalid sender %q", by)
	}
	var was broker.Found
	err := broker.Retry(ctx, func() error {
		got, err := b.k.Get(ctx, broker.Value(pauseKey))
		if err != nil {
			return err
		}
		switch was = got.Found[0]; {
		case !was.Exists:
			return nil
		case suspended(was):
			return ErrSuspended
		}
		_, err = b.k.Apply(ctx, broker.Change{
			Guards: []broker.Guard{broker.ValueWas(pauseKey, was)},
			Writes: []broker.Write{broker.Drop(pauseKey)},
		})
		return err
	})
	if errors.Is(err, ErrSuspended) {
		b.AuditAfter(ctx, AuditEntry{Action: "resume", Actor: by, Target: b.project, Outcome: AuditRefused, Detail: "the project is suspended"})
	}
	if err != nil || !was.Exists {
		return false, err
	}
	b.AuditAfter(ctx, AuditEntry{Action: "resume", Actor: by, Target: b.project, Outcome: AuditOK, Detail: "the pause lifted"})
	var p PauseRecord
	_ = json.Unmarshal([]byte(was.Value), &p)
	if !ValidName(p.Notify) {
		return true, nil
	}
	_, err = b.cmd(Composed(ctx), by, p.Notify, CmdDirective, "", resumeText(p, message), nil) // composed: the resume notice
	return true, err
}

func resumeText(p PauseRecord, message string) string {
	s := "Project resumed: the pause"
	if p.Reason != "" {
		s += " (" + p.Reason + ")"
	}
	s += " is over. Resume the team's work."
	if message != "" {
		s += " " + message
	}
	return s
}

// resumeDirective is the dispatcher's directive to target that a pause is over.
func resumeDirective(from, target, text string) broker.Write {
	return appendCmd(broker.F("from", from), broker.F("target", target), broker.F("type", CmdDirective),
		broker.F("ref", ""), broker.F("command", text), broker.F("text_complete", "yes"))
}

// FencedResume ends a due pause from the dispatcher (holding token): it
// deletes the record and sends the resume directive in one change. "" = not
// due or not this pause; ErrNotHolder when the lease is lost.
func (b *Bus) FencedResume(ctx context.Context, token, from string) (string, error) {
	got, err := b.k.Get(ctx, broker.Value(pauseKey))
	if err != nil || !got.Found[0].Exists {
		return "", err
	}
	var p PauseRecord
	if err := json.Unmarshal([]byte(got.Found[0].Value), &p); err != nil || !ValidName(p.Notify) {
		return "", fmt.Errorf("%s: unreadable pause record", PauseKey(b.project))
	}
	if p.Suspended() {
		return "", nil // never ended by the dispatcher, however due
	}
	// The pause as read: one that replaced it meanwhile, a suspend included, is
	// left alone, and the next pass judges it.
	c := broker.Change{Guards: []broker.Guard{broker.ValueWas(pauseKey, got.Found[0])}}
	if got.Time.UnixMilli() >= p.Until {
		c.Writes = []broker.Write{resumeDirective(from, p.Notify, resumeText(p, "")), broker.Drop(pauseKey)}
	}
	done, err := b.fencedDone(ctx, token, c)
	if errors.Is(err, broker.ErrConflict) || err == nil && len(c.Writes) == 0 {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	return done.Results[0], nil
}
