package bus

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"time"

	"github.com/redis/go-redis/v9"
)

// The person's "already merged" (merge-popup-stale, the person, typed): the
// popup may still list a PR he merged, until the dispatcher's next pass reads
// the forge again. One key in busmon records his statement here, by PR number
// and head; busmon drops those rows at once and the pass, marked due,
// confirms it within seconds. Person-only under the ACL, like his merge yes.

// MergeSaidKey is {p}:mergequeue:said, a hash: field <n>@<head>, value the
// person who said it.
func MergeSaidKey(project string) string { return project + ":mergequeue:said" }

// MergeSaidKeep bounds a statement: the pass has long caught up with a real
// merge by then, and a mistaken one stops hiding its PR.
const MergeSaidKeep = 24 * time.Hour

// MergeSaidField is a statement's field: the PR and the head it was said of.
func MergeSaidField(n int, head string) string { return strconv.Itoa(n) + "@" + head }

// SayMerged records that person says PR n at head is already merged, writes
// its audit line and marks the queue due. busmon only.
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
	key := MergeSaidKey(b.project)
	p := b.r.TxPipeline()
	p.HSet(ctx, key, MergeSaidField(n, head), person)
	p.PExpire(ctx, key, MergeSaidKeep)
	if _, err := p.Exec(ctx); err != nil {
		return err
	}
	b.AuditAfter(ctx, AuditEntry{Action: "merge-said", Actor: person, Human: "yes", Target: "PR " + strconv.Itoa(n),
		Outcome: AuditOK, Detail: "said already merged at " + head + ": dropped from busmon's merge queue"})
	if err := b.MarkMergeQueueDue(ctx); err != nil {
		return fmt.Errorf("recorded, but the queue was not marked due (it passes within 5 minutes): %w", err)
	}
	return nil
}

// MergeSaid is the statements that hold, by field.
func (b *Bus) MergeSaid(ctx context.Context) (map[string]bool, error) {
	h, err := b.r.HGetAll(ctx, MergeSaidKey(b.project)).Result()
	if err != nil && !errors.Is(err, redis.Nil) {
		return nil, err
	}
	said := make(map[string]bool, len(h))
	for f := range h {
		said[f] = true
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
