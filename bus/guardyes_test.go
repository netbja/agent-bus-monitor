package bus

import (
	"context"
	"errors"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/redis/go-redis/v9"
)

// claude-bp-guardrails-plan §2.2, §2.3, §2.6: a guardrail row, or one whose
// paths were not classified, passes agentbus merge approved only with the
// person's guardrail proof for that yes and head, which busmon writes beside
// the merge proof when the person types the word guardrail.

func guardItem(n int, head string) MergeItem {
	it := maItem(n, head, true)
	it.Guardrail = []string{"scripts/check.sh"}
	return it
}

// The writer: the guardrail proof under the yes's own nonce, naming the head
// and the person, then the same typed reply to master as a plain yes.
func TestTypedGuardrailMergeApproval(t *testing.T) {
	b := dialMerge(t)
	ctx := context.Background()
	if _, _, err := b.TypedGuardrailMergeApproval(ctx, "charlie", 42, maH[:12]); err == nil {
		t.Fatal("a short head: no refusal")
	}
	if keys, _ := b.r.Keys(ctx, b.project+":guardyes:*").Result(); len(keys) != 0 || cmdLen(t, b) != 0 {
		t.Fatalf("a refused call wrote %v and %d entries", keys, cmdLen(t, b))
	}
	ref, id, err := b.TypedGuardrailMergeApproval(ctx, "charlie", 42, maH)
	if err != nil {
		t.Fatal(err)
	}
	n, nonce, ok := mergeRefParts(ref)
	if !ok || n != 42 {
		t.Fatalf("ref %q", ref)
	}
	keys, _ := b.r.Keys(ctx, b.project+":guardyes:*").Result()
	if len(keys) != 1 || keys[0] != GuardYesKey(b.project, 42, nonce) {
		t.Fatalf("guardrail proofs %v, want one at %s", keys, GuardYesKey(b.project, 42, nonce))
	}
	g, _ := b.r.HGetAll(ctx, keys[0]).Result()
	if g["head"] != maH || g["by"] != "charlie" || g["at"] == "" {
		t.Fatalf("the guardrail proof: %v", g)
	}
	if ttl, _ := b.r.PTTL(ctx, keys[0]).Result(); ttl <= 0 || ttl > MergeUsedKeep {
		t.Fatalf("the guardrail proof's life: %v", ttl)
	}
	m, _ := b.r.HGetAll(ctx, MergeYesKey(b.project, 42, nonce)).Result()
	if m["head"] != maH || cmdLen(t, b) != 1 {
		t.Fatalf("the merge proof %v, %d entries", m, cmdLen(t, b))
	}
	evs, _ := b.Thread(ctx, ref)
	if len(evs) != 1 || evs[0].ID != id || !evs[0].Typed || evs[0].Said != "yes" {
		t.Fatalf("the reply: %+v", evs)
	}
}

// merge approved on a guardrail row: a plain yes is refused, a guardrail yes
// passes; for an unclassified row the same (fail-closed); an ordinary row
// needs no guardrail proof.
func TestMergeApprovedGuardrailNeedsTheWord(t *testing.T) {
	unclassified := maItem(42, maH, true)
	unclassified.Classified = false // an older dispatcher's row, or a failed read
	for name, it := range map[string]MergeItem{"guardrail": guardItem(42, maH), "unclassified": unclassified} {
		t.Run(name, func(t *testing.T) {
			b := dialMerge(t)
			ctx := context.Background()
			maReady(t, b, it)
			plain, _, err := b.TypedMergeApproval(ctx, "charlie", 42, maH)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := b.MergeApproved(ctx, "master", 42, maH, plain, 30*time.Minute); !errors.Is(err, ErrMergeNoGuardrail) {
				t.Fatalf("a plain yes on a %s row: %v", name, err)
			}
			if n, _ := b.r.ZCard(ctx, MergeUsedKey(b.project)).Result(); n != 0 {
				t.Fatalf("a refused yes was consumed (%d)", n)
			}
			guard, yes, err := b.TypedGuardrailMergeApproval(ctx, "charlie", 42, maH)
			if err != nil {
				t.Fatal(err)
			}
			if id, err := b.MergeApproved(ctx, "master", 42, maH, guard, 30*time.Minute); err != nil || id != yes {
				t.Fatalf("a guardrail yes on a %s row: %q %v", name, id, err)
			}
		})
	}
	b := dialMerge(t)
	ctx := context.Background()
	maReady(t, b, maItem(42, maH, true))
	plain, _, _ := b.TypedMergeApproval(ctx, "charlie", 42, maH)
	if _, err := b.MergeApproved(ctx, "master", 42, maH, plain, 30*time.Minute); err != nil {
		t.Fatalf("a plain yes on an ordinary row: %v", err)
	}
}

// A guardrail proof for another head is refused: the head moved after the
// person's confirmation, or a proof was forged beside a plain yes.
func TestMergeApprovedGuardrailProofAtAnotherHead(t *testing.T) {
	b := dialMerge(t)
	ctx := context.Background()
	maReady(t, b, guardItem(42, maH2))
	// The person typed guardrail at maH; the head then moved to maH2, and a
	// plain yes was typed there: no guardrail proof for that yes.
	if _, _, err := b.TypedGuardrailMergeApproval(ctx, "charlie", 42, maH); err != nil {
		t.Fatal(err)
	}
	plain, _, _ := b.TypedMergeApproval(ctx, "charlie", 42, maH2)
	if _, err := b.MergeApproved(ctx, "master", 42, maH2, plain, 30*time.Minute); !errors.Is(err, ErrMergeNoGuardrail) {
		t.Fatalf("a plain yes after a guardrail yes at an older head: %v", err)
	}
	// A guardrail proof under the plain yes's nonce, naming the older head.
	_, nonce, _ := mergeRefParts(plain)
	if err := mergeYesWrite.Run(ctx, b.r, []string{GuardYesKey(b.project, 42, nonce)}, maH, "charlie", MergeUsedKeep.Milliseconds()).Err(); err != nil {
		t.Fatal(err)
	}
	if _, err := b.MergeApproved(ctx, "master", 42, maH2, plain, 30*time.Minute); !errors.Is(err, ErrMergeNoGuardrail) || !strings.Contains(err.Error(), "another head") {
		t.Fatalf("a guardrail proof at an older head: %v", err)
	}
}

// With the broker ACL off the guardrail yes is refused, written nowhere.
func TestGuardrailACLOffRefuses(t *testing.T) {
	b := dialTest(t) // the real probe: the test broker's default user is on
	ctx := context.Background()
	if _, _, err := b.TypedGuardrailMergeApproval(ctx, "charlie", 42, maH); !errors.Is(err, ErrMergeACLOff) {
		t.Fatalf("the writer: %v", err)
	}
	if keys, _ := b.r.Keys(ctx, b.project+":*yes:*").Result(); len(keys) != 0 || cmdLen(t, b) != 0 {
		t.Fatalf("a refused guardrail yes wrote %v", keys)
	}
	maReady(t, b, guardItem(42, maH))
	if _, err := b.MergeApproved(ctx, "master", 42, maH, "merge:42:00112233445566ff", 30*time.Minute); !errors.Is(err, ErrMergeACLOff) {
		t.Fatalf("the check: %v", err)
	}
}

// guardyes is the person's alone under the broker ACL.
func TestGuardYesIsPersonOnly(t *testing.T) {
	if !aclPersonOnly["guardyes:*"] {
		t.Fatal("guardyes:* is not in aclPersonOnly")
	}
}

// Under a real broker ACL: an agent, master and the dispatcher get NOPERM
// writing a guardrail proof; busmon writes one; master's check reads it and
// passes.
func TestACLGuardYesIsThePersons(t *testing.T) {
	b := dialTest(t)
	ctx := context.Background()
	p := b.Project()
	as := func(role string) *Bus {
		name := "aclguardyes-" + role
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
		x.SetMergeACLCheck(func(context.Context) error { return nil })
		return x
	}
	maReady(t, b, guardItem(42, maH))
	key := GuardYesKey(p, 42, "0123456789abcdef")
	for _, role := range []string{ACLAgent, ACLMaster, ACLDispatcher, ACLObserver} {
		x := as(role)
		if err := x.r.HSet(ctx, key, "head", maH, "by", "charlie", "at", "1").Err(); err == nil || !strings.Contains(err.Error(), "NOPERM") {
			t.Errorf("%s HSETs a guardrail proof: %v", role, err)
		}
		if _, _, err := x.TypedGuardrailMergeApproval(ctx, "charlie", 42, maH); err == nil || !strings.Contains(err.Error(), "NOPERM") {
			t.Errorf("%s writes the person's guardrail yes: %v", role, err)
		}
	}
	ref, yes, err := as(ACLBusmon).TypedGuardrailMergeApproval(ctx, "charlie", 42, maH)
	if err != nil {
		t.Fatalf("busmon's guardrail yes: %v", err)
	}
	if id, err := as(ACLMaster).MergeApproved(ctx, "master", 42, maH, ref, 30*time.Minute); err != nil || id != yes {
		t.Fatalf("master's check of a guardrail yes: %q %v", id, err)
	}
}
