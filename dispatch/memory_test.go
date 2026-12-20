package dispatch

import (
	"context"
	"errors"
	"io"
	"strings"
	"testing"
	"time"

	"github.com/netbja/agent-bus-monitor/bus"
)

// agent-resource-limits §5, step 3e: each agent's observation carries its
// share of its holder build's cap (the unit's cap over its terminals); a
// pane of no build read, or a build with no cap, publishes none.
func TestObservePublishesTheMemCap(t *testing.T) {
	b, _ := dialRun(t)
	ctx := context.Background()
	const key = "v0.34.0.0123456789"
	register(t, b, "dev", key+"/t1")
	register(t, b, "dev2", key+"/t4")
	register(t, b, "dev3", key+"/t5")
	register(t, b, "dev4", key+"/t6") // its pane gone: out of the unit, not "not read" (foureyes r2)
	register(t, b, "docs", "other.0123456789/t2")
	register(t, b, "ops", "p3")
	rt := newFakeRT(func(pane string, _ int) Inspection {
		if pane == key+"/t6" {
			return Inspection{Gone: true}
		}
		in := readyIn()
		in.Usage = &Usage{Mem: 7 << 30, TopMem: 1 << 30}
		return in
	})
	cfg := fastConfig()
	cfg.Observe = 50 * time.Millisecond
	cfg.Memory.WarnAt = func() float64 { return 80 }
	cfg.Memory.Caps = func(context.Context) (map[string]HolderCap, error) {
		return map[string]HolderCap{key: {Max: 24 << 30, Terms: 3}, "other.0123456789": {Terms: 2}}, nil
	}
	start(t, b, rt, cfg)
	var obs map[string]bus.Observation
	waitFor(t, 5*time.Second, "all observed", func() bool {
		var err error
		obs, err = b.Observed(ctx)
		return err == nil && obs["dev"].At != 0 && obs["dev2"].At != 0 && obs["dev3"].At != 0 && obs["docs"].At != 0 && obs["ops"].At != 0
	})
	if c := obs["dev"].MemCap; c != 8<<30 {
		t.Fatalf("dev's cap %d, want 8G", c)
	}
	if c := obs["docs"].MemCap; c != 0 {
		t.Fatalf("a build with no cap published %d", c)
	}
	if c := obs["ops"].MemCap; c != 0 {
		t.Fatalf("a pane of no holder build published %d", c)
	}
	// The pass judges what it published, by holder unit: dev, dev2 and dev3
	// use 21G of their unit's 24G, master is told; docs and ops, with no
	// cap, count in no unit.
	waitFor(t, 5*time.Second, "master told of the unit", func() bool { return len(memNotices(t, b)) > 0 })
	if n := memNotices(t, b); len(n) != 1 || n[0].Target != "master" || !strings.Contains(n[0].Message, "memory: the holder unit uses 21.0G of its 24.0G cap") ||
		strings.Contains(n[0].Message, "not read") {
		t.Fatalf("notices %+v", n)
	}
}

func TestHolderCapShare(t *testing.T) {
	for _, c := range []struct {
		cap  HolderCap
		want int64
	}{{HolderCap{Max: 9, Terms: 3}, 3}, {HolderCap{Max: 9}, 0}, {HolderCap{Terms: 2}, 0}} {
		if got := c.cap.Share(); got != c.want {
			t.Errorf("%+v.Share() = %d, want %d", c.cap, got, c.want)
		}
	}
}

// memWorld is a loop holding the lease, its memory notice set at 80 %.
func memWorld(t *testing.T) (*loop, *bus.Bus) {
	t.Helper()
	b, _ := dialRun(t)
	if ok, err := b.AcquireDispatch(context.Background(), "mem-holder", time.Minute); err != nil || !ok {
		t.Fatalf("AcquireDispatch = %v, %v", ok, err)
	}
	l := &loop{b: b, token: "mem-holder", last: map[string]string{},
		cfg: Config{EscalateTo: "master", Log: io.Discard, Memory: MemoryConfig{WarnAt: func() float64 { return 80 }}}}
	return l, b
}

func memNotices(t *testing.T, b *bus.Bus) []bus.Event {
	t.Helper()
	evs, _, err := b.Recent(context.Background(), []string{"cmd"}, 200)
	if err != nil {
		t.Fatal(err)
	}
	var out []bus.Event
	for _, e := range evs {
		if strings.HasPrefix(e.Message, "memory: ") {
			out = append(out, e)
		}
	}
	return out
}

// wakes are the notices that wake their target.
func wakes(evs []bus.Event) int {
	n := 0
	for _, e := range evs {
		if !e.NoWake {
			n++
		}
	}
	return n
}

const (
	absent   = -2 // unitPass: the agent has no observation this pass
	paneGone = -3 // unitPass: the pass saw the agent's pane gone (its snapshot kept)
	memKey   = "v0.40.0.0123456789"
	gb       = int64(1) << 30
)

// unitPass is one pass of a holder unit of 24G and three terminals: coder,
// docs and qa use the given GiB (negative: unknown), at t0+at.
type unitPass struct {
	l     *loop
	t0    time.Time
	noCap bool // the holder's caps not read this pass
}

func (u unitPass) at(t *testing.T, at time.Duration, coder, docs, qa float64) {
	t.Helper()
	ms := u.t0.Add(at).UnixMilli()
	obs := map[string]Observation{}
	for i, a := range []string{"coder", "docs", "qa"} {
		use := []float64{coder, docs, qa}[i]
		if use == absent || use == paneGone {
			continue // no observation at all: its pane is still the unit's, unless the pass saw it gone
		}
		o := Observation{PID: 100 + i, At: ms, MemCap: 8 * gb}
		if use >= 0 {
			o.MemBytes = int64(use * float64(gb))
		}
		if a == "coder" {
			o.TopBytes, o.TopPID = 3*gb, 4242
		}
		obs[a] = o
	}
	snaps := map[string]bus.AgentSnapshot{"coder": {Pane: memKey + "/t1", PID: 100}, "docs": {Pane: memKey + "/t2", PID: 101},
		"qa": {Pane: memKey + "/t3", PID: 102}}
	gone := map[string]bool{}
	for i, a := range []string{"coder", "docs", "qa"} {
		gone[a] = []float64{coder, docs, qa}[i] == paneGone
	}
	panes := memPanes(snaps, gone)
	caps := map[string]HolderCap{memKey: {Max: uint64(24 * gb), Terms: 3}}
	if u.noCap {
		caps = nil
	}
	if err := u.l.memoryAlerts(context.Background(), ms, obs, panes, caps); err != nil {
		t.Fatal(err)
	}
}

func newUnit(t *testing.T) (unitPass, *bus.Bus) {
	l, b := memWorld(t)
	return unitPass{l: l, t0: time.UnixMilli(1_800_000_000_000)}, b
}

// The person's directive (memory-alert-noise): one agent over its share is
// no notice, the share is not a kernel limit; the unit's total at warn_at of
// its cap is, once, quiet (wake=no), naming the largest agent.
func TestMemoryNoticeIsTheUnits(t *testing.T) {
	u, b := newUnit(t)
	u.at(t, 0, 12, 2, 2) // coder at 150 % of its share, the unit at 67 %
	if n := memNotices(t, b); len(n) != 0 {
		t.Fatalf("an agent over its share told: %+v", n)
	}
	u.at(t, time.Minute, 15, 2, 3) // 20G of 24G: 83 %
	u.at(t, 2*time.Minute, 15, 2, 3)
	n := memNotices(t, b)
	if len(n) != 1 || n[0].Target != "master" || !n[0].NoWake {
		t.Fatalf("notices %+v", n)
	}
	for _, want := range []string{"the holder unit uses 20.0G of its 24.0G cap (83 %, limits.warn_at 80 %)",
		"largest agent coder 15.0G", "largest process 3.0G (pid 4242)"} {
		if !strings.Contains(n[0].Message, want) {
			t.Errorf("notice %q lacks %q", n[0].Message, want)
		}
	}
	u.l = &loop{b: b, token: "mem-holder", last: map[string]string{}, cfg: u.l.cfg} // a dispatcher restart
	u.at(t, 3*time.Minute, 15, 2, 3)
	if n := memNotices(t, b); len(n) != 1 {
		t.Fatalf("a restart told again: %d notices", len(n))
	}
}

// Hysteresis: readings around warn_at tell once; the episode ends only
// after the use stays 10 points below warn_at for memClearFor; a new rise
// within memCooldown of the last notice tells nothing, after it tells again.
func TestMemoryNoticeDoesNotFlap(t *testing.T) {
	u, b := newUnit(t)
	u.at(t, 0, 15, 2, 3)       // 83 %: told
	for i := 1; i <= 20; i++ { // a test run's flapping: 79 % and 83 % for 20 minutes
		use := 15.0
		if i%2 == 1 {
			use = 14
		}
		u.at(t, time.Duration(i)*time.Minute, use, 2, 3)
	}
	if n := memNotices(t, b); len(n) != 1 {
		t.Fatalf("flapping told %d times, want 1", len(n))
	}
	u.at(t, 21*time.Minute, 10, 2, 3) // 63 %: below 70 %, the clock starts
	u.at(t, 24*time.Minute, 10, 2, 3)
	u.at(t, 25*time.Minute, 15, 2, 3) // back up before memClearFor: the same episode
	u.at(t, 26*time.Minute, 10, 2, 3)
	u.at(t, 30*time.Minute, 10, 2, 3)                // 4 min below: not yet
	u.at(t, 30*time.Minute+30*time.Second, -1, 2, 3) // coder unknown: no clear reading, the clock stands
	u.at(t, 31*time.Minute, 15, 2, 3)
	if n := memNotices(t, b); len(n) != 1 {
		t.Fatalf("a short dip ended the episode: %d notices", len(n))
	}
	u.at(t, 32*time.Minute, 10, 2, 3)
	u.at(t, 37*time.Minute, 10, 2, 3) // 5 min below: the episode ends
	u.at(t, 38*time.Minute, 15, 2, 3) // within 30 min of the last notice? no: it was at 0, 38 min ago
	if n := memNotices(t, b); len(n) != 2 {
		t.Fatalf("a rise after the cooldown told %d times in all, want 2", len(n))
	}
	u.at(t, 39*time.Minute, 10, 2, 3)
	u.at(t, 45*time.Minute, 10, 2, 3) // ended again
	u.at(t, 50*time.Minute, 15, 2, 3) // 12 min after the last notice: in the cooldown
	if n := memNotices(t, b); len(n) != 2 {
		t.Fatalf("a rise in the cooldown told: %d notices", len(n))
	}
	u.at(t, 69*time.Minute, 15, 2, 3) // still high, the cooldown over: told
	if n := memNotices(t, b); len(n) != 3 {
		t.Fatalf("after the cooldown: %d notices, want 3", len(n))
	}
}

// A wake only near the cap (memWakeAt) and once it holds memWakeHold: a
// spike wakes nobody; a held one wakes once per episode, with the same
// hysteresis.
func TestMemoryWakeNearTheCapHeld(t *testing.T) {
	u, b := newUnit(t)
	u.at(t, 0, 18, 2, 2) // 92 %: the quiet notice only
	u.at(t, time.Minute, 15, 2, 3)
	u.at(t, 2*time.Minute, 18, 2, 2) // high again: its hold starts over
	u.at(t, 3*time.Minute, 18, 2, 2)
	if n := memNotices(t, b); wakes(n) != 0 || len(n) != 1 {
		t.Fatalf("a spike woke: %+v", n)
	}
	u.at(t, 4*time.Minute, 18, 2, 2) // held 2 min: one wake
	u.at(t, 5*time.Minute, 18, 2, 2)
	n := memNotices(t, b)
	if wakes(n) != 1 || len(n) != 2 {
		t.Fatalf("held near the cap: %d notices, %d wakes", len(n), wakes(n))
	}
	if w := n[len(n)-1]; !strings.Contains(w.Message, "near the cap") {
		t.Errorf("the wake %q", w.Message)
	}
	u.at(t, 6*time.Minute, 17, 2, 2)  // 88 %: not below 80 %, the wake episode stands
	u.at(t, 10*time.Minute, 18, 2, 2) // high again
	u.at(t, 13*time.Minute, 18, 2, 2)
	if n := memNotices(t, b); wakes(n) != 1 {
		t.Fatalf("one wake episode woke %d times", wakes(n))
	}
}

// The escalation target the largest agent: its wake is wake=no.
func TestMemoryWakeOfTheTargetIsQuiet(t *testing.T) {
	u, b := newUnit(t)
	u.l.cfg.EscalateTo = "coder"
	u.at(t, 0, 18, 2, 2)
	u.at(t, 3*time.Minute, 18, 2, 2)
	if n := memNotices(t, b); len(n) != 2 || wakes(n) != 0 {
		t.Fatalf("notices %+v", n)
	}
}

// warn_at 0 tells nothing; an episode mark of the agent notice before this
// change is removed.
func TestMemoryNoticeOffAndOldMarks(t *testing.T) {
	u, b := newUnit(t)
	ctx := context.Background()
	if err := b.FencedQuotaSet(ctx, "mem-holder", bus.MemoryMark("coder"), "7"); err != nil {
		t.Fatal(err)
	}
	u.l.cfg.Memory.WarnAt = func() float64 { return 0 }
	u.at(t, 0, 20, 2, 2)
	if n := memNotices(t, b); len(n) != 0 {
		t.Fatalf("a notice with warn_at off: %+v", n)
	}
	u.l.cfg.Memory.WarnAt = func() float64 { return 80 }
	u.at(t, time.Minute, 5, 2, 2)
	marks, _ := b.QuotaMarks(ctx)
	if _, ok := marks[bus.MemoryMark("coder")]; ok {
		t.Fatalf("the old agent mark stays: %v", marks)
	}
}

// memMark is the unit notice's mark.
func memMark(t *testing.T, b *bus.Bus) string {
	t.Helper()
	marks, err := b.QuotaMarks(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	return marks[bus.MemoryUnitMark(memKey)]
}

// Between warn_at and 10 points below it the episode stands however long;
// an unknown use ends nothing however long, though the known rest is low.
func TestMemoryEpisodeEndsOnlyClearAndKnown(t *testing.T) {
	u, b := newUnit(t)
	u.at(t, 0, 15, 2, 3) // 83 %: open
	start := memMark(t, b)
	if start == "" || strings.HasPrefix(start, "ended|") {
		t.Fatalf("mark %q", start)
	}
	for i := 1; i <= 10; i++ {
		u.at(t, time.Duration(i)*time.Minute, 13, 2, 3) // 75 %: under warn_at, not clear of it
	}
	if m := memMark(t, b); m != start {
		t.Fatalf("75 %% for 10 min ended the episode: %q", m)
	}
	for i := 11; i <= 20; i++ {
		u.at(t, time.Duration(i)*time.Minute, -1, 2, 3) // coder unknown, the rest 5G
	}
	if m := memMark(t, b); m != start {
		t.Fatalf("unknown readings ended the episode: %q", m)
	}
	for i := 21; i <= 26; i++ {
		u.at(t, time.Duration(i)*time.Minute, 10, 2, 3) // 63 %, known, 5 min
	}
	if m := memMark(t, b); m != "ended|"+start {
		t.Fatalf("clear and known 5 min: mark %q, want ended|%s", m, start)
	}
}

// The largest agent is the one using most, whatever its name.
func TestMemoryNamesTheLargestAgent(t *testing.T) {
	u, b := newUnit(t)
	u.at(t, 0, 3, 4, 13)
	if n := memNotices(t, b); len(n) != 1 || !strings.Contains(n[0].Message, "largest agent qa 13.0G") {
		t.Fatalf("notices %+v", n)
	}
}

// reviewer-codex r1: an agent of the unit with no observation at all (a
// failed look, its reading aged out) leaves the unit's use unknown, as a
// zero reading does: the rest low for long ends nothing, and the notice
// does not call the largest agent seen the largest.
func TestMemoryAbsentObservationIsUnknown(t *testing.T) {
	u, b := newUnit(t)
	u.at(t, 0, 2, 15, 3) // 83 %: open, docs the largest
	start := memMark(t, b)
	for i := 1; i <= 10; i++ {
		u.at(t, time.Duration(i)*time.Minute, 2, absent, 3) // docs unobserved, the rest 5G
	}
	if m := memMark(t, b); m != start {
		t.Fatalf("an unobserved member ended the episode: %q", m)
	}
	u2, b2 := newUnit(t)
	u2.at(t, 0, 16, absent, 4) // 20G seen of 24G, docs unobserved
	n := memNotices(t, b2)
	if len(n) != 1 || strings.Contains(n[0].Message, "largest agent coder") || !strings.Contains(n[0].Message, "largest agent seen coder 16.0G") ||
		!strings.Contains(n[0].Message, "1 agent not read") {
		t.Fatalf("notices %+v", n)
	}
}

// A unit's members are the panes the pass inspects: a snapshot with no pane
// or no process is none.
func TestMemPanes(t *testing.T) {
	got := memPanes(map[string]bus.AgentSnapshot{
		"coder": {Pane: memKey + "/t1", PID: 7},
		"gone":  {Pane: memKey + "/t2"},
		"none":  {PID: 9},
		"dead":  {Pane: memKey + "/t4", PID: 11},
	}, map[string]bool{"dead": true})
	if len(got) != 1 || got["coder"] != memKey+"/t1" {
		t.Fatalf("memPanes = %v", got)
	}
}

// foureyes r2: a pane the pass saw gone (a dead agent whose snapshot stays)
// is out of its unit, not unknown: the open wake episode ends, and a later
// near-cap episode wakes master again.
func TestMemoryGonePaneLeavesTheUnit(t *testing.T) {
	u, b := newUnit(t)
	for i := 0; i <= 3; i++ {
		u.at(t, time.Duration(i)*time.Minute, 15, 6, 2) // 23G of 24G: one wake
	}
	if n := memNotices(t, b); wakes(n) != 1 {
		t.Fatalf("near the cap: %d wakes", wakes(n))
	}
	for i := 4; i <= 44; i++ {
		u.at(t, time.Duration(i)*time.Minute, 2, paneGone, 2) // docs dead, the rest low
	}
	for i := 45; i <= 50; i++ {
		u.at(t, time.Duration(i)*time.Minute, 20, paneGone, 2) // 22G of 24G again
	}
	if n := memNotices(t, b); wakes(n) != 2 {
		t.Fatalf("near the cap again with a gone pane: %d wakes, want 2", wakes(n))
	}
}

// reviewer-codex r3: every pane of the unit gone (no observation, no member)
// after a wake: the open marks still age out, so an agent back in the same
// unit near the cap wakes master again.
func TestMemoryWholeUnitGoneEndsItsEpisodes(t *testing.T) {
	u, b := newUnit(t)
	for i := 0; i <= 3; i++ {
		u.at(t, time.Duration(i)*time.Minute, 15, 6, 2) // 23G of 24G: notice and wake
	}
	if n := memNotices(t, b); wakes(n) != 1 {
		t.Fatalf("near the cap: %d wakes", wakes(n))
	}
	for i := 4; i <= 44; i++ {
		u.at(t, time.Duration(i)*time.Minute, paneGone, paneGone, paneGone) // the whole unit gone
	}
	for i := 45; i <= 50; i++ {
		u.at(t, time.Duration(i)*time.Minute, 20, 2, 1) // back, 23G again
	}
	if n := memNotices(t, b); wakes(n) != 2 {
		t.Fatalf("near the cap after the unit was gone: %d wakes, want 2", wakes(n))
	}
}

// foureyes r3: a pane whose look failed (no fresh previous reading) is not
// gone: it stays in its unit, unknown, and the notice says it was not read.
func TestObserveFailedLookStaysInTheUnit(t *testing.T) {
	b, _ := dialRun(t)
	const key = "v0.34.0.0123456789"
	register(t, b, "dev", key+"/t1")
	register(t, b, "dev2", key+"/t4")
	register(t, b, "dev3", key+"/t5")
	register(t, b, "dev5", key+"/t7")
	rt := newFakeRT(func(pane string, _ int) Inspection {
		if pane == key+"/t7" {
			return Inspection{Err: errors.New("look failed")}
		}
		in := readyIn()
		in.Usage = &Usage{Mem: 7 << 30, TopMem: 1 << 30}
		return in
	})
	cfg := fastConfig()
	cfg.Observe = 50 * time.Millisecond
	cfg.Memory.WarnAt = func() float64 { return 80 }
	cfg.Memory.Caps = func(context.Context) (map[string]HolderCap, error) {
		return map[string]HolderCap{key: {Max: 24 << 30, Terms: 4}}, nil
	}
	start(t, b, rt, cfg)
	waitFor(t, 5*time.Second, "master told of the unit", func() bool { return len(memNotices(t, b)) > 0 })
	if n := memNotices(t, b); len(n) != 1 || !strings.Contains(n[0].Message, "the holder unit uses 21.0G of its 24.0G cap") ||
		!strings.Contains(n[0].Message, "largest agent seen") || !strings.Contains(n[0].Message, "1 agent not read") {
		t.Fatalf("notices %+v", n)
	}
}

// reviewer-codex r4: a unit whose panes are there but whose cap was not read
// is unknown, not gone: its open episodes stand however long.
func TestMemoryCapNotReadIsUnknown(t *testing.T) {
	u, b := newUnit(t)
	for i := 0; i <= 3; i++ {
		u.at(t, time.Duration(i)*time.Minute, 15, 6, 2) // 23G of 24G: notice and wake
	}
	marks, err := b.QuotaMarks(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	unit, wake := marks[bus.MemoryUnitMark(memKey)], marks[bus.MemoryWakeMark(memKey)]
	if unit == "" || wake == "" {
		t.Fatalf("not open: %v", marks)
	}
	u.noCap = true
	for i := 4; i <= 44; i++ {
		u.at(t, time.Duration(i)*time.Minute, 15, 6, 2) // the caps' read fails, the unit still there
	}
	marks, _ = b.QuotaMarks(context.Background())
	if marks[bus.MemoryUnitMark(memKey)] != unit || marks[bus.MemoryWakeMark(memKey)] != wake {
		t.Fatalf("a cap not read ended an episode: %v", marks)
	}
}
