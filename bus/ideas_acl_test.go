package bus

import (
	"context"
	"strings"
	"testing"

	"github.com/netbja/agent-bus-monitor/broker/redisbroker"
	"github.com/redis/go-redis/v9"
)

// sentNames keeps the commands of each pipeline and answers none.
type sentNames struct{ names []string }

func (s *sentNames) DialHook(next redis.DialHook) redis.DialHook          { return next }
func (s *sentNames) ProcessHook(next redis.ProcessHook) redis.ProcessHook { return next }
func (s *sentNames) ProcessPipelineHook(redis.ProcessPipelineHook) redis.ProcessPipelineHook {
	return func(_ context.Context, cmds []redis.Cmder) error {
		for _, c := range cmds {
			s.names = append(s.names, c.Name())
		}
		return nil
	}
}

// The observer's login has no MULTI: Open gives it the reads without one, and
// every other login the reads at one instant.
func TestOpenReadsAsTheObserver(t *testing.T) {
	for user, want := range map[string]string{
		ACLObserver: "hgetall time", ACLAgent: "multi hgetall time exec", "": "multi hgetall time exec",
	} {
		r := redis.NewClient(&redis.Options{Addr: "127.0.0.1:1", Username: user})
		sent := &sentNames{}
		r.AddHook(sent)
		b, err := Open(r, "p")
		if err != nil {
			t.Fatal(err)
		}
		if _, err := b.Ideas(context.Background()); err != nil {
			t.Fatal(err)
		}
		if got := strings.Join(sent.names, " "); got != want {
			t.Errorf("as %q: %s, want %s", user, got, want)
		}
		r.Close()
	}
}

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
		other, err := Open(c, b.project)
		if err != nil {
			t.Fatal(err)
		}
		if role == ACLObserver { // Open knows it by its login name (TestOpenReadsAsTheObserver), which is not this test's to take
			other.k = redisbroker.NewReadOnly(c, b.project)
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
