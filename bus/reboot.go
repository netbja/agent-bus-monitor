package bus

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/netbja/agent-bus-monitor/broker"
)

// After a reboot (spec docs/superpowers/specs/2026-11-15-reboot-resume-design.md
// §3): the dispatch service judges the project's run record once, before its
// first pass, and records the verdict in {p}:reboot for busmon and
// self-repair. Every write is the dispatcher's, fenced by its lease; at comes
// from Redis TIME.

// The verdicts (§3's table), a closed set.
const (
	RebootIntentional = "intentional" // a clean shutdown: busmon asks, self-repair holds
	RebootSuspended   = "suspended"   // suspended before the shutdown: busmon asks to resume
	RebootRestarting  = "restarting"  // unplanned, restarted by itself: self-repair relaunches
	RebootUnplanned   = "unplanned"   // unplanned, not restarted (Why): busmon asks
	RebootStopped     = "stopped"     // the repository check or the limit (Why): suspended
)

// RebootRecord is {p}:reboot (§3's schema). Why only with unplanned and
// stopped; N, Max and Window (ms) only with restarting and a stopped by the
// limit.
type RebootRecord struct {
	Boot    string `json:"boot"`
	Verdict string `json:"verdict"`
	Why     string `json:"why,omitempty"`
	N       int    `json:"n,omitempty"`
	Max     int    `json:"max,omitempty"`
	Window  int64  `json:"window,omitempty"`
	At      int64  `json:"at"`
}

// RebootKey is the project's reboot record.
func RebootKey(project string) string { return project + ":reboot" }

const rebootKey broker.Key = "reboot"

// Reboot reads {p}:reboot; ok is false when there is none.
func (b *Bus) Reboot(ctx context.Context) (RebootRecord, bool, error) {
	got, err := b.k.Get(ctx, broker.Value(rebootKey))
	if err != nil || !got.Found[0].Exists {
		return RebootRecord{}, false, err
	}
	var r RebootRecord
	if err := json.Unmarshal([]byte(got.Found[0].Value), &r); err != nil {
		return RebootRecord{}, false, fmt.Errorf("%s: %w", RebootKey(b.project), err)
	}
	return r, true, nil
}

// FencedPutReboot writes the verdict under the lease.
func (b *Bus) FencedPutReboot(ctx context.Context, token string, r RebootRecord) error {
	rec, err := stamped(r)
	if err != nil {
		return err
	}
	return b.fencedWrite(ctx, token, broker.Set(rebootKey, rec.JSON(), 0))
}

// FencedDelReboot deletes the record of boot under the lease (another
// boot's is left: a record unreadable as JSON is deleted).
func (b *Bus) FencedDelReboot(ctx context.Context, token, boot string) error {
	return broker.Retry(ctx, func() error {
		got, err := b.k.Get(ctx, broker.Value(rebootKey))
		if err != nil {
			return err
		}
		c := broker.Change{Guards: []broker.Guard{broker.ValueWas(rebootKey, got.Found[0])}}
		if r, err := broker.ParseObject(got.Found[0].Value); err != nil || r.Str("boot") == boot {
			c.Writes = []broker.Write{broker.Drop(rebootKey)}
		}
		return b.fenced(ctx, token, c)
	})
}

// FencedSuspend is the dispatcher's suspend (reboot-resume §3.2): Suspend
// under the lease. An existing suspend (the person's) is left and returned.
func (b *Bus) FencedSuspend(ctx context.Context, token string, s SuspendSpec) (PauseRecord, bool, error) {
	p, _, already, err := b.suspend(ctx, s, func(c broker.Change) error { return b.fenced(ctx, token, c) })
	return p, already, err
}
