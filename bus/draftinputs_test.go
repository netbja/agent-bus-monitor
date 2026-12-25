package bus

import (
	"context"
	"errors"
	"testing"

	"github.com/redis/go-redis/v9"
)

// onboarding §8.5: the inputs derive read for the tasks a draft drops,
// compared by runPlanLoadDraft.

// The digest an older build computes in Lua is HashDigest, on fields Lua's own < (strcoll) could
// order otherwise: case, punctuation, bytes above 0x7f, a prefix.
func TestHashDigestMatchesTheScript(t *testing.T) {
	b := dialTest(t)
	ctx := context.Background()
	key := b.Project() + ":digest-fixture"
	t.Cleanup(func() { b.r.Del(context.Background(), key) })
	h := map[string]string{"B": "1", "a": "2", "1795-0|a|plan-x": `{"choice":"yes"}`, "1795-0": "", "é": "v\x00w", "_z": "3", "1795": "x"}
	for f, v := range h {
		b.r.HSet(ctx, key, f, v)
	}
	got, err := redis.NewScript(luaHashDigest+`return hashdigest(KEYS[1])`).Run(ctx, b.r, []string{key}).Text()
	if err != nil {
		t.Fatal(err)
	}
	if got != HashDigest(h) {
		t.Fatalf("lua %s, go %s", got, HashDigest(h))
	}
	if HashDigest(map[string]string{"ab": "c"}) == HashDigest(map[string]string{"a": "bc"}) {
		t.Fatal("the separator lets a field's bytes move to its value")
	}
}

func TestReadDraftInputs(t *testing.T) {
	b := dialTest(t)
	ctx := context.Background()
	p := b.Project()
	t.Cleanup(func() { b.r.Del(context.Background(), BoardKey(p), VerdictsKey(p), MergeQueueKey(p)) })
	b.r.HSet(ctx, BoardKey(p), "a-impl", `{"state":"todo"}`)
	id, _ := b.r.XAdd(ctx, &redis.XAddArgs{Stream: VerdictsKey(p), Values: map[string]any{"subject": "s"}}).Result()
	got, err := b.ReadDraftInputs(ctx, []DraftInput{
		{Kind: InputField, Key: BoardKey(p), Field: "a-impl"},
		{Kind: InputField, Key: BoardKey(p), Field: "none"},
		{Kind: InputLastEntry, Key: VerdictsKey(p)},
		{Kind: InputHashDigest, Key: MergeQueueKey(p)},
	})
	if err != nil {
		t.Fatal(err)
	}
	want := []DraftInput{
		{Kind: InputField, Key: BoardKey(p), Field: "a-impl", Value: `{"state":"todo"}`, Present: true},
		{Kind: InputField, Key: BoardKey(p), Field: "none"},
		{Kind: InputLastEntry, Key: VerdictsKey(p), Value: id, Present: true},
		{Kind: InputHashDigest, Key: MergeQueueKey(p), Value: HashDigest(nil), Present: true},
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("%d: %+v, want %+v", i, got[i], want[i])
		}
	}
	if _, err := b.ReadDraftInputs(ctx, []DraftInput{{Kind: InputField, Key: "other:board", Field: "x"}}); err == nil {
		t.Error("another project's key read")
	}
	if _, err := b.ReadDraftInputs(ctx, []DraftInput{{Kind: "x", Key: BoardKey(p)}}); err == nil {
		t.Error("an unknown kind read")
	}
}

// activeDraftFixture loads an active plan of t0 and t1 with facts for both
// and an ignored PR, then records an approved draft of t1 alone over it.
func activeDraftFixture(t *testing.T, b *Bus) (PlanDraft, string) {
	t.Helper()
	ctx := context.Background()
	p := b.Project()
	cleanPlan(t, b)
	t.Cleanup(func() {
		b.r.Del(context.Background(), PlanDraftKey(p), AsksKey(p), BoardKey(p), VerdictsKey(p), MergeQueueKey(p), MissionsKey(p, "chg"))
	})
	b.Status(ctx, "master", "idle", "x", AgentIdent{})
	if err := b.LoadPlan(ctx, "docs/plans/a.json", "c0", []byte(`{"plan":"a"}`), []string{"t0", "t1"}); err != nil {
		t.Fatal(err)
	}
	b.r.HSet(ctx, PlanFactsKey(p), "t0", `{"note":"old","at":1}`, "t1", `{"pr":7,"at":2}`)
	if err := ignoreT(ctx, b, 99); err != nil {
		t.Fatal(err)
	}
	d := PlanDraft{Plan: "v0", Path: "docs/plans/v0.json", Commit: "c1", File: draftFile, Build: draftBuild, BuildPath: "BUILD.md", By: "architect",
		Replaces: "docs/plans/a.json@c0"}
	d.QID = PlanDraftQID(d.Path, []byte(d.File), []byte(d.Build), d.Replaces, nil)
	d.Ask = draftAsk(t, b, "architect", d.QID, "")
	if err := b.SetPlanDraft(ctx, d, PlanDraft{}); err != nil {
		t.Fatal(err)
	}
	if _, _, err := b.Answer(ctx, d.Ask, d.QID, "charlie", "yes", ""); err != nil {
		t.Fatal(err)
	}
	d, _, _ = b.PlanDraft(ctx)
	entry, err := b.TypedApproval(ctx, d.Ask, d.QID, "yes")
	if err != nil {
		t.Fatal(err)
	}
	return d, entry
}

// t0, dropped while not in hand: its inputs as part 1 read them.
func t0Inputs(p string) []DraftInput {
	return []DraftInput{
		{Kind: InputField, Key: BoardKey(p), Field: "t0-impl"},
		{Kind: InputField, Key: PlanFactsKey(p), Field: "t0"},
		{Kind: InputField, Key: MissionsKey(p, "chg"), Field: "m0"},
		{Kind: InputLastEntry, Key: VerdictsKey(p)},
		{Kind: InputHashDigest, Key: MergeQueueKey(p)},
		{Kind: InputHashDigest, Key: AsksKey(p)},
	}
}

// Each input changed between part 1 and the script refuses the load, and
// nothing is written; unchanged, the load keeps the facts of tasks still
// in the plan and deletes the ignore set and the draft.
func TestPlanLoadDraftComparesTheDroppedTasksInputs(t *testing.T) {
	for _, c := range []struct {
		name   string
		change func(ctx context.Context, b *Bus)
	}{
		{"board field created (its request sent)", func(ctx context.Context, b *Bus) {
			b.r.HSet(ctx, BoardKey(b.Project()), "t0-impl", `{"state":"todo"}`)
		}},
		{"facts field changed", func(ctx context.Context, b *Bus) {
			b.r.HSet(ctx, PlanFactsKey(b.Project()), "t0", `{"note":"new","at":3}`)
		}},
		{"facts field deleted", func(ctx context.Context, b *Bus) { b.r.HDel(ctx, PlanFactsKey(b.Project()), "t0") }},
		{"board field created empty", func(ctx context.Context, b *Bus) { b.r.HSet(ctx, BoardKey(b.Project()), "t0-impl", "") }},
		{"mission field", func(ctx context.Context, b *Bus) {
			b.r.HSet(ctx, MissionsKey(b.Project(), "chg"), "m0", `{"state":"accepted"}`)
		}},
		{"a new verdict", func(ctx context.Context, b *Bus) {
			b.r.XAdd(ctx, &redis.XAddArgs{Stream: VerdictsKey(b.Project()), Values: map[string]any{"subject": "t0-impl", "decision": "approve"}})
		}},
		{"the merge queue", func(ctx context.Context, b *Bus) {
			b.r.HSet(ctx, MergeQueueKey(b.Project()), "items_at", "5")
		}},
		{"an ask opened", func(ctx context.Context, b *Bus) {
			b.Ask(ctx, AskDef{From: "coder", Title: "t0?", Task: "t0", Questions: []AskQuestion{{ID: "q1", Header: "h", Question: "q?", Options: []AskOption{{Label: "a"}, {Label: "b"}}}}}, "")
		}},
	} {
		t.Run(c.name, func(t *testing.T) {
			b := dialTest(t)
			ctx := context.Background()
			p := b.Project()
			d, entry := activeDraftFixture(t, b)
			in, err := b.ReadDraftInputs(ctx, t0Inputs(p))
			if err != nil {
				t.Fatal(err)
			}
			c.change(ctx, b)
			before, _ := b.r.Get(ctx, PlanKey(p)).Result()
			err = b.runPlanLoadDraft(ctx, draftLoadArgs{qid: d.QID, ask: d.Ask, path: d.Path, commit: d.Commit, file: d.File, build: d.Build,
				entry: entry, tasks: []string{"t1"}, question: adoptQ(d.QID), inputs: in})
			if !errors.Is(err, ErrInputChanged) {
				t.Fatalf("got %v", err)
			}
			if after, _ := b.r.Get(ctx, PlanKey(p)).Result(); after != before {
				t.Fatal("the plan was written")
			}
			if _, ok, _ := b.PlanDraft(ctx); !ok {
				t.Fatal("the draft was deleted")
			}
		})
	}
	b := dialTest(t)
	ctx := context.Background()
	p := b.Project()
	d, _ := activeDraftFixture(t, b)
	in, err := b.ReadDraftInputs(ctx, t0Inputs(p))
	if err != nil {
		t.Fatal(err)
	}
	entry, err := b.LoadPlanDraft(ctx, d.Path, d.Commit, []byte(d.File), []byte(d.Build), []string{"t1"}, adoptQ, in)
	if err != nil {
		t.Fatal(err)
	}
	rec, _, _ := b.Plan(ctx)
	if rec.Path != d.Path || rec.Approved != entry {
		t.Fatalf("loaded %+v", rec)
	}
	facts, _ := b.r.HGetAll(ctx, PlanFactsKey(p)).Result()
	if len(facts) != 1 || facts["t1"] != `{"pr":7,"at":2}` {
		t.Errorf("facts after the load: %v (t1's kept, t0's dropped)", facts)
	}
	if n, _ := b.r.Exists(ctx, PlanIgnoreKey(p), PlanDraftKey(p)).Result(); n != 0 {
		t.Errorf("the ignore set or the draft is left (%d)", n)
	}
	// An input of another project is refused before the script runs.
	d, entry = activeDraftFixture(t, b)
	if err := b.runPlanLoadDraft(ctx, draftLoadArgs{qid: d.QID, ask: d.Ask, path: d.Path, commit: d.Commit, file: d.File, build: d.Build,
		entry: entry, tasks: []string{"t1"}, question: adoptQ(d.QID), inputs: []DraftInput{{Kind: InputField, Key: "other:board", Field: "x"}}}); err == nil {
		t.Error("another project's key in the script")
	}
}
