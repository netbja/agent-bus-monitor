// Package bustest opens test buses on the explicit test broker only
// (internal/testredis), for the tests of more than one package.
package bustest

import (
	"context"
	"os"
	"path/filepath"
	"strconv"
	"testing"
	"time"

	"github.com/redis/go-redis/v9"

	"github.com/netbja/agent-bus-monitor/bus"
	"github.com/netbja/agent-bus-monitor/internal/testredis"
)

// Connect is bus.Connect for a test that also writes on the broker beside the bus:
// the client itself. bus.OnRedis gives it to Open.
func Connect(host string) (*redis.Client, error) {
	c, err := bus.Connect(host)
	if err != nil {
		return nil, err
	}
	return c.Redis(), nil
}

// Open returns a project-scoped Bus on a throwaway project plus a raw client
// (tests need the client to pre-create consumer groups). Requires explicit test
// configuration; an unavailable configured broker fails rather than skips.
func Open(t *testing.T) (*bus.Bus, *redis.Client) {
	t.Helper()
	testredis.Configure(t)
	r, err := Connect("")
	if err != nil {
		t.Fatalf("explicit test Redis unavailable: %v", err)
	}
	project := "t" + strconv.FormatInt(time.Now().UnixNano(), 36)
	b, err := bus.Open(bus.OnRedis(r), project)
	if err != nil {
		t.Fatalf("Open(%q): %v", project, err)
	}
	t.Cleanup(func() {
		defer r.Close()
		ctx := context.Background()
		keys, err := bus.ProjectKeys(ctx, bus.OnRedis(r), project)
		if err == nil && len(keys) > 0 {
			err = r.Del(ctx, keys...).Err()
		}
		if err != nil {
			t.Errorf("cleanup: %v", err)
		}
	})
	return b, r
}

// ProjectArchive is the directory of project's own history archive under
// root, made as its dispatcher would: its id on the broker when it has none,
// and the directory it names.
func ProjectArchive(t *testing.T, r *redis.Client, project, root string) string {
	t.Helper()
	const id = "0123456789abcdef0123456789abcdef"
	key := bus.ProjectIDKey(project)
	if err := r.Set(context.Background(), key, id, 0).Err(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { r.Del(context.Background(), key) })
	dir := filepath.Join(root, id)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	return dir
}

// Leased is a Bus on a throwaway project whose dispatch lease is held with
// the token "tok", deleted at the end of the test.
func Leased(t *testing.T) *bus.Bus {
	t.Helper()
	testredis.Configure(t)
	r, err := bus.Connect("")
	if err != nil {
		t.Fatal(err)
	}
	b, err := bus.Open(r, "notify"+strconv.FormatInt(time.Now().UnixNano(), 10))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _, _ = bus.DeleteProject(context.Background(), r, b.Project()); _ = r.Close() })
	if ok, err := b.AcquireDispatch(context.Background(), "tok", time.Minute); err != nil || !ok {
		t.Fatalf("lease %v %v", ok, err)
	}
	return b
}
