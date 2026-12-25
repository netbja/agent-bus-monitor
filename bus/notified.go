package bus

import (
	"context"

	"github.com/netbja/agent-bus-monitor/broker"
)

// {p}:notified (notifications spec, "Where it runs"): what this host's
// notifier sent, per target. Fields <kind>|<episode>|<target> (Redis TIME in
// ms of the send, or "baseline") and _target|<target> (the target's baseline
// taken, Redis TIME). Every write is fenced on the dispatch lease. It holds
// kind, episode and time only: never a message, a URL or a token. Runtime
// (bus/keykinds.go), not in projectKinds, ignored by HasKeysBesidesDispatch.

// NotifiedKey is {p}:notified.
func NotifiedKey(project string) string { return project + ":notified" }

const notifiedKey broker.Key = "notified"

// Notified reads {p}:notified.
func (b *Bus) Notified(ctx context.Context) (map[string]string, error) {
	return b.fields(ctx, notifiedKey)
}

// FencedNotifiedSent records fields as sent now (one target's success).
func (b *Bus) FencedNotifiedSent(ctx context.Context, token string, fields ...string) error {
	return b.fencedWrite(ctx, token, putEach(notifiedKey, broker.Now(), fields)...)
}

// FencedNotifiedBaseline takes target's baseline: fields recorded as
// "baseline" and _target|<target> set, in one change, so a baseline is never
// half taken (foureyes).
func (b *Bus) FencedNotifiedBaseline(ctx context.Context, token, target string, fields ...string) error {
	writes := putEach(notifiedKey, broker.T("baseline"), fields)
	return b.fencedWrite(ctx, token, append(writes, broker.Put(notifiedKey, broker.T("_target|"+target), broker.Now()))...)
}

// putEach sets each of fields of the map k to v.
func putEach(k broker.Key, v broker.Text, fields []string) (out []broker.Write) {
	for _, f := range fields {
		out = append(out, broker.Put(k, broker.T(f), v))
	}
	return out
}

// FencedNotifiedDel deletes fields (a fact or a target gone).
func (b *Bus) FencedNotifiedDel(ctx context.Context, token string, fields ...string) error {
	return b.fencedRemove(ctx, token, notifiedKey, fields)
}

// FencedNotifiedClear deletes the whole record (notify.on turned false).
func (b *Bus) FencedNotifiedClear(ctx context.Context, token string) error {
	return b.fencedWrite(ctx, token, broker.Drop(notifiedKey))
}
