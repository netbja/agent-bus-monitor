package dispatch

import (
	"context"
	"fmt"
	"sort"
	"strings"

	"github.com/netbja/agent-bus-monitor/bus"
)

// The stop of a parking agent (cleaning-up-agents §4.3, spec
// docs/superpowers/specs/2026-11-26-cleaning-up-agents-design.md): the
// dispatcher re-checks a park intent against Redis as it is now, then closes
// the agent's terminal, the same act as a pop's end (decision
// 2026-11-13-dispatcher-ends-done-pop, extended to a parked role), keeping
// its registration and consumer group so it resumes on demand.

// ParkStop is what Stop did: Parked; Wait, nothing changed (not idle yet, a
// turn running, a wake being typed: the next pass judges again); Dropped,
// the intent dropped with what came in, Tell when its process still runs to
// be told; or Failed, after the stopping mark (master is told; the record
// stays stopping, so the next pass tries again).
type ParkStop struct {
	Parked  bool
	Detail  string
	Wait    string
	Dropped []string
	Tell    bool
	Failed  string
}

// ParkDroppedText is the directive a parking agent gets when its intent is
// dropped: what came in, and to park again once handled.
func ParkDroppedText(role string, held []string) string {
	return fmt.Sprintf("park dropped: %s. Handle it, then park again (agentbus park %s --report <id>).", strings.Join(held, "; "), role)
}

// ParkFailedText is the directive master gets when a stop failed.
func ParkFailedText(role, why string) string {
	return fmt.Sprintf("The dispatcher could not park %s: %s. Its park record stays stopping; the next pass tries again. To keep it running instead, it parks again later.", role, why)
}

// ParkDroppedMark and ParkFailedMark are the {p}:quota marks of the two
// directives, one per intent (its at).
func ParkDroppedMark(role string) string { return "park-dropped:" + role }
func ParkFailedMark(role string) string  { return "park-failed:" + role }

// parkPass stops each park intent not parked yet whose role is registered,
// through cfg.ParkStop (nil: no pass). After the pause check: a paused
// project stops nobody.
func (l *loop) parkPass(ctx context.Context, snaps map[string]bus.AgentSnapshot) error {
	if l.cfg.ParkStop == nil {
		return nil
	}
	parks, err := l.b.Parks(ctx)
	if err != nil {
		return err
	}
	roles := make([]string, 0, len(parks))
	for role, p := range parks {
		if _, ok := snaps[role]; ok && !p.Parked {
			roles = append(roles, role)
		}
	}
	sort.Strings(roles)
	for _, role := range roles {
		p := parks[role]
		r := l.cfg.ParkStop(ctx, l.token, role, p)
		episode := fmt.Sprint(p.At)
		switch {
		case r.Wait != "":
			l.logOnce("park:"+role, map[string]any{"agent": role, "action": "park-wait", "reason": r.Wait})
		case r.Parked:
			l.log(map[string]any{"agent": role, "action": "parked", "detail": r.Detail})
		case len(r.Dropped) > 0:
			l.log(map[string]any{"agent": role, "action": "park-dropped", "reason": strings.Join(r.Dropped, "; ")})
			if r.Tell {
				if _, err := l.b.FencedCmdOnce(ctx, l.token, ParkDroppedMark(role), episode, dispatchFrom,
					role, bus.CmdDirective, ParkDroppedText(role, r.Dropped), false); err != nil {
					return err
				}
			}
		case r.Failed != "":
			sent, err := l.b.FencedCmdOnce(ctx, l.token, ParkFailedMark(role), episode, dispatchFrom,
				l.cfg.EscalateTo, bus.CmdDirective, ParkFailedText(role, r.Failed), false)
			if err != nil {
				return err
			}
			if sent {
				l.log(map[string]any{"agent": role, "action": "park-failed", "to": l.cfg.EscalateTo, "reason": r.Failed})
			}
		}
	}
	return nil
}
