package plan

import (
	"testing"

	"github.com/netbja/agent-bus-monitor/bus"
)

const rsHead = "cccccccccccccccccccccccccccccccccccccccc"

// G8 (board-plan refinements §1.5): a task with no board or review field is
// reviewed under its id, as this team names subjects, so its verdicts
// count; a verdict under any other subject never does.
func TestDeriveReadsTheTaskIDAsItsSubject(t *testing.T) {
	const check = "go test ./plan passes"
	quoted := "check: " + check + " => exit 0 at " + rsHead
	for _, c := range []struct {
		name    string
		task    Task
		subject string
		verdict string
	}{
		{"ungated, under its id", Task{ID: "t", Title: "T", Owner: "coder"}, "t", Approved},
		{"ungated, under another subject", Task{ID: "t", Title: "T", Owner: "coder"}, "t-other", ""},
		{"gated, under its id, the check quoted", Task{ID: "t", Title: "T", Owner: "coder", Check: check}, "t", Approved},
		{"gated, under another subject", Task{ID: "t", Title: "T", Owner: "coder", Check: check}, "kanban-t", ""},
		{"a board field still wins over the id", Task{ID: "t", Title: "T", Owner: "coder", Board: "b"}, "t", ""},
	} {
		in := linkedIn(map[string]bus.BoardEntry{}, bus.Verdict{Subject: c.subject, Author: "coder", Reviewer: "foureyes", Decision: "approve", Head: rsHead, Message: quoted})
		in.Facts["t"] = Fact{}
		r := Derive(File{Tasks: []Task{c.task}}, in)[0]
		if r.Verdict != c.verdict {
			t.Errorf("%s: verdict %q (state %s, %q), want %q", c.name, r.Verdict, r.State, r.Reason, c.verdict)
		}
	}
}

// The merge queue is read under the same subject: an approved task with no
// board field, queued under its id, waits on the person's merge.
func TestQueuedUnderTheTaskID(t *testing.T) {
	in := linkedIn(map[string]bus.BoardEntry{}, bus.Verdict{Subject: "t", Author: "coder", Reviewer: "foureyes", Decision: "approve", Head: rsHead})
	in.Facts["t"] = Fact{}
	in.Merge = map[string]bus.MergeItem{"t": {Branch: "coder/t"}}
	r := Derive(File{Tasks: []Task{{ID: "t", Title: "T", Owner: "coder"}}}, in)[0]
	if r.State != Waiting || r.Reason != "merge coder/t" {
		t.Errorf("queued under its id: %s %q", r.State, r.Reason)
	}
}
