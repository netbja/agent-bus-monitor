package bus

import (
	"context"
	"strings"
	"testing"
	"time"
)

const testArchiveID = "0123456789abcdef0123456789abcdef"

// archive-isolation: {p}:archive-id names the archive the dispatcher writes
// for this broker. Only the lease holder writes it (fenced); a bare broker
// has none; a malformed id is never written nor read as one.
func TestArchiveIDIsFenced(t *testing.T) {
	b := dialTest(t)
	ctx := context.Background()
	p := b.Project()
	t.Cleanup(func() { b.r.Del(ctx, DispatchKey(p), ArchiveIDKey(p)) })
	if id, err := b.ArchiveID(ctx); id != "" || err != nil {
		t.Fatalf("a bare broker: %q %v", id, err)
	}
	if err := b.FencedSetArchiveID(ctx, "tok", testArchiveID); err != ErrNotHolder {
		t.Fatalf("without the lease: %v", err)
	}
	if n, _ := b.r.Exists(ctx, ArchiveIDKey(p)).Result(); n != 0 {
		t.Fatal("written without the lease")
	}
	if ok, _ := b.AcquireDispatch(ctx, "tok", time.Minute); !ok {
		t.Fatal("lease")
	}
	if err := b.FencedSetArchiveID(ctx, "tok", "not-an-id"); err == nil {
		t.Fatal("a malformed id was written")
	}
	if err := b.FencedSetArchiveID(ctx, "tok", testArchiveID); err != nil {
		t.Fatal(err)
	}
	if id, err := b.ArchiveID(ctx); id != testArchiveID || err != nil {
		t.Fatalf("read back: %q %v", id, err)
	}
	other := strings.Repeat("f", 32)
	if err := b.FencedSetArchiveID(ctx, "tok", other); err != nil {
		t.Fatal(err)
	}
	if id, _ := b.ArchiveID(ctx); id != other {
		t.Fatalf("a new archive's id replaces the old: %q", id)
	}
	// A value no dispatcher wrote is an error, never an id.
	b.r.Set(ctx, ArchiveIDKey(p), "forged", 0)
	if id, err := b.ArchiveID(ctx); id != "" || err == nil {
		t.Fatalf("a malformed value: %q %v", id, err)
	}
	// The key revives no project.
	b.r.Set(ctx, ArchiveIDKey(p), testArchiveID, 0)
	if has, err := b.HasKeysBesidesDispatch(ctx); err != nil || has {
		t.Errorf("archive-id counts as a project's key: %v %v", has, err)
	}
}

func TestArchiveIDIsDispatcherOnly(t *testing.T) {
	if !aclDispatcherOnly["archive-id"] {
		t.Fatal("archive-id is not dispatcher-only")
	}
	if keyKinds["archive-id"] != KeyRuntime {
		t.Fatal("archive-id is not a runtime key")
	}
}
