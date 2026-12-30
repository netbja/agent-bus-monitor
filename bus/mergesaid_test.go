package bus

import (
	"context"
	"errors"
	"os"
	"strconv"
	"strings"
	"testing"

	"github.com/redis/go-redis/v9"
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
	// Each statement holds a day from its own time (reviewer-codex r1): an
	// old one is no longer held, nor kept, when a new one is said, and a
	// value without a readable time hides nothing.
	now := b.r.Time(ctx).Val().UnixMilli()
	old := now - MergeSaidKeep.Milliseconds() + 60_000 // a minute left
	b.r.HSet(ctx, MergeSaidKey(b.project), MergeSaidField(20, head), "charlie|"+strconv.FormatInt(now-MergeSaidKeep.Milliseconds()-1, 10),
		MergeSaidField(21, head), "charlie|"+strconv.FormatInt(old, 10), MergeSaidField(22, head), "charlie")
	said, _ = b.MergeSaid(ctx)
	if said[MergeSaidField(20, head)] || !said[MergeSaidField(21, head)] || said[MergeSaidField(22, head)] {
		t.Fatalf("by age: %v", said)
	}
	if err := b.SayMerged(ctx, "charlie", 13, head); err != nil {
		t.Fatal(err)
	}
	if b.r.HExists(ctx, MergeSaidKey(b.project), MergeSaidField(20, head)).Val() || b.r.HExists(ctx, MergeSaidKey(b.project), MergeSaidField(22, head)).Val() {
		t.Fatal("an expired or unreadable statement was kept")
	}
	if v := b.r.HGet(ctx, MergeSaidKey(b.project), MergeSaidField(21, head)).Val(); v != "charlie|"+strconv.FormatInt(old, 10) {
		t.Fatalf("a new statement changed an older one's time: %q", v)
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

// Recorded, then the due mark refused (reviewer-codex r1): the statement
// holds, and the error says only the mark failed (ErrMergeDueNotMarked), so
// busmon drops the row instead of saying "not recorded".
func TestSayMergedDueNotMarked(t *testing.T) {
	b := dialTest(t)
	ctx := context.Background()
	const head = "0123456789abcdef0123456789abcdef01234567"
	const name = "said-noset"
	if err := b.r.Do(ctx, "ACL", "SETUSER", name, "reset", "on", "nopass", "+@all", "%R~*", "~*:mergequeue:said", "~*:audit").Err(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { b.r.Do(context.Background(), "ACL", "DELUSER", name) })
	opt, err := redis.ParseURL(os.Getenv("AGENTBUS_TEST_REDIS_URL"))
	if err != nil {
		t.Fatal(err)
	}
	opt.Username, opt.Password = name, "x"
	c := redis.NewClient(opt)
	t.Cleanup(func() { c.Close() })
	x, err := Open(OnRedis(c), b.Project())
	if err != nil {
		t.Fatal(err)
	}
	err = x.SayMerged(ctx, "charlie", 31, head)
	if !errors.Is(err, ErrMergeDueNotMarked) || !strings.Contains(err.Error(), "NOPERM") {
		t.Fatalf("due refused: %v", err)
	}
	if said, err := b.MergeSaid(ctx); err != nil || !said[MergeSaidField(31, head)] {
		t.Fatalf("the statement did not hold: %v %v", said, err)
	}
	// A refused record is not ErrMergeDueNotMarked.
	if err := b.r.Do(ctx, "ACL", "SETUSER", name, "-evalsha", "-eval").Err(); err != nil {
		t.Fatal(err)
	}
	if err := x.SayMerged(ctx, "charlie", 32, head); err == nil || errors.Is(err, ErrMergeDueNotMarked) {
		t.Fatalf("record refused: %v", err)
	}
}
