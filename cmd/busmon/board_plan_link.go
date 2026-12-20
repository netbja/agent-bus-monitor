package main

import (
	"slices"

	"github.com/netbja/agent-bus-monitor/plan"
)

// planCardKeys are the Board card keys that carry plan row r's work
// (board-v3-plan §6.1): its own row plan:<id>, task:<Task.Board>, and the
// row of every board entry plan.Links finds. Only these keys: no title,
// agent or position matching. planStage stages a task from them and
// planCardIndex reverses them, so both directions read one list.
func planCardKeys(r plan.Row, p planState) []string {
	keys := []string{"plan:" + r.Task.ID}
	if r.Task.Board != "" {
		keys = append(keys, "task:"+r.Task.Board)
	}
	for _, l := range plan.Links(r.Task, p.in.Facts[r.Task.ID], p.in) {
		if l.Task != "" {
			keys = append(keys, "task:"+l.Task)
		}
	}
	return keys
}

// planCardIndex is the reverse of planCardKeys over p's rows: card key →
// the ids of the plan tasks that claim it, in plan order, each once. Built
// with the board on each refresh, never in Update; empty with no plan
// loaded.
func planCardIndex(p planState) map[string][]string {
	out := map[string][]string{}
	if !p.loaded {
		return out
	}
	for _, r := range p.rows {
		for _, k := range planCardKeys(r, p) {
			if !slices.Contains(out[k], r.Task.ID) {
				out[k] = append(out[k], r.Task.ID)
			}
		}
	}
	return out
}
