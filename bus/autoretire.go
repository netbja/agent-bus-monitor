package bus

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/netbja/agent-bus-monitor/broker"
)

// The dispatcher's own end of a done pop (pop-retire-auto, decision
// 2026-11-13-dispatcher-ends-done-pop): the same steps as `retire --forget`,
// each write fenced by the dispatch lease. Its intent is a retire's (kind
// retire, a nonce), so ForgetIfClear and every other relauncher read it as
// one; it is taken, checked and ended only by the lease holder.

// BeginAutoRetire takes role's retire intent for the lease holder token,
// with nonce, the old process (ev.OldPID, oldStart) and its begin logged
// (ev's details, kind retire), in one change. It returns the intent as
// stored: ForgetIfClearFenced compares those bytes. ErrNotHolder without the
// lease, ErrNoSnapshot for a role with no snapshot, ErrSwapInProgress when
// any intent holds the role; nothing is written then.
func (b *Bus) BeginAutoRetire(ctx context.Context, token, role, nonce string, oldStart uint64, ev SwapEvent) (string, error) {
	if !ValidName(role) {
		return "", fmt.Errorf("invalid role %q", role)
	}
	if token == "" || nonce == "" {
		return "", fmt.Errorf("retire intent: token and nonce required")
	}
	v, err := json.Marshal(SwapIntent{By: ev.By, OldPID: ev.OldPID, OldStart: oldStart, Kind: SwapKindRetire, Nonce: nonce})
	if err != nil {
		return "", err
	}
	ev.Role, ev.Event, ev.Kind = role, SwapBegin, SwapKindRetire
	if err := ev.valid(); err != nil {
		return "", err
	}
	c := takeIntent(string(v), ev, true)
	if err := b.fenced(ctx, token, c); err != nil {
		return "", notTaken(err, c, 1)
	}
	return string(v), nil
}

// AutoRetireHeld: role's intent is still this retire's (kind retire, its
// nonce) and token still holds the lease.
func (b *Bus) AutoRetireHeld(ctx context.Context, token, role, nonce string) (bool, error) {
	return b.holdsIntent(ctx, token, role, SwapKindRetire, nonce)
}

// EndAutoRetire ends role's intent, only by the lease holder and only when
// it is this retire's: ErrNotHolder, ErrNotOwnIntent otherwise, nothing
// changed. An intent already gone is no error.
func (b *Bus) EndAutoRetire(ctx context.Context, token, role, nonce string) error {
	_, err := b.ownIntent(ctx, token, role, SwapKindRetire, nonce, true)
	return err
}

// FencedLogSwap appends one ledger entry for the lease holder (ErrNotHolder
// otherwise).
func (b *Bus) FencedLogSwap(ctx context.Context, token string, e SwapEvent) error {
	if err := e.valid(); err != nil {
		return err
	}
	return b.fencedWrite(ctx, token, appendSwap(e))
}

// FencedRetireSwap is RetireSwap for the lease holder: the retire entry and
// the role's fallback record cleared, in one change.
func (b *Bus) FencedRetireSwap(ctx context.Context, token string, e SwapEvent) error {
	e.Event = SwapRetire
	if err := e.valid(); err != nil {
		return err
	}
	return b.fencedWrite(ctx, token, broker.Remove(fallbackKey, e.Role), appendSwap(e))
}
