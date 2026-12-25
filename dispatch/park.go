package dispatch

import (
	"context"
	"fmt"
	"sort"
	"strings"
	"sync"
	"time"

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
		s, ok := snaps[role]
		switch {
		case !ok:
		case !p.Parked:
			roles = append(roles, role)
		case s.PID != 0 && !p.Names(s): // back as another process: by hand, or a relaunch this dispatcher did not end
			if err := l.dropParked(ctx, role, p, s); err != nil {
				return err
			}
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

// dropParked drops the record of a parked agent that runs again: its fenced
// script does it only while another process is registered. A relaunch not
// ended yet (its intent held) keeps it until its proof, and so does what one
// left without that proof (§5.4).
func (l *loop) dropParked(ctx context.Context, role string, p bus.Park, s bus.AgentSnapshot) error {
	if swapping, err := l.b.Swapping(ctx, role); err != nil || swapping {
		return err
	}
	if unproved, err := l.b.ParkUnproved(ctx, role, p, s); err != nil || unproved {
		return err
	}
	if _, err := l.b.FencedParkStop(ctx, l.token, role, p); err != nil {
		return err
	}
	l.log(map[string]any{"agent": role, "action": "park-ended", "reason": "it runs again, as another process"})
	return nil
}

// ParkWake is what Config.ParkWake did for a parked agent (§5): Woken, its new
// process proved and the park record dropped; Wait, nothing started (a hold,
// the budget, the holder); or Failed, no proof: the record stays.
type ParkWake struct {
	Woken  bool
	Detail string
	Wait   string
	Failed string
}

// parkWakeRetry spaces a role's next try after one that woke nothing.
const parkWakeRetry = time.Minute

// parkWakeState is the relaunches in flight and each role's next try (local
// clock: a throttle, never persisted; the budget is the bus's).
type parkWakeState struct {
	mu      sync.Mutex
	running map[string]bool
	next    map[string]time.Time
	woken   map[string]parkWoken
}

// parkWoken is a role's last relaunch that worked: when, and the park it ended
// (its at).
type parkWoken struct {
	at   time.Time
	park int64
}

// parkWakeSettle is how long a relaunched agent's client may take to be ready
// before its state escalates: what waits for it can be older than any
// threshold, held for hours by a quota.
const parkWakeSettle = time.Minute

func (w *parkWakeState) settling(role string) bool {
	w.mu.Lock()
	defer w.mu.Unlock()
	last, ok := w.woken[role]
	return ok && time.Since(last.at) < parkWakeSettle
}

// begin takes role's relaunch, from its park p. One already ended is a pass's
// read from before that relaunch ended: never relaunched twice.
func (w *parkWakeState) begin(role string, p bus.Park) bool {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.running[role] || time.Now().Before(w.next[role]) {
		return false
	}
	if last, ok := w.woken[role]; ok && last.park == p.At {
		return false
	}
	if w.running == nil {
		w.running, w.next, w.woken = map[string]bool{}, map[string]time.Time{}, map[string]parkWoken{}
	}
	w.running[role] = true
	return true
}

func (w *parkWakeState) end(role string, p bus.Park, woken bool) {
	w.mu.Lock()
	defer w.mu.Unlock()
	delete(w.running, role)
	delete(w.next, role)
	if woken {
		w.woken[role] = parkWoken{time.Now(), p.At}
	} else {
		w.next[role] = time.Now().Add(parkWakeRetry)
	}
}

// parkWake is ActRelaunch: one relaunch at a time per agent, beside the loop
// (its proof takes up to a minute). The wake line then follows through
// Decide, in the new terminal, once it is ready.
func (l *loop) parkWake(ctx context.Context, s *step, d Decision) {
	role, p, old := s.agent, *s.park, *s.snap
	if !l.pw.begin(role, p) {
		return
	}
	l.logDecision(s, d)
	l.bg.Add(1)
	go func() {
		defer l.bg.Done()
		r := l.cfg.ParkWake(ctx, l.token, role, p, old)
		l.pw.end(role, p, r.Woken)
		switch {
		case r.Woken:
			l.log(map[string]any{"agent": role, "action": "park-woken", "detail": r.Detail})
		case r.Failed != "":
			l.log(map[string]any{"agent": role, "action": "park-wake-failed", "reason": r.Failed})
		default:
			l.logOnce("park-wake:"+role, map[string]any{"agent": role, "action": "park-wake-wait", "reason": r.Wait})
		}
	}()
}

// ParkWakeText is the directive master gets when a parked agent was not
// relaunched: retry, a proof that failed, tried again within the budget; else
// a record no relaunch can use. byHand is how a person brings it back.
func ParkWakeText(role, why string, retry bool, byHand string) string {
	next := "It stays parked, and the dispatcher does not try again for this park."
	if retry {
		next = "It stays parked; the dispatcher tries again within self-repair's budget."
	}
	return fmt.Sprintf("The dispatcher could not relaunch %s, parked with work waiting: %s. %s By hand: %s", role, why, next, byHand)
}

// ParkWakeMark is that directive's {p}:quota mark, one per park (its at).
func ParkWakeMark(role string) string { return "park-wake:" + role }
