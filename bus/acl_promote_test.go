package bus

import (
	"context"
	"errors"
	"os"
	"strings"
	"testing"

	"github.com/redis/go-redis/v9"
)

// aclPromoteAs is a Bus on project p connected as a fresh ACL user with
// role's rules (the merge-yes test's pattern); the ACL probe passes.
func aclPromoteAs(t *testing.T, b *Bus, role string) *Bus {
	t.Helper()
	ctx := context.Background()
	name := "aclpromote-" + role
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
	x, err := Open(OnRedis(c), b.Project())
	if err != nil {
		t.Fatal(err)
	}
	x.SetMergeACLCheck(func(context.Context) error { return nil })
	return x
}

// promote-noperm: master's `agentbus promote approved` ran as the master ACL
// user and got NOPERM, because the consume deleted the person's proof
// ({p}:promoteyes:<ask>, busmon's alone). Under the real users: master
// consumes busmon's yes, once; the proof stays the person's, untouched; a
// replay of the record (master may write it) is refused as used; an agent
// consumes nothing and writes no used entry.
func TestACLPromotionApprovedAsMaster(t *testing.T) {
	b := dialMerge(t)
	ctx := context.Background()
	p := b.Project()
	master, busmon, agent := aclPromoteAs(t, b, ACLMaster), aclPromoteAs(t, b, ACLBusmon), aclPromoteAs(t, b, ACLAgent)
	id, err := master.ProposePromotion(ctx, prSha, 122, prCheck)
	if err != nil {
		t.Fatalf("master proposes: %v", err)
	}
	if _, err := busmon.TypedPromotionApproval(ctx, "charlie", id, prSha); err != nil {
		t.Fatalf("busmon's yes: %v", err)
	}
	// An agent: refused by the broker, nothing consumed.
	if _, err := agent.PromotionApproved(ctx, "coder", prSha, id); err == nil || !strings.Contains(err.Error(), "NOPERM") {
		t.Fatalf("an agent consumes the yes: %v", err)
	}
	if err := agent.r.ZAdd(ctx, PromoteUsedKey(p), redis.Z{Score: 1, Member: id}).Err(); err == nil || !strings.Contains(err.Error(), "NOPERM") {
		t.Fatalf("an agent writes promote:used: %v", err)
	}
	if _, ok, _ := b.PromoteOpen(ctx); !ok {
		t.Fatal("the agent's refusal dropped the record")
	}
	// Master: the yes used once.
	rec, err := master.PromotionApproved(ctx, "master", prSha, id)
	if err != nil {
		t.Fatalf("master's approved: %v", err)
	}
	if rec.Sha != prSha || rec.Ask != id {
		t.Fatalf("record %+v", rec)
	}
	if n, _ := b.r.Exists(ctx, PromoteOpenKey(p)).Result(); n != 0 {
		t.Fatal("the record is still there") // PromoteOpen alone hides an answered ask's record
	}
	if n, _ := b.r.Exists(ctx, PromoteYesKey(p, id)).Result(); n != 1 {
		t.Fatal("the person's proof was removed by master")
	}
	// A replay: master rewrites the record naming the used ask and sha.
	if err := master.r.HSet(ctx, PromoteOpenKey(p), "ask", id, "sha", prSha, "count", "122").Err(); err != nil {
		t.Fatal(err)
	}
	if _, err := master.PromotionApproved(ctx, "master", prSha, id); !errors.Is(err, ErrPromoteNoApproval) || !strings.Contains(err.Error(), "used") {
		t.Fatalf("a replayed yes: %v", err)
	}
}
