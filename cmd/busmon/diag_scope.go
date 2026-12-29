package main

import (
	"maps"
	"slices"
	"time"

	"github.com/netbja/agent-bus-monitor/plan"
)

// The diagnosis's scopes (board-plan-refinements §5.1): one task list,
// built once from the Board's cards and the plan's rows, then cut to the
// project (the Board) or to the loaded plan (the Plan). A plan task on
// the board is its card; one off it (ready, upcoming) is its row.

// diagInput is what the scopes read: the board busmon places (unfiltered:
// a local filter does not change the input), the cards the filter shows,
// the agents, the plan, the threshold.
type diagInput struct {
	board      boardModel
	shown      map[string]bool // the cards the Board's filter shows; nil: no filter
	agents     map[string]*agentState
	plan       planState
	stallAfter time.Duration
	now        time.Time
}

// diagTasksOf are the tasks of in, each marked by whether the plan holds
// it (the Plan's scope).
func diagTasksOf(in diagInput) (tasks []diagTask, inPlan []bool) {
	onBoard := map[int]bool{}
	awaiting := map[string]bool{} // an agent with an item of §3 on it
	var cards []boardCard
	for c := range in.board.Cols {
		for _, it := range in.board.Cols[c] {
			for _, card := range it.Cards {
				if card.staged() { // the person's own plan task has no stage of the team's: no task of theirs to diagnose, its agent is awaiting, below
					cards = append(cards, card)
				}
			}
		}
	}
	for _, card := range in.board.You { // every item, on a Board card or master's chat's alone (board-redesign §4.1)
		for _, a := range card.Attn {
			awaiting[a.Agent] = true
		}
	}
	cards = append(cards, in.board.Queued...)
	for _, card := range cards {
		t := diagTaskOfCard(in, card, awaiting)
		i := card.Row.planIdx
		plan := in.plan.loaded && i >= 0 && i < len(in.plan.rows)
		if plan {
			onBoard[i] = true
			r := in.plan.rows[i]
			t.ID, t.After = r.Task.ID, r.WaitingOn
			if r.LastFact > 0 {
				t.Progress = later(t.Progress, time.UnixMilli(r.LastFact))
			}
		}
		tasks, inPlan = append(tasks, t), append(inPlan, plan)
	}
	if in.plan.loaded {
		for i, r := range in.plan.rows {
			if !onBoard[i] {
				tasks, inPlan = append(tasks, diagTaskOfRow(r)), append(inPlan, true)
			}
		}
	}
	return tasks, inPlan
}

// diagTaskOfCard is a card's task: its stage, its oldest attention item,
// its progress and its expected reviewers.
func diagTaskOfCard(in diagInput, card boardCard, awaiting map[string]bool) diagTask {
	r := card.Row
	t := diagTask{ID: r.Key, Name: nowScrub(r.Subject), Agent: card.Owner, Since: r.since, Hidden: in.shown != nil && !in.shown[r.Key]}
	if t.Since.IsZero() {
		t.Since = r.At
	}
	switch card.Stage {
	case placeReview:
		t.Stage = dsReview
	case placeMerge:
		t.Stage = dsMerge
	case placeInProgress:
		t.Stage = dsProgress
	case placeBlocked:
		t.Stage = dsBlocked
	case placeDone:
		t.Stage = dsDone
	default: // queued, a thread, none
		t.Stage = dsWaiting
	}
	if t.Stage == dsBlocked {
		for _, rec := range r.Records {
			if rec.Word == "blocked" && rec.Note != "" {
				t.Reason = rec.Note
			}
		}
		if t.Reason == "" && r.request != nil {
			t.Reason = r.request.BlockedReason
		}
	}
	for i := range card.Attn {
		a := card.Attn[i]
		if t.Need == nil || (!a.Since.IsZero() && (t.Need.Since.IsZero() || a.Since.Before(t.Need.Since))) {
			t.Need = &a
		}
	}
	if r.request != nil {
		t.Progress = r.request.Updated                     // its state change (§5.2)
		for _, v := range in.plan.ledger[r.request.Task] { // a verdict on it (the ledger, read while a plan is loaded)
			t.Progress = later(t.Progress, time.UnixMilli(v.TS))
		}
	}
	gated := map[string]bool{} // the reviewers holding a gate on it: the expected ones
	refs := map[string]bool{}  // those gates
	for _, rec := range r.Records {
		if rec.Kind == "gate" {
			t.Progress = later(t.Progress, rec.At) // a gate opened on its subject
			refs[rec.ID] = true
			if rec.To != "" {
				gated[rec.To] = true
			}
		}
	}
	if r.Review != nil { // the reviewers holding a gate at its head (never its asked count: display only, Q6)
		for _, w := range r.Review.Waits {
			gated[w] = true
		}
	}
	if a := in.agents[card.Owner]; a != nil {
		t.Activity = a.lastSeen
	}
	if t.Stage == dsReview {
		for _, name := range slices.Sorted(maps.Keys(gated)) {
			t.Reviewers = append(t.Reviewers, diagReviewer{Name: name, Why: reviewerWhy(in, name, refs, awaiting)})
		}
	}
	return t
}

// reviewerWhy is why an expected reviewer (one holding a gate on the
// task) cannot take the review now: unknown (no fresh observation),
// awaiting approval (an item of §3 on it), busy (working, with a gate on
// another task too); "" eligible. A task with no gate at all is §5.1's
// undispatched (diagnose).
func reviewerWhy(in diagInput, name string, refs map[string]bool, awaiting map[string]bool) string {
	a := in.agents[name]
	switch {
	case a == nil || !attnObs(a).Fresh(in.now):
		return whyUnknown
	case awaiting[name]:
		return whyAwaiting
	case a.state == "working":
		for ref := range a.gates {
			if !refs[ref] {
				return whyBusy
			}
		}
	}
	return ""
}

// diagTaskOfRow is a plan row off the board: its state's stage; its last
// fact is its progress.
func diagTaskOfRow(r plan.Row) diagTask {
	t := diagTask{ID: r.Task.ID, Name: nowScrub(r.Task.ID + " " + nowTitle(r.Task.ID, r.Task.Title)), Agent: r.Task.Owner, After: r.WaitingOn, Reason: r.Reason} // the Board's subject of a plan row (nowOf)
	if r.LastFact > 0 {
		t.Progress = time.UnixMilli(r.LastFact)
		t.Since = t.Progress
	}
	switch {
	case r.State == plan.Done:
		t.Stage = dsDone
	case r.State == plan.Blocked:
		t.Stage = dsBlocked
	case r.State == plan.InReview:
		t.Stage = dsReview
	case r.State == plan.InProgress:
		t.Stage = dsProgress
	case r.State == plan.Waiting && r.Ask != "":
		t.Stage, t.Need = dsWaiting, &attnItem{Key: r.Ask, Kind: "ask", Agent: r.Task.Owner, Need: "ask", Jump: "!"}
	case r.State == plan.Waiting:
		t.Stage = dsMerge
	case plan.Ready(r):
		t.Stage = dsReady
	default:
		t.Stage = dsWaiting
	}
	return t
}

// later is the newer of a and b.
func later(a, b time.Time) time.Time {
	if b.After(a) {
		return b
	}
	return a
}

// diagInputOf is the model's input: the Board unfiltered, what its filter
// shows, the settings' threshold.
func (m *Model) diagInputOf() diagInput {
	in := diagInput{board: m.board, agents: m.snap.agents, plan: m.snap.planState, stallAfter: m.cfg.settings.StallAfter, now: m.now}
	if m.ui.now.filter != "" {
		in.shown = map[string]bool{}
		b := m.boardShown(parseBoardFilter(m.ui.now.filter))
		for c := range b.Cols {
			for _, it := range b.Cols[c] {
				for _, card := range it.Cards {
					in.shown[card.Row.Key] = true
				}
			}
		}
		for _, card := range b.Queued {
			in.shown[card.Row.Key] = true
		}
	}
	return in
}

// boardDiagnosis is the project's (the Board's line).
func boardDiagnosis(in diagInput) diagnosis {
	ts, _ := diagTasksOf(in)
	return diagnose(diagScope{Tasks: ts, StallAfter: in.stallAfter, Filtered: in.shown != nil}, in.now)
}

// planDiagnosis is the loaded plan's (the Plan's line), its name the scope.
func planDiagnosis(in diagInput) diagnosis {
	if !in.plan.loaded {
		return diagnosis{}
	}
	return diagnose(planDiagScope(in), in.now)
}

// planDiagScope is the Plan's scope: its own tasks, the Board's filter not
// applied; empty with no plan loaded.
func planDiagScope(in diagInput) diagScope {
	if !in.plan.loaded {
		return diagScope{}
	}
	ts, inPlan := diagTasksOf(in)
	var own []diagTask
	for i, t := range ts {
		if inPlan[i] {
			t.Hidden = false // the Board's filter is not the Plan's
			own = append(own, t)
		}
	}
	return diagScope{Name: in.plan.file.Plan, Tasks: own, StallAfter: in.stallAfter}
}

// planStall is the Plan's stall, whatever outranks it (the banner's source).
func planStall(in diagInput) diagnosis { return diagStall(planDiagScope(in), in.now) }
