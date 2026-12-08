package bus

import (
	"context"
	"strings"
	"testing"
)

// merge-popup-stale (the person, typed): a PR the popup still lists after he
// merged it takes one key, "already merged": his statement is recorded (by
// number and head), audited, and the queue marked due; busmon drops the row
// at once and does not re-offer it while the statement holds.
func TestSayMerged(t *testing.T) {
	b := dialTest(t)
	ctx := context.Background()
	const head = "0123456789abcdef0123456789abcdef01234567"
	if said, err := b.MergeSaid(ctx); err != nil || len(said) != 0 {
		t.Fatalf("none said: %v %v", said, err)
	}
	if err := b.SayMerged(ctx, "charlie", 12, head); err != nil {
		t.Fatal(err)
	}
	said, err := b.MergeSaid(ctx)
	if err != nil || !said[MergeSaidField(12, head)] || len(said) != 1 {
		t.Fatalf("said %v %v", said, err)
	}
	if v, _ := b.MergeQueueDue(ctx); v <= 0 {
		t.Fatalf("not marked due: %d", v)
	}
	es, err := b.AuditEntries(ctx, 0)
	if err != nil || len(es) == 0 || es[0].Action != "merge-said" || es[0].Actor != "charlie" || es[0].Target != "PR 12" || !strings.Contains(es[0].Detail, head) {
		t.Fatalf("audit %+v %v", es, err)
	}
	if ttl := b.r.PTTL(ctx, MergeSaidKey(b.project)).Val(); ttl <= 0 || ttl > MergeSaidKeep {
		t.Fatalf("ttl %v", ttl)
	}
	if c, _ := ClassOf(b.project, MergeSaidKey(b.project)); c != KeyRuntime {
		t.Fatalf("class %v", c)
	}
	for _, c := range []struct {
		person string
		n      int
		head   string
	}{{"Charlie!", 12, head}, {"charlie", 0, head}, {"charlie", 12, "abc"}} {
		if err := b.SayMerged(ctx, c.person, c.n, c.head); err == nil {
			t.Errorf("%+v accepted", c)
		}
	}
}

// DropSaidMerged drops the rows the person said are merged, by number and
// head: another head of the same PR (pushed past) stays.
func TestDropSaidMerged(t *testing.T) {
	const h1, h2 = "1111111111111111111111111111111111111111", "2222222222222222222222222222222222222222"
	rec := MergeQueueRecord{
		Items:   []MergeItem{{Number: 12, Head: h1}, {Number: 13, Head: h2}},
		Blocked: []MergeItem{{Number: 14, Head: h1}, {Number: 12, Head: h2}},
	}
	got := DropSaidMerged(rec, map[string]bool{MergeSaidField(12, h1): true, MergeSaidField(14, h1): true})
	if len(got.Items) != 1 || got.Items[0].Number != 13 || len(got.Blocked) != 1 || got.Blocked[0].Head != h2 {
		t.Fatalf("%+v", got)
	}
	if len(rec.Items) != 2 || len(rec.Blocked) != 2 {
		t.Fatalf("the record read was changed: %+v", rec)
	}
}

// The person's "already merged" has one writer, busmon's x: no agentbus verb
// reaches it, so no agent hides a PR from his merge queue.
func TestOnlyBusmonSaysMerged(t *testing.T) {
	if got := busmonOnlyCallers(t, "..", "SayMerged"); len(got) != 0 {
		t.Fatalf("only busmon writes the person's already-merged; called from %v", got)
	}
}
