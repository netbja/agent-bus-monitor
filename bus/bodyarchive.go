package bus

import (
	"context"
	"fmt"
	"regexp"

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

// bodyMissingID reads the request a script refused for its lost body.
var bodyMissingID = regexp.MustCompile(`^request body missing \(id ([0-9]+-[0-9]+)\)`)

// withArchivedBody runs a request script, then, when it refuses because the
// cmd stream lost the body, once more with what the archive says of the id
// that refusal names: "archived" or "missing" (as trimmedAvailability,
// missing without an archive). The script refuses when the task has another
// id by then: dropped and sent again meanwhile, it is another request. id,
// when the caller acts on one entry, binds the first call the same way. An
// archive that cannot be read is an error to retry.
func (b *Bus) withArchivedBody(ctx context.Context, task, id string, run func(id, body string) (string, error)) (string, error) {
	out, err := run(id, "")
	if err == nil {
		return out, nil
	}
	m := bodyMissingID.FindStringSubmatch(err.Error())
	if m == nil {
		return out, err
	}
	_, ok, aerr := b.archivedEntry(ctx, m[1])
	switch {
	case aerr != nil:
		return "", fmt.Errorf("%s left the cmd stream and the history archive could not be read, try again: %w", task, aerr)
	case ok:
		return run(m[1], "archived")
	}
	return run(m[1], "missing")
}
