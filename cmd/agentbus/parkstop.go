package main

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/netbja/agent-bus-monitor/bus"
	"github.com/netbja/agent-bus-monitor/dispatch"
)

// parkStop is the dispatcher's stop of a parking agent (cleaning-up-agents
// §4.3): once it is idle, with no turn running and no wake being typed,
// FencedParkStop re-checks §4.2's checks 1 and 2 against Redis as it is now;
// both hold, the terminal is closed (unless its process is already gone),
// the process waited for, and the record marked parked. Its registration and
// consumer group stay: it resumes on demand. Every write fenced by token.
func parkStop(ctx context.Context, b *bus.Bus, d swapDeps, token, role string, p bus.Park) dispatch.ParkStop {
	wait := func(format string, a ...any) dispatch.ParkStop {
		return dispatch.ParkStop{Wait: fmt.Sprintf(format, a...)}
	}
	snaps, err := b.Agents(ctx)
	if err != nil {
		return wait("%v", err)
	}
	snap, ok := snaps[role]
	if !ok {
		return wait("not registered")
	}
	closed := false
	if !p.Names(snap) {
		closed = true // another process registered: the re-check drops the intent, nothing to close
	} else if start, err := d.ProcStart(snap.PID); err != nil && !errors.Is(err, dispatch.ErrNoProcess) {
		return wait("cannot read its recorded process (pid %d): %v", snap.PID, err) // unreadable proves nothing
	} else if err != nil || start != snap.PIDStart {
		closed = true // died after its intent: judged by the same re-check (§4.3)
	}
	if !closed { // a retry after a failed close too (reviewer-codex): never an active pane
		switch {
		case snap.State != "idle":
			return wait("not idle yet (%s)", snap.State)
		}
		obs, err := b.Observed(ctx)
		if err != nil {
			return wait("%v", err)
		}
		if o, ok := obs[role]; ok && o.Busy && o.Fresh(d.Now().UnixMilli()) {
			return wait("its pane runs a turn")
		}
		if w, ok, err := b.Wake(ctx, role); err != nil {
			return wait("cannot read its wake record: %v", err)
		} else if ok && w.State == "prompting" {
			return wait("a wake is being typed into its pane")
		}
	}
	held, err := b.FencedParkStop(ctx, token, role, p)
	switch {
	case err != nil:
		return wait("%v", err) // no lease: nothing judged
	case len(held) == 1 && held[0] == "another park intent":
		return wait("another intent was declared since") // the next pass judges that one
	case len(held) > 0:
		return dispatch.ParkStop{Dropped: held, Tell: !closed}
	}
	fail := func(format string, a ...any) dispatch.ParkStop {
		return dispatch.ParkStop{Failed: fmt.Sprintf(format, a...)}
	}
	if !closed {
		if err := closeBoundPane(ctx, d, b.Project(), role, snap); err != nil {
			return fail("closing pane %s: %v", snap.Pane, err)
		}
		for deadline := d.Now().Add(d.PIDGone); !dispatch.ProcGone(&snap, d.ProcStart); d.Sleep(200 * time.Millisecond) {
			if d.Now().After(deadline) {
				return fail("pane %s closed but pid %d is still running after %s", snap.Pane, snap.PID, d.PIDGone)
			}
		}
	}
	if err := b.FencedParkDone(ctx, token, role, p); err != nil {
		return fail("marking it parked: %v", err)
	}
	if closed {
		return dispatch.ParkStop{Parked: true, Detail: fmt.Sprintf("its process (pid %d) was already gone; parked, session %s kept", snap.PID, p.Session)}
	}
	return dispatch.ParkStop{Parked: true, Detail: fmt.Sprintf("pane %s closed, pid %d gone; parked, session %s kept", snap.Pane, snap.PID, p.Session)}
}
