package bus

import (
	"context"
	"errors"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/netbja/agent-bus-monitor/broker"
	"github.com/redis/go-redis/v9"
)

// reviewer-codex r1 on merge-ready-3: the proof of the person's merge yes is
// busmon's alone under the broker ACL. An agent, master and the dispatcher get
// NOPERM writing it; busmon writes it; master checks it and consumes the yes
// as its own user; an agent may not consume one.
func TestACLMergeYesIsThePersons(t *testing.T) {
	b := dialTest(t)
	ctx := context.Background()
	p := b.Project()
	as := func(role string) *Bus {
		name := "aclmergeyes-" + role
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
		// This client's own user is real; the default user's probe is
		// TestMergeACLOffRefuses' (this broker runs with it on).
		x.SetMergeACLCheck(func(ctx context.Context) error {
			if who, err := x.r.Do(ctx, "ACL", "WHOAMI").Text(); err != nil || who == "default" {
				return ErrMergeACLOff
			}
			return nil
		})
		return x
	}
	maReady(t, b, maItem(42, maH, true))
	// The real probe from an ACL user: its WHOAMI passes, the default user
	// (on here) still refuses.
	real := as(ACLMaster)
	real.SetMergeACLCheck(nil)
	if err := real.MergeACLEnforced(ctx); !errors.Is(err, ErrMergeACLOff) || !strings.Contains(err.Error(), "default user logs in") {
		t.Fatalf("the default user on: %v", err)
	}
	key := MergeYesKey(p, 42, "0123456789abcdef")
	for _, role := range []string{ACLAgent, ACLMaster, ACLDispatcher, ACLObserver} {
		x := as(role)
		if err := mergeYesWrite.Run(ctx, x.r, []string{key}, maH, "charlie", time.Hour.Milliseconds()).Err(); err == nil || !strings.Contains(err.Error(), "NOPERM") {
			t.Errorf("%s writes a proof: %v", role, err)
		}
		if err := x.r.HSet(ctx, key, "head", maH, "at", "1").Err(); err == nil || !strings.Contains(err.Error(), "NOPERM") {
			t.Errorf("%s HSETs a proof: %v", role, err)
		}
		// The observer may not even ask ACL WHOAMI: refused before the write.
		if _, _, err := x.TypedMergeApproval(ctx, "charlie", 42, maH); err == nil || !strings.Contains(err.Error(), "NOPERM") && !(role == ACLObserver && errors.Is(err, ErrMergeACLOff)) {
			t.Errorf("%s writes the person's yes: %v", role, err)
		}
	}
	ref, _, err := as(ACLBusmon).TypedMergeApproval(ctx, "charlie", 42, maH)
	if err != nil {
		t.Fatalf("busmon's yes: %v", err)
	}
	if _, err := as(ACLAgent).MergeApproved(ctx, "coder", 42, maH, ref, 30*time.Minute); err == nil || !strings.Contains(err.Error(), "NOPERM") {
		t.Fatalf("an agent consumes the yes: %v", err)
	}
	if _, err := as(ACLMaster).MergeApproved(ctx, "master", 42, maH, ref, 30*time.Minute); err != nil {
		t.Fatalf("master's check: %v", err)
	}
}

// Security F1 on quiet-update-drain-build: the proof of the person's yes to
// updater's drain ask is busmon's alone under the broker ACL. An agent (and
// master, the dispatcher, the observer) gets NOPERM writing or deleting it;
// an agent's answer under the person's name approves nothing; busmon's yes
// approves.
func TestACLDrainYesIsThePersons(t *testing.T) {
	b := dialTest(t)
	ctx := context.Background()
	p := b.Project()
	as := func(role string) *Bus {
		name := "acldrainyes-" + role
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
		// This client's own user is real; the default user's probe is
		// TestMergeACLOffRefuses' (this broker runs with it on).
		x.SetMergeACLCheck(func(ctx context.Context) error {
			if who, err := x.r.Do(ctx, "ACL", "WHOAMI").Text(); err != nil || who == "default" {
				return ErrMergeACLOff
			}
			return nil
		})
		return x
	}
	def := DrainAskDef(p, "v9+z", "v9", drainAgents(1))
	qid := def.Questions[0].ID
	id, err := b.OpenDrainAsk(ctx, def)
	if err != nil {
		t.Fatal(err)
	}
	agent := as(ACLAgent)
	// The repro: the agent answers under the person's name.
	if _, _, err := agent.Answer(ctx, id, qid, "charlie", DrainYesUnknown, ""); err != nil {
		t.Fatal(err)
	}
	if c, err := agent.DrainApproved(ctx, id, "v9+z", "v9"); err == nil {
		t.Fatalf("an agent's answer approved: %q", c)
	}
	key := DrainYesKey(p, id)
	for _, role := range []string{ACLAgent, ACLMaster, ACLDispatcher, ACLObserver} {
		x := as(role)
		if err := x.r.Eval(ctx, "return redis.call('HSET', KEYS[1], 'qid', ARGV[1])", []string{key}, qid).Err(); !noperm(err) {
			t.Errorf("%s writes a proof by a script: %v", role, err)
		}
		if err := x.r.HSet(ctx, key, "qid", qid, "choice", DrainYesUnknown, "by", "charlie").Err(); !noperm(err) {
			t.Errorf("%s HSETs a proof: %v", role, err)
		}
		if err := x.r.Del(ctx, key).Err(); !noperm(err) {
			t.Errorf("%s DELs a proof: %v", role, err)
		}
	}
	if _, err := as(ACLAgent).DrainApproved(ctx, id, "v9+z", "v9"); err == nil {
		t.Fatal("approved after the agents' writes")
	}
	// busmon's yes, on a fresh ask, approves; the updater's CLI user reads it.
	id2, err := b.OpenDrainAsk(ctx, def)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := as(ACLAgent).TypedDrainApproval(ctx, "charlie", id2, qid, DrainYes); !noperm(err) {
		t.Fatalf("an agent writes the person's drain yes: %v", err)
	}
	if _, _, err := as(ACLBusmon).TypedDrainApproval(ctx, "charlie", id2, qid, DrainYes); err != nil {
		t.Fatalf("busmon's yes: %v", err)
	}
	if c, err := as(ACLBusmon).DrainApproved(ctx, id2, "v9+z", "v9"); err != nil || c != DrainYes {
		t.Fatalf("busmon's yes, the gate: %q %v", c, err)
	}
}

// PersonOnly says of a record what the ACL says of its key.
func TestPersonOnly(t *testing.T) {
	for kind := range keyKinds {
		if got := PersonOnly(broker.Key(strings.ReplaceAll(kind, "*", "x"))); got != aclPersonOnly[kind] {
			t.Errorf("%s: %v", kind, got)
		}
	}
	for k, want := range map[broker.Key]bool{"mergeyes:pr1-00": true, "mergeyes:": true, "mergeyes:a:b": true, "mergeyes": false, "person:x": false, "personx": false, "": false} {
		if PersonOnly(k) != want {
			t.Errorf("%q: %v", k, !want)
		}
	}
}
