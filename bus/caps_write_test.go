package bus

import (
	"context"
	"strings"
	"testing"
	"time"
)

// §7.1: CheckBody sits where each capped type is written, so no sender
// skips it: a body past its cap is written, and warned once per write; the
// person's entries, agentbus's composed texts and the uncapped types are not.
func TestCapsAtEveryWrite(t *testing.T) {
	b := dialTest(t)
	got := capLines(t, nil)
	ctx := context.Background()
	long := strings.Repeat("x", 4097) // past every cap
	writes := []struct {
		name  string
		warns int
		write func() (string, error)
	}{
		{"challenge", 1, func() (string, error) { return b.Cmd(ctx, "coder", "foureyes", CmdChallenge, "r1", long) }},
		{"verdict cmd", 1, func() (string, error) { return b.Cmd(ctx, "foureyes", "coder", CmdVerdict, "r1", long) }},
		{"directive", 1, func() (string, error) { return b.Cmd(ctx, "master", "coder", CmdDirective, "", long) }},
		{"reply", 1, func() (string, error) { return b.CmdNoWake(ctx, "coder", "master", CmdReply, "1-0", long) }},
		{"reply with a ttl", 1, func() (string, error) {
			return b.CmdNoWakeTTL(ctx, "coder", "master", CmdReply, "1-0", long, time.Minute)
		}},
		{"report", 1, func() (string, error) { return b.Report(ctx, "coder", "note", long) }},
		{"request", 1, func() (string, error) { return b.Request(ctx, "capt1", "master", "coder", "", long, 0) }},
		{"request by the person's flag", 1, func() (string, error) {
			return b.RequestBy(ctx, "capt2", "master", "coder", "", long, 0, true) // not a human=yes site (§7.1)
		}},
		{"ledger verdict", 1, func() (string, error) {
			return b.AppendVerdict(ctx, Verdict{Subject: "capt", Author: "coder", Reviewer: "foureyes", Decision: "approve", Message: long})
		}},
		{"an escalation", 0, func() (string, error) { return b.Cmd(ctx, "dispatch", "master", CmdEscalation, "", long) }},
		{"the person's directive", 0, func() (string, error) { return b.HumanCmd(ctx, "bernard", "coder", long) }},
		{"the person's close", 0, func() (string, error) { return b.HumanClose(ctx, "bernard", "coder", "1-0", long) }},
		{"a composed notice", 0, func() (string, error) { return b.ReportNotice(ctx, "coder", "master", "1-0", long, "") }},
		{"a composed directive", 0, func() (string, error) {
			return b.Cmd(Composed(ctx), "coder", "master", CmdDirective, "", long)
		}},
	}
	for _, w := range writes {
		*got = nil
		id, err := w.write()
		if err != nil || id == "" {
			t.Fatalf("%s: not written: %q %v", w.name, id, err)
		}
		if len(*got) != w.warns {
			t.Errorf("%s: %d warnings, want %d: %q", w.name, len(*got), w.warns, *got)
		}
	}
}
