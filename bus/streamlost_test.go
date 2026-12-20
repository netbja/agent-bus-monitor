package bus

import (
	"context"
	"testing"

	"github.com/redis/go-redis/v9"
)

// no-silent-wait S3: where a stream's kept history starts being complete.
// Trimming leaves max-deleted-entry-id at 0-0 (checked on redis 8), so the
// loss is entries-added above the length (gapPossible's rule).
func TestStreamLostBefore(t *testing.T) {
	b := dialDispatch(t)
	ctx := context.Background()
	key := StreamKey(b.project, "report")
	if id, err := b.StreamLostBefore(ctx, "report"); err != nil || id != "" {
		t.Fatalf("no stream: %q %v", id, err)
	}
	var ids []string
	for i := 0; i < 4; i++ {
		id, err := b.r.XAdd(ctx, &redis.XAddArgs{Stream: key, Values: map[string]any{"i": i}}).Result()
		if err != nil {
			t.Fatal(err)
		}
		ids = append(ids, id)
	}
	if id, err := b.StreamLostBefore(ctx, "report"); err != nil || id != "" {
		t.Fatalf("never trimmed: %q %v", id, err)
	}
	if err := b.r.XTrimMaxLen(ctx, key, 2).Err(); err != nil {
		t.Fatal(err)
	}
	if id, err := b.StreamLostBefore(ctx, "report"); err != nil || id != ids[2] {
		t.Fatalf("trimmed: %q %v, want the oldest kept %s", id, err, ids[2])
	}
	if err := b.r.XTrimMaxLen(ctx, key, 0).Err(); err != nil {
		t.Fatal(err)
	}
	if id, err := b.StreamLostBefore(ctx, "report"); err != nil || id != ids[3] {
		t.Fatalf("emptied: %q %v, want the last generated %s", id, err, ids[3])
	}
	// a deletion is a loss too, through the id deleted (max-deleted-entry-id)
	other := StreamKey(b.project, "cmd")
	var cids []string
	for i := 0; i < 3; i++ {
		id, err := b.r.XAdd(ctx, &redis.XAddArgs{Stream: other, Values: map[string]any{"i": i}}).Result()
		if err != nil {
			t.Fatal(err)
		}
		cids = append(cids, id)
	}
	if err := b.r.XDel(ctx, other, cids[1]).Err(); err != nil {
		t.Fatal(err)
	}
	if id, err := b.StreamLostBefore(ctx, "cmd"); err != nil || id != cids[1] {
		t.Fatalf("deleted: %q %v, want %s", id, err, cids[1])
	}
	// a key of another type: the error, never "complete"
	if err := b.r.Set(ctx, StreamKey(b.project, "notify"), "x", 0).Err(); err != nil {
		t.Fatal(err)
	}
	if _, err := b.StreamLostBefore(ctx, "notify"); err == nil {
		t.Fatal("wrong type read as complete")
	}
}
