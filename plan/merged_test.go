package plan

import (
	"testing"

	"github.com/netbja/agent-bus-monitor/bus"
)

// Each fact that names a merge, and a done that names none.
func TestWasMerged(t *testing.T) {
	const head = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	board := func(r *bus.RequestInfo) Inputs {
		return Inputs{Board: map[string]bus.BoardEntry{"t": {State: "done", Request: r}}}
	}
	for _, c := range []struct {
		name string
		r    Row
		in   Inputs
		want bool
	}{
		{"recorded, nothing else", Row{State: Done, Recorded: true}, Inputs{}, false},
		{"a pull request", Row{State: Done, PR: 3}, Inputs{}, true},
		{"a delivered ref", Row{State: Done, Ref: "coder/t@abc1234"}, Inputs{}, true},
		{"its request closed by the merge", Row{State: Done}, board(&bus.RequestInfo{ClosedOnMerge: &bus.MergeClose{Head: head}}), true},
		{"its request found merged", Row{State: Done}, board(&bus.RequestInfo{Merged: &bus.Merged{Head: head}}), true},
		{"its request done, not merged", Row{State: Done}, board(&bus.RequestInfo{}), false},
		{"an untracked entry", Row{State: Done}, board(nil), false},
		{"a pull request attached", Row{State: Done}, Inputs{Facts: map[string]Fact{"t": {Attached: []bus.PlanAttachment{{Item: "pr:9"}}}}}, true},
		{"not done", Row{State: InReview, PR: 3}, Inputs{}, false},
	} {
		c.r.Task.ID = "t"
		if got := WasMerged(c.r, c.in); got != c.want {
			t.Errorf("%s: %v, want %v", c.name, got, c.want)
		}
	}
}
