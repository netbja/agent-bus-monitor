package dispatchsvc

import (
	"context"
	"errors"
	"os"
	"slices"
	"sort"
	"time"

	"github.com/netbja/agent-bus-monitor/attention"
	"github.com/netbja/agent-bus-monitor/bus"
	"github.com/netbja/agent-bus-monitor/config"
	"github.com/netbja/agent-bus-monitor/health"
	"github.com/netbja/agent-bus-monitor/rolecfg"
)

// gate-owed's reader (no-silent-wait S2): every open gate of the project
// (bus.AllGates, so a gate on an unregistered role is seen), its challenge's
// entry and delivery, and, per reviewer owing one, the facts its row and
// S2a's words need. Each read that fails makes the pass unknown, with its
// phrase: no rung is sent on a partial read. The judgement is
// health.EvaluateGateOwed; the acts gateOwedAct's.

func (s *stallReader) gateOwed(ctx context.Context) (health.Outcome, error) {
	now := s.now()
	set := readStallSettings(s.getenv)
	in := health.GateOwedInput{Now: now, After: set.quiet}
	defer s.keep(func() { s.lastGate = &in }) // every return: never a stale act
	if in.After <= 0 {
		return health.EvaluateGateOwed(in), nil
	}
	if phrase := s.readGateOwed(ctx, &in); phrase != "" {
		in = health.GateOwedInput{Now: now, After: set.quiet, ReadErr: phrase}
	}
	return health.EvaluateGateOwed(in), nil
}

func (s *stallReader) readGateOwed(ctx context.Context, in *health.GateOwedInput) string {
	all, err := s.b.AllGates(ctx)
	if err != nil {
		return "gates unavailable"
	}
	if len(all) == 0 {
		return ""
	}
	cmds, _, err := s.b.Recent(ctx, []string{"cmd"}, stallCmdScan)
	if err != nil {
		return "cmd history unavailable"
	}
	challenge := map[string]bus.Event{} // target|ref -> its newest challenge entry
	for _, e := range cmds {
		if e.Type == bus.CmdChallenge && e.Ref != "" {
			challenge[e.Target+"|"+e.Ref] = e
		}
	}
	snaps, err := s.b.Agents(ctx)
	if err != nil {
		return "agents unavailable"
	}
	observed, err := s.b.Observed(ctx)
	if err != nil {
		return "observations unavailable"
	}
	usage, err := s.b.Usage(ctx)
	if err != nil {
		return "usage unavailable"
	}
	asks, err := s.b.Asks(ctx)
	if err != nil {
		return "asks unavailable"
	}
	marks, err := s.b.QuotaMarks(ctx)
	if err != nil {
		return "stall marks unavailable"
	}
	var autoPop map[string]string
	if s.autoPop != nil {
		autoPop, err = s.autoPop(ctx)
		if err != nil {
			autoPop = nil // a manifest not read starts nothing: the departed row, master at 2x
		}
	}
	var live map[string]bool
	if s.liveTerms != nil {
		live = s.liveTerms(ctx) // nil: not read, no pane is called gone
	}
	stuckAfter := config.Machine(s.getenv).Duration("dispatch.stuck_after")
	in.Reviewers = map[string]health.GateReviewer{}
	in.Woke = map[string]health.WokeMark{}
	for _, name := range sortedKeys(all) {
		snap, registered := snaps[name]
		var o bus.Obligation
		if registered {
			if o, err = s.b.Obligation(ctx, name, bus.DefaultHorizon); err != nil {
				return "delivery cursors unavailable"
			}
		}
		for _, ref := range sortedKeys(all[name]) {
			meta := bus.ParseGateMeta(all[name][ref])
			g := health.OwedGate{Reviewer: name, Ref: ref, Subject: meta.Subject, Author: meta.Challenger, Delivered: true}
			if e, ok := challenge[name+"|"+ref]; ok {
				g.At, g.ChallengeID = time.UnixMilli(idMS(e.ID)), e.ID
				if registered {
					g.Delivered = !health.StreamIDLess(o.LastDelivered, e.ID) && !slices.Contains(o.PendingIDs, e.ID)
				}
			}
			in.Gates = append(in.Gates, g)
		}
		r := health.GateReviewer{Registered: registered, AutoPopAny: autoPop[name] == "any"}
		if registered {
			r.State, r.DeclaredAt = snap.State, time.UnixMilli(snap.DeclaredTS())
			if r.Armed, err = s.b.Armed(ctx, name); err != nil {
				return "receiver leases unavailable"
			}
			if live != nil && snap.Pane != "" && !live[name] {
				r.Gone = true
			}
			if snap.Provider != "" && marks["hold:"+snap.Provider] != "" {
				r.Held = "quota held: " + snap.Provider
			}
			obs, ok := observed[name]
			a := attention.Agent{State: snap.State, StateAt: r.DeclaredAt, OpenAsk: bus.OpenQuestionsOf(name, asks),
				Obs: attention.Observe(obs, ok, snap.PID), StuckAfter: stuckAfter}
			if attention.ScreenStuck(a, in.Now) {
				r.Stuck = a.Obs.ScreenSince
			}
			r.Prompt = attention.PromptBlocked(a, in.Now)
			if a.Obs.OwnPID && a.Obs.Fresh(in.Now) && a.Obs.State == "idle" {
				r.ReadySince = a.Obs.Since
			}
			u, read := usage[name]
			r.Doing = health.ReviewerDoing(name, health.DoingFacts{Client: snap.Client,
				SessionProved: snap.PID != 0 && bus.ValidSessionID(snap.IdentSession), UsageRead: read,
				LastTool: u.LastTool, LastToolTS: u.LastToolTS, ObsFresh: ok && a.Obs.Fresh(in.Now), OwnPID: a.Obs.OwnPID,
				ObsAt: obs.At, ScreenSince: obs.ScreenSince})
		} else {
			evs, err := s.b.SwapLog(ctx, name, 0)
			if err != nil {
				return "swap ledger unavailable"
			}
			for _, e := range evs {
				if e.Event == bus.SwapWouldRelaunch {
					continue
				}
				if e.Event == bus.SwapRetire {
					r.RetiredBy = "other"
					if e.By == "dispatch" {
						r.RetiredBy = "dispatch"
					}
				}
				break
			}
			st, err := s.b.AutoPop(ctx, name)
			if err != nil {
				return "auto-pop record unavailable"
			}
			r.AutoPopState, r.AutoPopReason = st.Record.State, st.Record.Reason
			if st.Record.At > 0 {
				r.AutoPopAt = time.UnixMilli(st.Record.At)
			}
		}
		in.Reviewers[name] = r
		for _, m := range []string{health.GateOwedAgentMark, health.GateOwedMasterMark, health.GateOwedPersonMark} {
			in.Woke[m+name] = health.WokeMark{Episode: marks[m+name], At: bus.MarkAt(marks, m+name)}
		}
	}
	return ""
}

// gateOwedAct is gate-owed's hook after its stored record: the wakes with
// FencedCmdOnceAt (the rung's :at times the next), the person's notices,
// each once per episode. A target being swapped is skipped; the next pass
// sends it.
func (s *stallReader) gateOwedAct(ctx context.Context, token string) error {
	s.mu.Lock()
	var in health.GateOwedInput
	have := s.lastGate != nil
	if have {
		in = *s.lastGate
	}
	master := s.escalateTo()
	s.mu.Unlock()
	if !have {
		return nil
	}
	wakes, notices := health.GateOwedActs(in, master)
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

// gateStarts are the auto-pop starts the last gate-owed pass names, for the
// dispatch loop (AutoPopConfig.GateStarts); nil before the first pass.
func (s *stallReader) gateStarts() map[string]health.GateStart {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.lastGate == nil {
		return nil
	}
	return health.GateOwedStarts(*s.lastGate)
}

// manifestAutoPop is each pop role's auto_pop, from the installed manifest.
func manifestAutoPop(context.Context) (map[string]string, error) {
	path, err := rolecfg.ManifestPath(os.Getenv)
	if err != nil {
		return nil, err
	}
	m, err := rolecfg.Load(path)
	if err != nil {
		return nil, err
	}
	out := map[string]string{}
	for _, role := range m.RolesByTier("pop") {
		out[role] = m.RoleAutoPop(role)
	}
	return out, nil
}

// sortedKeys are m's keys in order: the reads and the gates come out the same
// on every pass.
func sortedKeys[V any](m map[string]V) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}
