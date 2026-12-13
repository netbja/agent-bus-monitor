package main

import (
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/netbja/agent-bus-monitor/bus"
	"github.com/netbja/agent-bus-monitor/internal/textfmt"
	"github.com/netbja/agent-bus-monitor/plan"
)

// The "Stuck on" line (board round 2, point 3; plan matrix §2.1 line 2):
// computed, never an agent's prose, one function for the Board's header
// and, with plan matrix step 3, the Plan's. The first rule that holds:
//
//	reviews pending:  Stuck on review · N PRs wait for <reviewers>, oldest Xh · <idle reviewers> idle · K tasks wait behind them
//	merge queue:      Next to land · N PRs in the merge queue · R tasks ready to start
//	else:             Moving · P in progress · R ready

// stuckInput is what the line reads: the board busmon places (m.board),
// the agents, the merge queue and the plan.
type stuckInput struct {
	board  boardModel
	agents map[string]*agentState
	merge  bus.MergeQueueRecord
	plan   planState
	now    time.Time
}

// stuckLine is the line, "" when nothing moves and nothing waits: no card
// in Review, no PR in the merge queue, none in progress, no task ready.
func stuckLine(in stuckInput) string {
	ready := 0
	if in.plan.loaded {
		for _, r := range in.plan.rows {
			if plan.Ready(r) {
				ready++
			}
		}
	}
	if n := in.board.count(boardReview); n > 0 {
		reviewers, oldest, tasks := map[string]bool{}, time.Time{}, map[string]bool{}
		for _, it := range in.board.Cols[boardReview] {
			for _, c := range it.Cards {
				for _, r := range c.Row.Records {
					if r.Kind == "gate" && r.To != "" { // a gate open on it: its reviewer
						reviewers[r.To] = true
					}
				}
				at := c.Row.since
				if at.IsZero() {
					at = c.Row.At
				}
				if !at.IsZero() && (oldest.IsZero() || at.Before(oldest)) {
					oldest = at
				}
				if i := c.Row.planIdx; in.plan.loaded && i >= 0 && i < len(in.plan.rows) {
					tasks[in.plan.rows[i].Task.ID] = true // a plan row's subject is its title
				} else {
					tasks[c.Row.Subject] = true
				}
			}
		}
		names := slices.Sorted(maps.Keys(reviewers))
		verb := "wait"
		if n == 1 {
			verb = "waits"
		}
		s := fmt.Sprintf("Stuck on review · %s %s", textfmt.Count(n, "PR"), verb)
		if len(names) > 0 {
			s += " for " + Preview(strings.Join(names, ", "))
		} else {
			s += ", no gate open"
		}
		if !oldest.IsZero() {
			s += ", oldest " + humanAge(in.now.Sub(oldest))
		}
		var idle []string
		for _, name := range names {
			if a := in.agents[name]; a != nil && a.state == "idle" {
				idle = append(idle, name)
			}
		}
		if len(idle) > 0 {
			s += " · " + Preview(strings.Join(idle, ", ")) + " idle"
		}
		if k := behind(in.plan, tasks); k > 0 {
			s += " · " + textfmt.Count(k, "task") + " wait behind them"
		}
		return s
	}
	if n := len(in.merge.Items); n > 0 {
		return fmt.Sprintf("Next to land · %s in the merge queue · %s ready to start", textfmt.Count(n, "PR"), textfmt.Count(ready, "task"))
	}
	p := in.board.count(boardInProgress)
	if p == 0 && ready == 0 {
		return ""
	}
	return fmt.Sprintf("Moving · %d in progress · %d ready", p, ready)
}

// behind is how many plan tasks wait on the given ones, transitively,
// each counted once; the given ones are not counted.
func behind(p planState, tasks map[string]bool) int {
	if !p.loaded {
		return 0
	}
	waiters := map[string][]string{} // a task → the tasks waiting on it
	for _, r := range p.rows {
		for _, on := range r.WaitingOn {
			waiters[on] = append(waiters[on], r.Task.ID)
		}
	}
	seen := map[string]bool{}
	queue := slices.Collect(maps.Keys(tasks))
	for len(queue) > 0 {
		t := queue[0]
		queue = queue[1:]
		for _, w := range waiters[t] {
			if !seen[w] && !tasks[w] {
				seen[w] = true
				queue = append(queue, w)
			}
		}
	}
	return len(seen)
}

// stuckInputOf is the model's input to the line.
func (m *Model) stuckInputOf() stuckInput {
	return stuckInput{board: m.board, agents: m.snap.agents, merge: m.snap.mergeQ, plan: m.snap.planState, now: m.now}
}

// stuckLineOf is the line drawn: its lead words bold, nil when there is none.
func (m *Model) stuckLineOf() Line {
	s := stuckLine(m.stuckInputOf())
	if s == "" {
		return nil
	}
	head, rest, _ := strings.Cut(s, " · ")
	return Line{{Text: head, Role: RoleText, Bold: true}, {Text: " · " + rest, Role: RoleMuted}}
}
