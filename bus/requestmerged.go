package bus

import (
	"context"
	"fmt"
	"strings"

	"github.com/netbja/agent-bus-monitor/broker"
	"github.com/netbja/agent-bus-monitor/config"
)

// Close on merge (board-drift §3.3, §3.4): the merge queue's pass found a
// review request's branch head delivered into the base. One fenced change
// checks the lease, that the request is still in review on that branch, and
// closes it (done, closed_on_merge, responded_at from TIME) or, for a
// --more step, sends it back to accepted with the step recorded. It writes
// no reply, so it wakes nobody (Q3), and one request-merged event.

// What FencedRequestMerged did.
const (
	MergedClosed = "closed" // done, closed on merge
	MergedStep   = "step"   // a --more step: back to accepted
	MergedOpen   = "open"   // a last review, steps still listed (sibling-enforce §3.4): back to accepted
	MergedNone   = ""       // nothing: not in review on that branch any more
)

// FencedRequestMerged closes task on its branch's merge, fenced by the
// dispatch lease; MergedNone when the request changed since it was read:
// another state or branch, or another review (reviewN, its review_n then).
// pr is the pull request the pass saw for the branch, recorded on a close
// (0: none seen).
func (b *Bus) FencedRequestMerged(ctx context.Context, token, task, branch, head, base string, reviewN, pr int) (string, error) {
	if !ValidName(task) || !config.ValidBranchName(branch) || !ValidHead(head) || !config.ValidBranchName(base) || pr < 0 {
		return "", fmt.Errorf("request merged: invalid task, branch, head or base")
	}
	out := MergedNone
	err := b.changeTaskFenced(ctx, token, task, nil, func(rec *boardRecord, _ broker.Snapshot) (*decision, error) {
		out = MergedNone
		r := rec.req
		if rec.state() != "review" || r.Str("branch") != branch || r.Int("review_n") != int64(reviewN) {
			return nil, nil
		}
		detail := task + " " + branch + " " + head
		open := openStepsOf(r)
		if more := r.Bool("review_more"); more || len(open) > 0 {
			out = MergedStep
			if !more {
				out = MergedOpen
				detail += " open " + strings.Join(open.names(), ",")
			}
			r["merged_steps"] = broker.Array(append(r.List("merged_steps"), broker.String(head))...)
			forgetReview(r)
			rec.e["state"] = broker.String("accepted")
		} else {
			out = MergedClosed
			closed := broker.Object{"head": broker.String(head), "base": broker.String(base), "via": broker.String("branch"), "from": broker.String("review")}
			if pr > 0 {
				closed["pr"] = broker.Int(int64(pr))
			}
			r["closed_on_merge"], r["responded_at"] = closed.JSON(), broker.Now()
			rec.e["state"] = broker.String("done")
		}
		rec.moved()
		// The merge's audit line goes in the same step (audit step 2, master's
		// answer: merge is recorded here).
		return &decision{writes: append([]broker.Write{appendDispatchEvent(EventRequestMerged, r.Str("target"), detail)},
			appendAudit(AuditEntry{Action: "merge", Actor: "dispatch", Target: branch, Outcome: AuditOK,
				Detail: "head " + head[:8] + " into " + base + ", request " + task + " " + out})...)}, nil
	})
	if err != nil {
		return "", err
	}
	return out, nil
}

// FencedRequestDoneMerged records the delivery of a request already done
// (plan-lifecycle §A2): its recorded commit head is in base, found by the
// merge queue's pass; pr the pull request seen for its branch (0 none).
// Fenced by the dispatch lease, written once; false when nothing was
// written (not done, another commit, merged or closed on merge already).
// It writes no reply, so it wakes nobody.
func (b *Bus) FencedRequestDoneMerged(ctx context.Context, token, task, head, base string, pr int) (bool, error) {
	return b.FencedRequestDoneMergedAs(ctx, token, task, head, head, base, pr)
}

// FencedRequestDoneMergedAs is FencedRequestDoneMerged for a request whose
// recorded commit is recorded, a prefix of head the pass resolved it to
// (G8: request done --commit takes a short sha); Merged.Head is head.
func (b *Bus) FencedRequestDoneMergedAs(ctx context.Context, token, task, recorded, head, base string, pr int) (bool, error) {
	if !ValidName(task) || !ValidHead(head) || !ValidCommitID(recorded) || !strings.HasPrefix(head, recorded) || !config.ValidBranchName(base) || pr < 0 {
		return false, fmt.Errorf("request done merged: invalid task, commit, head, base or pr")
	}
	wrote := false
	err := b.changeTaskFenced(ctx, token, task, nil, func(rec *boardRecord, _ broker.Snapshot) (*decision, error) {
		wrote = false
		r := rec.req
		if rec.state() != "done" || r.Str("commit") != recorded || r.Obj("merged") != nil || r.Obj("closed_on_merge") != nil {
			return nil, nil
		}
		merged := broker.Object{"head": broker.String(head), "base": broker.String(base), "at": broker.Now()}
		if pr > 0 {
			merged["pr"] = broker.Int(int64(pr))
		}
		r["merged"], wrote = merged.JSON(), true
		return &decision{writes: []broker.Write{appendDispatchEvent(EventRequestMerged, r.Str("target"), task+" "+head+" done")}}, nil
	})
	return wrote && err == nil, err
}
