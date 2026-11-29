package dispatchsvc

import (
	"context"
	"reflect"
	"testing"
	"time"

	"github.com/netbja/agent-bus-monitor/bus"
	"github.com/netbja/agent-bus-monitor/mergequeue"
)

// mqHead2 is a second approved head (another PR).
const mqHead2 = "2222222222222222222222222222222222222222"

// merge-ready step 1 (spec docs/superpowers/specs/2026-11-29-merge-ready-design.md §3, §4):
// the pass stores each row's verdict. A conflict state is clean only on
// git's word this pass, a conflicting approved PR is a blocked row, not
// absent, and a CI loop that failed this pass never leaves a row green.
func TestMergeQueuePassJudgesRows(t *testing.T) {
	ctx := context.Background()
	c, b := mqChore(t, "git@github.com:netbja/agent-bus-monitor.git")
	c.scratch = t.TempDir()
	env := map[string]string{"AGENT_BUS_CI_LOOP": "off"}
	c.getenv = func(k string) string { return env[k] }
	pass := func() bus.MergeQueueRecord {
		t.Helper()
		if err := c.pass(ctx, "mq"); err != nil {
			t.Fatal(err)
		}
		rec, err := b.MergeQueue(ctx)
		if err != nil {
			t.Fatal(err)
		}
		return rec
	}
	var calls []judgeCall

	// Clean by git, one approval, CI not read (the loop off).
	c.conflicts = judgeAs(&calls, map[string]mergequeue.Judged{"#309": {}}, "")
	rec := pass()
	if len(rec.Items) != 1 {
		t.Fatalf("one item: %+v", rec)
	}
	it := rec.Items[0]
	if it.Conflict != mergequeue.ConflictClean || it.CI != mergequeue.CIUnread || it.CIWhy != "ci.loop off" || it.Ready || it.Mergeable ||
		!reflect.DeepEqual(it.Reasons, []string{"CI not read: ci.loop off", "1 approval"}) {
		t.Fatalf("clean, one approval, CI unread: %+v", it)
	}
	// A second independent approve on the head: amber on CI alone, m allowed.
	if _, err := b.AppendVerdict(ctx, bus.Verdict{Subject: "request-priority", Author: "coder", Reviewer: "reviewer-codex", Decision: "approve", Head: mqHead, Message: "ok"}); err != nil {
		t.Fatal(err)
	}
	if it = pass().Items[0]; it.Ready || !it.Mergeable || !reflect.DeepEqual(it.Reasons, []string{"CI not read: ci.loop off"}) {
		t.Fatalf("two approvals, CI unread: %+v", it)
	}

	// Conflicting by git: out of the queue, a blocked row with its verdict.
	c.conflicts = judgeAs(&calls, map[string]mergequeue.Judged{"#309": {Conflict: true, Files: []string{"f"}}}, "")
	rec = pass()
	if len(rec.Items) != 0 || len(rec.Conflicting) != 1 || len(rec.Blocked) != 1 {
		t.Fatalf("a conflict: %+v", rec)
	}
	if bl := rec.Blocked[0]; bl.Number != 309 || bl.Title != "request priority" || bl.Conflict != mergequeue.ConflictFound || bl.Mergeable ||
		len(bl.Reasons) == 0 || bl.Reasons[0] != "conflict with main" || len(bl.Approvers) != 2 {
		t.Fatalf("the blocked row: %+v", bl)
	}

	// Not judged (the item's own why): amber, never ready, never mergeable.
	c.conflicts = judgeAs(&calls, map[string]mergequeue.Judged{"#309": {Why: "not checked this pass (time): next pass"}}, "")
	if it = pass().Items[0]; it.Conflict != mergequeue.ConflictUnknown || it.ConflictWhy != "not checked this pass (time): next pass" || it.Mergeable ||
		it.Reasons[0] != "conflict not checked: not checked this pass (time): next pass" {
		t.Fatalf("not judged: %+v", it)
	}
	// The whole check failed: every item unknown with that why; a PR the
	// forge flags is a blocked row on the forge's word.
	c.conflicts = judgeAs(&calls, nil, "git too old for the conflict check")
	if it = pass().Items[0]; it.Conflict != mergequeue.ConflictUnknown || it.ConflictWhy != "git too old for the conflict check" || it.Mergeable {
		t.Fatalf("no check: %+v", it)
	}
	c.github = func(context.Context, string, []string, bool) ([]mergequeue.PR, error) {
		return []mergequeue.PR{{Number: 309, Title: "request priority", Branch: "feat/request-priority", Head: mqHead, Base: "main", Conflicting: true}}, nil
	}
	if rec = pass(); len(rec.Items) != 0 || len(rec.Blocked) != 1 || rec.Blocked[0].Conflict != mergequeue.ConflictFound {
		t.Fatalf("flagged, no check: %+v", rec)
	}
	// Flagged, git could not judge it (its own why): blocked on the forge's word.
	c.conflicts = judgeAs(&calls, map[string]mergequeue.Judged{"#309": {Why: "the head is absent here"}}, "")
	if rec = pass(); len(rec.Items) != 0 || len(rec.Blocked) != 1 || rec.Blocked[0].Conflict != mergequeue.ConflictFound || rec.Blocked[0].Mergeable {
		t.Fatalf("flagged, not judged: %+v", rec)
	}
	// Flagged onto another base: never judged here, blocked on the forge's word.
	c.github = func(context.Context, string, []string, bool) ([]mergequeue.PR, error) {
		return []mergequeue.PR{{Number: 309, Title: "request priority", Branch: "feat/request-priority", Head: mqHead, Base: "release", Conflicting: true}}, nil
	}
	if rec = pass(); len(rec.Items) != 0 || len(rec.Blocked) != 1 || rec.Blocked[0].Conflict != mergequeue.ConflictFound {
		t.Fatalf("flagged onto release: %+v", rec)
	}
	c.github = func(context.Context, string, []string, bool) ([]mergequeue.PR, error) {
		return []mergequeue.PR{{Number: 309, Title: "request priority", Branch: "feat/request-priority", Head: mqHead, Base: "main", Conflicting: true}}, nil
	}
	// No conflict check at all: unknown, flagged still blocked.
	c.conflicts = nil
	if rec = pass(); len(rec.Blocked) != 1 || rec.Blocked[0].Conflict != mergequeue.ConflictFound {
		t.Fatalf("flagged, no checker: %+v", rec)
	}
	c.github = func(context.Context, string, []string, bool) ([]mergequeue.PR, error) {
		return []mergequeue.PR{{Number: 309, Title: "request priority", Branch: "feat/request-priority", Head: mqHead, Base: "main"}}, nil
	}
	if it = pass().Items[0]; it.Conflict != mergequeue.ConflictUnknown || it.ConflictWhy != "conflict check not run" {
		t.Fatalf("no checker: %+v", it)
	}
	// Onto another base: unknown, named.
	c.conflicts = judgeAs(&calls, map[string]mergequeue.Judged{"#309": {}}, "")
	c.github = func(context.Context, string, []string, bool) ([]mergequeue.PR, error) {
		return []mergequeue.PR{{Number: 309, Title: "request priority", Branch: "feat/request-priority", Head: mqHead, Base: "release"}}, nil
	}
	if it = pass().Items[0]; it.Conflict != mergequeue.ConflictUnknown || it.ConflictWhy != "onto release: not checked against main" {
		t.Fatalf("another base: %+v", it)
	}

	// The CI loop on: the rollup read gives the state; green and clean with
	// two approvals is ready.
	delete(env, "AGENT_BUS_CI_LOOP")
	c.readBase = func(context.Context, string, []string, string) (mergequeue.Base, error) {
		return mergequeue.Base{}, nil
	}
	c.github = func(_ context.Context, _ string, _ []string, checks bool) ([]mergequeue.PR, error) {
		pr := mergequeue.PR{Number: 309, Title: "request priority", Branch: "feat/request-priority", Head: mqHead, Base: "main"}
		if checks {
			pr.Checks = []mergequeue.Check{{Name: "build", At: time.Unix(1, 0)}}
		}
		return []mergequeue.PR{pr}, nil
	}
	rec = pass()
	if rec.CI != "" {
		t.Fatalf("the CI loop failed: %q", rec.CI)
	}
	if it = rec.Items[0]; it.CI != mergequeue.CIGreen || !it.Ready || !it.Mergeable || len(it.Reasons) != 0 {
		t.Fatalf("green, clean, two approvals: %+v", it)
	}
	// The loop fails this pass (a red PR's base read fails, rec.CI set): a
	// green row beside it is "CI not read", never ready. Judge runs after
	// the loop.
	if _, err := b.AppendVerdict(ctx, bus.Verdict{Subject: "other", Author: "coder", Reviewer: "foureyes", Decision: "approve", Head: mqHead2, Message: "ok"}); err != nil {
		t.Fatal(err)
	}
	c.readBase = func(context.Context, string, []string, string) (mergequeue.Base, error) {
		return mergequeue.Base{}, context.DeadlineExceeded
	}
	c.github = func(_ context.Context, _ string, _ []string, checks bool) ([]mergequeue.PR, error) {
		green := mergequeue.PR{Number: 309, Title: "request priority", Branch: "feat/request-priority", Head: mqHead, Base: "main",
			Checks: []mergequeue.Check{{Name: "build", At: time.Unix(1, 0)}}}
		red := mergequeue.PR{Number: 310, Title: "other", Branch: "feat/other", Head: mqHead2, Base: "main",
			Checks: []mergequeue.Check{{Name: "build", Failed: true, At: time.Unix(1, 0)}}}
		return []mergequeue.PR{green, red}, nil
	}
	c.conflicts = judgeAs(&calls, map[string]mergequeue.Judged{"#309": {}, "#310": {}}, "")
	rec = pass()
	if rec.CI == "" {
		t.Fatalf("the base read failed, yet no CI failure: %+v", rec)
	}
	byN := map[int]bus.MergeItem{}
	for _, x := range rec.Items {
		byN[x.Number] = x
	}
	if g := byN[309]; g.Ready || g.CI != mergequeue.CIUnread || g.CIWhy != "CI read failed" || !g.Mergeable {
		t.Fatalf("the green row under a failed loop: %+v", g)
	}
	if r := byN[310]; r.CI != mergequeue.CIRed || r.Mergeable {
		t.Fatalf("the red row: %+v", r)
	}
}
