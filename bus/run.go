package bus

import (
	"cmp"
	"context"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/netbja/agent-bus-monitor/broker"
)

// The run (spec docs/superpowers/specs/2026-11-15-run-budget-design.md §2):
// one record per project, {p}:run, written only by the dispatcher's
// merge-queue pass, fenced, on Redis TIME. It counts the run's time (the
// paused intervals left out) and its deliveries (approved heads the git
// test finds in the base, each once). `agentbus run reset` deletes it, and
// the next pass starts a new run with a new baseline.

// RunKey is {p}:run (a hash).
func RunKey(project string) string { return project + ":run" }

const runKey broker.Key = "run"

// The run's states.
const (
	RunRunning  = "running"
	RunDraining = "draining"
	RunStopped  = "stopped"
)

// RunRecord is the run as read; times are Redis TIME, Unix ms. Counted are
// the heads its d:<head> fields hold: the baseline and every delivery.
type RunRecord struct {
	StartedAt  int64
	PausedMs   int64
	SeenAt     int64
	Deliveries int
	State      string
	Since      int64
	Why        string
	Drains     int
	Counted    map[string]bool
}

// Elapsed is the run's time at nowMs (Redis time): since its start, less
// the paused intervals summed. The interval since the last pass counts as
// run time until the next pass judges it (to within one pass).
func (r RunRecord) Elapsed(nowMs int64) time.Duration {
	d := time.Duration(nowMs-r.StartedAt-r.PausedMs) * time.Millisecond
	return max(d, 0)
}

// Run reads the run; nil when there is none.
func (b *Bus) Run(ctx context.Context) (*RunRecord, error) {
	h, err := b.fields(ctx, runKey)
	if err != nil || len(h) == 0 {
		return nil, err
	}
	return parseRun(h), nil
}

func parseRun(h map[string]string) *RunRecord {
	n := func(k string) int64 { v, _ := strconv.ParseInt(h[k], 10, 64); return v }
	// Counts are parsed as int (no narrowing conversion, CodeQL): out of
	// range, negative or not a number reads 0.
	count := func(k string) int {
		v, err := strconv.Atoi(h[k])
		if err != nil || v < 0 {
			return 0
		}
		return v
	}
	r := &RunRecord{StartedAt: n("started_at"), PausedMs: n("paused_ms"), SeenAt: n("seen_at"), Deliveries: count("deliveries"),
		State: h["state"], Since: n("since"), Why: h["why"], Drains: count("drains"), Counted: map[string]bool{}}
	for k := range h {
		if head, ok := strings.CutPrefix(k, "d:"); ok {
			r.Counted[head] = true
		}
	}
	return r
}

// changeRun has decide change the run, nil when there is none, under the
// dispatch lease and guarded on the run as read. decide is given the pause as
// stored, which it guards when it goes by it, and the broker's time, Unix ms.
func (b *Bus) changeRun(ctx context.Context, token string, decide func(r *RunRecord, pause broker.Found, now int64) broker.Change) error {
	return broker.Retry(ctx, func() error {
		got, err := b.k.Get(ctx, broker.All(runKey), broker.Value(pauseKey))
		if err != nil {
			return err
		}
		var r *RunRecord
		if h := got.Found[0].Fields; len(h) > 0 {
			r = parseRun(h)
		}
		c := decide(r, got.Found[1], got.Time.UnixMilli())
		c.Guards = append(c.Guards, broker.Unchanged(runKey, got.Found[0].Rev))
		return b.fenced(ctx, token, c)
	})
}

// putRun writes fields of the run: a name, then its value, and so on.
func putRun(pairs ...any) (out []broker.Write) {
	for i := 0; i < len(pairs); i += 2 {
		out = append(out, broker.Put(runKey, broker.T(pairs[i].(string)), broker.T(fmt.Sprint(pairs[i+1]))))
	}
	return out
}

// FencedRunPass is one merge-queue pass's step of the run (§2): heads are
// the approved heads (within 72 h) the git test finds in the base, known
// false when the pass could not judge them. It returns the record after the
// write and whether this pass started the run; only the lease holder writes.
func (b *Bus) FencedRunPass(ctx context.Context, token string, heads []string, known bool, gap time.Duration) (RunRecord, bool, error) {
	for _, h := range heads {
		if !ValidHead(h) {
			return RunRecord{}, false, fmt.Errorf("run: invalid head %q", h)
		}
	}
	var rec RunRecord
	var started bool
	err := b.changeRun(ctx, token, func(r *RunRecord, pause broker.Found, now int64) (c broker.Change) {
		rec, started = RunRecord{}, r == nil && known
		switch {
		case r == nil && !known:
			return c // no baseline, no run
		case started:
			rec = RunRecord{StartedAt: now, SeenAt: now, State: RunRunning, Since: now, Counted: map[string]bool{}}
			c.Writes = putRun("started_at", now, "state", RunRunning, "since", now, "drains", 0)
		default:
			rec = *r
			seen := cmp.Or(rec.SeenAt, now)
			p, _ := broker.ParseObject(pause.Value)
			c.Guards = []broker.Guard{broker.ValueWas(pauseKey, pause)}
			if away := max(0, now-seen); suspended(pause) || p.Int("until") > seen || away > gap.Milliseconds() {
				rec.PausedMs += away
			}
			rec.SeenAt = now
		}
		for _, h := range heads {
			if known && !rec.Counted[h] {
				rec.Counted[h] = true
				c.Writes = append(c.Writes, putRun("d:"+h, now)...)
				if !started {
					rec.Deliveries++
				}
			}
		}
		c.Writes = append(c.Writes, putRun("seen_at", now, "paused_ms", rec.PausedMs, "deliveries", rec.Deliveries)...)
		return c
	})
	if err != nil {
		return RunRecord{}, false, err
	}
	return rec, started, nil
}

// The run's reasons to drain (§3, §4).
const (
	RunWhyDuration   = "duration"
	RunWhyDeliveries = "deliveries"
)

// RunWhyQuota is a drain for provider's quota (§4).
func RunWhyQuota(provider string) string { return "quota:" + provider }

// PauseKindRun is the pause a stopped run writes (§3): a year ahead, never
// lifted by a quota release, lifted by run reset.
const PauseKindRun = "run"

// runYearMs is how far ahead the run's pause ends: in effect, never.
const runYearMs = 365 * 24 * 3600 * 1000

// FencedRunDrain drains a running run for why (§3); drained reports a new
// drain, whose once-marks take episode. A limit reached while the run
// drains for a quota replaces its reason, so the quota's release never
// returns it to running.
func (b *Bus) FencedRunDrain(ctx context.Context, token, why string) (episode string, drained bool, err error) {
	err = b.changeRun(ctx, token, func(r *RunRecord, _ broker.Found, now int64) (c broker.Change) {
		episode, drained = "", false
		switch {
		case r == nil:
		case r.State == RunRunning:
			drained, episode = true, fmt.Sprintf("%d:%d", r.StartedAt, r.Drains+1)
			c.Writes = putRun("drains", r.Drains+1, "state", RunDraining, "why", why, "since", now)
		case r.State == RunDraining && forQuota(r.Why) && !forQuota(why):
			c.Writes = putRun("why", why)
		}
		return c
	})
	if err != nil {
		return "", false, err
	}
	return episode, drained, nil
}

func forQuota(why string) bool { return strings.HasPrefix(why, RunWhyQuota("")) }

// FencedRunQuotaRelease returns a run drained for provider's quota, and for
// nothing else, to running (§4: at that provider's release).
func (b *Bus) FencedRunQuotaRelease(ctx context.Context, token, provider string) (bool, error) {
	back := false
	err := b.changeRun(ctx, token, func(r *RunRecord, _ broker.Found, now int64) (c broker.Change) {
		if back = r != nil && r.State == RunDraining && r.Why == RunWhyQuota(provider); back {
			c.Writes = putRun("state", RunRunning, "why", "", "since", now)
		}
		return c
	})
	return back && err == nil, err
}

// FencedRunStop stops a draining run (§3): its state stopped and a kind-run
// pause a year ahead, which replaces any pause but a suspend.
func (b *Bus) FencedRunStop(ctx context.Context, token, notify string) (bool, error) {
	if !ValidName(notify) {
		return false, fmt.Errorf("run stop: invalid notify %q", notify)
	}
	stopped := false
	err := b.changeRun(ctx, token, func(r *RunRecord, pause broker.Found, now int64) (c broker.Change) {
		if stopped = r != nil && r.State == RunDraining; !stopped {
			return c
		}
		c.Guards = []broker.Guard{broker.ValueWas(pauseKey, pause)}
		c.Writes = putRun("state", RunStopped, "since", now)
		if !suspended(pause) {
			c.Writes = append(c.Writes, setPauseRecord(PauseRecord{Until: now + runYearMs, Reason: "run budget", By: "dispatch", Notify: notify, At: now, Kind: PauseKindRun}))
		}
		return c
	})
	return stopped && err == nil, err
}

// ResetRun deletes the run (the person's `agentbus run reset`) and lifts a
// stopped run's pause: the next merge-queue pass starts a new run with a
// new baseline.
func (b *Bus) ResetRun(ctx context.Context) error {
	return broker.Retry(ctx, func() error {
		got, err := b.k.Get(ctx, broker.Value(pauseKey))
		if err != nil {
			return err
		}
		c := broker.Change{Guards: []broker.Guard{broker.ValueWas(pauseKey, got.Found[0])}, Writes: []broker.Write{broker.Drop(runKey)}}
		if pauseKind(got.Found[0]) == PauseKindRun { // any other pause stays
			c.Writes = append(c.Writes, broker.Drop(pauseKey))
		}
		_, err = b.k.Apply(ctx, c)
		return err
	})
}
