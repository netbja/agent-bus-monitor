package bus

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/netbja/agent-bus-monitor/health"
	"github.com/redis/go-redis/v9"
)

// {p}:cmd keeps about streamMaxLen entries and trims the oldest, pending or
// not, accepted or not. The history archive (SetEntryArchive) keeps them
// longer, so what acts on a body (delivery, request accept, request reopen)
// reads it back from there before calling it lost.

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

// withArchivedBody runs a request script with no archived id, then, when it
// refuses because the cmd stream lost task's body, once more with the
// request's id if the archive holds that entry. The script compares the id
// with the request's own, so one replaced in between is still refused.
func (b *Bus) withArchivedBody(ctx context.Context, task string, run func(archivedID string) (string, error)) (string, error) {
	out, err := run("")
	if err == nil || b.entryArchive == nil || !strings.HasPrefix(err.Error(), "request body missing") {
		return out, err
	}
	raw, gerr := b.r.HGet(ctx, BoardKey(b.project), task).Result()
	if errors.Is(gerr, redis.Nil) {
		return out, err
	}
	if gerr != nil {
		return "", gerr
	}
	var e BoardEntry
	if json.Unmarshal([]byte(raw), &e) != nil || e.Request == nil {
		return out, err
	}
	_, ok, aerr := b.archivedEntry(ctx, e.Request.ID)
	if aerr != nil {
		return "", fmt.Errorf("%s left the cmd stream and the history archive could not be read, try again: %w", task, aerr)
	}
	if !ok {
		return out, err
	}
	return run(e.Request.ID)
}
