package bus

import (
	"context"
	"errors"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"
)

// dr-f1 (dev review F.3): each typed yes leaves one record, by PR number and
// head, that every busmon reads: who, and when by the broker's clock. A second
// yes for the same head replaces it; another head is another record.
func TestMergeAskedRecordsEachYes(t *testing.T) {
	b := dialMerge(t)
	ctx := context.Background()
	if asked, _, err := b.MergeAsked(ctx); err != nil || len(asked) != 0 {
		t.Fatalf("no yes: %v %v", asked, err)
	}
	before := b.r.Time(ctx).Val().UnixMilli()
	if _, _, err := b.TypedMergeApproval(ctx, "charlie", 42, maH); err != nil {
		t.Fatal(err)
	}
	if _, _, err := b.TypedGuardrailMergeApproval(ctx, "dana", 42, maH2); err != nil {
		t.Fatal(err)
	}
	asked, now, err := b.MergeAsked(ctx)
	if err != nil || len(asked) != 2 || now.UnixMilli() < before {
		t.Fatalf("asked %v now %v %v", asked, now, err)
	}
	first := asked[MergeSaidField(42, maH)]
	for f, who := range map[string]string{MergeSaidField(42, maH): "charlie", MergeSaidField(42, maH2): "dana"} {
		if a := asked[f]; a.Person != who || a.At.UnixMilli() < before || a.At.After(now) {
			t.Errorf("%s: %+v, want %s in [%d, %s]", f, a, who, before, now)
		}
	}
	time.Sleep(3 * time.Millisecond)
	if _, _, err := b.TypedMergeApproval(ctx, "erin", 42, maH); err != nil {
		t.Fatal(err)
	}
	if asked, _, _ = b.MergeAsked(ctx); len(asked) != 2 || asked[MergeSaidField(42, maH)].Person != "erin" || !asked[MergeSaidField(42, maH)].At.After(first.At) {
		t.Errorf("a second yes: %v", asked)
	}
	if ttl := b.r.PTTL(ctx, MergeAskedKey(b.project)).Val(); ttl <= 24*time.Hour || ttl > MergeAskedKeep {
		t.Errorf("kept %s: want over merge.approval_max's 24h", ttl)
	}
	if c, kind := ClassOf(b.project, MergeAskedKey(b.project)); c != KeyRuntime || kind != "mergequeue:asked" {
		t.Errorf("class %v %q", c, kind)
	}
}

// A yes that is refused, for its arguments or for the ACL, records nothing.
func TestARefusedYesIsNotAsked(t *testing.T) {
	b := dialMerge(t)
	ctx := context.Background()
	for _, c := range []struct {
		person string
		n      int
		head   string
	}{{"Bad Name", 42, maH}, {"charlie", 0, maH}, {"charlie", 42, maH[:12]}} {
		if _, _, err := b.TypedMergeApproval(ctx, c.person, c.n, c.head); err == nil {
			t.Errorf("%+v: no refusal", c)
		}
	}
	b.SetMergeACLCheck(func(context.Context) error { return ErrMergeACLOff })
	for _, yes := range []func(context.Context, string, int, string) (string, string, error){b.TypedMergeApproval, b.TypedGuardrailMergeApproval} {
		if _, _, err := yes(ctx, "charlie", 42, maH); !errors.Is(err, ErrMergeACLOff) {
			t.Fatal(err)
		}
	}
	if n := b.r.Exists(ctx, MergeAskedKey(b.project)).Val(); n != 0 {
		t.Error("a refused yes left a record")
	}
}

// The record comes after the word to master: when that word fails, no yes is
// with master, and a record would take the card out of For you for nothing.
func TestAYesNotSentIsNotAsked(t *testing.T) {
	b := dialMerge(t)
	ctx := context.Background()
	b.r.Set(ctx, b.project+":cmd", "not a stream", 0)
	for name, yes := range map[string]func(context.Context, string, int, string) (string, string, error){"merge": b.TypedMergeApproval, "guardrail": b.TypedGuardrailMergeApproval} {
		if _, _, err := yes(ctx, "charlie", 42, maH); err == nil {
			t.Errorf("%s: no error, though master was not told", name)
		}
		if asked, _, err := b.MergeAsked(ctx); err != nil || len(asked) != 0 {
			t.Errorf("%s: a yes not sent is recorded: %v %v", name, asked, err)
		}
	}
}

// What MergeAsked reads: a time in the future (forged: it would hold for as
// long as its writer likes), one past MergeAskedKeep, and one it cannot read
// are no record, and the next yes drops them; a record that holds keeps its
// own time.
func TestMergeAskedReadsOnlyWhatHolds(t *testing.T) {
	b := dialMerge(t)
	ctx := context.Background()
	key, now := MergeAskedKey(b.project), b.r.Time(ctx).Val().UnixMilli()
	at := func(d time.Duration) string { return "charlie|" + strconv.FormatInt(now+d.Milliseconds(), 10) }
	kept := at(-MergeAskedKeep + time.Minute)
	bad := map[string]string{
		"2@" + maH: at(time.Hour), "3@" + maH: at(-MergeAskedKeep - time.Second), "4@" + maH: "charlie", "5@" + maH: "charlie|soon",
		"6@" + maH: "|" + strconv.FormatInt(now, 10), "7@" + maH: "charlie|-5", "8@" + maH: "charlie|0", "9@" + maH: "",
	}
	b.r.HSet(ctx, key, "1@"+maH, kept)
	for f, v := range bad {
		b.r.HSet(ctx, key, f, v)
	}
	asked, _, err := b.MergeAsked(ctx)
	if err != nil || len(asked) != 1 || asked["1@"+maH].Person != "charlie" {
		t.Fatalf("read %v %v, want the first alone", asked, err)
	}
	if _, _, err := b.TypedMergeApproval(ctx, "charlie", 42, maH); err != nil {
		t.Fatal(err)
	}
	fields := b.r.HKeys(ctx, key).Val()
	slices.Sort(fields)
	if want := []string{"1@" + maH, "42@" + maH}; !slices.Equal(fields, want) {
		t.Errorf("kept %v, want %v", fields, want)
	}
	if v := b.r.HGet(ctx, key, "1@"+maH).Val(); v != kept {
		t.Errorf("another yes changed %q to %q", kept, v)
	}
	// A failed read is an error, never "no yes".
	b.r.Del(ctx, key)
	b.r.Set(ctx, key, "not a hash", 0)
	if asked, _, err := b.MergeAsked(ctx); err == nil {
		t.Errorf("an unreadable record reads as %v", asked)
	}
}

// The record is display only: when it cannot be written the yes stands, with
// no error (busmon reads any error as a yes not sent, and the person would
// give it twice); its audit line says so. MergeApproved never reads it.
func TestAYesStandsWithoutItsRecord(t *testing.T) {
	b := dialMerge(t)
	ctx := context.Background()
	maReady(t, b, maItem(42, maH, true))
	b.r.Set(ctx, MergeAskedKey(b.project), "not a hash", 0)
	ref, id, err := b.TypedMergeApproval(ctx, "charlie", 42, maH)
	if err != nil || ref == "" || id == "" {
		t.Fatalf("the yes: %q %q %v", ref, id, err)
	}
	if lines := maAudit(t, b); len(lines) != 1 || lines[0].Outcome != AuditOK || !strings.Contains(lines[0].Detail, "not marked") {
		t.Errorf("audit %+v", lines)
	}
	if got, err := b.MergeApproved(ctx, "master", 42, maH, ref, 30*time.Minute); err != nil || got != id {
		t.Errorf("master's check: %q %v", got, err)
	}
}
