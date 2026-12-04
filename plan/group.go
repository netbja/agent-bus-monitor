package plan

import (
	"slices"

	"github.com/netbja/agent-bus-monitor/bus"
)

// A group's state (plan-lifecycle §B1), as GroupState reads it.
const (
	GroupDone       = "done"
	GroupForYou     = "for you"
	GroupBlocked    = "blocked"
	GroupInProgress = "in progress"
	GroupTodo       = "todo"
)

// GroupState is a group's state from its tasks, the first rule that holds:
// every task done; one waits for the person; one is blocked; one is in hand
// (InHand), or some are done and some not; otherwise todo. So 2 of 3 done
// is in progress, never not started.
func GroupState(rows []Row) string {
	has := func(f func(Row) bool) bool { return slices.ContainsFunc(rows, f) }
	done, _ := Count(rows)
	switch {
	case len(rows) > 0 && done == len(rows):
		return GroupDone
	case has(func(r Row) bool { return r.State == Waiting }):
		return GroupForYou
	case has(func(r Row) bool { return r.State == Blocked }):
		return GroupBlocked
	case has(InHand), done > 0:
		return GroupInProgress
	}
	return GroupTodo
}

// PrioRank orders a task by its priority: high 0, normal 1, low 2.
func PrioRank(t Task) int {
	switch t.Priority {
	case bus.PriorityHigh:
		return 0
	case bus.PriorityLow:
		return 2
	}
	return 1
}

// Ready says r can start: upcoming, with none of its after tasks open.
func Ready(r Row) bool { return r.State == Upcoming && len(r.WaitingOn) == 0 }

// NextFree is the next task that can start (plan-lifecycle §B6): the first
// Ready row by priority (high, normal, low), then file order; nil when none
// is free. It is not NowNext, which names the first upcoming row whatever
// it waits on: two questions, two functions.
func NextFree(rows []Row) *Row {
	var best *Row
	for i := range rows {
		if Ready(rows[i]) && (best == nil || PrioRank(rows[i].Task) < PrioRank(best.Task)) {
			best = &rows[i]
		}
	}
	return best
}
