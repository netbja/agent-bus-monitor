package bus

// CurrentApprovers are h's current independent approvers, in the order of
// their first verdict in vs (one subject's, oldest first): the reviewers
// whose latest verdict, self-authored ones included (reviewer-codex), is an
// approve of another's change naming h. deliver and the merge queue count
// with it (single-approval §4.5): a reviewer's stale or repeated approves
// count once, or not at all.
func CurrentApprovers(vs []Verdict, h string) []string {
	var order []string
	latest := map[string]Verdict{}
	for _, v := range Conclusive(vs) { // an inconclusive replaces nothing (verdict-inconclusive §3)
		if _, seen := latest[v.Reviewer]; !seen {
			order = append(order, v.Reviewer)
		}
		latest[v.Reviewer] = v
	}
	var out []string
	for _, r := range order {
		if v := latest[r]; v.Decision == "approve" && v.Reviewer != v.Author && v.Head == h {
			out = append(out, r)
		}
	}
	return out
}

// StandingRejecters are the reviewers whose latest conclusive verdict in vs
// (one subject's, oldest first) is a reject, or changes, of another's change,
// on whatever head, in the order of their first verdict (single-approval
// §4.3): another reviewer's later approve lifts none, only the rejecter's
// own later approve does. deliver and the merge queue refuse a class
// needing fewer than two approvals while one stands (review.Needed).
func StandingRejecters(vs []Verdict) []string {
	var order []string
	latest := map[string]Verdict{}
	for _, v := range Conclusive(vs) { // an inconclusive lifts no reject (verdict-inconclusive §3)
		if _, seen := latest[v.Reviewer]; !seen {
			order = append(order, v.Reviewer)
		}
		latest[v.Reviewer] = v
	}
	var out []string
	for _, r := range order {
		if v := latest[r]; v.Reviewer != v.Author && (v.Decision == "reject" || v.Decision == "changes") {
			out = append(out, r)
		}
	}
	return out
}
