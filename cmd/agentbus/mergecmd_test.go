package main

import (
	"bytes"
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/netbja/agent-bus-monitor/bus"
)

const mcHead = "abcdef0123456789abcdef0123456789abcdef01"

type fakeApprover struct {
	calls int
	max   time.Duration
	err   error
}

func (f *fakeApprover) MergeApproved(_ context.Context, actor string, n int, head, ref string, max time.Duration) (string, error) {
	f.calls++
	f.max = max
	if actor != "master" {
		return "", errors.New("actor " + actor)
	}
	return "1796142587131-0", f.err
}

func mcEnv(agent string) func(string) string {
	return func(k string) string {
		switch k {
		case "AGENT_BUS_AGENT":
			return agent
		case "XDG_CONFIG_HOME", "HOME":
			return "/nonexistent-agentbus-test"
		}
		return ""
	}
}

// Any caller but master is refused before the check runs: the yes is not
// consumed by another agent, nor by a shell with no agent.
func TestMergeApprovedRefusesAnAgentCaller(t *testing.T) {
	for _, agent := range []string{"coder", "foureyes", "docs", ""} {
		f := &fakeApprover{}
		var out, errw bytes.Buffer
		if code := runMerge(context.Background(), f, mcEnv(agent), []string{"approved", "42", mcHead, "merge:42:0123456789abcdef"}, &out, &errw); code != 1 || f.calls != 0 {
			t.Fatalf("%q: exit %d, %d checks; %s", agent, code, f.calls, errw.String())
		}
		if !strings.Contains(errw.String(), "master's check") {
			t.Fatalf("%q: %s", agent, errw.String())
		}
	}
}

func TestMergeApprovedUsage(t *testing.T) {
	for _, args := range [][]string{nil, {"approved"}, {"approve", "42", mcHead, "r"}, {"approved", "0", mcHead, "r"}, {"approved", "x", mcHead, "r"},
		{"approved", "42", mcHead[:12], "r"}, {"approved", "42", mcHead, "r", "extra"}} {
		f := &fakeApprover{}
		var out, errw bytes.Buffer
		if code := runMerge(context.Background(), f, mcEnv("master"), args, &out, &errw); code != 2 || f.calls != 0 {
			t.Fatalf("%v: exit %d, %d checks", args, code, f.calls)
		}
	}
}

// master's call reads merge.approval_max (30 minutes by default), exits 0 on
// a pass, 1 with the reason on a refusal.
func TestMergeApprovedMaster(t *testing.T) {
	f := &fakeApprover{}
	var out, errw bytes.Buffer
	if code := runMerge(context.Background(), f, mcEnv("master"), []string{"approved", "42", mcHead, "merge:42:0123456789abcdef"}, &out, &errw); code != 0 || f.max != 30*time.Minute ||
		!strings.Contains(out.String(), "PR 42") {
		t.Fatalf("exit %d, max %v: %s %s", code, f.max, out.String(), errw.String())
	}
	f = &fakeApprover{err: bus.ErrMergeQueueNotCurrent}
	out.Reset()
	errw.Reset()
	if code := runMerge(context.Background(), f, mcEnv("master"), []string{"approved", "42", mcHead, "merge:42:0123456789abcdef"}, &out, &errw); code != 1 || !strings.Contains(errw.String(), "wait for its next pass") || out.Len() != 0 {
		t.Fatalf("a refusal: exit %d %q %q", code, out.String(), errw.String())
	}
}

// End to end on the test broker: the person's yes passes master's check
// once; the replay is refused.
func TestMergeApprovedOnTheBus(t *testing.T) {
	b, _ := dialMain(t)
	b.SetMergeACLCheck(func(context.Context) error { return nil }) // the test broker's default user is on
	ctx := context.Background()
	if _, err := b.AcquireDispatch(ctx, "mq", time.Minute); err != nil {
		t.Fatal(err)
	}
	if err := b.FencedPutMergeQueue(ctx, "mq", bus.MergeQueueRecord{Source: "gh", Items: []bus.MergeItem{{Number: 42, Head: mcHead, Branch: "b", Ready: true, Mergeable: true, Classified: true}}}); err != nil {
		t.Fatal(err)
	}
	ref, _, err := b.TypedMergeApproval(ctx, "charlie", 42, mcHead)
	if err != nil {
		t.Fatal(err)
	}
	args := []string{"approved", "42", mcHead, ref}
	var out, errw bytes.Buffer
	if code := runMerge(ctx, b, mcEnv("master"), args, &out, &errw); code != 0 {
		t.Fatalf("the first check: exit %d %s", code, errw.String())
	}
	errw.Reset()
	if code := runMerge(ctx, b, mcEnv("master"), args, &out, &errw); code != 1 || !strings.Contains(errw.String(), "already used") {
		t.Fatalf("the replay: exit %d %s", code, errw.String())
	}
}

// claude-bp §2.3, end to end: on a guardrail row a plain yes exits 1 with the
// reason and consumes nothing; the guardrail yes passes.
func TestMergeApprovedGuardrailOnTheBus(t *testing.T) {
	b, _ := dialMain(t)
	b.SetMergeACLCheck(func(context.Context) error { return nil })
	ctx := context.Background()
	if _, err := b.AcquireDispatch(ctx, "mq", time.Minute); err != nil {
		t.Fatal(err)
	}
	row := bus.MergeItem{Number: 42, Head: mcHead, Branch: "b", Ready: true, Mergeable: true, Classified: true, Guardrail: []string{"REVIEW.md"}}
	if err := b.FencedPutMergeQueue(ctx, "mq", bus.MergeQueueRecord{Source: "gh", Items: []bus.MergeItem{row}}); err != nil {
		t.Fatal(err)
	}
	plain, _, err := b.TypedMergeApproval(ctx, "charlie", 42, mcHead)
	if err != nil {
		t.Fatal(err)
	}
	var out, errw bytes.Buffer
	if code := runMerge(ctx, b, mcEnv("master"), []string{"approved", "42", mcHead, plain}, &out, &errw); code != 1 || !strings.Contains(errw.String(), "type guardrail") {
		t.Fatalf("a plain yes on a guardrail row: exit %d %s", code, errw.String())
	}
	guard, _, err := b.TypedGuardrailMergeApproval(ctx, "charlie", 42, mcHead)
	if err != nil {
		t.Fatal(err)
	}
	errw.Reset()
	if code := runMerge(ctx, b, mcEnv("master"), []string{"approved", "42", mcHead, guard}, &out, &errw); code != 0 {
		t.Fatalf("the guardrail yes: exit %d %s", code, errw.String())
	}
}
