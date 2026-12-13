package dispatch

import (
	"context"
	"errors"

	"github.com/netbja/agent-bus-monitor/bus"
	"github.com/netbja/agent-bus-monitor/termhost"
)

// DrainConfig lets the dispatcher drain a gone agent's queue when nothing
// ties it (stale-queue-drain §3), instead of escalating it. A nil reader
// never drains its case: without ProcStart no process is proved ended
// (case a), without Terms no live terminal is proved absent (case b, tie 10).
type DrainConfig struct {
	ProcStart func(pid int) (uint64, error)
	Terms     func(ctx context.Context) ([]termhost.Term, error)
}

// drainGone tries the drain where Decide escalates a gone agent (§3.1):
// rule 7 "pane gone" with the recorded process proved ended (a), or rule 6
// with no registration and no retire (b). It reports whether the queue was
// drained; any tie, and any failed read but a lost lease, leaves the
// escalation to go out as today.
func (l *loop) drainGone(ctx context.Context, s *step, d Decision) (bool, error) {
	q := bus.GoneQueue{Agent: s.agent, HighID: s.o.HighID, EscalateTo: l.cfg.EscalateTo, After: l.cfg.EscalateAfter}
	switch {
	case d.Rule == 7 && d.Cause == "pane gone" && s.snap != nil && s.snap.PID != 0:
		if !ProcGone(s.snap, l.cfg.Drain.ProcStart) {
			return false, nil // alive, or unknown: not gone
		}
		q.Was, q.Why = &bus.RetiredAs{PID: s.snap.PID, PIDStart: s.snap.PIDStart}, "pane gone"
	case d.Rule == 6 && s.snap == nil && !s.x.Retired:
		if why := l.liveTerm(ctx, s.agent); why != "" {
			l.log(map[string]any{"agent": s.agent, "action": "drain kept", "reason": why})
			return false, nil
		}
		q.Why = "not registered"
	default:
		return false, nil
	}
	if q.HighID == "" {
		return false, nil
	}
	call(l.h.beforeDrain)
	res, err := l.b.DrainGoneQueue(ctx, l.token, q)
	if errors.Is(err, bus.ErrNotHolder) {
		return false, err
	}
	if err != nil { // unknown is never untied: the escalation as today
		l.logError(s.agent, "drain", err)
		return false, nil
	}
	if !res.Drained {
		l.log(map[string]any{"agent": s.agent, "action": "drain kept", "reason": res.Tie, "scanned": res.Scanned})
		return false, nil
	}
	l.log(map[string]any{"agent": s.agent, "action": "drained", "reason": q.Why, "ids": res.Acked, "scanned": res.Scanned, "to": l.cfg.EscalateTo})
	if res.Resolved {
		l.log(map[string]any{"agent": s.agent, "action": "resolved", "ref": res.EscID, "to": l.cfg.EscalateTo, "reason": "its queue drained"})
	}
	w, exists, err := l.b.Wake(ctx, s.agent)
	if err != nil {
		return true, err
	}
	s.w, s.exists = w, exists
	return true, nil
}

// liveTerm is tie 10 (case b): why a terminal of the project named for the
// role may still hold it, or "". A failed or missing read is a tie.
func (l *loop) liveTerm(ctx context.Context, agent string) string {
	if l.cfg.Drain.Terms == nil {
		return "no terminal list to read"
	}
	terms, err := l.cfg.Drain.Terms(ctx)
	if err != nil {
		return "the terminal list is unreadable: " + err.Error()
	}
	for _, t := range terms {
		if t.Name == agent {
			return "a terminal named for the role (" + string(t.ID) + ")"
		}
	}
	return ""
}
