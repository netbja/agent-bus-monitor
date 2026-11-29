package dispatchsvc

import (
	"context"
	"errors"
	"sort"
	"strings"

	"github.com/netbja/agent-bus-monitor/bus"
	"github.com/netbja/agent-bus-monitor/health"
)

// Orphan requests (cleaning-up-agents §8, step 4b): after close on merge,
// the merge queue's pass looks at the open requests whose owner no longer
// holds them. A gone owner's request whose delivery link merged is closed
// (§8.3); a lost owner's request that no link closes is blocked, never
// closed by guess (§8.4). Everything else is left: a running owner on the
// accepting session (the same process, or a resume of it) and a parked
// one close their own requests. Every read that fails leaves the request.

// orphanRelaunchGrace is the presence reason of a required role self-repair
// relaunches: its requests are not blocked while the relaunch is pending.
const orphanRelaunchGrace = "required: self-repair relaunches it"

// orphanAct is one write of the pass: a close on link (close set) or a
// block with reason, each re-checked against state, owner and read.
type orphanAct struct {
	task, state, owner string
	read               bus.OwnerRead
	close              *bus.DeliveredLink
	reason             string
	link               *bus.DeliveredLink // a block's link as read (nil: none), re-checked by the write
}

// ownerGone is §8.1: the owner lost or stopped, never registered, or run
// as another process on another session than the one that accepted it. A
// resume of the accepting session is the same owner; a request with no
// accepted_by, or no session on either side, has its owner gone only when
// it is lost or stopped. A parked owner is never gone.
func ownerGone(r *bus.RequestInfo, s bus.AgentSnapshot, registered bool, presence string) bool {
	switch {
	case !registered:
		return true
	case presence == health.PresenceParked:
		return false
	case presence == health.PresenceLost || presence == health.PresenceStopped:
		return true
	}
	a := r.AcceptedBy
	if a == nil || a.Session == "" || s.IdentSession == "" {
		return false
	}
	return (s.PID != a.PID || s.PIDStart != a.PIDStart) && s.IdentSession != a.Session
}

// judgeOrphans is the pass's decision for each open request, sorted by
// task. merged judges a delivery link: (merged, known); an unknown one is
// left for the next pass.
func judgeOrphans(board map[string]bus.BoardEntry, snaps map[string]bus.AgentSnapshot, pres map[string]health.PresenceAgent, merged func(bus.DeliveredLink) (bool, bool)) []orphanAct {
	tasks := make([]string, 0, len(board))
	for t := range board {
		tasks = append(tasks, t)
	}
	sort.Strings(tasks)
	var out []orphanAct
	for _, task := range tasks {
		e := board[task]
		r := e.Request
		if r == nil || r.Target == "" || (e.State != "accepted" && e.State != "review") {
			continue
		}
		s, registered := snaps[r.Target]
		p, judged := pres[r.Target]
		if registered && !judged {
			continue // its presence unread: nothing is told from a guess
		}
		act := orphanAct{task: task, state: e.State, owner: r.Target, read: bus.OwnerReadOf(snaps, r.Target)}
		if ownerGone(r, s, registered, p.Presence) && !r.ReviewMore && r.Delivered != nil {
			m, known := merged(*r.Delivered)
			if !known {
				continue
			}
			if m {
				l := *r.Delivered
				act.close = &l
				out = append(out, act)
				continue
			}
		}
		if registered && p.Presence == health.PresenceLost && p.Reason != orphanRelaunchGrace && !strings.HasPrefix(p.Reason, "unknown") {
			if r.Delivered != nil && !r.ReviewMore {
				if _, known := merged(*r.Delivered); !known {
					continue
				}
			}
			act.reason = p.Reason
			if r.Delivered != nil {
				l := *r.Delivered
				act.link = &l
			}
			out = append(out, act)
		}
	}
	return out
}

// orphans runs the pass's orphan writes; only a lost lease is returned.
// It reads the board and the agents again, after close on merge's writes,
// and judges presence on the holder's live terminals: with none read,
// every agent reads as running and nothing is closed or blocked on a
// presence.
func (c *mergeQueueChore) orphans(ctx context.Context, token string, mc mergeClosePass) error {
	board, err := c.b.Board(ctx)
	if err != nil {
		return nil
	}
	snaps, err := c.b.Agents(ctx)
	if err != nil {
		return nil
	}
	pres := map[string]health.PresenceAgent{}
	for _, a := range presenceOf(ctx, c.b, c.getenv, c.liveTerms, snaps) {
		pres[a.Name] = a
	}
	type key struct {
		pr         int
		head, base string
	}
	seen := map[key][2]bool{} // once per link per pass
	merged := func(l bus.DeliveredLink) (bool, bool) {
		k := key{l.PR, l.Head, l.Base}
		if v, ok := seen[k]; ok {
			return v[0], v[1]
		}
		m, known := c.linkMerged(ctx, mc, l)
		seen[k] = [2]bool{m, known}
		return m, known
	}
	for _, a := range judgeOrphans(board, snaps, pres, merged) {
		if a.close != nil {
			_, err = c.b.FencedRequestMergedDelivery(ctx, token, a.task, a.state, a.owner, a.read, *a.close)
		} else {
			_, err = c.b.FencedRequestOrphaned(ctx, token, a.task, a.state, a.owner, a.read, a.link, a.reason)
		}
		if errors.Is(err, bus.ErrNotHolder) {
			return err
		}
	}
	return nil
}

// linkMerged judges a delivery link (§8.2): by its pull request when it has
// one (gh, in the merge queue's hardened environment), else, in local
// mode, its head by the git test of delivery (a squash counts by
// patch-id) into the base the pass read. known is false when the
// judgement could not be made: no gh, another base, a failed read.
func (c *mergeQueueChore) linkMerged(ctx context.Context, mc mergeClosePass, l bus.DeliveredLink) (merged, known bool) {
	if l.Base != mc.base {
		return false, false
	}
	cctx, cancel := context.WithTimeout(ctx, mergeQueueCall)
	defer cancel()
	if l.PR > 0 {
		if c.prMerged == nil || c.hasGH == nil || !c.hasGH(mc.env) {
			return false, false
		}
		m, err := c.prMerged(cctx, c.dir, mc.env, l.PR, l.Head, l.Base)
		return m, err == nil
	}
	if !mc.local || mc.baseTip == "" || c.delivered == nil {
		return false, false
	}
	d, err := c.delivered(cctx, c.dir, mc.env, mc.baseTip, []string{l.Head})
	if err != nil {
		return false, false
	}
	return d[l.Head], true
}
