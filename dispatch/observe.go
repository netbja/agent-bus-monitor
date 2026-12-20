package dispatch

import (
	"context"
	"errors"
	"math"
	"time"

	"github.com/netbja/agent-bus-monitor/bus"
)

// ObserveEvery is how often the services' dispatcher looks at every
// registered pane to publish what it sees ({p}:observed, v0.14.3).
const ObserveEvery = 15 * time.Second

// observeBudget bounds the inspections and time reads of one pass (the
// final write adds at most observeWrite): panes not reached in time wait for
// the next pass, so observing never starves the wake reconciliation.
const observeBudget = 5 * time.Second

// observeWrite bounds the publication that ends a pass.
const observeWrite = 2 * time.Second

// observePass inspects each agent with a verified pane, at most once per
// cfg.Observe counted from the end of the previous pass, and replaces
// {p}:observed. It only reads panes: it never types, never changes a declared
// state, and a pane whose identity does not match the snapshot is not
// observed (it may be another process). Each observation carries the Redis
// time taken right after its own inspection.
func (l *loop) observePass(ctx context.Context, snaps map[string]bus.AgentSnapshot) error {
	if l.cfg.Observe <= 0 || time.Since(l.observedAt) < l.cfg.Observe {
		return nil
	}
	defer func() { l.observedAt = time.Now() }()
	pctx, cancel := context.WithTimeout(ctx, observeBudget)
	defer cancel()
	// The previous pass (from Redis, so a restart keeps the episodes) carries
	// `since` forward and stands in for a pane whose inspection fails, until
	// it ages out (v0.15 §13).
	prev, err := l.b.Observed(pctx)
	if err != nil {
		prev = l.obs
	}
	start, err := l.b.ServerTime(pctx)
	if err != nil {
		return err
	}
	var caps map[string]HolderCap // the holder builds' caps (step 3e); none on a failed read
	if read := l.cfg.Memory.Caps; read != nil {
		if c, err := read(pctx); err == nil {
			caps = c
		} else {
			l.logError("", "holder caps", err)
		}
	}
	obs := map[string]Observation{}
	keep := func(a string) {
		if p, ok := prev[a]; ok && p.Fresh(start.UnixMilli()) {
			obs[a] = p
		}
	}
	gone := map[string]bool{} // the agents whose pane this pass saw gone
	for a, s := range snaps {
		if s.Pane == "" || s.PID == 0 {
			continue
		}
		if pctx.Err() != nil {
			keep(a)
			continue
		}
		snap := s
		in := l.rt.Inspect(pctx, snap.Pane)
		if err := l.blockedObserve(pctx, a, &snap, in); errors.Is(err, bus.ErrNotHolder) {
			return err
		} else if err != nil {
			l.logError(a, "blocked report", err) // the next look sends it: the episode stays open
		}
		if in.Gone {
			gone[a] = true // out of its holder unit's memory sum (memPanes)
		}
		if in.Err != nil || in.Gone || !identityOK(&snap, in) {
			if !in.Gone {
				// A failed look, or a pane whose process is not the agent's at
				// this instant, is no new fact: the last reading stands until it
				// ages out. Its pid says whose it was; busmon shows it only for
				// that process. A gone pane is a fact: nothing is kept.
				keep(a)
			}
			continue
		}
		now, err := l.b.ServerTime(pctx)
		if err != nil {
			if pctx.Err() != nil {
				keep(a)
				continue // out of budget: publish what was observed
			}
			return err
		}
		o := Observation{Busy: in.State == "working" || in.Busy, State: in.State, At: now.UnixMilli(),
			Since: now.UnixMilli(), PID: snap.PID, ScreenHash: in.ScreenHash}
		if p, ok := prev[a]; ok && p.State == o.State && p.PID == o.PID && p.Since != 0 {
			o.Since = p.Since
		}
		if u, known := l.probeClient(a, snap); known {
			o.ClientJudged, o.Update = true, u
			if u != nil {
				u.Since = now.UnixMilli()
				if p, ok := prev[a]; ok && p.PID == o.PID && p.Update != nil && p.Update.Hash == u.Hash && p.Update.Since != 0 {
					u.Since = p.Update.Since
				}
			}
		}
		if j := in.Background; j != nil { // was the tree read (dispatch-bg-tasks)
			o.BgProcsRead = j.ProcessRead()
		}
		if j := in.Background; j != nil && j.Procs() > 0 { // the process source (background-work-visible step 2)
			o.BgProcs = j.Procs()
			if age := j.OldestAge(); age > 0 {
				o.BgOldest = now.UnixMilli() - age.Milliseconds()
			}
		}
		if u := in.Usage; u != nil { // agent-resource-limits §5
			o.MemBytes, o.TopBytes, o.TopPID = u.Mem, u.TopMem, u.TopPID
			o.MemCap = paneCap(caps, snap.Pane)
			if u.CPUKnown {
				pct := int(math.Round(u.CPU))
				o.CPUPct = &pct
			}
		}
		p, ok := prev[a]
		// One episode per process (codex-sandbox-network part 2): a refusal
		// read keeps the first reading's time; a pass that read no settled
		// screen carries the last one; a settled screen without it ends it.
		carried := ok && p.PID == o.PID && p.BusRefused != 0
		switch {
		case in.BusRefused && carried, !in.Settled && carried:
			o.BusRefused = p.BusRefused
		case in.BusRefused:
			o.BusRefused = now.UnixMilli()
		}
		carryScreen(&o, p, ok)
		obs[a] = o
	}
	l.obs = obs
	// The write has its own short bound, so a spent budget still publishes
	// the partial snapshot and a slow broker cannot hold the pass.
	wctx, wcancel := context.WithTimeout(ctx, observeWrite)
	defer wcancel()
	if err := l.b.FencedPutObserved(wctx, l.token, obs); err != nil {
		return err
	}
	l.obsFresh = true
	if err := l.memoryAlerts(ctx, start.UnixMilli(), obs, memPanes(snaps, gone), caps); err != nil {
		if errors.Is(err, bus.ErrNotHolder) {
			return err
		}
		l.logError("", "memory notices", err)
	}
	return l.proposeReloads(wctx, snaps, obs)
}

// Observation is bus.Observation, named here for the loop.
type Observation = bus.Observation

// carryScreen sets o's ScreenRepeats and ScreenSince from the previous
// reading prev (has: there was one): the same pid and hash carry them on (the
// health runaway warning counts passes; a stuck screen, agent-screen-blocked
// §3, measures time, since a pass can be skipped); a new hash or pid starts
// them at this reading; no hash (a screen not settled) has neither.
func carryScreen(o *Observation, prev Observation, has bool) {
	if o.ScreenHash == "" {
		o.ScreenRepeats, o.ScreenSince = 0, 0
		return
	}
	o.ScreenRepeats, o.ScreenSince = 1, o.At
	if has && prev.PID == o.PID && prev.ScreenHash == o.ScreenHash {
		o.ScreenRepeats = min(prev.ScreenRepeats+1, 10000)
		if prev.ScreenSince != 0 {
			o.ScreenSince = prev.ScreenSince
		}
	}
}
