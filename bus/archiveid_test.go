package bus

import (
	"context"
	"testing"
)

// {p}:archive-id is an older dispatcher's: known, the dispatcher's alone, and
// it revives no project.
func TestAnOlderBuildsArchiveIDStaysKnown(t *testing.T) {
	if !aclDispatcherOnly["archive-id"] {
		t.Error("archive-id is not dispatcher-only")
	}
	if keyKinds["archive-id"] != KeyRuntime {
		t.Error("archive-id is not a runtime key")
	}
	b := dialTest(t)
	ctx := context.Background()
	b.r.Set(ctx, ArchiveIDKey(b.project), idA, 0)
	t.Cleanup(func() { b.r.Del(ctx, ArchiveIDKey(b.project)) })
	if has, err := b.HasKeysBesidesDispatch(ctx); err != nil || has {
		t.Errorf("archive-id counts as a project's key: %v %v", has, err)
	}
	if id, err := b.ProjectID(ctx); id != "" || err != nil {
		t.Errorf("archive-id names the project: %q %v", id, err)
	}
}
