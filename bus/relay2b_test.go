package bus

import (
	"context"
	"strings"
	"testing"
	"time"
)

// reviewer-acl-user §3 (PR 2b): the verbs 2a left out.

// An inconclusive verdict on an open challenge of the owner's gate: the
// ledger entry (it counts for nothing), the audit line, a report to master
// with its notice (ref = the report id); the gate stays open and no cmd is
// written on the challenge's ref.
func TestRelayVerdictInconclusive(t *testing.T) {
	b, ref := relayWorld(t)
	ctx := context.Background()
	time.Sleep(3 * time.Millisecond) // the report's id is never the challenge's (each stream numbers its own)
	id := outbox(t, b, relayOwner, "verdict", map[string]string{"subject": "s1", "author": "coder", "decision": Inconclusive, "ref": ref,
		"message": "bus-refused: the sandbox denied the disposable socket"})
	res, err := relayOne(t, b, relayOwner, id, "tok")
	if err != nil || res.State != RelayApplied {
		t.Fatalf("relay = %+v, %v", res, err)
	}
	vs := ledger(t, b)
	if len(vs) != 1 || vs[0].Decision != Inconclusive || vs[0].Reviewer != relayOwner || vs[0].Ref != ref {
		t.Fatalf("ledger %+v", vs)
	}
	if open, _ := b.OpenChallenges(ctx, relayOwner); len(open) != 1 {
		t.Errorf("the gate closed: %v", open)
	}
	reps, _ := b.Reports(ctx, 10)
	if len(reps) != 1 || reps[0].Agent != relayOwner || !strings.HasPrefix(reps[0].Message, "s1: INCONCLUSIVE (challenge "+ref+", no head): bus-refused") {
		t.Fatalf("reports %+v", reps)
	}
	full := reps[0].Full
	if full == "" {
		full = reps[0].Message
	}
	if !strings.Contains(full, relayOwner+" has no earlier verdict on s1.") || reps[0].To != "master" {
		t.Errorf("standing not said, or not to master: %q %q", full, reps[0].To)
	}
	var notice map[string]any
	for _, c := range cmdEntries(t, b) {
		if c["ref"] == ref && c["id"] != ref {
			t.Errorf("a cmd on the challenge's ref: %v", c)
		}
		if c["target"] == "master" {
			notice = c
		}
	}
	if notice == nil || notice["from"] != relayOwner || notice["ref"] != reps[0].ID || !strings.HasPrefix(notice["command"].(string), "Report "+reps[0].ID+" for you") {
		t.Errorf("notice %v", notice)
	}
	if res.Text != "inconclusive recorded on s1; the gate on "+relayOwner+" stays open (the review is still owed)" {
		t.Errorf("text %q", res.Text)
	}
	al := auditLines(t, b)
	if len(al) != 1 || al[0].Action != Inconclusive || al[0].Ref != vsID(t, b) {
		t.Errorf("audit %+v", al)
	}
	// No cause, or no matching challenge: refused, nothing written.
	for _, args := range []map[string]string{
		{"subject": "s1", "author": "coder", "decision": Inconclusive, "ref": ref},
		{"subject": "s1", "author": "coder", "decision": Inconclusive, "ref": "1-1", "message": "x"},
	} {
		id := outbox(t, b, relayOwner, "verdict", args)
		if res, err := relayOne(t, b, relayOwner, id, "tok"); err != nil || res.State != RelayRefused {
			t.Errorf("%v: %+v %v", args, res, err)
		}
	}
	if len(ledger(t, b)) != 1 {
		t.Error("a refused inconclusive was recorded")
	}
}

// A reply is relayed when the entry it answers was addressed to the owner
// (a cmd entry, or a report to it); its from is the owner.
func TestRelayReply(t *testing.T) {
	b, ref := relayWorld(t)
	ctx := context.Background()
	// Spaced, so no report shares a cmd entry's id (each stream numbers its own).
	rep, _ := b.ReportActions(ctx, "master", ReportNote, "for you", []string{relayOwner}, "", "", nil)
	time.Sleep(3 * time.Millisecond)
	notMine, _ := b.ReportActions(ctx, "master", ReportNote, "not for you", []string{"foureyes"}, "", "", nil)
	time.Sleep(3 * time.Millisecond)
	other, _ := b.Cmd(ctx, "coder", "foureyes", CmdDirective, "", "for foureyes")
	// A thread rooted at another's entry, where master then wrote to the owner.
	root, _ := b.Cmd(ctx, "coder", "master", CmdDirective, "", "question")
	b.Cmd(ctx, "master", relayOwner, CmdReply, root, "can you look")
	for _, c := range []struct {
		ref, target, msg, want string
	}{
		{ref, "coder", "looking now", RelayApplied},
		{rep, "master", "noted", RelayApplied},
		{root, "master", "on it", RelayApplied},
		{other, "coder", "x", RelayRefused},
		{notMine, "master", "x", RelayRefused},
		{"1-1", "coder", "x", RelayRefused},
		{ref, "anonymous", "x", RelayRefused},
		{ref, "Bad", "x", RelayRefused},
		{ref, "coder", "", RelayRefused},
		{"", "coder", "x", RelayRefused},
	} {
		id := outbox(t, b, relayOwner, "reply", map[string]string{"ref": c.ref, "target": c.target, "message": c.msg}, "from", "foureyes")
		res, err := relayOne(t, b, relayOwner, id, "tok")
		if err != nil || res.State != c.want {
			t.Errorf("%+v: %+v %v", c, res, err)
			continue
		}
		if c.want != RelayApplied {
			continue
		}
		var got map[string]any
		for _, e := range cmdEntries(t, b) {
			if e["id"] == res.Text {
				got = e
			}
		}
		if got == nil || got["from"] != relayOwner || got["target"] != c.target || got["type"] != CmdReply || got["ref"] != c.ref || got["command"] != c.msg {
			t.Errorf("%+v: written %v (text %q)", c, got, res.Text)
		}
	}
}

// The health's reading (2b): the entries of an outbox the relay has not
// answered yet, and the oldest one's time.
func TestOutboxBacklog(t *testing.T) {
	b, _ := relayWorld(t)
	ctx := context.Background()
	if n, oldest, err := b.OutboxBacklog(ctx, relayOwner); err != nil || n != 0 || !oldest.IsZero() {
		t.Fatalf("empty: %d %v %v", n, oldest, err)
	}
	first := outbox(t, b, relayOwner, "report", map[string]string{"message": "a"})
	time.Sleep(3 * time.Millisecond) // two times, so the oldest is told apart
	outbox(t, b, relayOwner, "report", map[string]string{"message": "b"})
	if n, oldest, err := b.OutboxBacklog(ctx, relayOwner); err != nil || n != 2 || !oldest.Equal(IDTime(first)) {
		t.Fatalf("two: %d %v %v", n, oldest, err)
	}
	relayOne(t, b, relayOwner, first, "tok")
	if n, oldest, _ := b.OutboxBacklog(ctx, relayOwner); n != 1 || oldest.Equal(IDTime(first)) {
		t.Errorf("one answered: %d %v", n, oldest)
	}
}
