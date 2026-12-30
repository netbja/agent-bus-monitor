package bus

import (
	"context"
	"testing"

	"github.com/redis/go-redis/v9"
)

// The ideas rules under the broker's ACL users, for real: any agent adds,
// busmon (the person) sets a state, an observer lists and changes nothing.
func TestIdeasUnderTheACL(t *testing.T) {
	b := dialTest(t)
	cleanIdeas(t, b)
	ctx := context.Background()
	as := func(role string) *Bus {
		user := b.project + "-" + role
		args := []any{"ACL", "SETUSER", user, "reset", "on", "nopass"}
		for _, r := range ACLRules(role) {
			args = append(args, r)
		}
		if err := b.r.Do(ctx, args...).Err(); err != nil {
			t.Fatal(err)
		}
		opt := *b.r.Options()
		opt.Username, opt.Password, opt.Dialer = user, "x", nil
		c := redis.NewClient(&opt)
		t.Cleanup(func() { c.Close(); b.r.Do(ctx, "ACL", "DELUSER", user) })
		other, err := Open(OnRedis(c), b.project)
		if err != nil {
			t.Fatal(err)
		}
		return other
	}
	id, err := as(ACLAgent).AddIdea(ctx, IdeaDef{Title: "t", By: "coder", Request: NewIntentNonce()})
	if err != nil {
		t.Fatalf("an agent adds: %v", err)
	}
	if err := as(ACLBusmon).SetIdeaState(ctx, id, IdeaToDiscuss, IdeaDecided, "charlie"); err != nil {
		t.Fatalf("the person sets: %v", err)
	}
	observer := as(ACLObserver)
	if ideas, err := observer.Ideas(ctx); err != nil || len(ideas) != 1 || ideas[0].State != IdeaDecided {
		t.Fatalf("an observer lists: %+v %v", ideas, err)
	}
	if _, err := observer.AddIdea(ctx, IdeaDef{Title: "t", By: "watcher"}); err == nil {
		t.Fatal("an observer added an idea")
	}
}
