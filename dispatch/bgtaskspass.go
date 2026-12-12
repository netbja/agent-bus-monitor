package dispatch

import (
	"context"
	"errors"
	"time"

	"github.com/netbja/agent-bus-monitor/bus"
)

// The hook records' pass (holder-drain-auto §3.1 B): a local agent's
// {p}:bgtasks:<agent>:<pid>-<start> has no TTL, so the dispatcher deletes the
// key of an ended process, fenced like its other writes. Ended: the pid is
// gone (ErrNoProcess), or now has another start. A key that does not parse,
// the old per-agent key included, is deleted too. Each deletion is logged.
// A process it cannot read (any other error) keeps its key: only a proof
// ends it. A relayed agent's key is kept by the script itself (its TTL: its
// pid is another host's, bus.BgTasksRelayTTL).

// bgTasksEvery is the pass's throttle (local clock, never persisted).
const bgTasksEvery = time.Minute

func (l *loop) bgTasksPass(ctx context.Context) error {
	if !l.bgTasksAt.IsZero() && time.Since(l.bgTasksAt) < bgTasksEvery {
		return nil
	}
	keys, err := l.b.BgTasksKeys(ctx)
	if err != nil {
		return err
	}
	procStart := l.cfg.BgProcStart
	if procStart == nil {
		procStart = ProcStart
	}
	for _, k := range keys {
		agent, p, ok := bus.ParseBgTasksKey(l.b.Project(), k)
		why := "the key does not parse"
		if ok {
			start, err := procStart(p.PID)
			switch {
			case errors.Is(err, ErrNoProcess):
				why = "its process is gone"
			case err != nil:
				continue // not read: no proof it ended
			case start != p.Start:
				why = "its pid has another start"
			default:
				continue // live
			}
		}
		dropped, err := l.b.FencedDropBgTasks(ctx, l.token, k, ok)
		if err != nil {
			return err
		}
		if dropped {
			l.log(map[string]any{"op": "bgtasks-drop", "key": k, "agent": agent, "why": why})
		}
	}
	l.bgTasksAt = time.Now()
	return nil
}
