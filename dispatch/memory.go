package dispatch

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/netbja/agent-bus-monitor/bus"
)

// A holder unit near its memory cap (agent-resource-limits §5, step 3e;
// memory-alert-noise). Each observation carries the agent's share of its
// holder unit's cap (the unit's over its terminals), shown amber in busmon;
// the share is no kernel limit: the kernel kills one process of the unit at
// the UNIT's cap. So the escalation target is told about a unit, never an
// agent over its share: when the unit's total use reaches limits.warn_at of
// its cap, once per episode, wake=no, naming the largest agent. It is woken
// only near the cap (memWakeAt), once that holds memWakeHold, once per wake
// episode. An episode ends only after the use stays memClearDrop below its
// threshold for memClearFor, and a new one tells nothing within memCooldown
// of the last notice, so a test run's flapping around the threshold tells
// once. The marks hold each episode's start (Redis TIME), so a dispatcher
// restart repeats nothing; the clocks below and above live in the loop, and
// a restart only delays them. An unknown use counts nothing and ends nothing.
// Sentinel is not woken: it reads holder-memory at its daily review.

const (
	memWakeAt    = 0.90            // the share of the unit's cap that wakes the escalation target
	memWakeHold  = 2 * time.Minute // how long it must hold before the wake
	memClearDrop = 0.10            // an episode ends this far below its threshold...
	memClearFor  = 5 * time.Minute // ...held this long
	memCooldown  = 30 * time.Minute
)

// MemoryConfig is the memory notice's settings.
type MemoryConfig struct {
	// WarnAt is limits.warn_at, a percentage, read at each pass; nil or 0:
	// no notice.
	WarnAt func() float64
	// Caps reads each holder build's unit cap and terminal count, by build
	// key, once per observation pass; nil or an error: no cap published.
	Caps func(ctx context.Context) (map[string]HolderCap, error)
}

// HolderCap is one holder build's unit memory cap (0: none) and its
// terminals.
type HolderCap struct {
	Max   uint64
	Terms int
}

// Share is one terminal's part of the cap; 0 without a cap or a terminal.
func (c HolderCap) Share() int64 {
	if c.Max == 0 || c.Terms <= 0 {
		return 0
	}
	return int64(c.Max / uint64(c.Terms))
}

// paneCap is the share of the holder build holding pane ("<key>/<terminal>").
func paneCap(caps map[string]HolderCap, pane string) int64 {
	key, _, ok := strings.Cut(pane, "/")
	if !ok {
		return 0
	}
	return caps[key].Share()
}

// memState is the loop's clocks of the memory episodes, by mark: since
// when the use is clear below an open episode, and since when it is at
// memWakeAt (the wake's hold).
type memState struct {
	clear, high map[string]int64
	oldGone     bool // the agent episode marks of before memory-alert-noise are removed
}

// memUnit is one holder unit's reading in a pass.
type memUnit struct {
	key    string
	cap    int64
	use    int64
	known  bool   // every agent of the unit has a known use
	unread int    // its agents with no known use this pass
	top    string // its largest agent
	topO   Observation
}

// memPanes are the panes an observation pass inspects (a pane and a pid),
// by agent: a unit's members, read or not. A snapshot with no process, or
// whose pane the pass saw gone (gone: a dead agent whose snapshot stays,
// foureyes r2), is none: it would hold its unit's use unknown for good, so
// an open episode would never end and the next near-cap one never wake.
func memPanes(snaps map[string]bus.AgentSnapshot, gone map[string]bool) map[string]string {
	panes := make(map[string]string, len(snaps))
	for a, s := range snaps {
		if s.Pane != "" && s.PID != 0 && !gone[a] {
			panes[a] = s.Pane
		}
	}
	return panes
}

// memoryAlerts judges this pass's observations, by holder unit (panes:
// each agent's pane, "<key>/<terminal>"; caps: the units' caps): a lost
// lease is ErrNotHolder, any other failure is logged and retried next pass.
func (l *loop) memoryAlerts(ctx context.Context, now int64, obs map[string]Observation, panes map[string]string, caps map[string]HolderCap) error {
	c := l.cfg.Memory
	if c.WarnAt == nil {
		return nil
	}
	warn := c.WarnAt() / 100
	to := l.cfg.EscalateTo
	if warn <= 0 || !bus.ValidName(to) {
		return nil
	}
	if l.mem.clear == nil {
		l.mem.clear, l.mem.high = map[string]int64{}, map[string]int64{}
	}
	units := map[string]*memUnit{}
	// A unit is every pane of its build, observed or not (reviewer-codex
	// r1): an agent with no observation this pass, or no known use, leaves
	// the unit's use unknown.
	names := make([]string, 0, len(panes))
	for a := range panes {
		names = append(names, a)
	}
	sort.Strings(names)
	for _, a := range names {
		key, _, ok := strings.Cut(panes[a], "/")
		if !ok || caps[key].Max == 0 {
			continue
		}
		u := units[key]
		if u == nil {
			u = &memUnit{key: key, cap: int64(caps[key].Max), known: true}
			units[key] = u
		}
		o, seen := obs[a]
		if !seen || o.MemBytes <= 0 {
			u.known = false // unknown: it counts nothing and ends nothing
			u.unread++
			continue
		}
		u.use += o.MemBytes
		if o.MemBytes > u.topO.MemBytes {
			u.top, u.topO = a, o
		}
	}
	if now <= 0 {
		return nil
	}
	marks, err := l.b.QuotaMarks(ctx)
	if err != nil {
		return err
	}
	if !l.mem.oldGone {
		var old []string
		for f := range marks {
			if a, ok := strings.CutPrefix(f, "memory:"); ok && bus.ValidName(a) {
				old = append(old, f)
			}
		}
		if len(old) > 0 {
			if err := l.b.FencedQuotaDel(ctx, l.token, old...); err != nil {
				return err
			}
		}
		l.mem.oldGone = true
	}
	keys := make([]string, 0, len(units))
	for k := range units {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		u := units[k]
		pct := float64(u.use) / float64(u.cap)
		if err := l.memEpisode(ctx, marks, bus.MemoryUnitMark(k), u, pct, warn, now, 0, true, MemoryNoticeText(*u, warn)); err != nil {
			return err
		}
		if err := l.memEpisode(ctx, marks, bus.MemoryWakeMark(k), u, pct, memWakeAt, now, memWakeHold.Milliseconds(), u.top == to,
			MemoryWakeText(*u)); err != nil {
			return err
		}
	}
	// A unit with an episode and no pane this pass (every pane gone or
	// retired: reviewer-codex r3) uses nothing: its episode ages out like
	// any clear unit's, so a unit back under the same key near the cap is
	// told again. A unit whose panes are there but whose cap was not read
	// (reviewer-codex r4) is unknown: its episode stands. Its text is never
	// sent: at 0 % no episode opens.
	present := map[string]bool{} // the unit keys of this pass's panes
	for _, p := range panes {
		if k, _, ok := strings.Cut(p, "/"); ok {
			present[k] = true
		}
	}
	vanished := map[string]string{} // its marks' unit keys, by mark (an ended one stays ended at 0 %)
	for f := range marks {
		k, ok := strings.CutPrefix(f, bus.MemoryUnitMark(""))
		if !ok {
			k, ok = strings.CutPrefix(f, bus.MemoryWakeMark(""))
		}
		if ok && units[k] == nil {
			vanished[f] = k
		}
	}
	for _, f := range slices.Sorted(maps.Keys(vanished)) {
		k := vanished[f]
		if err := l.memEpisode(ctx, marks, f, &memUnit{key: k, known: !present[k]}, 0, memWakeAt, now, 0, true, ""); err != nil {
			return err
		}
	}
	return nil
}

// memEpisode moves one episode of unit u (its mark in {p}:quota: the start
// "<ms>" while open, "ended|<ms>" after) by this pass's share pct of the
// cap against threshold at, and tells text once when one opens: past the
// cooldown of the last start, and once pct has held hold ms.
func (l *loop) memEpisode(ctx context.Context, marks map[string]string, mark string, u *memUnit, pct, at float64, now, hold int64, noWake bool, text string) error {
	v := marks[mark]
	startStr, ended := strings.CutPrefix(v, "ended|")
	start, _ := strconv.ParseInt(startStr, 10, 64)
	open := v != "" && !ended
	if pct >= at {
		if l.mem.high[mark] == 0 {
			l.mem.high[mark] = now
		}
	} else {
		delete(l.mem.high, mark)
	}
	if open {
		if !u.known || pct >= at-memClearDrop {
			delete(l.mem.clear, mark)
			return nil
		}
		if l.mem.clear[mark] == 0 {
			l.mem.clear[mark] = now
		}
		if now-l.mem.clear[mark] < memClearFor.Milliseconds() {
			return nil
		}
		delete(l.mem.clear, mark)
		l.log(map[string]any{"unit": u.key, "action": "memory-episode-end", "mark": mark, "mem": u.use, "cap": u.cap})
		return l.b.FencedQuotaSet(ctx, l.token, mark, "ended|"+startStr)
	}
	if pct < at || now-l.mem.high[mark] < hold || (v != "" && now-start < memCooldown.Milliseconds()) {
		return nil
	}
	sent, err := l.b.FencedCmdOnce(ctx, l.token, mark, strconv.FormatInt(now, 10), dispatchFrom, l.cfg.EscalateTo, bus.CmdDirective, text, noWake)
	if errors.Is(err, bus.ErrSwapInProgress) {
		return nil
	}
	if err != nil {
		if errors.Is(err, bus.ErrNotHolder) {
			return err
		}
		l.logError("", "memory notice", err)
		return nil
	}
	if sent {
		l.log(map[string]any{"unit": u.key, "action": "memory-notice", "mark": mark, "mem": u.use, "cap": u.cap, "wake": !noWake})
	}
	return nil
}

// MemoryNoticeText is the quiet notice to the escalation target: the
// unit's use and cap, its largest agent, and that agent's largest process's
// size and pid, never its name (spec §5).
func MemoryNoticeText(u memUnit, warn float64) string {
	return fmt.Sprintf("memory: the holder unit uses %s of its %s cap (%d %%, limits.warn_at %.0f %%)%s. "+
		"At the cap the kernel kills one process of the unit, maybe any agent's. Nothing to do yet; "+
		"you are woken if it nears the cap and stays there.",
		gib(u.use), gib(u.cap), u.use*100/u.cap, warn*100, memLargest(u))
}

// MemoryWakeText is the wake near the cap.
func MemoryWakeText(u memUnit) string {
	return fmt.Sprintf("memory: the holder unit is near the cap and stays there: %s of its %s (%d %%)%s. "+
		"At the cap the kernel kills one process of the unit, maybe any agent's. Look at the agents' mem in busmon; "+
		"ask the largest to stop what it runs, or to run its tests under agentbus run --cap with a smaller --mem.",
		gib(u.use), gib(u.cap), u.use*100/u.cap, memLargest(u))
}

// memLargest names the unit's largest agent and its largest process; with
// an agent not read, the largest seen, and how many were not read.
func memLargest(u memUnit) string {
	s := ""
	if u.top != "" {
		seen := ""
		if u.unread > 0 {
			seen = " seen"
		}
		s = fmt.Sprintf("; largest agent%s %s %s", seen, u.top, gib(u.topO.MemBytes))
		if o := u.topO; o.TopBytes > 0 && o.TopPID > 0 {
			s += fmt.Sprintf(", largest process %s (pid %d)", gib(o.TopBytes), o.TopPID)
		}
	}
	if u.unread > 0 {
		s += fmt.Sprintf("; %d agent", u.unread)
		if u.unread > 1 {
			s += "s"
		}
		s += " not read"
	}
	return s
}

// gib is n bytes in GiB, one decimal ("21.0G").
func gib(n int64) string {
	return fmt.Sprintf("%.1fG", float64(n)/(1<<30))
}
