package mergequeue

import (
	"fmt"
	"github.com/netbja/agent-bus-monitor/review"
	"strings"

	"github.com/netbja/agent-bus-monitor/bus"
)

// The merge-ready verdict (spec docs/superpowers/specs/2026-11-29-merge-ready-design.md
// §3, §4, with the person's answers of §8): one verdict per row, computed once by the
// dispatcher's pass (Judge) and stored on the row, so busmon's popup and detail only read it.

// A row's CI state (Q1): green only with evidence.
const (
	CIGreen  = "green"  // every check of the head finished, none failed
	CIRed    = "red"    // a check failed: m disabled
	CIUnread = "unread" // not read, cut or still running (CIWhy says which): amber, m still allowed
	CINone   = "none"   // the forge lists no check at all: no blocker, a dim "no CI" note
)

// A row's conflict state: clean only when git judged the head clean against
// the base tip in this pass (reviewer-codex on the note, r3).
const (
	ConflictClean   = "clean"
	ConflictFound   = "conflict"
	ConflictUnknown = "unknown" // not judged: ConflictWhy says why
)

// NoCheckRunReason is the amber reason of a head check.sh never ran on
// (claude-bp §1.5, Q2 = A).
const NoCheckRunReason = "check.sh never ran on this head"

// ciState is a PR's CI state from its rollup: read is whether the pass read
// the rollup at all (gh reads it only for the CI loop).
func ciState(pr PR, read bool) (state, why string) {
	switch {
	case !read:
		return CIUnread, "ci.loop off"
	case pr.ChecksCut:
		return CIUnread, "checks list cut"
	}
	r := Classify(pr.Checks)
	switch {
	case len(r.Failing) > 0:
		return CIRed, ""
	case r.Running:
		return CIUnread, "checks pending"
	case len(r.Status) == 0:
		return CINone, ""
	}
	return CIGreen, ""
}

// Verdict is a row's merge-ready verdict.
type Verdict struct {
	Ready     bool     // green: no reason
	Mergeable bool     // the person's m allowed: ready, or amber on CI not read alone
	Reasons   []string // amber: in the fixed order conflict, CI, older approval or approvals, [wip]
	Note      string   // green's dim note ("no CI")
}

// Readiness is it's verdict against base. Ready needs the current
// approvers its class needs (review.Needed: two with no class), CI green or none, git's clean judgement this pass, and no
// [wip] in the title.
func Readiness(it bus.MergeItem, base string) Verdict {
	var v Verdict
	blocked := false
	block := func(r string) { v.Reasons, blocked = append(v.Reasons, r), true }
	older := it.Approval != "" // an older approval's row: never judged for conflicts, its approvers the old head's
	switch it.Conflict {
	case ConflictClean:
	case ConflictFound:
		block("conflict with " + base)
	default:
		if older {
			break
		}
		if it.ConflictWhy != "" {
			block("conflict not checked: " + it.ConflictWhy)
		} else {
			block("conflict not checked")
		}
	}
	switch it.CI {
	case CIGreen:
	case CINone:
		v.Note = "no CI"
	case CIRed:
		block("CI red: " + CIRedText(it.CIRed))
	default: // unread, or a row judged before CI states: amber, m still allowed
		if it.CIWhy != "" {
			v.Reasons = append(v.Reasons, "CI not read: "+it.CIWhy)
		} else {
			v.Reasons = append(v.Reasons, "CI not read")
		}
	}
	if it.NoCheckRun && it.CI == CINone { // §1.5: amber, mergeable with the person's yes
		v.Reasons = append(v.Reasons, NoCheckRunReason)
	}
	if r := approvalReason(it); r != "" {
		block(r)
	} else if ok, why := review.Needed(review.Class(it.Class), it.Approvers, it.Rejecters); !ok {
		if it.Class == "" { // no class: two approvals, as before, said as before
			n := len(it.Approvers)
			why = fmt.Sprintf("%d %s", n, map[bool]string{true: "approval", false: "approvals"}[n == 1])
		}
		block(why)
	}
	if strings.Contains(strings.ToLower(it.Title), "[wip]") {
		block("[wip] in the title")
	}
	v.Ready = len(v.Reasons) == 0
	v.Mergeable = !blocked
	if !v.Ready {
		v.Note = ""
	}
	return v
}

// Judge stores each row's verdict, the queue's and the blocked ones. A pass
// whose CI loop failed (rec.CI set) first makes a green or no-CI row "CI
// not read": an old rollup must not stand (foureyes on the note, r4).
func Judge(rec *bus.MergeQueueRecord) {
	for _, list := range [][]bus.MergeItem{rec.Items, rec.Blocked} {
		for i := range list {
			it := &list[i]
			if rec.CI != "" && (it.CI == CIGreen || it.CI == CINone) {
				it.CI, it.CIWhy = CIUnread, "CI read failed"
			}
			v := Readiness(*it, rec.Base)
			it.Ready, it.Mergeable, it.Reasons, it.Note = v.Ready, v.Mergeable, v.Reasons, v.Note
		}
	}
}
