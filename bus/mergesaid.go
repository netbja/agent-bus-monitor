package bus

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/redis/go-redis/v9"
)

// The person's "already merged" (merge-popup-stale, the person, typed): the
// popup may still list a PR he merged, until the dispatcher's next pass reads
// the forge again. One key in busmon records his statement here, by PR number
// and head; busmon drops those rows at once and the pass, marked due,
// confirms it within seconds. Person-only under the ACL, like his merge yes.

// MergeSaidKey is {p}:mergequeue:said, a hash: field <n>@<head>, value
// "<person>|<Redis TIME ms>". Each statement holds MergeSaidKeep from its own
// time (reviewer-codex r1, foureyes): a later one never extends an older one.
func MergeSaidKey(project string) string { return project + ":mergequeue:said" }

// MergeSaidKeep bounds a statement: the pass has long caught up with a real
// merge by then, and a mistaken one stops hiding its PR.
const MergeSaidKeep = 24 * time.Hour

// MergeSaidField is a statement's field: the PR and the head it was said of.
func MergeSaidField(n int, head string) string { return strconv.Itoa(n) + "@" + head }

// ErrMergeDueNotMarked: the statement is recorded, but the queue was not
// marked due; the pass reads the forge within 5 minutes anyway.
var ErrMergeDueNotMarked = errors.New("recorded, but the queue was not marked due (it passes within 5 minutes)")

// sayMerged: KEYS the hash; ARGV field, person, keep ms. The statement with
// Redis TIME, statements past keep (or unreadable) dropped, the key's TTL
// the newest statement's.
var sayMerged = redis.NewScript(`
local t = redis.call('TIME')
local now = tonumber(t[1]) * 1000 + math.floor(tonumber(t[2]) / 1000)
local keep = tonumber(ARGV[3])
local h = redis.call('HGETALL', KEYS[1])
for i = 1, #h, 2 do
  local at = tonumber(string.match(h[i + 1], '|(%d+)$') or '')
  if not at or now - at >= keep then redis.call('HDEL', KEYS[1], h[i]) end
end
redis.call('HSET', KEYS[1], ARGV[1], ARGV[2] .. '|' .. string.format('%d', now))
redis.call('PEXPIRE', KEYS[1], keep)
return 1`)

// SayMerged records that person says PR n at head is already merged, writes
// its audit line and marks the queue due. busmon only. ErrMergeDueNotMarked
// (wrapped) when only the due mark failed: the statement holds.
func (b *Bus) SayMerged(ctx context.Context, person string, n int, head string) error {
	if !ValidName(person) {
		return fmt.Errorf("invalid person %q", person)
	}
	if n < 1 {
		return fmt.Errorf("invalid PR number %d", n)
	}
	if !ValidHead(head) {
		return fmt.Errorf("the head must be a full commit SHA, not %q", head)
	}
	if err := sayMerged.Run(ctx, b.r, []string{MergeSaidKey(b.project)}, MergeSaidField(n, head), person, MergeSaidKeep.Milliseconds()).Err(); err != nil {
		return err
	}
	b.AuditAfter(ctx, AuditEntry{Action: "merge-said", Actor: person, Human: "yes", Target: "PR " + strconv.Itoa(n),
		Outcome: AuditOK, Detail: "said already merged at " + head + ": dropped from busmon's merge queue"})
	if err := b.MarkMergeQueueDue(ctx); err != nil {
		return fmt.Errorf("%w: %v", ErrMergeDueNotMarked, err)
	}
	return nil
}

// MergeSaid is the statements that hold, by field: each within
// MergeSaidKeep of its own time, by Redis TIME. A value without a readable
// time hides nothing.
func (b *Bus) MergeSaid(ctx context.Context) (map[string]bool, error) {
	h, err := b.r.HGetAll(ctx, MergeSaidKey(b.project)).Result()
	if err != nil && !errors.Is(err, redis.Nil) {
		return nil, err
	}
	if len(h) == 0 {
		return map[string]bool{}, nil
	}
	now, err := b.r.Time(ctx).Result()
	if err != nil {
		return nil, err
	}
	said := make(map[string]bool, len(h))
	for f, v := range h {
		_, ms, ok := strings.Cut(v, "|")
		at, err := strconv.ParseInt(ms, 10, 64)
		if ok && err == nil && now.UnixMilli()-at < MergeSaidKeep.Milliseconds() {
			said[f] = true
		}
	}
	return said, nil
}

// DropSaidMerged is rec without the rows said merged, by number and head;
// rec itself is not changed.
func DropSaidMerged(rec MergeQueueRecord, said map[string]bool) MergeQueueRecord {
	keep := func(items []MergeItem) []MergeItem {
		var out []MergeItem
		for _, it := range items {
			if !said[MergeSaidField(it.Number, it.Head)] {
				out = append(out, it)
			}
		}
		return out
	}
	rec.Items, rec.Blocked = keep(rec.Items), keep(rec.Blocked)
	return rec
}
