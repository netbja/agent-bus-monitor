package dispatchsvc

import (
	"context"
	"errors"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/netbja/agent-bus-monitor/bus"
	"github.com/netbja/agent-bus-monitor/internal/bustest"
	"github.com/netbja/agent-bus-monitor/mergequeue"
)

// plan-lifecycle step 2a (§A3) in the merge queue's pass: the forge's merged
// PRs no request references are off-bus items, a merged request no task
// links a request item; a failed or cut read keeps the previous off-bus
// items; another forge, or no gh, reads no forge and says so; no plan, no
// write.
func TestMergeQueuePassUnplanned(t *testing.T) {
	ctx := context.Background()
	c, b := mqChore(t, "git@github.com:netbja/agent-bus-monitor.git")
	c.getenv = func(k string) string { return map[string]string{"AGENT_BUS_CI_LOOP": "off"}[k] }
	r, err := bustest.Connect("") // the test broker mqChore opened
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	pass := func() bus.Unplanned {
		t.Helper()
		if err := c.pass(ctx, "mq"); err != nil {
			t.Fatal(err)
		}
		u, err := b.PlanUnplanned(ctx)
		if err != nil {
			t.Fatal(err)
		}
		return u
	}
	var calls []string
	merged := []mergequeue.MergedPR{
		{Number: 900, Title: "a hotfix", Branch: "hotfix/x", Head: strings.Repeat("9", 40), MergedAt: time.Now().UnixMilli()},
		{Number: 901, Title: "planned", Branch: "coder/planned", Head: strings.Repeat("8", 40), MergedAt: time.Now().UnixMilli()},
	}
	var mergedErr error
	c.githubMerged = func(_ context.Context, _ string, _ []string, base string, since time.Time) ([]mergequeue.MergedPR, error) {
		calls = append(calls, base+"@"+since.Format(time.RFC3339Nano))
		return merged, mergedErr
	}

	// No plan: nothing judged, nothing written, no forge call.
	if err := c.pass(ctx, "mq"); err != nil {
		t.Fatal(err)
	}
	if n, _ := r.Exists(ctx, bus.PlanUnplannedKey(b.Project())).Result(); n != 0 || len(calls) != 0 {
		t.Fatalf("no plan: key %d, calls %q", n, calls)
	}
	if err := b.LoadPlan(ctx, "p.json", "abc1234", []byte(`{"plan":"v","tasks":[{"id":"a","title":"A","owner":"coder"}]}`), []string{"a"}); err != nil {
		t.Fatal(err)
	}
	rec, _, _ := b.Plan(ctx)
	now := rec.LoadedAt + 1000 // merged after the load
	merged[0].MergedAt, merged[1].MergedAt = now, now
	// A --plan request for a (planned, its branch coder/planned) and an --own
	// one merged since the load (unplanned): raw board JSON, never a struct.
	for task, js := range map[string]string{
		"plan-a": `{"owner":"coder","state":"done","updated":1,"branch":"coder/planned","request":{"id":"1-0","provenance":"plan:a","branch":"coder/planned","merged":{"head":"` + strings.Repeat("8", 40) + `","base":"main","pr":901,"at":` + strconv.FormatInt(now, 10) + `}}}`,
		"own-x":  `{"owner":"coder","state":"done","updated":1,"request":{"id":"2-0","provenance":"own","merged":{"head":"` + strings.Repeat("7", 40) + `","base":"main","pr":902,"at":` + strconv.FormatInt(now, 10) + `}}}`,
	} {
		if err := r.HSet(ctx, bus.BoardKey(b.Project()), task, js).Err(); err != nil {
			t.Fatal(err)
		}
	}
	u := pass()
	if len(u.Items) != 2 || u.Items[0].Key != "pr:900" || u.Items[0].Source != bus.UnplannedOffBus || u.Items[1].Key != "req:own-x" || u.Notice != "" {
		t.Fatalf("gh: %+v", u)
	}
	if len(calls) != 1 || calls[0] != "main@"+time.UnixMilli(rec.LoadedAt).Format(time.RFC3339Nano) {
		t.Fatalf("the forge's call (base, since the load): %q", calls)
	}
	// A failed read and a cut one: the off-bus item stays, said in the notice.
	for _, e := range []error{errors.New("gh: 502"), mergequeue.ErrIncomplete} {
		mergedErr = e
		if u = pass(); len(u.Items) != 2 || u.Items[0].Key != "pr:900" || !strings.HasPrefix(u.Notice, "off-bus PRs not read this pass: ") {
			t.Fatalf("%v: %+v", e, u)
		}
	}
	mergedErr = nil
	// An ignored PR is not listed by the pass (the set alone, no sort).
	if err := r.SAdd(ctx, bus.PlanIgnoreKey(b.Project()), 900).Err(); err != nil {
		t.Fatal(err)
	}
	r.HDel(ctx, bus.PlanUnplannedKey(b.Project()), "pr:900")
	if u = pass(); len(u.Items) != 1 || u.Items[0].Key != "req:own-x" {
		t.Fatalf("ignored: %+v", u)
	}
	// plan ignore is a sort (step 2b): the item stays, sorted, so busmon
	// shows who ignored it; its undo lists it again as unsorted work.
	r.SRem(ctx, bus.PlanIgnoreKey(b.Project()), 900)
	if u = pass(); len(u.Items) != 2 {
		t.Fatalf("unignored: %+v", u)
	}
	if _, err := b.SortUnplanned(ctx, bus.Sort{Action: bus.SortIgnore, Item: "pr:900", By: "master", Reason: "a release"}); err != nil {
		t.Fatal(err)
	}
	if u = pass(); len(u.Items) != 2 || u.Items[0].Key != "pr:900" || u.Items[0].Sort == nil || u.Items[0].Sort.Action != bus.SortIgnore {
		t.Fatalf("ignored by a sort: %+v", u)
	}
	if _, err := b.SortUnplanned(ctx, bus.Sort{Action: bus.SortUnignore, Item: "pr:900", By: "master", Reason: "wrong one"}); err != nil {
		t.Fatal(err)
	}
	if u = pass(); len(u.Items) != 2 || u.Items[0].Sort == nil || u.Items[0].Sort.Action != bus.SortUnignore {
		t.Fatalf("unignored by a sort: %+v", u)
	}
	r.HDel(ctx, bus.PlanUnplannedKey(b.Project()), "pr:900")
	r.SAdd(ctx, bus.PlanIgnoreKey(b.Project()), 900)
	// No gh: no forge call, the board only, the notice.
	calls = nil
	c.hasGH = func([]string) bool { return false }
	if u = pass(); len(calls) != 0 || u.Notice != "off-bus PRs not read: no forge reader for github (gh missing)" || len(u.Items) != 1 {
		t.Fatalf("no gh: %+v %q", u, calls)
	}
	// A local forge: the same.
	c2, b2 := mqChore(t, "/srv/git/r.git")
	c2.githubMerged = c.githubMerged
	if err := b2.LoadPlan(ctx, "p.json", "abc1234", []byte(`{"plan":"v","tasks":[{"id":"a","title":"A","owner":"coder"}]}`), []string{"a"}); err != nil {
		t.Fatal(err)
	}
	if err := c2.pass(ctx, "mq"); err != nil {
		t.Fatal(err)
	}
	if u, _ = b2.PlanUnplanned(ctx); len(calls) != 0 || u.Notice != "off-bus PRs not read: no forge reader for local" {
		t.Fatalf("local: %+v %q", u, calls)
	}
}
