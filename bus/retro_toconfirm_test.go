package bus

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
)

// The person, typed: a yes with more words ("1 — yes, apply it
// (typed=yes). One commit in …") is "to confirm": never rejected, never on
// the rejected list, never approved. A bare no, or other text, stays
// rejected; a bare yes is the one approval.
func TestRetroYesWithTextIsToConfirm(t *testing.T) {
	b, ctx := retroWorld(t)
	r := propose(t, b, ctx, retroRec("ty", "yes with words", "plain no", "other words"))
	o := propose(t, b, ctx, retroRec("tz", "yes not bare")) // queued behind ty
	text := func(n int, s string) {
		t.Helper()
		if _, _, err := b.Answer(ctx, r.AskID, "p"+string(rune('0'+n)), "charlie", "", s); err != nil {
			t.Fatal(err)
		}
	}
	text(1, "1 — yes, apply it (typed=yes). One commit in skills/agent-bus/SKILL.md.")
	answer(t, b, ctx, r.AskID, 2, "no")
	text(3, "not this one: my eyes say no, yesterday too")
	outs, err := b.RetroOutcomes(ctx, "ty")
	if err != nil {
		t.Fatal(err)
	}
	want := []string{OutcomeToConfirm, OutcomeRejected, OutcomeRejected}
	for i, w := range want {
		if outs[i].Outcome != w {
			t.Fatalf("row %d: %q, want %q (%+v)", i+1, outs[i].Outcome, w, outs)
		}
	}
	if _, err := b.RetroApproved(ctx, "ty", 1); err == nil {
		t.Fatal("approved by a yes with words")
	}
	if _, err := b.RetroRoute(ctx, "ty"); err != nil {
		t.Fatal(err)
	}
	o, _ = b.Retro(ctx, "tz")
	if _, _, err := b.Answer(ctx, o.AskID, "p1", "charlie", "", "Yes."); err != nil {
		t.Fatal(err)
	}
	if outs, err := b.RetroOutcomes(ctx, "tz"); err != nil || outs[0].Outcome != OutcomeToConfirm {
		t.Fatalf("Yes. %+v, %v", outs, err)
	}
	if _, err := b.RetroApproved(ctx, "tz", 1); err == nil {
		t.Fatal("approved by Yes.")
	}
	rej, err := b.RetroRejected(ctx, "")
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, x := range rej {
		got = append(got, x.Lesson)
	}
	if strings.Join(got, ",") != "other words,plain no" {
		t.Fatalf("rejected list %v", got)
	}
	if _, err := b.RetroPropose(ctx, retroRec("ty2", "yes with words"), 0, 0); err != nil {
		t.Fatalf("a to-confirm row refused as rejected: %v", err)
	}
}

// routedBefore is a retro routed by the old parser: the yes with words
// recorded rejected and on the rejected list, as cleaning-4#1 and
// verdict-inconclusive#1 were.
func routedBefore(t *testing.T, b *Bus, ctx context.Context, task, yes string) RetroRecord {
	t.Helper()
	r := propose(t, b, ctx, retroRec(task, task+" lesson", task+" no"))
	if _, _, err := b.Answer(ctx, r.AskID, "p1", "charlie", "", yes); err != nil {
		t.Fatal(err)
	}
	answer(t, b, ctx, r.AskID, 2, "no")
	if _, err := b.RetroRoute(ctx, task); err != nil {
		t.Fatal(err)
	}
	rec, err := b.Retro(ctx, task)
	if err != nil {
		t.Fatal(err)
	}
	rec.Outcomes[0].Outcome = OutcomeRejected
	raw := mustJSON(t, rec)
	if err := b.r.HSet(ctx, RetrosKey(b.project), task, raw).Err(); err != nil {
		t.Fatal(err)
	}
	if err := b.r.HSet(ctx, RetroRejectedKey(b.project), rejectedHashField(rec.Rows[0].File, rec.Rows[0].Lesson), task+"#1").Err(); err != nil {
		t.Fatal(err)
	}
	return rec
}

// RetroUnreject clears a rejection the old parser recorded for a yes with
// words: the rejected field gone and the row's outcome to confirm, in one
// fenced write. It refuses a row the person's answer rejects now, a row not
// recorded rejected, a row out of range, and a retro not routed.
func TestRetroUnreject(t *testing.T) {
	b, ctx := retroWorld(t)
	routedBefore(t, b, ctx, "ua", "1 — yes, apply it (typed=yes). One commit in x.")
	if err := b.RetroUnreject(ctx, "ua", 2); err == nil || !strings.Contains(err.Error(), "rejects it") {
		t.Fatalf("a real no cleared: %v", err)
	}
	if err := b.RetroUnreject(ctx, "ua", 3); err == nil {
		t.Fatal("row 3 of 2")
	}
	if err := b.RetroUnreject(ctx, "ua", 1); err != nil {
		t.Fatal(err)
	}
	rec, _ := b.Retro(ctx, "ua")
	if rec.Outcomes[0].Outcome != OutcomeToConfirm || rec.Outcomes[1].Outcome != OutcomeRejected {
		t.Fatalf("outcomes %+v", rec.Outcomes)
	}
	rej, _ := b.RetroRejected(ctx, "")
	if len(rej) != 1 || rej[0].From != "ua#2" {
		t.Fatalf("rejected list %+v", rej)
	}
	if err := b.RetroUnreject(ctx, "ua", 1); err == nil || !strings.Contains(err.Error(), "not recorded rejected") {
		t.Fatalf("cleared twice: %v", err)
	}
	if _, err := b.RetroPropose(ctx, retroRec("ub", "ua lesson"), 0, 0); err != nil {
		t.Fatalf("the cleared lesson still refused: %v", err)
	}
	open := propose(t, b, ctx, retroRec("uc", "uc lesson"))
	_ = open
	if err := b.RetroUnreject(ctx, "uc", 1); err == nil || !strings.Contains(err.Error(), "routed") {
		t.Fatalf("an open retro: %v", err)
	}
}

// The rejected field names another retro's row (a later rejection of the
// same lesson): unreject leaves it and the record as they were.
func TestRetroUnrejectFieldOfAnother(t *testing.T) {
	b, ctx := retroWorld(t)
	rec := routedBefore(t, b, ctx, "uf", "yes, apply it")
	f := rejectedHashField(rec.Rows[0].File, rec.Rows[0].Lesson)
	if err := b.r.HSet(ctx, RetroRejectedKey(b.project), f, "other#1").Err(); err != nil {
		t.Fatal(err)
	}
	if err := b.RetroUnreject(ctx, "uf", 1); err == nil || !strings.Contains(err.Error(), "other#1") {
		t.Fatalf("another retro's rejection cleared: %v", err)
	}
	if v, _ := b.r.HGet(ctx, RetroRejectedKey(b.project), f).Result(); v != "other#1" {
		t.Fatalf("field %q", v)
	}
	if got, _ := b.Retro(ctx, "uf"); got.Outcomes[0].Outcome != OutcomeRejected {
		t.Fatalf("record changed %+v", got.Outcomes)
	}
}

func mustJSON(t *testing.T, v any) string {
	t.Helper()
	raw, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return string(raw)
}

// The script is the fence: with the record changed since it was read, it
// refuses and leaves the rejected field and the record as they were.
func TestRetroUnrejectScriptFencesTheRecord(t *testing.T) {
	b, ctx := retroWorld(t)
	rec := routedBefore(t, b, ctx, "us", "yes, apply it")
	key := RetrosKey(b.project)
	f := rejectedHashField(rec.Rows[0].File, rec.Rows[0].Lesson)
	cur, err := b.r.HGet(ctx, key, "us").Result()
	if err != nil {
		t.Fatal(err)
	}
	err = retroUnrejectScript.Run(ctx, b.r, []string{key, RetroRejectedKey(b.project)}, "us", cur+" ", "{}", f, "us#1").Err()
	if err == nil || !strings.Contains(err.Error(), "RETRO_CHANGED") {
		t.Fatalf("a stale record: %v", err)
	}
	if v, _ := b.r.HGet(ctx, RetroRejectedKey(b.project), f).Result(); v != "us#1" {
		t.Fatalf("field %q", v)
	}
	if v, _ := b.r.HGet(ctx, key, "us").Result(); v != cur {
		t.Fatal("record rewritten")
	}
}
