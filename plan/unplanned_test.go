package plan

import (
	"reflect"
	"testing"

	"github.com/netbja/agent-bus-monitor/bus"
	"github.com/netbja/agent-bus-monitor/mergequeue"
)

func uplHead(c byte) string {
	b := make([]byte, 40)
	for i := range b {
		b[i] = c
	}
	return string(b)
}

// plan-lifecycle §A3: what merged while the plan was active and belongs to
// no task. A request closed on merge (or Merged) after the load whose
// provenance is no task of the plan, attached to none, matching none by
// board or id; an off-bus PR no request references (number, branch, head or
// merge commit), attached to none; never an ignored PR.
func TestUnplanned(t *testing.T) {
	const load = int64(1000)
	f := File{Plan: "v", Tasks: []Task{{ID: "a", Title: "A", Owner: "coder"}, {ID: "b", Title: "B", Owner: "coder", Board: "b-impl"}}}
	req := func(prov string, merged *bus.Merged, closed *bus.MergeClose, branch, commit string) bus.BoardEntry {
		return bus.BoardEntry{Owner: "coder", State: "done", Updated: 2, Branch: branch,
			Request: &bus.RequestInfo{Provenance: prov, Merged: merged, ClosedOnMerge: closed, Commit: commit, Branch: branch}}
	}
	in := Inputs{
		Board: map[string]bus.BoardEntry{
			"plan-a":   req("plan:a", &bus.Merged{Head: uplHead('1'), PR: 801, At: 2000}, nil, "coder/a", uplHead('1')),      // provenance: planned
			"b-impl":   req("", nil, &bus.MergeClose{Head: uplHead('2'), PR: 802}, "coder/b", ""),                            // the board field: planned
			"a":        req("", &bus.Merged{Head: uplHead('3'), PR: 803, At: 2000}, nil, "coder/a2", ""),                     // the id: planned
			"own-x":    req("own", &bus.Merged{Head: uplHead('4'), PR: 804, At: 3000}, nil, "coder/x", uplHead('4')),         // --own: unplanned
			"fix-y":    req("", &bus.Merged{Head: uplHead('5'), PR: 805, At: 2500}, nil, "coder/y", ""),                      // no provenance: unplanned
			"old-z":    req("", &bus.Merged{Head: uplHead('6'), PR: 806, At: 500}, nil, "coder/z", ""),                       // before the load
			"attached": req("", &bus.Merged{Head: uplHead('7'), PR: 807, At: 2000}, nil, "coder/at", ""),                     // attached to a
			"open-w":   {Owner: "coder", State: "accepted", Request: &bus.RequestInfo{Provenance: "own", Branch: "coder/w"}}, // not merged
			"other-p":  req("plan:not-in-this-plan", &bus.Merged{Head: uplHead('8'), PR: 808, At: 2000}, nil, "coder/p", ""), // another plan's task
		},
		Facts: map[string]Fact{"a": {Attached: []bus.PlanAttachment{{Item: "req:attached"}, {Item: "pr:950"}}}},
	}
	merged := []mergequeue.MergedPR{
		{Number: 900, Title: "a hotfix", URL: "u900", Branch: "hotfix/x", Head: uplHead('9'), MergeCommit: uplHead('c'), MergedAt: 4000}, // off-bus
		{Number: 804, Branch: "coder/x", Head: uplHead('4'), MergedAt: 3000},                                                             // the --own request's: by number
		{Number: 910, Branch: "coder/y", Head: uplHead('d'), MergedAt: 3000},                                                             // fix-y's branch
		{Number: 911, Branch: "elsewhere", Head: uplHead('1'), MergedAt: 3000},                                                           // plan-a's recorded commit
		{Number: 912, Branch: "elsewhere2", Head: uplHead('e'), MergeCommit: uplHead('4'), MergedAt: 3000},                               // a merge commit a request recorded
		{Number: 950, Branch: "attached-pr", Head: uplHead('f'), MergedAt: 3000},                                                         // attached by pr:950
		{Number: 960, Branch: "docs/notes", Head: uplHead('a'), MergedAt: 3000},                                                          // ignored
	}
	got := Unplanned(f, in, load, map[int]bool{960: true}, merged)
	want := []bus.UnplannedItem{
		{Key: "pr:900", Source: bus.UnplannedOffBus, PR: 900, Title: "a hotfix", Head: uplHead('9'), URL: "u900", MergedAt: 4000},
		{Key: "req:fix-y", Source: bus.UnplannedRequest, Task: "fix-y", PR: 805, Head: uplHead('5'), MergedAt: 2500},
		{Key: "req:other-p", Source: bus.UnplannedRequest, Task: "other-p", PR: 808, Head: uplHead('8'), MergedAt: 2000},
		{Key: "req:own-x", Source: bus.UnplannedRequest, Task: "own-x", PR: 804, Head: uplHead('4'), MergedAt: 3000},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got\n%+v\nwant\n%+v", got, want)
	}
	// A request's PR ignored drops it too; with no forge read, the board only.
	if got := Unplanned(f, in, load, map[int]bool{805: true}, nil); len(got) != 2 || got[0].Key != "req:other-p" || got[1].Key != "req:own-x" {
		t.Fatalf("ignored request, no forge: %+v", got)
	}
	// A close on merge with no Merged: its time is the entry's update (seconds).
	in.Board["closed-q"] = bus.BoardEntry{Owner: "coder", State: "done", Updated: 5, Request: &bus.RequestInfo{ClosedOnMerge: &bus.MergeClose{Head: uplHead('b'), PR: 813}}}
	got = Unplanned(f, in, load, nil, nil)
	found := false
	for _, it := range got {
		if it.Key == "req:closed-q" && it.MergedAt == 5000 && it.PR == 813 {
			found = true
		}
	}
	if !found {
		t.Fatalf("a close on merge: %+v", got)
	}
}

// Each reference alone keeps an off-bus PR out: its number in a request's
// Merged, the request's review or work branch, its recorded commit, its
// merged head. A PR merged before the load is never listed.
func TestUnplannedEachReference(t *testing.T) {
	const load = int64(1000)
	f := File{Plan: "v", Tasks: []Task{{ID: "a", Title: "A", Owner: "coder"}}}
	in := Inputs{Board: map[string]bus.BoardEntry{
		"by-pr":     {Owner: "c", State: "done", Request: &bus.RequestInfo{Provenance: "plan:a", Merged: &bus.Merged{PR: 11, At: 2000}}},
		"by-branch": {Owner: "c", State: "accepted", Request: &bus.RequestInfo{Provenance: "plan:a", Branch: "rb"}},
		"by-work":   {Owner: "c", State: "accepted", Request: &bus.RequestInfo{Provenance: "plan:a", WorkBranch: "wb"}},
		"by-commit": {Owner: "c", State: "accepted", Request: &bus.RequestInfo{Provenance: "plan:a", Commit: uplHead('3')}},
		"by-head":   {Owner: "c", State: "done", Request: &bus.RequestInfo{Provenance: "plan:a", ClosedOnMerge: &bus.MergeClose{Head: uplHead('4')}}},
	}}
	merged := []mergequeue.MergedPR{
		{Number: 11, Branch: "x11", Head: uplHead('a'), MergedAt: 3000},
		{Number: 12, Branch: "rb", Head: uplHead('b'), MergedAt: 3000},
		{Number: 13, Branch: "wb", Head: uplHead('c'), MergedAt: 3000},
		{Number: 14, Branch: "x14", Head: uplHead('3'), MergedAt: 3000},
		{Number: 15, Branch: "x15", Head: uplHead('4'), MergedAt: 3000},
		{Number: 16, Branch: "x16", Head: uplHead('d'), MergedAt: 500},  // before the load
		{Number: 17, Branch: "x17", Head: uplHead('e'), MergedAt: 3000}, // nobody's
	}
	got := Unplanned(f, in, load, nil, merged)
	if len(got) != 1 || got[0].Key != "pr:17" {
		t.Fatalf("%+v", got)
	}
}
