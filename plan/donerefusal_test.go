package plan

import (
	"strings"
	"testing"

	"github.com/netbja/agent-bus-monitor/bus"
)

// plan done on a task with linked work is refused: its state comes from
// that work (plan-lifecycle §A2). The exception: every linked request done
// with no recorded commit, which nothing can show merged. A request with a
// commit, an open one, a PR or a request attached keep the refusal.
func TestDoneRefusal(t *testing.T) {
	const sha = "1111111111111111111111111111111111111111"
	done := func(commit string) bus.BoardEntry {
		return bus.BoardEntry{State: "done", Request: &bus.RequestInfo{Provenance: "plan:t", Commit: commit, CreatedAt: 1}}
	}
	refused := "t has linked work: its state comes from it"
	for _, c := range []struct {
		name  string
		board map[string]bus.BoardEntry
		fact  Fact
		task  Task
		want  string
	}{
		{"no linked work", map[string]bus.BoardEntry{}, Fact{}, Task{ID: "t"}, ""},
		{"done, no commit: the exception", map[string]bus.BoardEntry{"t-1": done(""), "t-2": done("")}, Fact{}, Task{ID: "t"}, ""},
		{"done with a commit", map[string]bus.BoardEntry{"t-1": done(""), "t-2": done(sha)}, Fact{}, Task{ID: "t"}, refused},
		{"one open", map[string]bus.BoardEntry{"t-1": done(""), "t-2": {State: "accepted", Request: &bus.RequestInfo{Provenance: "plan:t", CreatedAt: 2}}}, Fact{}, Task{ID: "t"}, refused},
		{"a PR attached", map[string]bus.BoardEntry{}, Fact{Attached: []bus.PlanAttachment{{Item: "pr:7"}}}, Task{ID: "t"}, refused},
		{"a request attached, done, no commit", map[string]bus.BoardEntry{"old": {State: "done", Request: &bus.RequestInfo{}}}, Fact{Attached: []bus.PlanAttachment{{Item: "req:old"}}}, Task{ID: "t"}, refused},
		// Found by its board field or its id: derived as before, plan done its record.
		{"its board field, open", map[string]bus.BoardEntry{"t-impl": {State: "review", Request: &bus.RequestInfo{}}}, Fact{}, Task{ID: "t", Board: "t-impl"}, ""},
		{"its id, open", map[string]bus.BoardEntry{"t": {State: "accepted", Request: &bus.RequestInfo{}}}, Fact{}, Task{ID: "t"}, ""},
	} {
		err := DoneRefusal(c.task, c.fact, Inputs{Board: c.board})
		switch {
		case c.want == "" && err != nil:
			t.Errorf("%s: refused: %v", c.name, err)
		case c.want != "" && (err == nil || !strings.Contains(err.Error(), c.want)):
			t.Errorf("%s: %v, want %q", c.name, err, c.want)
		}
	}
}
