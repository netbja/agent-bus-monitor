package bus

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/netbja/agent-bus-monitor/broker"
)

// Orphan requests (cleaning-up-agents §8.3, §8.4, step 4b): the merge
// queue's pass closes a gone owner's request on the delivery link agentbus
// deliver recorded, and blocks a lost owner's request no link closes. Each
// write is one fenced change that re-checks what the pass read: the
// request's state and owner, the owner's registration in {p}:agents (pid,
// pid_start and ts, or still absent: a respawn between the read and the
// write is another owner) and, for a close, the link recorded.

// MergedOpenMark is the {p}:quota mark of §8.4's flag to master, its
// episode the head that merged: one directive per request and head.
func MergedOpenMark(task string) string { return "merged-open:" + task }

// OwnerRead is the owner's registration as the pass read it: absent, or
// its pid, the pid's start and the snapshot's ts.
type OwnerRead struct {
	Absent   bool
	PID      int
	PIDStart uint64
	TS       int64
}

// OwnerReadOf is the read of snaps' entry for owner.
func OwnerReadOf(snaps map[string]AgentSnapshot, owner string) OwnerRead {
	s, ok := snaps[owner]
	if !ok {
		return OwnerRead{Absent: true}
	}
	return OwnerRead{PID: s.PID, PIDStart: s.PIDStart, TS: s.TS}
}

// still is whether owner's registration in agents ({p}:agents, as read) is the
// one the pass read.
func (o OwnerRead) still(agents map[string]string, owner string) bool {
	raw, ok := agents[owner]
	if o.Absent || !ok {
		return o.Absent && !ok
	}
	var s AgentSnapshot
	return json.Unmarshal([]byte(raw), &s) == nil && s.PID == o.PID && s.PIDStart == o.PIDStart && s.TS == o.TS
}

// changeOwned is changeTaskFenced on owner's request in state, while owner's
// registration is the one read: both are guarded. wrote is false when either
// changed since, or decide wrote nothing.
func (b *Bus) changeOwned(ctx context.Context, token, task, state, owner string, read OwnerRead, decide func(rec *boardRecord) *decision) (wrote bool, err error) {
	err = b.changeTaskFenced(ctx, token, task, []broker.Read{broker.Fields(agentsKey, owner)}, func(rec *boardRecord, got broker.Snapshot) (*decision, error) {
		wrote = false
		agents := got.Found[2].Fields
		if rec.state() != state || rec.req.Str("target") != owner || !read.still(agents, owner) {
			return nil, nil
		}
		d := decide(rec)
		if d != nil {
			wrote = true
			d.guards = append(d.guards, broker.FieldWas(agentsKey, owner, agents))
		}
		return d, nil
	})
	return wrote && err == nil, err
}

// holds is whether r's delivery link is l (its pull request, head and base).
func holds(r broker.Object, l DeliveredLink) bool {
	d := r.Obj("delivered")
	return d != nil && d.Str("head") == l.Head && d.Str("base") == l.Base && d.Int("pr") == int64(l.PR)
}

// FencedRequestMergedDelivery closes task, owned by owner, on its delivery
// link l, which merged (§8.3: the pass judged its pull request, or its head
// in local mode), its owner gone. It writes nothing, and says false, when
// the request is no longer in state, owned by owner, without review_more
// and holding l, or when the owner's registration is no longer read. It
// writes closed_on_merge {head, base, via: delivery, pr, owner_gone, from}, done,
// responded_at from TIME, one request-merged event and no reply.
func (b *Bus) FencedRequestMergedDelivery(ctx context.Context, token, task, state, owner string, read OwnerRead, l DeliveredLink) (bool, error) {
	if !ValidName(task) || !ValidName(owner) || !ValidHead(l.Head) || l.Base == "" || l.PR < 0 || (state != "accepted" && state != "review") {
		return false, fmt.Errorf("request merged: invalid task, owner, state or link")
	}
	return b.changeOwned(ctx, token, task, state, owner, read, func(rec *boardRecord) *decision {
		r := rec.req
		if r.Bool("review_more") || !holds(r, l) {
			return nil
		}
		closed := broker.Object{"head": broker.String(l.Head), "base": broker.String(l.Base), "via": broker.String("delivery"),
			"owner_gone": broker.T("true"), "from": broker.String(state)}
		if l.PR > 0 {
			closed["pr"] = broker.Int(int64(l.PR))
		}
		r["closed_on_merge"], r["responded_at"] = closed.JSON(), broker.Now()
		rec.e["state"] = broker.String("done")
		rec.moved()
		return &decision{writes: append([]broker.Write{appendDispatchEvent(EventRequestMerged, owner, task+" delivery "+l.Head)},
			appendAudit(AuditEntry{Action: "merge", Actor: "dispatch", Target: task, Outcome: AuditOK,
				Detail: fmt.Sprintf("head %s into %s, request %s closed, its owner %s gone (delivery, PR #%d)", l.Head[:8], l.Base, task, owner, l.PR)})...)}
	})
}

// FencedRequestOrphaned blocks task, owned by owner (lost, §8.4), with
// blocked_reason "owner lost: <reason>": never closed by guess. It writes
// no blocked cmd entry (master hears of it in the lost agent's notice) and
// one request-orphaned event; nothing, and false, when the request, the
// owner's registration or its delivery link (link, nil for none) changed
// since the read: a link agentbus deliver records meanwhile is judged at
// the next pass, never left in a block no pass reopens (reviewer-codex on
// 4b). The owner's request accept resumes it.
func (b *Bus) FencedRequestOrphaned(ctx context.Context, token, task, state, owner string, read OwnerRead, link *DeliveredLink, reason string) (bool, error) {
	if !ValidName(task) || !ValidName(owner) || reason == "" || (state != "accepted" && state != "review") {
		return false, fmt.Errorf("request orphaned: invalid task, owner, state or reason")
	}
	return b.changeOwned(ctx, token, task, state, owner, read, func(rec *boardRecord) *decision {
		r := rec.req
		if link == nil && r.Obj("delivered") != nil || link != nil && !holds(r, *link) {
			return nil
		}
		rec.e["state"], r["blocked_reason"] = broker.String("blocked"), broker.String("owner lost: "+reason)
		rec.moved()
		return &decision{writes: []broker.Write{appendDispatchEvent(EventRequestOrphaned, owner, task+" "+reason)}}
	})
}
