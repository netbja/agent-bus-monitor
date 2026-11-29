package bus

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"
)

// Every request names where it comes from (status-summary §4.3, spec
// docs/superpowers/specs/2026-11-27-status-summary-design.md): the entry
// it comes from (--ref), a task of the plan the person adopted (--plan), or
// the sender's own initiative with a reason (--own), recorded on the board
// as provenance ref:<id>, plan:<task> or own (with reason). A question or a
// note from the person starts no tracked work: a --ref to one is refused.

// Provenance is one request's source: exactly one field is set.
type Provenance struct {
	Ref  string // a cmd entry id: the request is threaded on it
	Plan string // a task id of the loaded plan
	Own  string // the sender's reason, one line
}

// OwnReasonMax bounds --own's reason.
const OwnReasonMax = 200

// EntryArchive reads a cmd entry the stream no longer holds, ok false when
// the archive has none either.
type EntryArchive func(ctx context.Context, id string) (Event, bool, error)

// SetEntryArchive makes RequestFrom's --ref check read the history archive
// after the cmd stream.
func (b *Bus) SetEntryArchive(f EntryArchive) { b.entryArchive = f }

// RequestFrom is RequestBy with its provenance, checked before anything is
// written: --ref's entry and its thread's root must be readable and carry
// no intent; --plan's task must be in the loaded plan; --own's reason must
// be one line. A refused request writes nothing.
func (b *Bus) RequestFrom(ctx context.Context, task, from, target, body string, ttl time.Duration, person bool, p Provenance) (string, error) {
	prov, reason, err := b.checkProvenance(ctx, p)
	if err != nil {
		return "", err
	}
	return b.requestProv(ctx, task, from, target, p.Ref, body, ttl, person, "", false, prov, reason)
}

// checkProvenance is p's board field and reason, or why it is refused.
func (b *Bus) checkProvenance(ctx context.Context, p Provenance) (string, string, error) {
	set := 0
	for _, v := range []string{p.Ref, p.Plan, p.Own} {
		if v != "" {
			set++
		}
	}
	if set != 1 {
		return "", "", errors.New("a request names exactly one source: --ref <id>, --plan <task> or --own \"<reason>\"")
	}
	switch {
	case p.Ref != "":
		if err := b.checkRef(ctx, p.Ref); err != nil {
			return "", "", err
		}
		return "ref:" + p.Ref, "", nil
	case p.Plan != "":
		if !ValidName(p.Plan) {
			return "", "", fmt.Errorf("invalid plan task %q", p.Plan)
		}
		rec, ok, err := b.Plan(ctx)
		if err != nil {
			return "", "", err
		}
		if !ok {
			return "", "", errors.New("no plan is loaded: --plan names a task of the person's adopted plan")
		}
		if !slices.Contains(rec.Tasks, p.Plan) {
			return "", "", fmt.Errorf("%s is not a task of the loaded plan", p.Plan)
		}
		if open, err := b.openPlanRequest(ctx, p.Plan); err != nil {
			return "", "", err
		} else if open != "" {
			return "", "", fmt.Errorf("%s has request %s open: add a step to it (request step), or close it first", p.Plan, open)
		}
		return "plan:" + p.Plan, "", nil
	}
	r := strings.TrimSpace(p.Own)
	if r == "" || strings.ContainsAny(r, "\r\n") || ValidateText(r, OwnReasonMax) != nil { // ValidateText bounds its length
		return "", "", fmt.Errorf("--own needs a one-line reason of at most %d characters", OwnReasonMax)
	}
	return "own", r, nil
}

// checkRef refuses id unless it, and its thread's root when it has one,
// are cmd entries (in the stream or the archive) with no intent field.
func (b *Bus) checkRef(ctx context.Context, id string) error {
	e, err := b.refEntry(ctx, id)
	if err != nil {
		return err
	}
	if err := intentRefusal(e); err != nil {
		return err
	}
	if e.Ref == "" || e.Ref == id {
		return nil
	}
	root, err := b.refEntry(ctx, e.Ref)
	if err != nil {
		return err
	}
	return intentRefusal(root)
}

// refEntry is the cmd entry id, from the stream then the archive; one in
// neither cannot be read, never read as "no intent".
func (b *Bus) refEntry(ctx context.Context, id string) (Event, error) {
	unread := fmt.Errorf("%s cannot be read: give a directive's id, --plan, or --own", id)
	if !streamIDPattern.MatchString(id) {
		return Event{}, unread
	}
	e, ok, err := b.EntryByID(ctx, "cmd", id)
	if err != nil {
		return Event{}, err
	}
	if !ok && b.entryArchive != nil {
		if e, ok, err = b.entryArchive(ctx, id); err != nil {
			return Event{}, fmt.Errorf("the archive, reading %s: %w", id, err)
		}
	}
	if !ok {
		return Event{}, unread
	}
	return e, nil
}

func intentRefusal(e Event) error {
	what := ""
	switch e.Intent {
	case "":
		return nil
	case IntentQuestion:
		what = "is a question"
	case IntentNote:
		what = "is a note"
	default:
		what = "carries an intent"
	}
	return fmt.Errorf("%s %s from the person: it starts no tracked work; ask the person for a directive", e.ID, what)
}

// openPlanRequest is the open request sent for plan task (provenance
// plan:<task>, not done), "" none (plan-lifecycle §A1: a task's work is one
// request, its slices --more steps; one sent after it closed is a rework).
func (b *Bus) openPlanRequest(ctx context.Context, task string) (string, error) {
	board, err := b.Board(ctx)
	if err != nil {
		return "", err
	}
	var open []string
	for key, e := range board {
		if e.Request != nil && e.Request.Provenance == "plan:"+task && e.State != "done" {
			open = append(open, key)
		}
	}
	slices.Sort(open)
	if len(open) == 0 {
		return "", nil
	}
	return open[0], nil
}
