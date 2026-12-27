package bus

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"github.com/netbja/agent-bus-monitor/broker"
)

// The reviewer's side of the relay (reviewer-acl-user §3, PR 3a): a process
// connected as rev:<p>:<role> writes its verbs to its outbox and waits,
// bounded, for the relay's answer.

// relayAwaitEvery is how often AwaitRelay reads the result hash.
const relayAwaitEvery = 100 * time.Millisecond

// RelayedRole is the reviewer role this bus's connection writes as: its
// broker user is rev:<project>:<role> (ReviewerAnonymous for rev:<p>:-).
// false for any other user, broker.acl off included.
func (b *Bus) RelayedRole() (string, bool) {
	return relayedRoleOf(b.r.Options().Username, b.project)
}

func relayedRoleOf(user, project string) (string, bool) {
	p, role, ok := ParseReviewerUser(user)
	if !ok || p != project {
		return "", false
	}
	return role, true
}

// SendOutbox writes one entry to role's outbox, as the relay reads it (verb,
// args as a JSON object of strings), and returns its id.
func (b *Bus) SendOutbox(ctx context.Context, role, verb string, args map[string]string) (string, error) {
	if !ValidName(role) {
		return "", fmt.Errorf("outbox: invalid role %q", role)
	}
	if args == nil {
		args = map[string]string{}
	}
	raw, err := json.Marshal(args)
	if err != nil {
		return "", err
	}
	return appended(b.k.Apply(ctx, broker.Change{Writes: []broker.Write{broker.Append(outboxKey(role), broker.AppendOptions{Keep: broker.KeepAll}, broker.F("verb", verb), broker.F("args", string(raw)))}}))
}

// AwaitRelay waits up to wait for the relay's answer to role's entry id; ok
// is false when none came in time. A failed read is an error, never "no
// answer".
func (b *Bus) AwaitRelay(ctx context.Context, role, id string, wait time.Duration) (RelayResult, bool, error) {
	deadline := time.Now().Add(wait)
	for {
		r, ok, err := b.RelayResultOf(ctx, role, id)
		if err != nil || ok {
			return r, ok, err
		}
		left := time.Until(deadline)
		if left <= 0 {
			return RelayResult{}, false, nil
		}
		select {
		case <-ctx.Done():
			return RelayResult{}, false, ctx.Err()
		case <-time.After(min(left, relayAwaitEvery)):
		}
	}
}
