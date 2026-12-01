package bus

// Inconclusive is a verdict's third decision (verdict-inconclusive §2): a
// review that could not finish, for a cause outside the change. It is in the
// ledger and counts for nothing: it never approves, never rejects, and never
// replaces the reviewer's earlier verdict.
const Inconclusive = "inconclusive"

// Conclusive is vs without its inconclusive entries, order kept: what every
// reader takes "a reviewer's latest verdict" from (§3). vs is not changed.
func Conclusive(vs []Verdict) []Verdict {
	out := make([]Verdict, 0, len(vs))
	for _, v := range vs {
		if v.Decision != Inconclusive {
			out = append(out, v)
		}
	}
	return out
}

// RollUp computes the 4-eyes state of a subject from its verdicts, which MUST be
// ordered oldest→newest (as Bus.Verdicts returns them). An approve counts only
// when reviewer != author. A reject supersedes earlier verdicts, but a later
// independent approve wins again. Returns the state and the index of the
// deciding entry (-1 for PENDING). An inconclusive entry, as any value
// other than approve or reject, is skipped where it stands, so the index
// stays one of vs (Conclusive's rule, verdict-inconclusive §3).
func RollUp(vs []Verdict) (state string, deciderIdx int) {
	indepApproveIdx, lastRejectIdx := -1, -1
	for i := range vs {
		switch vs[i].Decision {
		case "approve":
			if vs[i].Reviewer != vs[i].Author {
				indepApproveIdx = i
			}
		case "reject":
			lastRejectIdx = i
		}
	}
	switch {
	case indepApproveIdx >= 0 && indepApproveIdx > lastRejectIdx:
		return "APPROVED", indepApproveIdx
	case lastRejectIdx >= 0:
		return "REJECTED", lastRejectIdx
	default:
		return "PENDING", -1
	}
}
