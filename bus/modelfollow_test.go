package bus

import (
	"context"
	"os"
	"slices"
	"testing"

	"github.com/redis/go-redis/v9"
)

// model-follow §4, §6, §7 (step 3): a profile's two records, read together;
// modelfollow written by the launch, read back as written; none, nil.
func TestModelRecords(t *testing.T) {
	b := dialTest(t)
	ctx := context.Background()
	yes, fol, err := b.ModelRecords(ctx, "agy-review")
	if err != nil || yes != nil || fol != nil {
		t.Fatalf("no record: %+v %+v %v", yes, fol, err)
	}
	if err := b.PutModelFollow(ctx, "agy-review", ModelFollow{ID: "gemini-4.1-hydrogen-high", Floor: "gemini-4-hydrogen-high", Base: "gemini-4-hydrogen-high"}); err != nil {
		t.Fatal(err)
	}
	// The person's yes, as busmon's dialog writes it (step 4).
	if err := b.r.HSet(ctx, ModelYesKey(b.Project(), "agy-review"), "id", "gemini-5-helium-high", "floor", "gemini-4-hydrogen-high", "by", "charlie", "at", "1", "said", "agy-review").Err(); err != nil {
		t.Fatal(err)
	}
	yes, fol, err = b.ModelRecords(ctx, "agy-review")
	if err != nil {
		t.Fatal(err)
	}
	if yes == nil || *yes != (ModelYes{ID: "gemini-5-helium-high", Floor: "gemini-4-hydrogen-high"}) {
		t.Fatalf("yes = %+v", yes)
	}
	if fol == nil || *fol != (ModelFollow{ID: "gemini-4.1-hydrogen-high", Floor: "gemini-4-hydrogen-high", Base: "gemini-4-hydrogen-high"}) {
		t.Fatalf("follow = %+v", fol)
	}
	// Another profile's records are its own.
	if yes, fol, _ := b.ModelRecords(ctx, "codex-review"); yes != nil || fol != nil {
		t.Fatalf("another profile: %+v %+v", yes, fol)
	}
	// A profile that is not a name builds no key.
	if _, _, err := b.ModelRecords(ctx, "a*"); err == nil {
		t.Fatal("read a glob profile")
	}
	if err := b.PutModelFollow(ctx, "a:b", ModelFollow{ID: "x"}); err == nil {
		t.Fatal("wrote under a non-name profile")
	}
}

// §7: modelyes:* is the person's (busmon and admin) under the ACL users;
// modelfollow:* is the launching agent's, with no rule of its own.
func TestACLModelYesIsThePersons(t *testing.T) {
	if !aclPersonOnly["modelyes:*"] {
		t.Fatal("modelyes:* is not person-only")
	}
	for _, k := range []string{"modelyes:*", "modelfollow:*"} {
		if _, ok := keyKinds[k]; !ok {
			t.Errorf("%s has no key kind", k)
		}
	}
	b := dialTest(t)
	ctx := context.Background()
	p := b.Project()
	as := func(role string) *Bus {
		name := "aclmodelyes-" + role
		args := []any{"ACL", "SETUSER", name, "reset", "on", "nopass"}
		for _, r := range ACLRules(role) {
			args = append(args, r)
		}
		if err := b.r.Do(ctx, args...).Err(); err != nil {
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
		x, err := Open(OnRedis(c), p)
		if err != nil {
			t.Fatal(err)
		}
		return x
	}
	key := ModelYesKey(p, "agy-review")
	for _, role := range []string{ACLAgent, ACLMaster, ACLDispatcher, ACLObserver} {
		x := as(role)
		if err := x.r.HSet(ctx, key, "id", "gemini-5-helium-high", "floor", "gemini-4-hydrogen-high").Err(); !noperm(err) {
			t.Errorf("%s HSETs the person's model yes: %v", role, err)
		}
		if err := x.r.Del(ctx, key).Err(); !noperm(err) {
			t.Errorf("%s DELs the person's model yes: %v", role, err)
		}
	}
	if err := as(ACLBusmon).r.HSet(ctx, key, "id", "gemini-5-helium-high", "floor", "gemini-4-hydrogen-high").Err(); err != nil {
		t.Fatalf("busmon writes the yes: %v", err)
	}
	agent := as(ACLAgent)
	if yes, _, err := agent.ModelRecords(ctx, "agy-review"); err != nil || yes == nil || yes.ID != "gemini-5-helium-high" {
		t.Fatalf("an agent's launch reads the yes: %+v %v", yes, err)
	}
	if err := agent.PutModelFollow(ctx, "agy-review", ModelFollow{ID: "gemini-4.1-hydrogen-high", Floor: "gemini-4-hydrogen-high", Base: "gemini-4-hydrogen-high"}); err != nil {
		t.Fatalf("an agent's launch writes modelfollow: %v", err)
	}
}

// §6: the launch's line, model-follow, chained as any other: actor the
// role, target the profile, refused only when the launch is.
func TestModelFollowAudit(t *testing.T) {
	if !slices.Contains(AuditActions, "model-follow") {
		t.Fatal("model-follow is not an audit action")
	}
	b := dialTest(t)
	ctx := context.Background()
	for _, e := range []AuditEntry{
		ModelFollowAudit("reviewer-codex", "codex-review", "followed", "followed gpt-6.2-astra → gpt-6.3-astra"),
		ModelFollowAudit("reviewer-codex", "codex-review", "refused", "refused: gpt-6.2-astra gone"),
	} {
		if _, err := b.Audit(ctx, e); err != nil {
			t.Fatal(err)
		}
	}
	got, err := b.AuditLast(ctx, 2)
	if err != nil || len(got) != 2 {
		t.Fatalf("%d entries, %v", len(got), err)
	}
	want := []struct{ outcome, detail string }{{AuditRefused, "refused: gpt-6.2-astra gone"}, {AuditOK, "followed gpt-6.2-astra → gpt-6.3-astra"}} // newest first
	for i, e := range got {
		if e.Action != "model-follow" || e.Actor != "reviewer-codex" || e.Target != "codex-review" || e.Outcome != want[i].outcome || e.Detail != want[i].detail {
			t.Errorf("entry %d = %+v", i, e)
		}
	}
	if c, err := b.AuditVerify(ctx); err != nil || !c.OK {
		t.Fatalf("chain: %+v %v", c, err)
	}
}
