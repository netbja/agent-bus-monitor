package mergequeue

import (
	"fmt"
	"sort"
	"strings"

	"github.com/netbja/agent-bus-monitor/bus"
)

// Older approvals (merge-ready step 1b, spec docs/superpowers/specs/2026-11-29-merge-ready-design.md
// §4 and the person's Q3): an open PR whose own head no approval names, but whose request
// an approval of an older head names, is an amber row the person sees, never a silent count.

// An older approval's state.
const (
	ApprovalStale     = "stale"     // the approved head is an ancestor of the current one, or dropped as superseded
	ApprovalRewritten = "rewritten" // it is not: the branch was rewritten under the approval
	ApprovalOlder     = "older"     // git could not say (ApprovalWhy)
)

// OlderApproval is an open PR linked to the approval of an older head: the
// board task whose branch is the PR's and whose name the approval's subject
// is (or pr-<task>, docs' subject), with that head's current approvers.
type OlderApproval struct {
	PR        PR
	Subject   string
	Head      string
	Approvers []string
	At        int64
}

// OlderApprovals links each open, non-draft PR whose head is no deciding
// approved head to the newest approved head of a subject its request names:
// by the request's branch AND subject on the board (Q3), never the branch
// alone.
func OlderApprovals(vs []bus.Verdict, prs []PR, board map[string]bus.BoardEntry) []OlderApproval {
	cand := candidates(vs, nil)
	// Each subject's own deciding head and time (reviewer-codex on 1b r1:
	// a head's time in candidates is the newest across every subject on it),
	// and its own verdicts for its approvers.
	decided := ApprovedSubjects(vs)
	bySubject := map[string][]bus.Verdict{}
	for _, v := range vs {
		bySubject[v.Subject] = append(bySubject[v.Subject], v)
	}
	tasks := make([]string, 0, len(board))
	for t := range board {
		tasks = append(tasks, t)
	}
	sort.Strings(tasks)
	var out []OlderApproval
	for _, pr := range prs {
		if pr.Draft || pr.Head == "" || pr.Branch == "" || cand[pr.Head] != nil {
			continue
		}
		var best *OlderApproval
		for _, t := range tasks {
			if !onBranch(board[t], pr.Branch) {
				continue
			}
			for _, s := range []string{t, "pr-" + t} {
				d, ok := decided[s] // never pr.Head: an approved current head was skipped above
				if !ok {
					continue
				}
				if best == nil || d.At > best.At {
					best = &OlderApproval{PR: pr, Subject: s, Head: d.Head, Approvers: bus.CurrentApprovers(bySubject[s], d.Head), At: d.At}
				}
			}
		}
		if best != nil {
			out = append(out, *best)
		}
	}
	return out
}

// onBranch: the board entry, or its request, names branch.
func onBranch(e bus.BoardEntry, branch string) bool {
	if e.Branch == branch {
		return true
	}
	r := e.Request
	return r != nil && (r.Branch == branch || r.WorkBranch == branch)
}

// SupersededDrop: master dropped the head as superseded (merge-queue drop).
func SupersededDrop(d bus.MergeDrop) bool {
	return strings.Contains(strings.ToLower(d.Reason), "supersed")
}

// OlderApprovalRow is o's blocked row in state (ApprovalStale,
// ApprovalRewritten, or ApprovalOlder with why); checksRead as Derive's.
func OlderApprovalRow(o OlderApproval, state, why string, checksRead bool) bus.MergeItem {
	pr := o.PR
	it := bus.MergeItem{Number: pr.Number, Title: pr.Title, URL: pr.URL, FilesURL: pr.FilesURL, Branch: pr.Branch, Head: pr.Head, CIRed: ciRed(pr),
		Subjects: []string{o.Subject}, Approvers: o.Approvers, ApprovedAt: o.At, Approval: state, ApprovedHead: o.Head, ApprovalWhy: why}
	it.CI, it.CIWhy = ciState(pr, checksRead)
	return it
}

// approvalReason is an older approval's amber reason, "" for a row on its
// approved head.
func approvalReason(it bus.MergeItem) string {
	who := strings.Join(it.Approvers, ", ")
	switch it.Approval {
	case "":
		return ""
	case ApprovalStale:
		return fmt.Sprintf("stale approval: approved at %s, now %s (%s)", short(it.ApprovedHead), short(it.Head), who)
	case ApprovalRewritten:
		return fmt.Sprintf("approval on rewritten head: approved at %s (%s)", short(it.ApprovedHead), who)
	}
	r := fmt.Sprintf("approval on an older head: approved at %s (%s)", short(it.ApprovedHead), who)
	if it.ApprovalWhy != "" {
		r += "; ancestry not checked: " + it.ApprovalWhy
	}
	return r
}
