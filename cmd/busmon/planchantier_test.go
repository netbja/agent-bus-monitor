package main

import "github.com/netbja/agent-bus-monitor/plan"

// plan-chantier §3's fixtures, kept for the Plan tab's tests (the drawer's
// group blocks they drew are gone, plan-lifecycle r7 §B10.5).

func inGroup(r plan.Row, g string) plan.Row {
	r.Task.Group = g
	return r
}

// chantierPlan: Leave herdr (a row waiting for the person, one in progress,
// one approved in review, one later, one done), Self-repair watcher (one
// ready, one done), Work tab (every task done), and one task with no group.
func chantierPlan() planState {
	approved := boardRow("h5", plan.InReview, "coder")
	approved.Verdict = plan.Approved
	p := boardPlan(
		inGroup(boardRow("w1", plan.Done, "coder"), "work-tab"),
		inGroup(boardRow("s1", plan.Upcoming, "coder"), "self-repair"),
		inGroup(boardRow("h1", plan.InProgress, "coder"), "herdr-exit"),
		inGroup(boardRow("h2", plan.Waiting, plan.Person), "herdr-exit"),
		inGroup(boardRow("h3", plan.Upcoming, "coder", "h1"), "herdr-exit"),
		inGroup(boardRow("h4", plan.Done, "coder"), "herdr-exit"),
		inGroup(approved, "herdr-exit"),
		inGroup(boardRow("s2", plan.Done, "coder"), "self-repair"),
		boardRow("o1", plan.Upcoming, "coder"),
	)
	p.file.Groups = []plan.Group{{ID: "self-repair", Title: "Self-repair watcher"}, {ID: "work-tab", Title: "Work tab"}, {ID: "herdr-exit", Title: "Leave herdr"}}
	return p
}
