package dispatchsvc

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"strings"

	"github.com/netbja/agent-bus-monitor/bus"
	"github.com/netbja/agent-bus-monitor/health"
	"github.com/netbja/agent-bus-monitor/mergequeue"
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
	presence           string             // the owner's presence, "" when not registered
	// flag: §8.4's flag to master (delivery: its link merged, the owner
	// still holding it; name: only a name match), with what merged.
	flag, flagHead, flagBase string
	flagPR                   int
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
// left for the next pass. named judges a name match (§8.4): the head
// approved under the task's own subject since the request's creation, and
// whether it is in the base; read only for a request deliver recorded no
// link on.
func judgeOrphans(board map[string]bus.BoardEntry, snaps map[string]bus.AgentSnapshot, pres map[string]health.PresenceAgent,
	merged func(bus.DeliveredLink) (bool, bool), named func(task string, since int64) (head string, merged, known bool)) []orphanAct {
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
		act := orphanAct{task: task, state: e.State, owner: r.Target, read: bus.OwnerReadOf(snaps, r.Target), presence: p.Presence}
		if !r.ReviewMore && r.Delivered != nil {
			m, known := merged(*r.Delivered)
			if !known {
				continue
			}
			if m {
				l := *r.Delivered
				if ownerGone(r, s, registered, p.Presence) {
					act.close = &l
				} else { // parked, or on the accepting session: its owner closes it (§8.4's flag)
					act.flag, act.flagPR, act.flagHead, act.flagBase = "delivery", l.PR, l.Head, l.Base
				}
				out = append(out, act)
				continue
			}
		}
		if registered && p.Presence == health.PresenceLost && p.Reason != orphanRelaunchGrace && !strings.HasPrefix(p.Reason, "unknown") {
			act.reason = p.Reason
			if r.Delivered != nil {
				l := *r.Delivered
				act.link = &l
			}
			out = append(out, act)
			continue
		}
		if r.ReviewMore || r.Delivered != nil {
			continue
		}
		// A name match is never a close (§8.2): it is flagged, once per head,
		// unless reopen undid a close on that very head.
		h, m, known := named(task, r.CreatedAt)
		if !known || !m || h == "" || (r.Reopened != nil && r.Reopened.ClosedOnMerge != nil && r.Reopened.ClosedOnMerge.Head == h) {
			continue
		}
		act.flag, act.flagHead = "name", h
		out = append(out, act)
	}
	return out
}

// mergedOpenText is §8.4's flag to master: the request, its owner's
// presence, what merged, and the two ways out.
func mergedOpenText(a orphanAct) string {
	who := a.presence
	if who == "" {
		who = "not registered"
	}
	what := fmt.Sprintf("its PR #%d merged into %s", a.flagPR, a.flagBase)
	switch {
	case a.flag == "name":
		what = fmt.Sprintf("head %s, approved under its name, merged into %s (deliver recorded no link)", a.flagHead[:8], a.flagBase)
	case a.flagPR == 0:
		what = fmt.Sprintf("its delivered head %s merged into %s", a.flagHead[:8], a.flagBase)
	}
	return fmt.Sprintf("%s (%s, %s %s): %s; close it (agentbus request done %s …) or say why it stays open.", a.task, a.state, a.owner, who, what, a.task)
}

// orphans runs the pass's orphan writes and flags; only a lost lease is
// returned.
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
	subjects := mergequeue.ApprovedSubjects(mc.vs)
	headIn := map[string][2]bool{} // a name match's head, once per pass
	named := func(task string, since int64) (string, bool, bool) {
		sh, ok := subjects[task]
		if p, okp := subjects["pr-"+task]; !ok || (okp && p.At > sh.At) { // docs' subject (pr-<task>), the newer
			sh, ok = p, okp
		}
		if !ok || sh.At < since { // none, or an approve older than the request: another task's
			return "", false, true
		}
		if v, ok := headIn[sh.Head]; ok {
			return sh.Head, v[0], v[1]
		}
		m, known := c.headMerged(ctx, mc, sh.Head)
		headIn[sh.Head] = [2]bool{m, known}
		return sh.Head, m, known
	}
	for _, a := range judgeOrphans(board, snaps, pres, merged, named) {
		switch {
		case a.flag != "":
			if a.flagBase == "" {
				a.flagBase = mc.base
			}
			_, err = c.b.FencedCmdOnce(ctx, token, bus.MergedOpenMark(a.task), a.flagHead, "dispatch", c.masterName(), bus.CmdDirective, mergedOpenText(a), false)
		case a.close != nil:
			_, err = c.b.FencedRequestMergedDelivery(ctx, token, a.task, a.state, a.owner, a.read, *a.close)
		default:
			_, err = c.b.FencedRequestOrphaned(ctx, token, a.task, a.state, a.owner, a.read, a.link, a.reason)
		}
		if errors.Is(err, bus.ErrNotHolder) {
			return err
		}
	}
	return c.dropMergedOpenMarks(ctx, token, board)
}

// dropMergedOpenMarks drops the flag's mark of a request no longer open
// (closed, or gone from the board): only a lost lease is returned.
func (c *mergeQueueChore) dropMergedOpenMarks(ctx context.Context, token string, board map[string]bus.BoardEntry) error {
	marks, err := c.b.QuotaMarks(ctx)
	if err != nil {
		return nil
	}
	var stale []string
	for field := range marks {
		task, ok := strings.CutPrefix(field, bus.MergedOpenMark(""))
		if !ok {
			continue
		}
		if e, on := board[task]; !on || (e.State != "accepted" && e.State != "review") {
			stale = append(stale, field)
		}
	}
	if len(stale) == 0 {
		return nil
	}
	sort.Strings(stale)
	if err := c.b.FencedQuotaDel(ctx, token, stale...); errors.Is(err, bus.ErrNotHolder) {
		return err
	}
	return nil
}

// headMerged judges a name match's head into the base tip the pass read,
// by the git test of delivery (a squash counts by patch-id); known is false
// when it could not be judged.
func (c *mergeQueueChore) headMerged(ctx context.Context, mc mergeClosePass, head string) (merged, known bool) {
	if mc.baseTip == "" || c.delivered == nil {
		return false, false
	}
	cctx, cancel := context.WithTimeout(ctx, mergeQueueCall)
	defer cancel()
	d, err := c.delivered(cctx, c.dir, mc.env, mc.baseTip, []string{head})
	if err != nil {
		return false, false
	}
	return d[head], true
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
