package dispatchsvc

import (
	"context"
	"errors"
	"os"
	"slices"

	"github.com/netbja/agent-bus-monitor/bus"
	"github.com/netbja/agent-bus-monitor/health"
	"github.com/netbja/agent-bus-monitor/rolecfg"
)

// idle-implementer's reader (spec docs/superpowers/specs/2026-11-08-idle-implementer-design.md
// §2): the team as the stall guards read it, the quota holds by agent, the
// roles with the implement skill and the board's requested tasks by target.
// The judgement is health.EvaluateIdleImplementer.

func (s *stallReader) idleImplementer(ctx context.Context) (health.Outcome, error) {
	now := s.now()
	set := readStallSettings(s.getenv)
	in := health.IdleImplementerInput{Now: now, After: set.idle}
	defer s.keep(func() { s.lastIdle = &in }) // every return: never a stale wake
	if in.After <= 0 {
		return health.EvaluateIdleImplementer(in), nil
	}
	fail := func(phrase string) (health.Outcome, error) {
		in.ReadErr = phrase
		return health.EvaluateIdleImplementer(in), nil
	}
	read := s.implementers
	if read == nil {
		read = manifestImplementers
	}
	impl, err := read()
	if err != nil {
		return fail("role manifest unavailable")
	}
	in.Implementers = impl
	tr, phrase := s.readTeam(ctx, now, set)
	if phrase != "" {
		return fail(phrase)
	}
	in.Agents, in.Held = tr.agents, map[string]string{}
	for name, snap := range tr.snaps {
		if why := tr.held.of(name, snap.Provider); why != "" {
			in.Held[name] = why
		}
	}
	board, err := s.b.Board(ctx)
	if err != nil {
		return fail("board unavailable")
	}
	in.Requested, in.Accepted = map[string][]string{}, map[string][]health.AcceptedTask{}
	for task, e := range board {
		// A request's owner is its target (bus/requests.go writes both from one argument).
		switch {
		case e.State == "requested":
			in.Requested[e.Owner] = append(in.Requested[e.Owner], task)
		case e.State == "accepted" && e.Request != nil: // a request's, not a claim's; review, blocked, done: not idle on it (no-silent-wait S3)
			in.Accepted[e.Owner] = append(in.Accepted[e.Owner], health.AcceptedTask{Task: task, At: e.Updated})
		}
	}
	if phrase, err := s.readAcceptedFacts(ctx, &in, tr.snaps); err != nil {
		return fail(phrase)
	}
	return health.EvaluateIdleImplementer(in), nil
}

// readAcceptedFacts fills what S3 judges an accepted request by, only when an
// implementer of the team holds one: each read failed is the phrase of an
// unknown pass, never "no word" or "not armed" (fail closed).
func (s *stallReader) readAcceptedFacts(ctx context.Context, in *health.IdleImplementerInput, snaps map[string]bus.AgentSnapshot) (string, error) {
	var holders []string
	for _, a := range in.Agents {
		if !a.Dormant && slices.Contains(in.Implementers, a.Name) && len(in.Accepted[a.Name]) > 0 {
			holders = append(holders, a.Name)
		}
	}
	if len(holders) == 0 {
		return "", nil
	}
	// The retained cmd and report history, quiet-agent's read and latest-id rule.
	in.LastWrite = map[string]int64{}
	wrote := func(agent string, ms int64) { in.LastWrite[agent] = max(in.LastWrite[agent], ms) }
	for _, kind := range []string{"cmd", "report"} {
		evs, _, err := s.b.Recent(ctx, []string{kind}, stallCmdScan)
		if err != nil {
			return kind + " history unavailable", err
		}
		// Complete from where the stream lost entries, if it did: a stream that
		// merely began after the accept lost nothing (foureyes r1).
		lost, err := s.b.StreamLostBefore(ctx, kind)
		if err != nil {
			return kind + " history unavailable", err
		}
		in.HistoryFrom = max(in.HistoryFrom, idMS(lost))
		for _, e := range evs {
			if kind == "cmd" {
				wrote(e.From, idMS(e.ID))
			} else {
				wrote(e.Agent, idMS(e.ID))
			}
		}
	}
	for name, snap := range snaps {
		wrote(name, snap.DeclaredTS()) // a turn's flip is no word of the agent's
	}
	handoffs, err := s.b.Handoffs(ctx)
	if err != nil {
		return "hand-offs unavailable", err
	}
	parks, err := s.b.Parks(ctx)
	if err != nil {
		return "park records unavailable", err
	}
	marks, err := s.b.QuotaMarks(ctx)
	if err != nil {
		return "stall marks unavailable", err
	}
	in.Aside, in.Woke = map[string]string{}, map[string]health.WokeMark{}
	for _, name := range holders {
		armed, err := s.b.Armed(ctx, name)
		if err != nil {
			return "receiver leases unavailable", err
		}
		_, handedOff := handoffs[name]
		_, parked := parks[name]
		switch {
		case armed:
			in.Aside[name] = "armed"
		case handedOff:
			in.Aside[name] = "hand-off declared"
		case parked:
			in.Aside[name] = "parked"
		}
		for _, m := range []string{health.AcceptedAgentMark, health.AcceptedMasterMark, health.AcceptedPersonMark} {
			in.Woke[m+name] = health.WokeMark{Episode: marks[m+name], At: bus.MarkAt(marks, m+name)}
		}
	}
	return "", nil
}

// idMS is a stream id's millisecond part (bus.IDTime); 0 when malformed.
func idMS(id string) int64 {
	if t := bus.IDTime(id); !t.IsZero() {
		return t.UnixMilli()
	}
	return 0
}

// idleImplementerAct is the health loop's hook after a stored
// idle-implementer record: master woken for a requested task (FencedCmdOnce,
// as before), and the accepted ladder (no-silent-wait S3): its wakes with
// FencedCmdOnceAt, whose time sets the next rung, its notice for the person.
func (s *stallReader) idleImplementerAct(ctx context.Context, token string) error {
	s.mu.Lock()
	var in health.IdleImplementerInput
	ok := s.lastIdle != nil
	if ok {
		in = *s.lastIdle
	}
	master := s.escalateTo()
	s.mu.Unlock()
	if !ok {
		return nil
	}
	for _, w := range health.IdleImplementerWakes(in, master) {
		if _, err := s.b.FencedCmdOnce(ctx, token, w.Mark, w.Episode, "dispatch", w.Target, bus.CmdDirective, w.Text, false); err != nil && !errors.Is(err, bus.ErrSwapInProgress) {
			return err
		}
	}
	wakes, notices := health.AcceptedIdleActs(in, master)
	for _, w := range wakes {
		if _, err := s.b.FencedCmdOnceAt(ctx, token, w.Mark, w.Episode, "dispatch", w.Target, bus.CmdDirective, w.Text, false); err != nil && !errors.Is(err, bus.ErrSwapInProgress) {
			return err
		}
	}
	for _, n := range notices {
		if _, err := s.b.FencedNotifyOnceForPerson(ctx, token, n.Mark, n.Episode, "dispatch", n.Text); err != nil {
			return err
		}
	}
	return nil
}

// manifestImplementers are the manifest's roles whose skills include
// implement, sorted.
func manifestImplementers() ([]string, error) {
	path, err := rolecfg.ManifestPath(os.Getenv)
	if err != nil {
		return nil, err
	}
	m, err := rolecfg.Load(path)
	if err != nil {
		return nil, err
	}
	return rolesWithSkill(m, "implement"), nil
}

// rolesWithSkill are m's roles that resolve with skill, sorted.
func rolesWithSkill(m *rolecfg.Manifest, skill string) []string {
	var out []string
	for name := range m.Roles {
		if p, err := m.Resolve(name); err == nil && slices.Contains(p.Skills, skill) {
			out = append(out, name)
		}
	}
	slices.Sort(out)
	return out
}
