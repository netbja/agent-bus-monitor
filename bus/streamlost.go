package bus

import (
	"context"
	"strings"
)

// StreamLostBefore is the id through which kind's stream may have lost
// entries: "" when it holds every entry it was given (entries-added equals
// its length) or does not exist. Otherwise the later of its oldest kept entry
// (the last generated id when it is empty: a trim lost what came before) and
// max-deleted-entry-id (an XDEL lost that one). Trimming does not set
// max-deleted-entry-id, so the length is the trim's evidence, as in
// gapPossible. A reader dating "nothing written since" by the stream must not
// trust it at or before this id (no-silent-wait S3). An XINFO failure is the
// error, never "complete".
func (b *Bus) StreamLostBefore(ctx context.Context, kind string) (string, error) {
	info, err := b.r.XInfoStream(ctx, StreamKey(b.project, kind)).Result()
	switch {
	case err != nil && strings.Contains(err.Error(), "no such key"):
		return "", nil
	case err != nil:
		return "", err
	case info.EntriesAdded <= info.Length:
		return "", nil
	}
	lost := info.LastGeneratedID
	if info.Length > 0 {
		lost = info.FirstEntry.ID
	}
	if idLess(lost, info.MaxDeletedEntryID) {
		lost = info.MaxDeletedEntryID
	}
	return lost, nil
}
