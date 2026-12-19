package bus

import (
	"context"
	"errors"
	"fmt"
	"strconv"
)

// The person's guardrail confirmation (claude-bp-guardrails-plan §2.2,
// §2.3): when a merge row changes a guardrail path, or its paths were not
// classified, busmon asks the person to type the word guardrail instead of
// yes, and writes this proof beside the merge proof. agentbus merge approved
// refuses such a row without it: the barrier against a habitual yes.

// GuardYesKey is {p}:guardyes:pr<n>-<nonce>: the guardrail proof of the
// merge yes merge:<n>:<nonce>, naming its head, its writer and the Redis TIME
// it was written, expiring after MergeUsedKeep. Keyed by the yes's own nonce,
// so it binds that one yes and its head: no earlier confirmation, at another
// head or for another yes, is ever the one checked. Under the broker ACL only
// busmon (and admin) may write it (aclPersonOnly).
func GuardYesKey(project string, n int, nonce string) string {
	return project + ":guardyes:" + "pr" + strconv.Itoa(n) + "-" + nonce
}

// guardYesWrite is mergeYesWrite's script: the same fields, never replaced.
var guardYesWrite = mergeYesWrite

// ErrMergeNoGuardrail: the row changes a guardrail path (or was not
// classified) and the yes has no guardrail proof for its head.
var ErrMergeNoGuardrail = errors.New("this PR changes a guardrail path: the person must type guardrail in busmon's merge dialog, not yes")

// TypedGuardrailMergeApproval is TypedMergeApproval for a guardrail row: the
// guardrail proof is written first, under the yes's nonce, then the merge
// proof and the typed reply to master. busmon only
// (TestOnlyBusmonWritesMergeApprovals).
func (b *Bus) TypedGuardrailMergeApproval(ctx context.Context, person string, n int, head string) (ref, id string, err error) {
	return b.typedMergeApproval(ctx, person, n, head, true)
}

// guardrailAt: the record's row for PR n at head is a guardrail change
// (MergeItem.GuardrailChange); no such row is not one (mergeableAt refuses
// it first).
func guardrailAt(rec MergeQueueRecord, n int, head string) bool {
	for _, it := range append(append([]MergeItem{}, rec.Items...), rec.Blocked...) {
		if it.Number == n && it.Head == head {
			return it.GuardrailChange()
		}
	}
	return false
}

// checkGuardYes: the guardrail proof of the yes nonce exists, names head and
// the merge proof's writer. A failed read is an error, never a pass.
func (b *Bus) checkGuardYes(ctx context.Context, n int, nonce, head, by string) error {
	g, err := b.r.HGetAll(ctx, GuardYesKey(b.project, n, nonce)).Result()
	if err != nil {
		return err
	}
	switch {
	case len(g) == 0:
		return fmt.Errorf("%w (no guardrail proof for this yes)", ErrMergeNoGuardrail)
	case g["head"] != head:
		return fmt.Errorf("%w (the guardrail proof is for another head)", ErrMergeNoGuardrail)
	case g["by"] != by:
		return fmt.Errorf("%w (the guardrail proof is another person's)", ErrMergeNoGuardrail)
	}
	return nil
}
