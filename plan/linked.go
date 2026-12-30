package plan

import (
	"sort"
	"strconv"

	"github.com/netbja/agent-bus-monitor/bus"
)

// A merge task's state from its linked work (plan-lifecycle §A2, as built):
// the work found by provenance or by attachment (Links' rules 1 and 2; a
// task found by its board field or its id keeps today's derivation, so an
// old plan reads as before). Done is derived, never recorded:
//   - nothing linked is open (a rework reopens the task);
//   - the newest request is merged: its Merged record (a request already
//     done) or its closed_on_merge (closed from review);
//   - its review is approved at that merged head: every verdict whose head
//     is the merged head counts, on any subject (the merge queue's own head
//     match: a step's reviews carry the step's subject, not the request's),
//     rolled up as bus.RollUp does, so a reject there wins. An older
//     verdict with no head counts only on the request's own subjects (its
//     task name, pr-<n>, pr:<n>) and only once merged, labelled "approval
//     names no head". An approval on those subjects at another head reads
//     "approved, head changed".
// A manual done (plan done) stands, unless newer linked work shows the task
// unfinished: a linked request open, or sent or attached after the fact.

// newWorkLinks is t's links found by provenance or attachment; nil when it
// has none (it is then derived as before).
func newWorkLinks(t Task, fact Fact, in Inputs) []Link {
	ls := Links(t, fact, in)
	if len(ls) == 0 || (ls[0].Rule != LinkProvenance && ls[0].Rule != LinkAttached) {
		return nil
	}
	return ls
}

// mergedHead is a request's merged head and when it was seen merged.
func mergedHead(r *bus.RequestInfo) (head string, at int64, ok bool) {
	switch {
	case r == nil:
		return "", 0, false
	case r.Merged != nil && r.Merged.Head != "":
		return r.Merged.Head, r.Merged.At, true
	case r.ClosedOnMerge != nil && r.ClosedOnMerge.Head != "":
		return r.ClosedOnMerge.Head, r.RespondedAt, true
	}
	return "", 0, false
}

// WasMerged says r is done by a merge: it has a pull request or a delivered
// ref, or the work it links to was found merged. A done with none of them is a
// claim that names no merge.
func WasMerged(r Row, in Inputs) bool {
	if r.State != Done {
		return false
	}
	if r.PR > 0 || r.Ref != "" {
		return true
	}
	for _, l := range Links(r.Task, in.Facts[r.Task.ID], in) {
		if _, _, ok := mergedHead(in.Board[l.Task].Request); ok || l.PR > 0 {
			return true
		}
	}
	return false
}

// ownSubjects are a request's own verdict subjects: its task name and its
// PR's pr-<n> and pr:<n>.
func ownSubjects(key string, r *bus.RequestInfo) []string {
	out := []string{key}
	pr := 0
	if r != nil && r.Merged != nil {
		pr = r.Merged.PR
	}
	if r != nil && r.ClosedOnMerge != nil && pr == 0 {
		pr = r.ClosedOnMerge.PR
	}
	if pr > 0 {
		out = append(out, "pr-"+strconv.Itoa(pr), "pr:"+strconv.Itoa(pr))
	}
	return out
}

// reviewAt is the review of a merged head: its label, a note, and whether
// it approves.
func reviewAt(in Inputs, head string, own []string) (label, note string, approved bool) {
	var at []bus.Verdict
	for _, vs := range in.Verdicts {
		for _, v := range vs {
			if v.Head == head {
				at = append(at, v)
			}
		}
	}
	if len(at) > 0 {
		sort.SliceStable(at, func(i, j int) bool { return IDLess(at[i].ID, at[j].ID) })
		switch s, _ := bus.RollUp(at); s {
		case "APPROVED":
			return Approved, "", true
		case "REJECTED":
			return ChangesAsked, "", false
		}
		return Pending, "", false
	}
	var headless []bus.Verdict
	otherHead := false
	for _, s := range own {
		for _, v := range in.Verdicts[s] {
			switch {
			case v.Head == "":
				headless = append(headless, v)
			case v.Decision == "approve":
				otherHead = true
			}
		}
	}
	if len(headless) > 0 {
		sort.SliceStable(headless, func(i, j int) bool { return IDLess(headless[i].ID, headless[j].ID) })
		if s, _ := bus.RollUp(headless); s == "APPROVED" {
			return Approved, "approval names no head", true
		}
	}
	if otherHead {
		return HeadChanged, "not approved at its merged head " + sha7(head), false
	}
	return NoVerdict, "not approved at its merged head " + sha7(head), false
}

// deriveLinked is r for a merge task with new-rule links (newWorkLinks).
func deriveLinked(r Row, fact Fact, in Inputs, links []Link) Row {
	// Its newest fact is its linked work's too (reviewer-codex): a request
	// just sent over an old done is never read as quiet (plan.Quiet).
	for _, l := range links {
		if e, ok := in.Board[l.Task]; ok {
			r.LastFact = max(r.LastFact, boardTime(e))
			for _, s := range ownSubjects(l.Task, e.Request) {
				for _, v := range in.Verdicts[s] {
					r.LastFact = max(r.LastFact, v.TS)
				}
			}
		}
	}
	for _, a := range fact.Attached {
		r.LastFact = max(r.LastFact, a.At)
	}
	overridden := ""
	if fact.Done > 0 {
		for _, l := range links {
			e, ok := in.Board[l.Task]
			newer := l.PR == 0 && (!ok || e.State != "done" || (e.Request != nil && e.Request.CreatedAt > fact.Done))
			if newer && overridden == "" {
				overridden = l.Task
			}
		}
		for _, a := range fact.Attached {
			if a.At > fact.Done && overridden == "" {
				overridden = a.Item
			}
		}
		if overridden == "" {
			r.State, r.DoneAt, r.Recorded = Done, fact.Done, true
			return r
		}
	}
	var newest *bus.RequestInfo
	newestKey := ""
	for _, l := range links {
		if l.PR > 0 { // a PR attached by hand: in review until its merge is judged
			r.State, r.Reason = InReview, "PR #"+strconv.Itoa(l.PR)+" attached"
			continue
		}
		e, ok := in.Board[l.Task]
		switch {
		case !ok:
			r.State, r.Reason = InReview, "attached request "+l.Task+" not on the board"
			return r
		case e.State != "done":
			switch e.State {
			case "review":
				r.State = InReview
			case "blocked":
				r.State = Blocked
				if e.Request != nil {
					r.Reason = e.Request.BlockedReason
				}
			case "requested":
				r.State = Upcoming
			default:
				r.State = InProgress
			}
			if overridden != "" {
				r.Reason = "recorded done overridden: newer work " + overridden + " is open"
			}
			return r
		}
		if e.Request != nil && (newest == nil || e.Request.CreatedAt >= newest.CreatedAt) {
			newest, newestKey = e.Request, l.Task
		}
	}
	if newest == nil { // only PRs attached
		return r
	}
	head, at, merged := mergedHead(newest)
	if !merged {
		r.State, r.Reason = InReview, "done, its merge not seen"
		return r
	}
	label, note, ok := reviewAt(in, head, ownSubjects(newestKey, newest))
	r.Verdict, r.Reason = label, note
	if !ok {
		r.State = InReview
		return r
	}
	r.State, r.DoneAt = Done, at
	return r
}
