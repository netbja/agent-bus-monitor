package dispatchsvc

import (
	"context"
	"errors"
	"reflect"
	"strings"
	"testing"

	"github.com/netbja/agent-bus-monitor/bus"
	"github.com/netbja/agent-bus-monitor/mergequeue"
)

// merge-ready step 1b (the person's Q3): an open PR whose head no approval
// names, linked by its request's branch and subject to an approval of an
// older head, is a blocked row: stale when that head is an ancestor of the
// PR's (or master dropped it as superseded), rewritten otherwise, never
// mergeable; the older head and its reviewers named.
func TestMergeQueuePassOlderApprovals(t *testing.T) {
	ctx := context.Background()
	c, b := mqChore(t, "git@github.com:netbja/agent-bus-monitor.git")
	c.scratch = t.TempDir()
	c.getenv = func(k string) string { return map[string]string{"AGENT_BUS_CI_LOOP": "off"}[k] }
	var calls []judgeCall
	c.conflicts = judgeAs(&calls, map[string]mergequeue.Judged{}, "")
	// The task request-priority (mqChore's approve on mqHead) is on the
	// board with the PR's branch; the PR now carries a newer head.
	if err := b.BoardClaim(ctx, "request-priority", "coder", "feat/request-priority"); err != nil {
		t.Fatal(err)
	}
	c.github = func(context.Context, string, []string, bool) ([]mergequeue.PR, error) {
		return []mergequeue.PR{{Number: 309, Title: "request priority", Branch: "feat/request-priority", Head: mqHead2, Base: "main"}}, nil
	}
	present := map[string]bool{mqHead: true, mqHead2: true}
	var fetched []string
	c.hasCommit = func(_ context.Context, _ string, _ []string, h string) (bool, error) { return present[h], nil }
	c.fetchBase = func(_ context.Context, _ string, _ []string, branch string) error {
		if branch != "main" { // the pass fetches its base each time; only a PR's branch counts here
			fetched = append(fetched, branch)
		}
		return nil
	}
	ancestor, ancErr := true, error(nil)
	c.isAncestor = func(_ context.Context, _ string, _ []string, old, cur string) (bool, error) {
		if old != mqHead || cur != mqHead2 {
			t.Fatalf("is-ancestor %s %s", old, cur)
		}
		return ancestor, ancErr
	}
	// reason is the row's older-approval reason (after "CI not read", the loop off).
	reason := func(it bus.MergeItem) string {
		if len(it.Reasons) != 2 || it.Reasons[0] != "CI not read: ci.loop off" {
			t.Fatalf("reasons %q", it.Reasons)
		}
		return it.Reasons[1]
	}
	row := func() bus.MergeItem {
		t.Helper()
		if err := c.pass(ctx, "mq"); err != nil {
			t.Fatal(err)
		}
		rec, err := b.MergeQueue(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if len(rec.Items) != 0 || len(rec.Blocked) != 1 || rec.Unapproved != 1 {
			t.Fatalf("one blocked row, still counted unapproved: %+v", rec)
		}
		return rec.Blocked[0]
	}

	it := row()
	if it.Number != 309 || it.Head != mqHead2 || it.ApprovedHead != mqHead || it.Approval != mergequeue.ApprovalStale || it.Mergeable || it.Ready ||
		!reflect.DeepEqual(it.Approvers, []string{"foureyes"}) || !strings.HasPrefix(reason(it), "stale approval: approved at f98091b, now 2222222 (foureyes)") {
		t.Fatalf("an ancestor: %+v", it)
	}
	if row(); len(fetched) != 0 {
		t.Fatalf("both heads here: no fetch, got %q", fetched)
	}
	ancestor = false
	if it = row(); it.Approval != mergequeue.ApprovalRewritten || it.Mergeable || !strings.HasPrefix(reason(it), "approval on rewritten head: approved at f98091b") {
		t.Fatalf("not an ancestor: %+v", it)
	}
	// The approved head absent while the PR's head is here: rewritten (an
	// ancestor comes with the head it precedes), no is-ancestor asked.
	present[mqHead] = false
	ancErr = errors.New("must not be asked")
	if it = row(); it.Approval != mergequeue.ApprovalRewritten {
		t.Fatalf("the approved head absent: %+v", it)
	}
	// The PR's head absent: fetched by its branch; still absent, git cannot say.
	present[mqHead], present[mqHead2] = true, false
	fetched = nil
	if it = row(); it.Approval != mergequeue.ApprovalOlder || it.ApprovalWhy != "the PR's head is absent here, even after a fetch" ||
		!reflect.DeepEqual(fetched, []string{"feat/request-priority"}) || it.Mergeable {
		t.Fatalf("the PR's head absent: %+v, fetched %q", it, fetched)
	}
	// The fetch brings the PR's head: judged after it (here: an ancestor).
	ancestor, ancErr = true, nil
	c.fetchBase = func(_ context.Context, _ string, _ []string, branch string) error {
		if branch == "feat/request-priority" {
			present[mqHead2] = true
		}
		return nil
	}
	if it = row(); it.Approval != mergequeue.ApprovalStale {
		t.Fatalf("fetched, then judged: %+v", it)
	}
	ancErr = errors.New("is-ancestor broke")
	// is-ancestor fails: older, with why.
	present[mqHead2] = true
	if it = row(); it.Approval != mergequeue.ApprovalOlder || it.ApprovalWhy != "git merge-base --is-ancestor failed" {
		t.Fatalf("is-ancestor failed: %+v", it)
	}
	// git cannot read a head at all.
	c.hasCommit = func(context.Context, string, []string, string) (bool, error) { return false, errors.New("git broke") }
	if it = row(); it.Approval != mergequeue.ApprovalOlder || it.ApprovalWhy != "git cannot read the PR's head" {
		t.Fatalf("no git: %+v", it)
	}
	// Master dropped the approved head as superseded: stale, git not asked.
	if err := b.DropHead(ctx, mqHead, "superseded by #310", "master"); err != nil {
		t.Fatal(err)
	}
	if it = row(); it.Approval != mergequeue.ApprovalStale {
		t.Fatalf("dropped as superseded: %+v", it)
	}

	// The board entry on another branch: no link, no row (Q3: never the
	// branch alone, nor the subject alone).
	c.hasCommit = func(_ context.Context, _ string, _ []string, h string) (bool, error) { return present[h], nil }
	if err := b.BoardClaim(ctx, "request-priority", "coder", "feat/elsewhere"); err != nil {
		t.Fatal(err)
	}
	if err := c.pass(ctx, "mq"); err != nil {
		t.Fatal(err)
	}
	if rec, _ := b.MergeQueue(ctx); len(rec.Blocked) != 0 || rec.Unapproved != 1 {
		t.Fatalf("the subject alone: %+v", rec)
	}
}
