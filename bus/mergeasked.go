package bus

import (
	"context"
	"strconv"
	"strings"
	"time"

	"github.com/netbja/agent-bus-monitor/broker"
)

// The person's yes, remembered (dev review F.3): each typed merge yes also
// leaves who gave it and when, by PR number and head, so any busmon, after a
// restart too, draws that card as with master and does not take a second yes
// at once. A display fact, never a proof: MergeApproved does not read it (the
// proof is MergeYesKey's). Person-only under the ACL; with the broker ACL off
// anyone may write it, so a reader asks MergeACLEnforced before it believes it.

// MergeAskedKey is {p}:mergequeue:asked, a hash: field MergeSaidField, value
// "<person>|<Redis TIME ms>".
func MergeAskedKey(project string) string { return project + ":mergequeue:asked" }

const askedKey broker.Key = "mergequeue:asked"

// MergeAskedKeep outlives the longest a yes may hold (merge.approval_max, 24h
// at most), so a card can say that its yes has ended.
const MergeAskedKeep = 25 * time.Hour

// MergeAsk is one yes given: who, and when by the broker's clock.
type MergeAsk struct {
	Person string
	At     time.Time
}

// readAsk is the record v at the broker's time now; false when it has no
// person or no readable time, is past MergeAskedKeep, or is ahead of now: only
// a forged one is, and it would hold for as long as its writer likes.
func readAsk(v string, now time.Time) (MergeAsk, bool) {
	person, ms, _ := strings.Cut(v, "|")
	at, err := strconv.ParseInt(ms, 10, 64)
	if err != nil || at <= 0 || !ValidName(person) || at > now.UnixMilli() || now.UnixMilli()-at >= MergeAskedKeep.Milliseconds() {
		return MergeAsk{}, false
	}
	return MergeAsk{Person: person, At: time.UnixMilli(at)}, true
}

// putAsked records person's yes for the field f; a second one replaces the
// first. Only typedMergeApproval calls it, once the yes is sent.
func (b *Bus) putAsked(ctx context.Context, f, person string) error {
	return b.putStatement(ctx, askedKey, f, person, MergeAskedKeep, func(v string, now time.Time) bool {
		_, ok := readAsk(v, now)
		return ok
	})
}

// MergeAsked is the yeses recorded, by MergeSaidField, and the broker's time
// they were read at. A failed read is an error, never none.
func (b *Bus) MergeAsked(ctx context.Context) (map[string]MergeAsk, time.Time, error) {
	got, err := b.k.Get(ctx, broker.All(askedKey))
	if err != nil {
		return nil, time.Time{}, err
	}
	asked := map[string]MergeAsk{}
	for f, v := range got.Found[0].Fields {
		if a, ok := readAsk(v, got.Time); ok {
			asked[f] = a
		}
	}
	return asked, got.Time, nil
}
