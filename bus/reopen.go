package bus

import (
	"context"
	"fmt"

	"github.com/netbja/agent-bus-monitor/broker"
)

// Reopen (cleaning-up-agents §8.5): request reopen, by master or the
// person, puts a request the merge queue closed back in the state it was
// closed from. Its closed_on_merge moves into reopened {closed_on_merge,
// by, person, at, reason}, with the link that closed it cleared so the
// next pass does not close it again on the same head: delivered, and a
// review's review_base (its branch kept, judged again at its next review).
// The WIP limit does not refuse it: a resume.

// ReopenRequest reopens task, closed on merge, by by (person: the person,
// --as); it returns the state restored. Refused on any other request: one
// not done, done by its owner or the body's loss, or reopened since (its
// close then moved into reopened); on one whose body neither the cmd stream
// nor the history archive holds (no accept could resume it, reviewer-codex); and without a
// reason.
func (b *Bus) ReopenRequest(ctx context.Context, task, by, reason string, person bool) (string, error) {
	if !ValidName(task) || !ValidName(by) {
		return "", fmt.Errorf("invalid task or name")
	}
	if err := stepReason(reason); err != nil {
		return "", err
	}
	body, from, bound := b.bodyOf(task), "", ""
	_, err := b.changeTask(ctx, task, nil, func(rec *boardRecord, _ broker.Snapshot) (*decision, error) {
		if err := tracked(rec); err != nil {
			return nil, err
		}
		if err := sameRequest(rec, &bound); err != nil {
			return nil, err
		}
		r := rec.req
		closed := r.Obj("closed_on_merge")
		if rec.state() != "done" || closed == nil {
			return nil, refuseRequest("only a request closed on merge reopens: %s is %s", task, rec.state())
		}
		where, err := body(ctx, bound)
		if err != nil {
			return nil, err
		}
		if where == bodyMissing {
			return nil, refuseRequest("request body missing (id %s); cannot reopen (cmd retention removed it: send the task again)", bound)
		}
		from = closed.Str("from")
		if via := closed.Str("via"); from == "" && (via == "" || via == "branch") {
			from = "review" // a close older than the record: a branch close was always from review
		}
		if from != "accepted" && from != "review" {
			return nil, refuseRequest("only a request closed on merge reopens: its closed-from state is not recorded")
		}
		reopened := broker.Object{"closed_on_merge": r["closed_on_merge"], "by": broker.String(by), "at": broker.Now(), "reason": broker.String(reason)}
		if person {
			reopened["person"] = broker.T("true")
		}
		r["reopened"] = reopened.JSON()
		for _, n := range []string{"closed_on_merge", "responded_at", "delivered", "review_base"} {
			delete(r, n)
		}
		rec.e["state"] = broker.String(from)
		rec.moved()
		return &decision{guards: where.guard(bound)}, nil
	})
	if err != nil {
		return "", err
	}
	return from, nil
}
