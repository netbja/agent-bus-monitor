package bus

import (
	"context"
	"fmt"

	"github.com/netbja/agent-bus-monitor/broker"
	"github.com/netbja/agent-bus-monitor/health"
)

// {p}:cmd keeps about streamMaxLen entries and trims the oldest, pending or
// not, accepted or not. The history archive (SetEntryArchive) keeps them
// longer, so what acts on a body (delivery, request accept, reopen, and done without
// an accept) asks it before calling the body lost.

// archivedEntry is the cmd entry id as the history archive holds it, ok
// false without an archive, when the archive has none, or when its text was
// redacted there: a redacted body cannot be acted on.
func (b *Bus) archivedEntry(ctx context.Context, id string) (Event, bool, error) {
	if b.entryArchive == nil {
		return Event{}, false, nil
	}
	e, ok, err := b.entryArchive(ctx, id)
	if err != nil || !ok || e.Message == health.Redacted {
		return Event{}, false, err
	}
	return e, true, nil
}

// bodyPlace is where a request's body is.
type bodyPlace string

const (
	bodyInCmd    bodyPlace = "cmd"
	bodyArchived bodyPlace = "archived"
	bodyMissing  bodyPlace = "missing" // neither has it, or without an archive the cmd stream lost it
)

// guard holds the body where the rule found it. The archive is no record of the
// broker: the entry as read, which holds the request's id, is guard enough.
func (p bodyPlace) guard(id string) []broker.Guard {
	if p == bodyInCmd {
		return []broker.Guard{broker.EntryPresent(cmdKey, id)}
	}
	return nil
}

// bodyOf looks for the body of task's request, by the request's id: in the cmd
// stream, then in the archive, asked once however many times the rule runs. An
// archive that cannot be read is an error to retry.
func (b *Bus) bodyOf(task string) func(ctx context.Context, id string) (bodyPlace, error) {
	var asked bodyPlace
	return func(ctx context.Context, id string) (bodyPlace, error) {
		if asked != "" {
			return asked, nil // it left the stream, and no entry comes back
		}
		got, err := b.k.Get(ctx, broker.Entries(cmdKey, id))
		if err != nil {
			return "", err
		}
		if _, ok := got.Found[0].Entries[id]; ok {
			return bodyInCmd, nil
		}
		_, ok, err := b.archivedEntry(ctx, id)
		if err != nil {
			return "", fmt.Errorf("%s left the cmd stream and the history archive could not be read, try again: %w", task, err)
		}
		if asked = bodyMissing; ok {
			asked = bodyArchived
		}
		return asked, nil
	}
}
