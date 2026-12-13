package bus

import (
	"context"
	"strings"
	"testing"
	"time"
)

// reviewer-acl-user §3, PR 3a: the reviewer's CLI writes its outbox entry
// and waits for the relay's answer.
func TestSendOutboxAndAwait(t *testing.T) {
	b, ref := relayWorld(t)
	ctx := context.Background()
	id, err := b.SendOutbox(ctx, relayOwner, "verdict", map[string]string{"subject": "s1", "author": "coder", "decision": "reject", "message": "no", "ref": ref, "findings": `["logic"]`})
	if err != nil || id == "" {
		t.Fatalf("SendOutbox = %q, %v", id, err)
	}
	// The relay reads it as written.
	es, _, err := b.OutboxAfter(ctx, relayOwner, "0-0", 10)
	if err != nil || len(es) != 1 || es[0].ID != id || es[0].Verb != "verdict" || es[0].Args["ref"] != ref || es[0].Bad != "" {
		t.Fatalf("outbox %+v %v", es, err)
	}
	// No answer yet: not ok, after the wait.
	start := time.Now()
	if _, ok, err := b.AwaitRelay(ctx, relayOwner, id, 150*time.Millisecond); ok || err != nil {
		t.Fatalf("before the relay: ok %v, %v", ok, err)
	}
	if time.Since(start) < 150*time.Millisecond {
		t.Fatal("returned before the wait")
	}
	// The relay answers while the CLI waits.
	go func() {
		time.Sleep(100 * time.Millisecond)
		_, _ = b.Relay(context.Background(), "tok", es[0], nil)
	}()
	r, ok, err := b.AwaitRelay(ctx, relayOwner, id, 5*time.Second)
	if err != nil || !ok || r.State != RelayApplied || !strings.Contains(r.Text, "verdict recorded: reject s1 on coder") {
		t.Fatalf("after the relay: %+v %v %v", r, ok, err)
	}
	// A failed read is an error, never "no answer".
	cctx, cancel := context.WithCancel(ctx)
	cancel()
	if _, ok, err := b.AwaitRelay(cctx, relayOwner, id, time.Second); err == nil || ok {
		t.Fatalf("failed read: ok %v, %v", ok, err)
	}
	// An answer that cannot be read is an error at once, never a wait that
	// ends in "no answer".
	if err := b.r.HSet(ctx, OutboxResultKey(b.project, relayOwner), "9-9", "{not json").Err(); err != nil {
		t.Fatal(err)
	}
	start = time.Now()
	if _, ok, err := b.AwaitRelay(ctx, relayOwner, "9-9", 5*time.Second); err == nil || ok || time.Since(start) > time.Second {
		t.Fatalf("unreadable answer: ok %v, %v after %v", ok, err, time.Since(start))
	}
	if _, err := b.SendOutbox(ctx, "Not A Name", "report", nil); err == nil {
		t.Fatal("an invalid role was written")
	}
}

func TestRelayedRole(t *testing.T) {
	for _, c := range []struct {
		user, project, role string
		ok                  bool
	}{
		{"rev:demo:reviewer-codex", "demo", "reviewer-codex", true},
		{"rev:demo:-", "demo", "-", true},
		{"rev:other:reviewer-codex", "demo", "", false},
		{"agent", "demo", "", false},
		{"", "demo", "", false},
	} {
		role, ok := relayedRoleOf(c.user, c.project)
		if role != c.role || ok != c.ok {
			t.Errorf("%q in %s: %q %v", c.user, c.project, role, ok)
		}
	}
}
