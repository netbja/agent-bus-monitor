package bus

import (
	"context"
	"errors"
	"strconv"
	"strings"
	"testing"

	"github.com/redis/go-redis/v9"
)

// onboarding §5.5: a kept answer is a typed reply by the person to an
// onboarding ask (task onboarding), as its kept record holds it; anything
// else is refused. The kept hash reads back, a corrupt field is an error,
// and forget deletes it.
func TestOnboardingAnswers(t *testing.T) {
	b := dialTest(t)
	ctx := context.Background()
	t.Cleanup(func() { b.r.Del(context.Background(), OnboardingAnswersKey(b.project)) })
	ask := func(from, task string) string { // one open ask per sender
		t.Helper()
		id, _, err := b.Ask(ctx, AskDef{From: from, Title: "Onboarding demo: round 1/3", Task: task, Questions: []AskQuestion{
			{ID: "goal", Header: "Goal", Question: "What is it for?", Options: []AskOption{{Label: "a CLI"}, {Label: "a service"}}},
			{ID: "dod", Header: "Done", Question: "When is it done?", Options: []AskOption{{Label: "tests pass"}, {Label: "it ships"}}}}}, "")
		if err != nil {
			t.Fatal(err)
		}
		return id
	}
	entry := func(id string) Event {
		t.Helper()
		e, ok, err := b.EntryByID(ctx, "cmd", id)
		if err != nil || !ok {
			t.Fatalf("entry %s: %v %v", id, ok, err)
		}
		return e
	}
	a := ask("architect", OnboardingAsksTask)
	if _, _, err := b.Answer(ctx, a, "goal", "charlie", "", "a CLI for the team's notes"); err != nil {
		t.Fatal(err)
	}
	evs, _ := b.Thread(ctx, a) // the reply is the newest entry of the ask's thread
	reply := evs[len(evs)-1]
	got, err := b.CheckOnboardingReply(ctx, reply)
	if err != nil {
		t.Fatal(err)
	}
	if got.Said != "a CLI for the team's notes" || got.QID != "goal" || got.Ask != a || got.At == 0 || !strings.HasPrefix(reply.ID, strconv.FormatInt(got.At, 10)+"-") {
		t.Errorf("kept %+v from %s", got, reply.ID)
	}
	if err := b.KeepOnboardingAnswer(ctx, reply.ID, got); err != nil {
		t.Fatal(err)
	}
	if back, err := b.OnboardingAnswerOf(ctx, reply.ID); err != nil || back != got {
		t.Errorf("read back %+v %v", back, err)
	}
	if _, err := b.OnboardingAnswerOf(ctx, "1-0"); !errors.Is(err, ErrNoOnboardingAnswer) {
		t.Error("an absent id read")
	}

	xadd := func(fields map[string]any) Event {
		t.Helper()
		f := map[string]any{"from": "architect", "target": "architect", "type": "reply", "ref": a, "qid": "goal", "said": "a CLI for the team's notes", "command": "x", "human": "yes", "typed": "yes", "text_complete": "yes"}
		for k, v := range fields {
			if v == nil {
				delete(f, k)
			} else {
				f[k] = v
			}
		}
		id, err := b.r.XAdd(ctx, &redis.XAddArgs{Stream: StreamKey(b.project, "cmd"), Values: f}).Result()
		if err != nil {
			t.Fatal(err)
		}
		return entry(id)
	}
	other := ask("docs", "spec-x")
	if _, _, err := b.Answer(ctx, other, "goal", "charlie", "a CLI", ""); err != nil {
		t.Fatal(err)
	}
	for name, e := range map[string]Event{
		"untyped":          xadd(map[string]any{"typed": nil}),
		"an intent":        xadd(map[string]any{"intent": "note"}),
		"not a reply":      xadd(map[string]any{"type": "directive"}),
		"no qid":           xadd(map[string]any{"qid": nil}),
		"another said":     xadd(map[string]any{"said": "a service"}),
		"unanswered qid":   xadd(map[string]any{"qid": "dod"}),
		"no such ask":      xadd(map[string]any{"ref": "1-0"}),
		"another task":     xadd(map[string]any{"ref": other, "said": "a CLI"}),
		"no such question": xadd(map[string]any{"qid": "risks"}),
	} {
		if _, err := b.CheckOnboardingReply(ctx, e); err == nil {
			t.Errorf("%s: kept", name)
		}
	}
	// The asker's own answer on the record is not the person's.
	self := ask("coder", OnboardingAsksTask)
	if _, _, err := b.Answer(ctx, self, "goal", "coder", "a CLI", ""); err != nil {
		t.Fatal(err)
	}
	if _, err := b.CheckOnboardingReply(ctx, xadd(map[string]any{"ref": self, "said": "a CLI"})); err == nil {
		t.Error("the asker's answer: kept")
	}
	// A withdrawn question is no answer.
	wd := ask("foureyes", OnboardingAsksTask)
	if _, _, err := b.Answer(ctx, wd, "goal", "charlie", "a CLI", ""); err != nil {
		t.Fatal(err)
	}
	if _, err := b.WithdrawQuestion(ctx, "foureyes", wd, "dod", "answered elsewhere"); err != nil {
		t.Fatal(err)
	}
	// said as the record's value reads, so only the withdrawn check refuses it.
	if _, err := b.CheckOnboardingReply(ctx, xadd(map[string]any{"ref": wd, "qid": "dod", "said": "withdrawn by foureyes: answered elsewhere"})); err == nil {
		t.Error("a withdrawn question: kept")
	}
	// A withdrawn record by anyone but the asker (only the asker withdraws
	// today): refused for being withdrawn alone.
	b.r.HSet(ctx, AsksKey(b.project), wd+"|a|dod", `{"withdrawn":true,"text":"x","by":"charlie","at":1}`)
	if _, err := b.CheckOnboardingReply(ctx, xadd(map[string]any{"ref": wd, "qid": "dod", "said": "withdrawn by charlie: x"})); err == nil || !strings.Contains(err.Error(), "withdrawn") {
		t.Errorf("a withdrawn answer: %v", err)
	}

	all, err := b.OnboardingAnswers(ctx)
	if err != nil || len(all) != 1 || all[reply.ID] != got {
		t.Fatalf("all %+v %v", all, err)
	}
	b.r.HSet(ctx, OnboardingAnswersKey(b.project), "2-0", "not json")
	if _, err := b.OnboardingAnswers(ctx); err == nil {
		t.Error("a corrupt field left out silently")
	}
	if n, err := b.ForgetOnboardingAnswers(ctx); err != nil || n != 2 {
		t.Errorf("forget %d %v", n, err)
	}
	if n, _ := b.r.Exists(ctx, OnboardingAnswersKey(b.project)).Result(); n != 0 {
		t.Error("still there")
	}
}

// The answers are a record a backup keeps, and agents may write them.
func TestOnboardingAnswersKeyKind(t *testing.T) {
	if c, kind := ClassOf("demo", OnboardingAnswersKey("demo")); c != KeyRecord || kind != "onboarding:answers" {
		t.Fatalf("%v %q", c, kind)
	}
	found := false
	for _, r := range ACLRules(ACLAgent) {
		found = found || r == "~*:onboarding:answers"
	}
	if !found {
		t.Fatal("agents cannot write {p}:onboarding:answers")
	}
}
