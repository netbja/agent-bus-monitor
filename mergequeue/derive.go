// Package mergequeue derives the merge queue (spec
// docs/superpowers/specs/2026-11-05-merge-queue-design.md): the changes whose
// head is a subject's deciding approved head, still open. Derive is pure;
// the readers (forge.go, git.go) gather its input.
package mergequeue

import (
	"slices"
	"sort"

	"github.com/netbja/agent-bus-monitor/bus"
)

// PR is an open change request as the forge lists it.
type PR struct {
	Number                   int
	Title, URL, Branch, Head string
	FilesURL                 string // its "Files changed" page, "" unknown
	Base                     string
	Draft                    bool
	Conflicting              bool    // the forge says it conflicts with its base: no merge before a rebase
	Checks                   []Check // the head's rollup (gh only; the CI loop, ci-loop §2)
	ChecksCut                bool    // the rollup may be cut (gh lists at most ghRollupMax): its checks are unknown
}

// Tip is a branch and its tip commit (the git fallback: a remote branch, or a
// local one for the local forge).
type Tip struct{ Branch, Head string }

// Input is what Derive joins: the ledger in order, and either the forge's open
// PRs or the branch tips with what is merged.
type Input struct {
	Verdicts []bus.Verdict
	PRs      []PR // the forge's open PRs; nil under the git fallback
	Tips     []Tip
	Merged   func(head string) bool // the git fallback: head is in the base (ancestor, or its contents are)
	// ChecksRead: the PRs' rollups were read (gh reads them for the CI loop
	// only); false, every PR's CI is "not read" (merge-ready §4).
	ChecksRead bool
	// CodeReviewer: the role reviews code (the manifest's reviews kind,
	// rolecfg.RoleReviews). Only such an approver clears the same-model
	// mark (the person, 1797237803355-0); nil, none does.
	CodeReviewer func(role string) bool
}

// Result is the queue, and the open PRs not on an approved head (counted, so a
// PR never leaves silently: a newer push, no review, an approve trimmed out,
// a late approve on an older head).
type Result struct {
	Items      []bus.MergeItem
	Unapproved int
	// Conflicting are the approved PRs the forge cannot merge (they conflict
	// with their base): never an item, the person cannot merge them; master
	// has them rebased (the person, merge-queue-stale-rows).
	Conflicting []bus.MergeConflict
	// Flagged are those same PRs as the items they would be: the conflict
	// check (conflict-owner §2) makes one an item again when git finds it
	// clean (a forge's flag lags).
	Flagged []bus.MergeItem
	// Bases are the PRs' own bases, by number: the conflict check judges only
	// those onto the queue's base (reviewer-codex).
	Bases map[int]string
	// Clean are the items git judged clean this pass (the conflict check):
	// their conflict hand-off, if any, is resolved (conflict-owner §4 step 1).
	Clean []bus.MergeItem
	// Blocked are the conflicting approved PRs as the items they would be,
	// for the person's amber rows (merge-ready §4); the conflict check fills it.
	Blocked []bus.MergeItem
}

// approved is a subject's deciding approve.
type approved struct {
	subjects  []string
	approvals []bus.MergeApproval
	approvers []string // the head's current approvers, each once
	rejecters []string // the reviewers whose latest verdict on one of its subjects is a reject (claude-bp-4 F1)
	other     bool     // a current code approver's approve at the head is of another provider than its author's
	at        int64
}

// sameModel: the head has current approvers, none a code reviewer of
// another family.
func (a *approved) sameModel() bool { return len(a.approvers) > 0 && !a.other }

// candidates are the approved deciding heads: per subject, bus.RollUp's
// decider when APPROVED and naming a head (deliver's own rule). code is
// Input.CodeReviewer: only its roles can mark another family.
func candidates(vs []bus.Verdict, code func(string) bool) map[string]*approved {
	bySubject := map[string][]bus.Verdict{}
	var order []string
	for _, v := range vs {
		if _, ok := bySubject[v.Subject]; !ok {
			order = append(order, v.Subject)
		}
		bySubject[v.Subject] = append(bySubject[v.Subject], v)
	}
	sort.Strings(order)
	out := map[string]*approved{}
	for _, s := range order {
		svs := bySubject[s]
		state, idx := bus.RollUp(svs)
		if state != "APPROVED" || svs[idx].Head == "" {
			continue
		}
		h := svs[idx].Head
		a := out[h]
		if a == nil {
			a = &approved{}
			out[h] = a
		}
		a.subjects = append(a.subjects, s)
		a.at = max(a.at, svs[idx].TS)
		for _, v := range svs {
			if v.Decision == "approve" && v.Reviewer != v.Author && v.Head == h {
				a.approvals = append(a.approvals, bus.MergeApproval{Reviewer: v.Reviewer, At: v.TS, Message: v.Message})
			}
		}
		for _, r := range bus.StandingRejecters(svs) {
			if !slices.Contains(a.rejecters, r) {
				a.rejecters = append(a.rejecters, r)
			}
		}
		for _, r := range bus.CurrentApprovers(svs, h) {
			if !slices.Contains(a.approvers, r) {
				a.approvers = append(a.approvers, r)
			}
			// its approves at h (CurrentApprovers: its latest is one). The
			// providers are compared as recorded: the model table's Family
			// (a provider serving another maker's model, agy) is not applied,
			// so such an approver counts as another family; no code reviewer
			// runs on agy today (foureyes on r1). A security or design
			// approver never counts (the person, 1797237803355-0).
			if code == nil || !code(r) {
				continue
			}
			for _, v := range svs {
				if v.Reviewer == r && v.Decision == "approve" && v.Head == h &&
					v.AuthorProvider != "" && v.ReviewerProvider != "" && v.AuthorProvider != v.ReviewerProvider {
					a.other = true
				}
			}
		}
	}
	return out
}

// Derive joins the ledger with the open PRs (or the branch tips): an item is
// a change whose head is an approved deciding head. Drafts are never queued
// and never counted; under the git fallback a merged head (Merged) is no item.
func Derive(in Input) Result {
	cand := candidates(in.Verdicts, in.CodeReviewer)
	var res Result
	seen := map[string]bool{}
	add := func(it bus.MergeItem, a *approved) {
		if seen[it.Head] {
			return
		}
		seen[it.Head] = true
		it.Subjects, it.Approvals, it.Approvers, it.Rejecters, it.ApprovedAt, it.SameModel = a.subjects, a.approvals, a.approvers, a.rejecters, a.at, a.sameModel()
		res.Items = append(res.Items, it)
	}
	for _, pr := range in.PRs {
		if pr.Draft {
			continue
		}
		if pr.Base != "" {
			if res.Bases == nil {
				res.Bases = map[int]string{}
			}
			res.Bases[pr.Number] = pr.Base
		}
		a := cand[pr.Head]
		if pr.Head == "" || a == nil {
			res.Unapproved++
			continue
		}
		it := bus.MergeItem{Number: pr.Number, Title: pr.Title, URL: pr.URL, FilesURL: pr.FilesURL, Branch: pr.Branch, Head: pr.Head, CIRed: ciRed(pr)}
		it.CI, it.CIWhy = ciState(pr, in.ChecksRead)
		if pr.Conflicting {
			res.Conflicting = append(res.Conflicting, bus.MergeConflict{Number: pr.Number, Base: pr.Base, Branch: pr.Branch, Head: pr.Head})
			it.Subjects, it.Approvals, it.Approvers, it.Rejecters, it.ApprovedAt, it.SameModel = a.subjects, a.approvals, a.approvers, a.rejecters, a.at, a.sameModel()
			res.Flagged = append(res.Flagged, it)
			continue
		}
		add(it, a)
	}
	for _, tp := range in.Tips {
		a := cand[tp.Head]
		if a == nil || (in.Merged != nil && in.Merged(tp.Head)) {
			continue
		}
		add(bus.MergeItem{Branch: tp.Branch, Head: tp.Head, CI: CIUnread, CIWhy: "no CI reader"}, a)
	}
	sort.SliceStable(res.Items, func(i, j int) bool { return res.Items[i].ApprovedAt < res.Items[j].ApprovedAt })
	return res
}

// ciRed is the "CI red" mark of a PR (ci-loop §8 Q8): its head's failing
// checks by §2's rule (Classify: each name's latest entry), red even while
// another check still runs; nil when none failed or the rollup is cut (its
// checks are unknown, as the loop reads them).
func ciRed(pr PR) []string {
	if pr.ChecksCut {
		return nil
	}
	if f := Classify(pr.Checks).Failing; len(f) > 0 {
		return failingNames(f)
	}
	return nil
}

// CIRedText names a mark's checks as the loop's hand-off does: at most 10,
// then "and N more".
func CIRedText(names []string) string {
	cs := make([]Check, len(names))
	for i, n := range names {
		cs[i] = Check{Name: n}
	}
	return ciList(cs, false)
}

// ApprovedHeads are the heads some subject's deciding approve names: the only
// ones the git fallback needs to judge (in base or not).
func ApprovedHeads(vs []bus.Verdict) map[string]bool {
	out := map[string]bool{}
	for h := range candidates(vs, nil) {
		out[h] = true
	}
	return out
}

// SubjectHead is a subject's approved deciding head and its verdict's time.
type SubjectHead struct {
	Head string
	At   int64
}

// ApprovedSubjects is each approved subject's deciding head, as the roll-up
// decides it (one naming no head is left out): the name match of
// cleaning-up-agents §8.4, a subject equal to a request's task.
func ApprovedSubjects(vs []bus.Verdict) map[string]SubjectHead {
	bySubject := map[string][]bus.Verdict{}
	for _, v := range vs {
		bySubject[v.Subject] = append(bySubject[v.Subject], v)
	}
	out := map[string]SubjectHead{}
	for s, svs := range bySubject {
		if state, idx := bus.RollUp(svs); state == "APPROVED" && svs[idx].Head != "" {
			out[s] = SubjectHead{Head: svs[idx].Head, At: svs[idx].TS}
		}
	}
	return out
}
