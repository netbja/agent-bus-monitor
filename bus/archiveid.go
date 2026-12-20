package bus

import (
	"context"
	"errors"
	"fmt"
	"regexp"

	"github.com/redis/go-redis/v9"
)

// ArchiveIDKey is {p}:archive-id: the id of the history archive the lease
// holder writes for this broker (archive-isolation). The archive on disk is
// keyed by project name only, so a reader that connects to another broker of
// the same name (a --test-broker) finds a different id, or none, and reads
// no archive.
func ArchiveIDKey(project string) string { return project + ":archive-id" }

// archiveIDForm is history's archive id: 16 random bytes in hex.
var archiveIDForm = regexp.MustCompile(`^[0-9a-f]{32}$`)

var fencedSetArchiveID = redis.NewScript(`
if redis.call('GET', KEYS[1]) ~= ARGV[1] then return 0 end
redis.call('SET', KEYS[2], ARGV[2])
return 1
`)

// FencedSetArchiveID publishes the archive's id while token holds the
// project's dispatch lease; it replaces an older archive's.
func (b *Bus) FencedSetArchiveID(ctx context.Context, token, id string) error {
	if !archiveIDForm.MatchString(id) {
		return fmt.Errorf("invalid archive id")
	}
	n, err := fencedSetArchiveID.Run(ctx, b.r, []string{DispatchKey(b.project), ArchiveIDKey(b.project)}, token, id).Int()
	if err != nil {
		return err
	}
	if n == 0 {
		return ErrNotHolder
	}
	return nil
}

// ArchiveID reads the id this broker's dispatcher published: "" when none
// was; an error, never an id, for a value no dispatcher writes.
func (b *Bus) ArchiveID(ctx context.Context) (string, error) {
	id, err := b.r.Get(ctx, ArchiveIDKey(b.project)).Result()
	if errors.Is(err, redis.Nil) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	if !archiveIDForm.MatchString(id) {
		return "", errors.New("malformed archive id")
	}
	return id, nil
}
