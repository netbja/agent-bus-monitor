package bus

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/netbja/agent-bus-monitor/broker"
)

// Quota (v0.13, spec 2026-10-15-quota-awareness-design.md §7): the dispatcher
// publishes provider readings to {p}:budget, keeps its warn and hold marks in
// {p}:quota, and may pause the project for the coordinator's provider. Every
// one of these writes checks the dispatch lease in the same step.

// QuotaKey is the {p}:quota hash: "warn:<provider>:<window>" → that window's
// resets_at, "hold:<provider>" → the resets_at of the window that held it.
func QuotaKey(project string) string { return project + ":quota" }

const quotaKey broker.Key = "quota"

// FencedPutBudgets replaces {p}:budget with the given provider readings while
// token holds the dispatch lease: a provider no longer used, or a legacy row,
// does not linger.
func (b *Bus) FencedPutBudgets(ctx context.Context, token string, snaps map[string]BudgetSnapshot) error {
	w, err := putRows(budgetKey, snaps)
	if err != nil {
		return err
	}
	return b.fencedWrite(ctx, token, whole(budgetKey, w, 0)...)
}

// QuotaMarks reads {p}:quota.
func (b *Bus) QuotaMarks(ctx context.Context) (map[string]string, error) {
	return b.fields(ctx, quotaKey)
}

// FencedQuotaSet sets {p}:quota fields (field, value, …) under the lease.
func (b *Bus) FencedQuotaSet(ctx context.Context, token string, fieldValues ...string) error {
	if len(fieldValues)%2 != 0 {
		return fmt.Errorf("FencedQuotaSet: odd field/value list")
	}
	var writes []broker.Write
	for i := 0; i < len(fieldValues); i += 2 {
		writes = append(writes, broker.Put(quotaKey, broker.T(fieldValues[i]), broker.T(fieldValues[i+1])))
	}
	return b.fencedWrite(ctx, token, writes...)
}

// FencedQuotaDel deletes {p}:quota fields under the lease.
func (b *Bus) FencedQuotaDel(ctx context.Context, token string, fields ...string) error {
	return b.fencedRemove(ctx, token, quotaKey, fields)
}

// QuotaPauseReason is the pause reason the dispatcher writes for a provider.
func QuotaPauseReason(provider string) string { return "quota " + provider }

// FencedQuotaPause pauses the project for a provider's quota until untilMS,
// unless another pause is in place. It reports whether it wrote.
func (b *Bus) FencedQuotaPause(ctx context.Context, token, provider, notify string, untilMS int64) (bool, error) {
	if !ValidName(notify) {
		return false, fmt.Errorf("invalid notify %q", notify)
	}
	if !ValidName(provider) {
		return false, fmt.Errorf("invalid provider %q", provider)
	}
	detail := "paused until " + time.UnixMilli(untilMS).UTC().Format(time.RFC3339) + ", " + notify + " told" // fixed parts only
	reason, wrote := QuotaPauseReason(provider), false
	err := broker.Retry(ctx, func() error {
		got, err := b.k.Get(ctx, broker.Value(pauseKey))
		if err != nil {
			return err
		}
		was := got.Found[0]
		old, _ := broker.ParseObject(was.Value)
		c := broker.Change{Guards: []broker.Guard{broker.ValueWas(pauseKey, was)}}
		// Another pause, a person's or master's or another provider's, is never replaced.
		if wrote = !was.Exists || !suspended(was) && old.Str("reason") == reason; wrote {
			c.Writes = []broker.Write{setPauseRecord(PauseRecord{Until: untilMS, Reason: reason, By: "dispatch", Notify: notify, At: got.Time.UnixMilli()})}
		}
		if !was.Exists { // a new pause writes its audit line, a refresh none
			c.Writes = append(c.Writes, appendAudit(AuditEntry{Action: "quota-pause", Actor: "dispatch", Target: provider, Outcome: AuditOK, Detail: detail})...)
		}
		return b.fenced(ctx, token, c)
	})
	return wrote && err == nil, err
}

// FencedQuotaUnpause ends this provider's quota pause early (a reading back
// under the threshold, a call served after the limit hit); it never touches
// another pause. Like FencedResume, it sends the pause's notify target the
// resume directive in the same script, so the coordinator learns the team
// may go on.
func (b *Bus) FencedQuotaUnpause(ctx context.Context, token, provider, from string) (bool, error) {
	return b.FencedQuotaUnpauseWhy(ctx, token, provider, from, "The provider's limit was lifted before the announced reset.")
}

// FencedQuotaUnpauseWhy is FencedQuotaUnpause with the reason told to the
// coordinator (v0.15 §8: master no longer runs on that provider).
func (b *Bus) FencedQuotaUnpauseWhy(ctx context.Context, token, provider, from, why string) (bool, error) {
	p, was, err := b.quotaPause(ctx, provider)
	if err != nil || p == nil {
		return false, err
	}
	writes := []broker.Write{broker.Drop(pauseKey)}
	if ValidName(p.Notify) {
		writes = append(writes, resumeDirective(from, p.Notify, resumeText(*p, why)))
	}
	return b.replaceQuotaPause(ctx, token, was, writes)
}

// quotaPause is the dispatcher's own pause for provider's quota, and as stored;
// nil when the pause is another one, or none.
func (b *Bus) quotaPause(ctx context.Context, provider string) (*PauseRecord, broker.Found, error) {
	got, err := b.k.Get(ctx, broker.Value(pauseKey))
	if err != nil {
		return nil, broker.Found{}, err
	}
	var p PauseRecord
	if json.Unmarshal([]byte(got.Found[0].Value), &p) != nil || p.Reason != QuotaPauseReason(provider) || p.By != "dispatch" || p.Suspended() {
		return nil, broker.Found{}, nil
	}
	return &p, got.Found[0], nil
}

// replaceQuotaPause makes writes while the pause is still was, byte for byte: one
// that replaced it meanwhile, even with the same reason, is left alone (false),
// and nobody is told about the old one.
func (b *Bus) replaceQuotaPause(ctx context.Context, token string, was broker.Found, writes []broker.Write) (bool, error) {
	err := b.fenced(ctx, token, broker.Change{Guards: []broker.Guard{broker.ValueWas(pauseKey, was)}, Writes: writes})
	if errors.Is(err, broker.ErrConflict) {
		return false, nil
	}
	return err == nil, err
}

// FencedQuotaRepause (v0.15 §8) replaces the dispatcher's quota pause for
// provider from by one for provider to, until untilMS, when the coordinator
// now runs on to and to is held too. Only the exact record the dispatcher
// wrote is replaced; a person's pause is never touched. It reports whether
// it replaced.
func (b *Bus) FencedQuotaRepause(ctx context.Context, token, from, to string, untilMS int64) (bool, error) {
	p, was, err := b.quotaPause(ctx, from)
	if err != nil || p == nil {
		return false, err
	}
	if !ValidName(to) {
		return false, fmt.Errorf("invalid provider %q", to)
	}
	next, err := stamped(PauseRecord{Until: untilMS, Reason: QuotaPauseReason(to), By: "dispatch", Notify: p.Notify})
	if err != nil {
		return false, err
	}
	detail := "paused until " + time.UnixMilli(untilMS).UTC().Format(time.RFC3339) + ", replacing " + from + "'s pause" // fixed parts only
	return b.replaceQuotaPause(ctx, token, was, append([]broker.Write{broker.Set(pauseKey, next.JSON(), 0)},
		appendAudit(AuditEntry{Action: "quota-pause", Actor: "dispatch", Target: to, Outcome: AuditOK, Detail: detail})...))
}

// QuotaPauseProvider is the provider of the dispatcher's own quota pause, or
// "" for any other pause (a person's, master's) or none.
func QuotaPauseProvider(p *PauseRecord) string {
	if p == nil || p.By != "dispatch" {
		return ""
	}
	prov, ok := strings.CutPrefix(p.Reason, "quota ")
	if !ok || !ValidName(prov) {
		return ""
	}
	return prov
}
