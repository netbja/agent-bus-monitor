package dispatchsvc

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"strconv"
	"strings"

	"github.com/netbja/agent-bus-monitor/bus"
	"github.com/netbja/agent-bus-monitor/dispatch"
	"github.com/netbja/agent-bus-monitor/health"
	"github.com/netbja/agent-bus-monitor/lifecycle"
)

// A holder build lost (cleaning-up-agents §6.2, step 4c-2): after §8's pass,
// the merge queue's pass tells master once per episode of a build lost (no
// holder of its key answers: <K>@gone:<its agents' newest proof>, so a loss
// after the build came back is another episode; or its holder restarted:
// <K>@<its socket's start, Unix s>), mark holderlost:<K>, and each agent
// named its own mark (bus.HolderLostAgentMark) in the same script, listing each
// agent lost with it with its presence, its requests and what §8 did, and
// the line that brings it back. A loss whose agents all stopped owing
// nothing wakes nobody (a planned switch's notice is step 7's). With master
// among them, the person is told once (holderlost-person:<K>): the
// directive waits in master's queue.

// holderLoss is one build's loss: its agents proved gone with it, not done,
// neither parked nor running.
type holderLoss struct {
	key, raw, episode string
	restarted         bool
	agents            []health.HolderAgent
}

// holderLosses are e's lost builds, by key: one no holder answers, and one
// whose holder started after an agent's last proof in its terminals.
func holderLosses(e health.HolderEvidence) []holderLoss {
	if !e.AgentsKnown {
		return nil
	}
	answers, raw := map[string]*health.HolderBuild{}, map[string]string{}
	for i := range e.Builds {
		b := &e.Builds[i]
		if b.Answers {
			answers[b.Key] = b
		}
		if b.Raw != "" {
			raw[b.Key] = b.Raw
		}
	}
	byKey := map[string]*holderLoss{}
	for _, a := range e.Agents {
		if a.Presence == health.PresenceParked || a.Presence == health.PresenceRunning {
			continue
		}
		b, on := answers[a.Key]
		if on && a.ProvedAgo <= b.Since { // proved since its holder started: not lost with it
			continue
		}
		l := byKey[a.Key]
		if l == nil {
			l = &holderLoss{key: a.Key, raw: a.Key}
			if r, ok := raw[a.Key]; ok {
				l.raw = r
			}
			if on {
				l.restarted, l.episode = true, a.Key+"@"+strconv.FormatInt(b.Started.Unix(), 10)
			}
			byKey[a.Key] = l
		}
		l.agents = append(l.agents, a)
	}
	out := make([]holderLoss, 0, len(byKey))
	for _, l := range byKey {
		if !l.restarted { // this loss: its agents as they were proved last
			var newest int64
			for _, a := range l.agents {
				newest = max(newest, a.IdentTS)
			}
			l.episode = l.key + "@gone:" + strconv.FormatInt(newest, 10)
		}
		sort.Slice(l.agents, func(i, j int) bool { return l.agents[i].Name < l.agents[j].Name })
		out = append(out, *l)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].key < out[j].key })
	return out
}

// lostRequest is what a request of an agent lost says, "" for one the loss
// does not concern: open, blocked by §8, or closed by §8 since the agent's
// last proof (identTS, Unix ms).
func lostRequest(e bus.BoardEntry, identTS int64) string {
	r := e.Request
	switch {
	case e.State == "done":
		c := r.ClosedOnMerge
		if c == nil || !c.OwnerGone || r.RespondedAt < identTS || len(c.Head) < 8 {
			return ""
		}
		if c.PR > 0 {
			return fmt.Sprintf("closed on merge, #%d head %s in %s", c.PR, c.Head[:8], c.Base)
		}
		return fmt.Sprintf("closed on merge, head %s in %s", c.Head[:8], c.Base)
	case e.State == "blocked" && strings.HasPrefix(r.BlockedReason, "owner lost:"):
		return "blocked, owner lost"
	case e.State == "requested" || e.State == "accepted" || e.State == "review" || e.State == "blocked":
		return "open"
	}
	return ""
}

// lostRequests are agent's requests the loss concerns, sorted by task.
func lostRequests(agent string, board map[string]bus.BoardEntry, snaps map[string]bus.AgentSnapshot) []string {
	var out []string
	for task, e := range board {
		if e.Request == nil || e.Request.Target != agent {
			continue
		}
		if what := lostRequest(e, snaps[agent].IdentTS); what != "" {
			out = append(out, fmt.Sprintf("%s (%s): %s", task, e.State, what))
		}
	}
	sort.Strings(out)
	return out
}

// holderLossTellable: an agent lost (or not judged), or a request the loss
// concerns.
func holderLossTellable(l holderLoss, board map[string]bus.BoardEntry, snaps map[string]bus.AgentSnapshot) bool {
	for _, a := range l.agents {
		if a.Presence != health.PresenceStopped || len(lostRequests(a.Name, board, snaps)) > 0 {
			return true
		}
	}
	return false
}

// holderLostText is master's directive. resume is the session {p}:resume
// holds for an agent, "" none.
func holderLostText(project string, l holderLoss, board map[string]bus.BoardEntry, snaps map[string]bus.AgentSnapshot, pres map[string]health.PresenceAgent, resume func(string) string) string {
	how := "gone"
	if l.restarted {
		how = "restarted"
	}
	lines := []string{fmt.Sprintf("Holder build %s %s (unplanned). Agents:", l.raw, how)}
	for _, a := range l.agents {
		word := a.Presence
		if word == "" {
			word = "presence unknown"
		}
		reqs := lostRequests(a.Name, board, snaps)
		owed := "nothing owed."
		if len(reqs) > 0 {
			owed = strings.Join(reqs, "; ") + "."
		}
		line := fmt.Sprintf("- %s (%s): %s", a.Name, word, owed)
		if a.Presence == health.PresenceLost {
			if why := pres[a.Name].Reason; strings.HasPrefix(why, "required: ") {
				line = strings.TrimSuffix(line, ".") + "; " + why + "."
			} else {
				back := "agentbus --project " + project + " pop " + a.Name
				if s := resume(a.Name); s != "" {
					back += " --resume " + s
				}
				line += " Bring " + a.Name + " back: " + back
			}
		}
		lines = append(lines, line)
	}
	return strings.Join(lines, "\n")
}

// holderLost runs §6.2's notices; only a lost lease is returned. Nothing is
// told from a guess: the evidence, the agents, the holder's live terminals
// and the board must all be read.
func (c *mergeQueueChore) holderLost(ctx context.Context, token string) error {
	if c.holderNow == nil || c.liveTerms == nil {
		return nil
	}
	e, err := c.holderNow()
	if err != nil || !e.Known {
		return nil
	}
	snaps, err := c.b.Agents(ctx)
	if err != nil {
		return nil
	}
	now, err := c.b.ServerTime(ctx)
	if err != nil {
		return nil
	}
	live := c.liveTerms(ctx) // unread (nil): every agent reads as running, so none is lost and nothing is told
	pres := map[string]health.PresenceAgent{}
	words := map[string]string{}
	for _, a := range presenceOf(ctx, c.b, c.getenv, func(context.Context) map[string]bool { return live }, snaps) {
		pres[a.Name], words[a.Name] = a, a.Presence
	}
	alive := c.alive
	if alive == nil {
		alive = provedAlive(lifecycle.HostBootID(), dispatch.ProcStart)
	}
	e = withHolderAgents(e, snaps, now, alive, words)
	board, err := c.b.Board(ctx)
	if err != nil {
		return nil
	}
	resume := func(a string) string {
		if r, err := c.b.ResumeOf(ctx, a); err == nil && r != nil && bus.ValidSessionID(r.Session) {
			return r.Session
		}
		return ""
	}
	master := c.masterName()
	for _, l := range holderLosses(e) {
		if !holderLossTellable(l, board, snaps) {
			continue
		}
		named := make([]string, len(l.agents))
		for i, a := range l.agents {
			named[i] = bus.HolderLostAgentMark(l.key, a.Name, a.IdentTS)
		}
		_, err := c.b.FencedCmdOnceMarks(ctx, token, bus.HolderLostMark(l.key), l.episode, named, "dispatch", master, bus.CmdDirective,
			holderLostText(c.b.Project(), l, board, snaps, pres, resume), false)
		if errors.Is(err, bus.ErrNotHolder) {
			return err
		}
		for _, a := range l.agents {
			if a.Name != master {
				continue
			}
			msg := fmt.Sprintf("holder build %s lost with %s in it; %s is told when it returns.", l.raw, master, master)
			if _, err := c.b.FencedNotifyOnceForPerson(ctx, token, bus.HolderLostPersonMark(l.key), l.episode, "dispatch", msg); errors.Is(err, bus.ErrNotHolder) {
				return err
			}
		}
	}
	return c.dropHolderLostMarks(ctx, token, e, snaps)
}

// dropHolderLostMarks drops the marks no loss holds any more: an agent's
// whose snapshot is gone, or is another incarnation;
// and a build's (master's and the person's) once no agent's pane and no
// build of the evidence carry its key. Only a lost lease is returned.
func (c *mergeQueueChore) dropHolderLostMarks(ctx context.Context, token string, e health.HolderEvidence, snaps map[string]bus.AgentSnapshot) error {
	marks, err := c.b.QuotaMarks(ctx)
	if err != nil {
		return nil
	}
	live := map[string]bool{}
	for _, b := range e.Builds {
		live[b.Key] = true
	}
	for _, s := range snaps {
		if k, _, ok := health.HolderPane(s.Pane); ok {
			live[k] = true
		}
	}
	var stale []string
	for field := range marks {
		key, agent, ts, ok := bus.HolderLostMarkParts(field)
		if !ok {
			continue
		}
		if agent != "" {
			if s, on := snaps[agent]; !on || s.IdentTS != ts { // another pane is another proof: another incarnation
				stale = append(stale, field)
			}
			continue
		}
		if !live[key] {
			stale = append(stale, field)
			if _, on := marks[bus.HolderLostPersonMark(key)]; on {
				stale = append(stale, bus.HolderLostPersonMark(key))
			}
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
