package bus

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"
)

// sortFixture: a plan of tasks a and b, its unplanned hash judged by a pass
// with an off-bus PR and a request merged with its PR.
func sortFixture(t *testing.T) (*Bus, context.Context) {
	t.Helper()
	b := dialTest(t)
	ctx := context.Background()
	t.Cleanup(func() { b.r.Del(context.Background(), PlanUnplannedKey(b.project), PlanNextKey(b.project)) })
	if ok, err := b.AcquireDispatch(ctx, "mq", time.Minute); err != nil || !ok {
		t.Fatalf("AcquireDispatch %v %v", ok, err)
	}
	if err := b.LoadPlan(ctx, "p.json", "abc1234", []byte(`{"plan":"v","tasks":[{"id":"a","title":"A","owner":"coder"},{"id":"b","title":"B","owner":"coder"}]}`), []string{"a", "b"}); err != nil {
		t.Fatal(err)
	}
	rec, _, _ := b.Plan(ctx)
	items := []UnplannedItem{
		{Key: "pr:901", Source: UnplannedOffBus, PR: 901, Title: "a hotfix", Head: "abc", MergedAt: 5},
		{Key: "req:other", Source: UnplannedRequest, Task: "other", PR: 902, Head: "def", MergedAt: 6},
		{Key: "req:nopr", Source: UnplannedRequest, Task: "nopr", MergedAt: 7},
	}
	if err := b.FencedPutUnplanned(ctx, "mq", rec.LoadedAt, items, true, ""); err != nil {
		t.Fatal(err)
	}
	return b, ctx
}

func itemOf(t *testing.T, b *Bus, key string) UnplannedItem {
	t.Helper()
	u, err := b.PlanUnplanned(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	for _, it := range u.Items {
		if it.Key == key {
			return it
		}
	}
	t.Fatalf("%s not listed: %+v", key, u.Items)
	return UnplannedItem{}
}

// Every sort is a record on the item: who, whether the person, when (Redis
// TIME), why, and the act itself is done in the same script (§A3, Q4).
func TestSortUnplannedRecords(t *testing.T) {
	b, ctx := sortFixture(t)
	before, _ := b.r.Time(ctx).Result()

	// attach: the fact on the task, and the record on the item.
	if changed, err := b.SortUnplanned(ctx, Sort{Action: SortAttach, Item: "pr:901", Task: "a", By: "master", Reason: "the hotfix of a"}); err != nil || !changed {
		t.Fatalf("attach: %v %v", changed, err)
	}
	facts, _ := b.PlanFacts(ctx)
	if len(facts["a"].Attached) != 1 || facts["a"].Attached[0].Item != "pr:901" {
		t.Fatalf("attach wrote no fact: %+v", facts["a"])
	}
	s := itemOf(t, b, "pr:901").Sort
	if s == nil || s.Action != SortAttach || s.Task != "a" || s.By != "master" || s.Person || s.Reason != "the hotfix of a" || s.At < before.UnixMilli() {
		t.Fatalf("attach record: %+v", s)
	}

	// next: appended to plan:next once, with its title, and recorded.
	for i := 0; i < 2; i++ {
		changed, err := b.SortUnplanned(ctx, Sort{Action: SortNext, Item: "req:other", By: "charlie", Person: true})
		if err != nil || changed != (i == 0) {
			t.Fatalf("next #%d: %v %v", i, changed, err)
		}
	}
	next, err := b.PlanNext(ctx)
	if err != nil || len(next) != 1 || next[0].Item != "req:other" || next[0].PR != 902 || next[0].By != "charlie" || !next[0].Person {
		t.Fatalf("plan:next: %+v %v", next, err)
	}
	if s := itemOf(t, b, "req:other").Sort; s == nil || s.Action != SortNext || !s.Person || s.Reason != "" {
		t.Fatalf("next record: %+v", s)
	}

	// ignore: a request item ignores its PR; one with no PR is refused.
	if _, err := b.SortUnplanned(ctx, Sort{Action: SortIgnore, Item: "req:nopr", By: "master", Reason: "notes"}); !errors.Is(err, ErrSortNoPR) {
		t.Fatalf("ignore of a request with no PR: %v", err)
	}
	if itemOf(t, b, "req:nopr").Sort != nil {
		t.Fatal("a refused sort recorded")
	}
	if changed, err := b.SortUnplanned(ctx, Sort{Action: SortIgnore, Item: "pr:901", By: "master", Reason: "a release"}); err != nil || !changed {
		t.Fatalf("ignore: %v %v", changed, err)
	}
	if ign, _ := b.PlanIgnored(ctx); !ign[901] {
		t.Fatalf("ignore wrote no PR: %v", ign)
	}
	if s := itemOf(t, b, "pr:901").Sort; s.Action != SortIgnore || s.Reason != "a release" {
		t.Fatalf("ignore record replaces the last: %+v", s)
	}
}

// An undo reverses the act and is recorded the same way; undoing what was
// never done is refused (§A3, z).
func TestSortUnplannedUndo(t *testing.T) {
	b, ctx := sortFixture(t)
	do := func(s Sort) {
		t.Helper()
		if _, err := b.SortUnplanned(ctx, s); err != nil {
			t.Fatalf("%+v: %v", s, err)
		}
	}
	for _, s := range []Sort{
		{Action: SortUnattach, Item: "pr:901", Task: "a", By: "charlie", Person: true},
		{Action: SortUnnext, Item: "pr:901", By: "charlie", Person: true},
		{Action: SortUnignore, Item: "pr:901", By: "charlie", Person: true},
	} {
		if _, err := b.SortUnplanned(ctx, s); !errors.Is(err, ErrSortNotDone) {
			t.Errorf("%s of nothing: %v", s.Action, err)
		}
	}
	do(Sort{Action: SortAttach, Item: "pr:901", Task: "a", By: "charlie", Person: true})
	do(Sort{Action: SortAttach, Item: "req:other", Task: "a", By: "charlie", Person: true})
	do(Sort{Action: SortUnattach, Item: "pr:901", Task: "a", By: "charlie", Person: true, Reason: "wrong task"})
	facts, _ := b.PlanFacts(ctx)
	if len(facts["a"].Attached) != 1 || facts["a"].Attached[0].Item != "req:other" {
		t.Fatalf("unattach left: %+v", facts["a"].Attached)
	}
	if s := itemOf(t, b, "pr:901").Sort; s.Action != SortUnattach || s.Task != "a" || s.Reason != "wrong task" || !s.Person {
		t.Fatalf("unattach record: %+v", s)
	}

	// The last attachment undone: the task keeps its other facts.
	if err := b.PlanNote(ctx, "a", "kept"); err != nil {
		t.Fatal(err)
	}
	do(Sort{Action: SortUnattach, Item: "req:other", Task: "a", By: "charlie", Person: true})
	if facts, _ := b.PlanFacts(ctx); facts["a"].Note != "kept" || len(facts["a"].Attached) != 0 {
		t.Fatalf("the last unattach: %+v", facts["a"])
	}
	// An unchanged sort records nothing: the record is the last act's.
	do(Sort{Action: SortAttach, Item: "req:other", Task: "a", By: "charlie", Person: true, Reason: "first"})
	do(Sort{Action: SortAttach, Item: "req:other", Task: "a", By: "dana", Person: true, Reason: "again"})
	if s := itemOf(t, b, "req:other").Sort; s.By != "charlie" || s.Reason != "first" {
		t.Fatalf("an unchanged sort recorded: %+v", s)
	}

	do(Sort{Action: SortNext, Item: "pr:901", By: "charlie", Person: true})
	do(Sort{Action: SortNext, Item: "req:other", By: "charlie", Person: true})
	do(Sort{Action: SortUnnext, Item: "pr:901", By: "charlie", Person: true})
	if next, _ := b.PlanNext(ctx); len(next) != 1 || next[0].Item != "req:other" {
		t.Fatalf("unnext left: %+v", next)
	}

	do(Sort{Action: SortIgnore, Item: "req:other", By: "charlie", Person: true})
	do(Sort{Action: SortUnignore, Item: "req:other", By: "charlie", Person: true})
	if ign, _ := b.PlanIgnored(ctx); ign[902] {
		t.Fatalf("unignore left: %v", ign)
	}
	if s := itemOf(t, b, "req:other").Sort; s.Action != SortUnignore {
		t.Fatalf("unignore record: %+v", s)
	}
}

// Master never overrides the person: a sort or an undo by master on an
// item the person sorted (or undid) is refused, nothing written; the
// person changes master's (§A3, Q4).
func TestSortUnplannedPersonWins(t *testing.T) {
	b, ctx := sortFixture(t)
	if _, err := b.SortUnplanned(ctx, Sort{Action: SortNext, Item: "pr:901", By: "master", Reason: "for v0.37"}); err != nil {
		t.Fatal(err)
	}
	// The person changes master's sort.
	if _, err := b.SortUnplanned(ctx, Sort{Action: SortUnnext, Item: "pr:901", By: "charlie", Person: true}); err != nil {
		t.Fatalf("the person undoing master's: %v", err)
	}
	for _, s := range []Sort{
		{Action: SortNext, Item: "pr:901", By: "master", Reason: "again"},
		{Action: SortAttach, Item: "pr:901", Task: "a", By: "master", Reason: "x"},
		{Action: SortIgnore, Item: "pr:901", By: "master", Reason: "x"},
	} {
		_, err := b.SortUnplanned(ctx, s)
		if !errors.Is(err, ErrPersonSorted) || !strings.Contains(err.Error(), "the person sorted pr:901: only busmon changes it") {
			t.Errorf("master's %s over the person's undo: %v", s.Action, err)
		}
	}
	if next, _ := b.PlanNext(ctx); len(next) != 0 {
		t.Fatalf("a refused sort wrote plan:next: %+v", next)
	}
	if facts, _ := b.PlanFacts(ctx); len(facts["a"].Attached) != 0 {
		t.Fatalf("a refused sort attached: %+v", facts["a"])
	}
	if ign, _ := b.PlanIgnored(ctx); ign[901] {
		t.Fatal("a refused sort ignored")
	}
	if s := itemOf(t, b, "pr:901").Sort; s.By != "charlie" || s.Action != SortUnnext {
		t.Fatalf("the person's record replaced: %+v", s)
	}
	// The person may sort again.
	if _, err := b.SortUnplanned(ctx, Sort{Action: SortIgnore, Item: "pr:901", By: "charlie", Person: true}); err != nil {
		t.Fatal(err)
	}
}

// A sort is checked before anything is written: an action, a valid item and
// author; attach and unattach name a task of the plan; master's needs a
// reason. With no plan, refused.
func TestSortUnplannedRefusals(t *testing.T) {
	b, ctx := sortFixture(t)
	for _, x := range []struct {
		s    Sort
		want string
	}{
		{Sort{Action: "drop", Item: "pr:901", By: "master", Reason: "r"}, "unknown sort"},
		{Sort{Action: SortNext, Item: "issue:3", By: "master", Reason: "r"}, "req:<task> or pr:<n>"},
		{Sort{Action: SortNext, Item: "pr:901", By: "", Person: true}, "invalid author"},
		{Sort{Action: SortNext, Item: "pr:901", By: "master"}, "master's sort needs a reason"},
		{Sort{Action: SortNext, Item: "pr:901", By: "master", Reason: "two\nlines"}, "one line"},
		{Sort{Action: SortNext, Item: "pr:901", By: "master", Reason: strings.Repeat("x", PlanNoteMax+1)}, "one line"},
		{Sort{Action: SortAttach, Item: "pr:901", By: "master", Reason: "r"}, "names a task"},
		{Sort{Action: SortNext, Item: "pr:901", Task: "a", By: "master", Reason: "r"}, "names no task"},
		{Sort{Action: SortAttach, Item: "pr:901", Task: "zz", By: "master", Reason: "r"}, `task "zz" is not in the loaded plan`},
	} {
		if _, err := b.SortUnplanned(ctx, x.s); err == nil || !strings.Contains(err.Error(), x.want) {
			t.Errorf("%+v: %v, want %q", x.s, err, x.want)
		}
	}
	if itemOf(t, b, "pr:901").Sort != nil {
		t.Fatal("a refused sort recorded")
	}
	// An item the pass has not listed: the act is done, no record is made.
	if _, err := b.SortUnplanned(ctx, Sort{Action: SortNext, Item: "pr:77", By: "master", Reason: "r"}); err != nil {
		t.Fatal(err)
	}
	if next, _ := b.PlanNext(ctx); len(next) != 1 || next[0].Item != "pr:77" || next[0].Reason != "r" {
		t.Fatalf("an unlisted item: %+v", next)
	}
	if u, _ := b.PlanUnplanned(ctx); len(u.Items) != 3 {
		t.Fatalf("an unlisted item made an entry: %+v", u.Items)
	}
	if err := b.ClearPlan(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := b.SortUnplanned(ctx, Sort{Action: SortNext, Item: "pr:901", By: "master", Reason: "r"}); err == nil || !strings.Contains(err.Error(), "no plan is loaded") {
		t.Fatalf("no plan: %v", err)
	}
}

// A load drops the unplanned hash, as it drops plan:ignore; plan:next is the
// next draft's, so it stays (§A3, §A4).
func TestPlanLoadDropsUnplanned(t *testing.T) {
	b, ctx := sortFixture(t)
	if _, err := b.SortUnplanned(ctx, Sort{Action: SortNext, Item: "pr:901", By: "master", Reason: "r"}); err != nil {
		t.Fatal(err)
	}
	if err := b.LoadPlan(ctx, "p.json", "abc1235", []byte(`{"plan":"v","tasks":[{"id":"a","title":"A","owner":"coder"}]}`), []string{"a"}); err != nil {
		t.Fatal(err)
	}
	if n, _ := b.r.Exists(ctx, PlanUnplannedKey(b.project)).Result(); n != 0 {
		t.Fatal("a load kept plan:unplanned")
	}
	if next, _ := b.PlanNext(ctx); len(next) != 1 {
		t.Fatalf("a load dropped plan:next: %+v", next)
	}
	b.r.HSet(ctx, PlanUnplannedKey(b.project), "meta", "{}")
	if err := b.ClearPlan(ctx); err != nil {
		t.Fatal(err)
	}
	if n, _ := b.r.Exists(ctx, PlanUnplannedKey(b.project)).Result(); n != 0 {
		t.Fatal("plan clear kept plan:unplanned")
	}
}

// plan:next is a record no agent writes; master and the person do; master
// writes the sort onto plan:unplanned, the agent may not (ACL, §A3).
func TestPlanNextACL(t *testing.T) {
	b := dialTest(t)
	k := PlanNextKey(b.project)
	if c, kind := ClassOf(b.project, k); c != KeyRecord || kind != "plan:next" {
		t.Fatalf("class %v %q", c, kind)
	}
	if got := aclDryRun(t, b.r, ACLAgent, "rpush", k, "x"); got == "OK" {
		t.Fatal("the agent may write plan:next")
	}
	for _, u := range []string{ACLMaster, ACLBusmon} {
		if got := aclDryRun(t, b.r, u, "rpush", k, "x"); got != "OK" {
			t.Errorf("%s may not write plan:next: %s", u, got)
		}
		if got := aclDryRun(t, b.r, u, "hset", PlanUnplannedKey(b.project), "pr:1", "x"); got != "OK" {
			t.Errorf("%s may not sort plan:unplanned: %s", u, got)
		}
	}
	if got := aclDryRun(t, b.r, ACLAgent, "hset", PlanUnplannedKey(b.project), "pr:1", "x"); got == "OK" {
		t.Fatal("the agent may write plan:unplanned")
	}
}

// Fail closed: a corrupt entry or meta in plan:unplanned refuses a sort (who
// sorted it is unknown), and nothing is written; a corrupt plan:next record
// fails the read, never a shorter list.
func TestSortUnplannedCorrupt(t *testing.T) {
	b, ctx := sortFixture(t)
	k := PlanUnplannedKey(b.project)
	for _, bad := range []string{"{not json", `"a string"`, `{"source":"off-bus","sort":"master"}`} {
		b.r.HSet(ctx, k, "pr:901", bad)
		if _, err := b.SortUnplanned(ctx, Sort{Action: SortNext, Item: "pr:901", By: "master", Reason: "r"}); err == nil || !strings.Contains(err.Error(), "pr:901 is unreadable") {
			t.Errorf("entry %s: %v", bad, err)
		}
	}
	meta, _ := b.r.HGet(ctx, k, "meta").Result()
	b.r.HSet(ctx, k, "meta", "{bad")
	if _, err := b.SortUnplanned(ctx, Sort{Action: SortNext, Item: "req:other", By: "master", Reason: "r"}); err == nil || !strings.Contains(err.Error(), "meta is unreadable") {
		t.Errorf("meta: %v", err)
	}
	if n, _ := b.r.LLen(ctx, PlanNextKey(b.project)).Result(); n != 0 {
		t.Fatalf("a refused sort wrote plan:next (%d)", n)
	}
	b.r.HSet(ctx, k, "meta", meta)
	if _, err := b.SortUnplanned(ctx, Sort{Action: SortNext, Item: "req:other", By: "master", Reason: "r"}); err != nil {
		t.Fatal(err)
	}
	for _, bad := range []string{"{bad", `{"item":"issue:3","by":"x"}`, `{"by":"x"}`} {
		b.r.RPush(ctx, PlanNextKey(b.project), bad)
		if got, err := b.PlanNext(ctx); !errors.Is(err, ErrPlanNextCorrupt) || got != nil {
			t.Errorf("plan:next with %s: %+v %v", bad, got, err)
		}
		b.r.RPop(ctx, PlanNextKey(b.project))
	}
	if got, err := b.PlanNext(ctx); err != nil || len(got) != 1 {
		t.Fatalf("plan:next: %+v %v", got, err)
	}
}

// foureyes on 4b4b4b10: a load drops plan:unplanned but keeps plan:next
// and the tasks' attachments, so the person's mark rides on those records
// too. After a load, master's drop of the person's next item, or undo of
// the person's attachment, is refused; the person's own is allowed; and an
// item never listed is guarded the same way.
func TestSortPersonWinsAfterALoad(t *testing.T) {
	b, ctx := sortFixture(t)
	do := func(s Sort) error {
		_, err := b.SortUnplanned(ctx, s)
		return err
	}
	for _, s := range []Sort{
		{Action: SortNext, Item: "pr:901", By: "charlie", Person: true},
		{Action: SortAttach, Item: "pr:901", Task: "a", By: "charlie", Person: true},
		{Action: SortNext, Item: "pr:77", By: "charlie", Person: true}, // never listed
		{Action: SortNext, Item: "req:other", By: "master", Reason: "r"},
	} {
		if err := do(s); err != nil {
			t.Fatalf("%+v: %v", s, err)
		}
	}
	facts, _ := b.PlanFacts(ctx)
	if a := facts["a"].Attached; len(a) != 1 || a[0].By != "charlie" || !a[0].Person {
		t.Fatalf("the attachment names no person: %+v", a)
	}
	if err := b.LoadPlan(ctx, "p.json", "abc1239", []byte(`{"plan":"v","tasks":[{"id":"a","title":"A","owner":"coder"}]}`), []string{"a"}); err != nil {
		t.Fatal(err)
	}
	for _, s := range []Sort{
		{Action: SortUnnext, Item: "pr:901", By: "master", Reason: "r"},
		{Action: SortNext, Item: "pr:901", By: "master", Reason: "r"},
		{Action: SortUnnext, Item: "pr:77", By: "master", Reason: "r"},
		{Action: SortUnattach, Item: "pr:901", Task: "a", By: "master", Reason: "r"},
		{Action: SortAttach, Item: "pr:901", Task: "a", By: "master", Reason: "r"},
	} {
		if err := do(s); !errors.Is(err, ErrPersonSorted) {
			t.Errorf("master's %s of %s after a load: %v", s.Action, s.Item, err)
		}
	}
	if next, _ := b.PlanNext(ctx); len(next) != 3 {
		t.Fatalf("a refused drop removed an item: %+v", next)
	}
	// master's own item stays master's to drop; the person drops theirs.
	for _, s := range []Sort{
		{Action: SortUnnext, Item: "req:other", By: "master", Reason: "r"},
		{Action: SortUnnext, Item: "pr:901", By: "charlie", Person: true},
		{Action: SortUnattach, Item: "pr:901", Task: "a", By: "charlie", Person: true},
	} {
		if err := do(s); err != nil {
			t.Errorf("%+v: %v", s, err)
		}
	}
	if next, _ := b.PlanNext(ctx); len(next) != 1 || next[0].Item != "pr:77" {
		t.Fatalf("plan:next: %+v", next)
	}
}

// reviewer-codex on 5263c3a1: the person's ignore of a PR plan:unplanned
// does not list (no entry to carry the mark) is still the person's: master
// may not undo it, the person may; master's own ignore stays master's to
// undo. The mark is no ignored PR to the pass.
func TestSortPersonIgnoreUnlisted(t *testing.T) {
	b, ctx := sortFixture(t)
	if ch, err := b.SortUnplanned(ctx, Sort{Action: SortIgnore, Item: "pr:999", By: "charlie", Person: true}); err != nil || !ch {
		t.Fatalf("the person's ignore: %v %v", ch, err)
	}
	if _, err := b.SortUnplanned(ctx, Sort{Action: SortUnignore, Item: "pr:999", By: "master", Reason: "x"}); !errors.Is(err, ErrPersonSorted) {
		t.Fatalf("master undid the person's ignore: %v", err)
	}
	if ign, err := b.PlanIgnored(ctx); err != nil || len(ign) != 1 || !ign[999] {
		t.Fatalf("ignored %v %v", ign, err)
	}
	if _, err := b.SortUnplanned(ctx, Sort{Action: SortUnignore, Item: "pr:999", By: "charlie", Person: true}); err != nil {
		t.Fatalf("the person's undo: %v", err)
	}
	if n, _ := b.r.SCard(ctx, PlanIgnoreKey(b.project)).Result(); n != 0 {
		t.Fatalf("the undo left %d members", n)
	}
	// Master's ignore of an unlisted PR is master's to undo.
	if _, err := b.SortUnplanned(ctx, Sort{Action: SortIgnore, Item: "pr:998", By: "master", Reason: "notes"}); err != nil {
		t.Fatal(err)
	}
	if _, err := b.SortUnplanned(ctx, Sort{Action: SortUnignore, Item: "pr:998", By: "master", Reason: "a task's"}); err != nil {
		t.Fatalf("master's own undo: %v", err)
	}
	// The person's ignore over master's takes it over.
	if _, err := b.SortUnplanned(ctx, Sort{Action: SortIgnore, Item: "pr:997", By: "master", Reason: "notes"}); err != nil {
		t.Fatal(err)
	}
	if ch, err := b.SortUnplanned(ctx, Sort{Action: SortIgnore, Item: "pr:997", By: "charlie", Person: true}); err != nil || !ch {
		t.Fatalf("the person's ignore over master's: %v %v", ch, err)
	}
	if _, err := b.SortUnplanned(ctx, Sort{Action: SortUnignore, Item: "pr:997", By: "master", Reason: "x"}); !errors.Is(err, ErrPersonSorted) {
		t.Fatalf("master undid the person's ignore over its own: %v", err)
	}
}
