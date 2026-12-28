package bus

import (
	"context"
	"errors"
	"testing"

	"github.com/redis/go-redis/v9"

	"github.com/netbja/agent-bus-monitor/broker"
)

// reviewer-acl-user §2, §3 (PR 2b): the relay copies each {p}:cmd entry
// addressed to a reviewer role into its inbox, under the lease, each once
// and in order, with the cmd entry's id as cmd_id (the delivery marks are
// copied back by it).

func inbox(t *testing.T, b *Bus, role string) []redis.XMessage {
	t.Helper()
	es, err := b.r.XRange(context.Background(), InboxKey(b.project, role), "-", "+").Result()
	if err != nil {
		t.Fatal(err)
	}
	return es
}

func TestFillInbox(t *testing.T) {
	b, challenge := relayWorld(t)
	ctx := context.Background()
	// No group, an empty inbox: it starts at the stream's end (the
	// challenge before it is subscribe's, as today).
	cur, n, err := b.FillInbox(ctx, "tok", relayOwner, "")
	if err != nil || n != 0 || len(inbox(t, b, relayOwner)) != 0 {
		t.Fatalf("first fill: %q %d %v", cur, n, err)
	}
	if cur != challenge {
		t.Errorf("cursor %q, want the stream's last id %s", cur, challenge)
	}
	mine, _ := b.Cmd(ctx, "coder", relayOwner, CmdDirective, "", "do x")
	b.Cmd(ctx, "coder", "foureyes", CmdDirective, "", "not yours")
	last, _ := b.Cmd(ctx, "master", relayOwner, CmdDirective, "t1", "and y")
	cur, n, err = b.FillInbox(ctx, "tok", relayOwner, cur)
	if err != nil || n != 2 || cur != last {
		t.Fatalf("fill: %q %d %v", cur, n, err)
	}
	got := inbox(t, b, relayOwner)
	if len(got) != 2 || got[0].Values["cmd_id"] != mine || got[1].Values["cmd_id"] != last {
		t.Fatalf("inbox %v", got)
	}
	v := got[1].Values
	if v["from"] != "master" || v["target"] != relayOwner || v["command"] != "and y" || v["ref"] != "t1" || v["type"] != CmdDirective {
		t.Errorf("copied fields %v", v)
	}
	// Again, and from a restart (no cursor): nothing twice.
	for _, c := range []string{cur, ""} {
		if _, n, err := b.FillInbox(ctx, "tok", relayOwner, c); err != nil || n != 0 {
			t.Errorf("refill from %q: %d %v", c, n, err)
		}
	}
	if len(inbox(t, b, relayOwner)) != 2 {
		t.Error("copied twice")
	}
	// Without the lease: nothing.
	b.Cmd(ctx, "coder", relayOwner, CmdDirective, "", "z")
	if _, _, err := b.FillInbox(ctx, "other", relayOwner, cur); !errors.Is(err, ErrNotHolder) {
		t.Errorf("without the lease: %v", err)
	}
	if len(inbox(t, b, relayOwner)) != 2 {
		t.Error("copied without the lease")
	}
}

// With the role's subscribe group on {p}:cmd, an empty inbox starts where
// that group stands: what it has not read yet is copied.
func TestFillInboxStartsAtTheGroup(t *testing.T) {
	b, challenge := relayWorld(t)
	ctx := context.Background()
	if err := b.r.XGroupCreate(ctx, StreamKey(b.project, "cmd"), relayOwner, "0-0").Err(); err != nil {
		t.Fatal(err)
	}
	_, n, err := b.FillInbox(ctx, "tok", relayOwner, "")
	if got := inbox(t, b, relayOwner); err != nil || n != 1 || len(got) != 1 || got[0].Values["cmd_id"] != challenge {
		t.Fatalf("%d %v %v", n, err, got)
	}
}

// The inbox moved since it was read (another copy landed): refused, nothing
// written; the next pass reads again.
func TestFillInboxStaleExpectation(t *testing.T) {
	b, _ := relayWorld(t)
	ctx := context.Background()
	cur, _, _ := b.FillInbox(ctx, "tok", relayOwner, "")
	id, _ := b.Cmd(ctx, "coder", relayOwner, CmdDirective, "", "x")
	n, err := b.copyToInbox(ctx, "tok", relayOwner, "9-9 1 1", []broker.Entry{{ID: id, Fields: map[string]string{"target": relayOwner}}})
	if !errors.Is(err, errInboxMoved) || n != 0 || len(inbox(t, b, relayOwner)) != 0 {
		t.Fatalf("stale: %d %v", n, err)
	}
	if _, n, err := b.FillInbox(ctx, "tok", relayOwner, cur); err != nil || n != 1 {
		t.Errorf("next pass: %d %v", n, err)
	}
}
