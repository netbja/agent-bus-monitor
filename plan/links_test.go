package plan

import (
	"slices"
	"testing"

	"github.com/netbja/agent-bus-monitor/bus"
)

// A task finds its work by the first rule that finds one (plan-lifecycle
// §A1): its requests by provenance, oldest first; else what was attached by
// hand; else its board field's entry; else the entry named as the task.
func TestLinks(t *testing.T) {
	req := func(prov string, at int64) bus.BoardEntry {
		return bus.BoardEntry{State: "done", Request: &bus.RequestInfo{Provenance: prov, CreatedAt: at}}
	}
	board := map[string]bus.BoardEntry{
		"wip-limit-step2": req("plan:wip-limit", 200),
		"wip-limit-step1": req("plan:wip-limit", 100),
		"other":           req("plan:other-task", 50),
		"own-idea":        req("own", 10),
		"quiet-old":       {State: "done"},
		"quiet":           {State: "done"},
		"named":           {State: "accepted"},
	}
	in := Inputs{Board: board}
	cases := []struct {
		name string
		task Task
		fact Fact
		want []Link
	}{
		{"provenance, oldest first, over every other rule", Task{ID: "wip-limit", Board: "quiet"},
			Fact{Attached: []bus.PlanAttachment{{Item: "pr:7"}}},
			[]Link{{Rule: LinkProvenance, Task: "wip-limit-step1"}, {Rule: LinkProvenance, Task: "wip-limit-step2"}}},
		{"attached, over the board field", Task{ID: "quiet-update", Board: "quiet"},
			Fact{Attached: []bus.PlanAttachment{{Item: "req:quiet-old"}, {Item: "pr:817"}}},
			[]Link{{Rule: LinkAttached, Task: "quiet-old"}, {Rule: LinkAttached, PR: 817}}},
		{"the board field", Task{ID: "quiet-update", Board: "quiet"}, Fact{}, []Link{{Rule: LinkBoard, Task: "quiet"}}},
		{"the board field names no entry: the id", Task{ID: "named", Board: "gone"}, Fact{}, []Link{{Rule: LinkID, Task: "named"}}},
		{"the id", Task{ID: "named"}, Fact{}, []Link{{Rule: LinkID, Task: "named"}}},
		{"nothing", Task{ID: "nowhere"}, Fact{}, nil},
		{"an attachment it cannot read is no link", Task{ID: "nowhere"}, Fact{Attached: []bus.PlanAttachment{{Item: "junk"}, {Item: "pr:0"}, {Item: "req:Bad Name"}}}, nil},
	}
	for _, c := range cases {
		if got := Links(c.task, c.fact, in); !slices.Equal(got, c.want) {
			t.Errorf("%s: %+v, want %+v", c.name, got, c.want)
		}
	}
}
