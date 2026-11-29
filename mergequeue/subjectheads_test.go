package mergequeue

import (
	"testing"

	"github.com/netbja/agent-bus-monitor/bus"
)

// The approved head of each subject, as the roll-up decides it, and when
// (cleaning-up-agents §8.4's name match).
func TestApprovedSubjects(t *testing.T) {
	vs := []bus.Verdict{
		{Subject: "t1", Author: "coder", Reviewer: "foureyes", Decision: "reject", Head: hA, TS: 1},
		{Subject: "t1", Author: "coder", Reviewer: "foureyes", Decision: "approve", Head: hB, TS: 5},
		{Subject: "t2", Author: "coder", Reviewer: "foureyes", Decision: "approve", Head: hA, TS: 3},
		{Subject: "t2", Author: "coder", Reviewer: "codex", Decision: "reject", Head: hA, TS: 4},
		{Subject: "t3", Author: "coder", Reviewer: "foureyes", Decision: "approve", TS: 6}, // no head
		{Subject: "t4", Author: "coder", Reviewer: "coder", Decision: "approve", Head: hA, TS: 7},
	}
	got := ApprovedSubjects(vs)
	if len(got) != 1 || got["t1"] != (SubjectHead{Head: hB, At: 5}) {
		t.Fatalf("%+v", got)
	}
}
