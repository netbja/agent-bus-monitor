package bus

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/netbja/agent-bus-monitor/broker"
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

const saidKey broker.Key = "mergequeue:said"

// MergeSaidKeep bounds a statement: the pass has long caught up with a real
// merge by then, and a mistaken one stops hiding its PR.
const MergeSaidKeep = 24 * time.Hour

// MergeSaidField is a statement's field: the PR and the head it was said of.
func MergeSaidField(n int, head string) string { return strconv.Itoa(n) + "@" + head }

// ErrMergeDueNotMarked: the statement is recorded, but the queue was not
// marked due; the pass reads the forge within 5 minutes anyway.
var ErrMergeDueNotMarked = errors.New("recorded, but the queue was not marked due (it passes within 5 minutes)")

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
	if err := b.putSaid(ctx, MergeSaidField(n, head), person); err != nil {
		return err
	}
	b.AuditAfter(ctx, AuditEntry{Action: "merge-said", Actor: person, Human: "yes", Target: "PR " + strconv.Itoa(n),
		Outcome: AuditOK, Detail: "said already merged at " + head + ": dropped from busmon's merge queue"})
	if err := b.MarkMergeQueueDue(ctx); err != nil {
		return fmt.Errorf("%w: %v", ErrMergeDueNotMarked, err)
	}
	return nil
}

// putSaid records the statement f at the broker's time and drops those that no
// longer hold, each only as it was read: one said again meanwhile stays. The
// record expires with its newest statement.
func (b *Bus) putSaid(ctx context.Context, f, person string) error {
	return b.putStatement(ctx, saidKey, f, person, MergeSaidKeep, saidHolds)
}

// putStatement is putSaid's write on key, a hash of "<person>|<Redis TIME
// ms>" values that each hold for keep (mergequeue:said, mergequeue:asked).
func (b *Bus) putStatement(ctx context.Context, key broker.Key, f, person string, keep time.Duration, holds func(v string, now time.Time) bool) error {
	return broker.Retry(ctx, func() error {
		got, err := b.k.Get(ctx, broker.All(key))
		if err != nil {
			return err
		}
		var c broker.Change
		for old, v := range got.Found[0].Fields {
			if old != f && !holds(v, got.Time) {
				c.Guards = append(c.Guards, broker.FieldIs(key, old, v))
				c.Writes = append(c.Writes, broker.Remove(key, old))
			}
		}
		c.Writes = append(c.Writes,
			broker.Put(key, broker.T(f), broker.Join(broker.T(person+"|"), broker.Now())),
			broker.Expire(key, keep))
		_, err = b.k.Apply(ctx, c)
		return err
	})
}

// saidHolds is whether the statement v is within MergeSaidKeep of its own time;
// one without a readable time is not.
func saidHolds(v string, now time.Time) bool {
	_, ms, ok := strings.Cut(v, "|")
	at, err := strconv.ParseInt(ms, 10, 64)
	return ok && err == nil && now.UnixMilli()-at < MergeSaidKeep.Milliseconds()
}

// MergeSaid is the statements that hold, by field: each within
// MergeSaidKeep of its own time, by the broker's. A value without a readable
// time hides nothing.
func (b *Bus) MergeSaid(ctx context.Context) (map[string]bool, error) {
	got, err := b.k.Get(ctx, broker.All(saidKey))
	if err != nil {
		return nil, err
	}
	said := map[string]bool{}
	for f, v := range got.Found[0].Fields {
		if saidHolds(v, got.Time) {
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
