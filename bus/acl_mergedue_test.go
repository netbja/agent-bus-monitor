package bus

import (
	"context"
	"os"
	"strings"
	"testing"

	"github.com/redis/go-redis/v9"
)

// With broker.acl on, master's agentbus deliver marks the merge queue due
// ({p}:mergequeue:due): master's user may write it; an agent's may not (the
// mark makes the dispatcher run a merge-queue pass at once). #1118's
// "marking the merge queue due failed: NOPERM".
func TestACLMergeQueueDueIsMasters(t *testing.T) {
	b := dialTest(t)
	ctx := context.Background()
	p := b.Project()
	t.Cleanup(func() { b.r.Del(context.Background(), MergeQueueDueKey(p)) })
	as := func(role string) *Bus {
		name := "aclmergedue-" + role + "-" + p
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
	for _, role := range []string{ACLMaster, ACLDispatcher} {
		if err := as(role).MarkMergeQueueDue(ctx); err != nil {
			t.Errorf("%s marks the merge queue due: %v", role, err)
		}
	}
	if v, err := b.MergeQueueDue(ctx); err != nil || v <= 0 {
		t.Fatalf("no mark: %d %v", v, err)
	}
	if err := as(ACLAgent).MarkMergeQueueDue(ctx); err == nil || !strings.Contains(err.Error(), "NOPERM") {
		t.Fatalf("an agent marked the merge queue due: %v", err)
	}
}
