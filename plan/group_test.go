package plan

import (
	"testing"

	"github.com/netbja/agent-bus-monitor/bus"
)

func st(id string, s State, after ...string) Row {
	return Row{Task: Task{ID: id, Title: id, Owner: "coder", After: after}, State: s}
}

// plan-lifecycle §B1: a group's state, one case per rule, in order; 2 of 3
// done reads "in progress", never "todo".
func TestGroupState(t *testing.T) {
	for _, c := range []struct {
		name string
		rows []Row
		want string
	}{
		{"all done", []Row{st("a", Done), st("b", Done)}, GroupDone},
		{"for you over blocked", []Row{st("a", Waiting), st("b", Blocked), st("c", InProgress)}, GroupForYou},
		{"blocked over in hand", []Row{st("a", Blocked), st("b", InProgress)}, GroupBlocked},
		{"in hand", []Row{st("a", InReview), st("b", Upcoming)}, GroupInProgress},
		{"answered is in hand", []Row{st("a", Answered), st("b", Upcoming)}, GroupInProgress},
		{"2 of 3 done", []Row{st("a", Done), st("b", Done), st("c", Upcoming)}, GroupInProgress},
		{"nothing started", []Row{st("a", Upcoming), st("b", Upcoming, "a")}, GroupTodo},
		{"empty", nil, GroupTodo},
	} {
		if got := GroupState(c.rows); got != c.want {
			t.Errorf("%s: %q, want %q", c.name, got, c.want)
		}
	}
}

// plan-lifecycle §B6: NextFree is the first upcoming row with no open
// dependency, by priority then file order (Q8's recommendation); NowNext is
// unchanged and names the first upcoming row even when it waits.
func TestNextFree(t *testing.T) {
	low := st("low", Upcoming)
	low.Task.Priority = bus.PriorityLow
	high := st("high", Upcoming)
	high.Task.Priority = bus.PriorityHigh
	waits := st("waits", Upcoming, "open")
	waits.WaitingOn = []string{"open"}
	rows := []Row{st("open", InProgress), waits, low, st("plain", Upcoming), high}
	if r := NextFree(rows); r == nil || r.Task.ID != "high" {
		t.Fatalf("NextFree = %+v, want high", r)
	}
	if r := NextFree([]Row{st("open", InProgress), waits, low, st("plain", Upcoming)}); r == nil || r.Task.ID != "plain" {
		t.Fatalf("NextFree = %+v, want plain (normal before low)", r)
	}
	_, next := NowNext([]Row{st("open", InProgress), waits, st("plain", Upcoming)})
	if next == nil || next.Task.ID != "waits" {
		t.Fatalf("NowNext next = %+v, want waits (unchanged: deps not read)", next)
	}
	if r := NextFree([]Row{st("open", InProgress), waits}); r != nil {
		t.Fatalf("NextFree = %+v, want none free", r)
	}
	if r := NextFree([]Row{st("w", Waiting), st("d", Done)}); r != nil {
		t.Fatalf("NextFree = %+v, want nil with no upcoming row", r)
	}
}
