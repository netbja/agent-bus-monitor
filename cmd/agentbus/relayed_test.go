package main

import (
	"bytes"
	"context"
	"strings"
	"testing"
	"time"

	"github.com/netbja/agent-bus-monitor/bus"
	"github.com/netbja/agent-bus-monitor/internal/bustest"
)

// relayedWorld: a bus holding the dispatcher's lease, a challenge from coder
// on reviewer-codex (subject s1, its ref returned), and a relay that
// answers each outbox entry of reviewer-codex while the test runs (off: no
// relay, the CLI's wait runs out).
func relayedWorld(t *testing.T, relay bool) (*bus.Bus, string) {
	t.Helper()
	b, _ := bustest.Open(t)
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	if ok, err := b.AcquireDispatch(ctx, "tok", time.Minute); err != nil || !ok {
		t.Fatalf("AcquireDispatch = %v, %v", ok, err)
	}
	ref, err := b.Cmd(ctx, "coder", "reviewer-codex", bus.CmdChallenge, "", "review s1")
	if err != nil {
		t.Fatal(err)
	}
	if err := b.OpenChallenge(ctx, "reviewer-codex", ref, bus.FormatGateMeta("coder", "s1", "review s1")); err != nil {
		t.Fatal(err)
	}
	if relay {
		go func() {
			cur := "0-0"
			for ctx.Err() == nil {
				es, next, err := b.OutboxAfter(ctx, "reviewer-codex", cur, 10)
				if err == nil {
					for _, e := range es {
						_, _ = b.Relay(ctx, "tok", e, nil)
					}
					cur = next
				}
				time.Sleep(20 * time.Millisecond)
			}
		}()
	}
	return b, ref
}

func runRelayedT(t *testing.T, b *bus.Bus, role, cmd string, args ...string) (int, string, string) {
	t.Helper()
	var out, errw bytes.Buffer
	code := runRelayed(context.Background(), b, role, cmd, args, &out, &errw)
	return code, out.String(), errw.String()
}

func TestRelayedVerdict(t *testing.T) {
	old := relayWait
	relayWait = 5 * time.Second
	t.Cleanup(func() { relayWait = old })
	b, ref := relayedWorld(t, true)
	ctx := context.Background()
	code, out, errw := runRelayedT(t, b, "reviewer-codex", "verdict", "--subject", "s1", "--ref", ref, "--finding", "logic", "coder", "reject", "a finding")
	if code != 0 || !strings.Contains(out, "verdict recorded: reject s1 on coder") {
		t.Fatalf("applied: %d %q %q", code, out, errw)
	}
	vs, err := b.Verdicts(ctx, "s1")
	if err != nil || len(vs) != 1 || vs[0].Reviewer != "reviewer-codex" || vs[0].Author != "coder" || vs[0].Message != "a finding" {
		t.Fatalf("ledger %+v %v", vs, err)
	}
	// Refused: no challenge with that ref; the reason, non-zero, nothing written.
	code, out, errw = runRelayedT(t, b, "reviewer-codex", "verdict", "--subject", "s1", "--ref", "dnno00000000", "--finding", "logic", "coder", "reject", "x")
	if code == 0 || out != "" || !strings.Contains(errw, "refused by the relay: no open challenge dnno00000000 on reviewer-codex") {
		t.Fatalf("refused: %d %q %q", code, out, errw)
	}
	if vs, _ := b.Verdicts(ctx, "s1"); len(vs) != 1 {
		t.Fatalf("a refused verdict was recorded: %+v", vs)
	}
	// An approve names its head; the ledger records the one sent (foureyes
	// nit on 3a r1).
	headOut, err := runOut("git", "rev-parse", "HEAD")
	if err != nil {
		t.Fatalf("head: %v %s", err, headOut)
	}
	head := strings.TrimSpace(string(headOut))
	ref2, err := b.Cmd(ctx, "coder", "reviewer-codex", bus.CmdChallenge, "", "review s1 again")
	if err != nil {
		t.Fatal(err)
	}
	if err := b.OpenChallenge(ctx, "reviewer-codex", ref2, bus.FormatGateMeta("coder", "s1", "review s1 again")); err != nil {
		t.Fatal(err)
	}
	if code, out, errw := runRelayedT(t, b, "reviewer-codex", "verdict", "--subject", "s1", "--ref", ref2, "--head", head, "coder", "approve", "read it"); code != 0 || !strings.Contains(out, "verdict recorded: approve s1 on coder") {
		t.Fatalf("approve: %d %q %q", code, out, errw)
	}
	if vs, err := b.Verdicts(ctx, "s1"); err != nil || len(vs) != 2 || vs[1].Decision != "approve" || vs[1].Head != head {
		t.Fatalf("approve's head: %+v %v", vs, err)
	}
	// Usage is checked before anything is written.
	if code, _, errw := runRelayedT(t, b, "reviewer-codex", "verdict", "--subject", "s1", "coder", "maybe"); code != 2 || !strings.Contains(errw, "approve, reject or inconclusive") {
		t.Fatalf("usage: %d %q", code, errw)
	}
}

func TestRelayedNoAnswerIsNotSuccess(t *testing.T) {
	old := relayWait
	relayWait = 200 * time.Millisecond
	t.Cleanup(func() { relayWait = old })
	b, ref := relayedWorld(t, false)
	code, out, errw := runRelayedT(t, b, "reviewer-codex", "reply", "--ref", ref, "coder", "on it")
	if code == 0 || out != "" || !strings.Contains(errw, "queued, not applied yet") {
		t.Fatalf("no relay: %d %q %q", code, out, errw)
	}
	es, _, err := b.OutboxAfter(context.Background(), "reviewer-codex", "0-0", 10)
	if err != nil || len(es) != 1 || es[0].Verb != "reply" || es[0].Args["target"] != "coder" || es[0].Args["ref"] != ref || es[0].Args["message"] != "on it" {
		t.Fatalf("the entry stays queued: %+v %v", es, err)
	}
	if !strings.Contains(errw, es[0].ID) {
		t.Fatalf("the queued entry's id is not named: %q", errw)
	}
}

func TestRelayedReportReplyGateClose(t *testing.T) {
	old := relayWait
	relayWait = 5 * time.Second
	t.Cleanup(func() { relayWait = old })
	b, ref := relayedWorld(t, true)
	ctx := context.Background()
	// report: prints the report's id, as before; addressed copies sent.
	code, out, errw := runRelayedT(t, b, "reviewer-codex", "report", "reviewer-codex", "--to", "master", "--needs", "read", "review done")
	id := strings.TrimSpace(out)
	if code != 0 || id == "" {
		t.Fatalf("report: %d %q %q", code, out, errw)
	}
	if e, err := b.ReportByID(ctx, id); err != nil || e.Agent != "reviewer-codex" || !strings.Contains(e.Message, "review done") {
		t.Fatalf("report %s: %+v %v", id, e, err)
	}
	// Two recipients, each told (foureyes nit on 3a r1).
	code, out, errw = runRelayedT(t, b, "reviewer-codex", "report", "reviewer-codex", "--to", "master", "--to", "coder", "two readers")
	id2 := strings.TrimSpace(out)
	if code != 0 || id2 == "" {
		t.Fatalf("report to two: %d %q %q", code, out, errw)
	}
	if e, err := b.ReportByID(ctx, id2); err != nil || e.To != "master,coder" {
		t.Fatalf("report %s to: %+v %v", id2, e, err)
	}
	// report as another agent, or with a flag the relay does not take: refused before writing.
	for _, args := range [][]string{
		{"coder", "x"},
		{"reviewer-codex", "--task", "t1", "x"},
		{"reviewer-codex", "--task", "t1", "--done", "x"},
		{"reviewer-codex", "--action", "open:1-1", "x"},
	} {
		if code, _, errw := runRelayedT(t, b, "reviewer-codex", "report", args...); code != 2 || errw == "" {
			t.Errorf("report %v: %d %q", args, code, errw)
		}
	}
	// reply: prints nothing, as before.
	if code, out, errw := runRelayedT(t, b, "reviewer-codex", "reply", "--ref", ref, "coder", "on it"); code != 0 || out != "" {
		t.Fatalf("reply: %d %q %q", code, out, errw)
	}
	// gate close: a gate reviewer-codex opened on foureyes.
	if err := b.OpenChallenge(ctx, "foureyes", "dngc00000001", bus.FormatGateMeta("reviewer-codex", "s2", "look")); err != nil {
		t.Fatal(err)
	}
	if code, out, errw := runRelayedT(t, b, "reviewer-codex", "gate", "close", "foureyes", "dngc00000001", "--note", "stale"); code != 0 || !strings.Contains(out, "closed foureyes dngc00000001") {
		t.Fatalf("gate close: %d %q %q", code, out, errw)
	}
	if m, err := b.OpenChallenges(ctx, "foureyes"); err != nil || len(m) != 0 {
		t.Fatalf("gate still open: %v %v", m, err)
	}
	// The sweeps and --as are not relayed.
	for _, args := range [][]string{{"close", "--mine", "--note", "x"}, {"close", "--subject", "s1", "--note", "x"}, {"close", "foureyes", "r", "--note", "x", "--as", "charlie"}, {"close", "foureyes", "r"}, {"close", "foureyes", "r", "--note", " "}} {
		if code, _, errw := runRelayedT(t, b, "reviewer-codex", "gate", args...); code != 2 || errw == "" {
			t.Errorf("gate %v: %d %q", args, code, errw)
		}
	}
}

// rev:<p>:- writes nothing: a relayed verb says so and writes no entry.
func TestRelayedAnonymousReviewerWritesNothing(t *testing.T) {
	b, ref := relayedWorld(t, false)
	code, _, errw := runRelayedT(t, b, bus.ReviewerAnonymous, "reply", "--ref", ref, "coder", "x")
	if code == 0 || !strings.Contains(errw, "writes nothing") {
		t.Fatalf("anonymous: %d %q", code, errw)
	}
}

// A failed read of the answer is not known to be applied: non-zero.
func TestRelayedUnreadableAnswer(t *testing.T) {
	b, ref := relayedWorld(t, false)
	ctx, cancel := context.WithCancel(context.Background())
	var out, errw bytes.Buffer
	relayAwait = func(b *bus.Bus, ctx2 context.Context, role, id string, wait time.Duration) (bus.RelayResult, bool, error) {
		cancel()
		return b.AwaitRelay(ctx, role, id, wait)
	}
	t.Cleanup(func() { relayAwait = (*bus.Bus).AwaitRelay })
	code := runRelayed(context.Background(), b, "reviewer-codex", "reply", []string{"--ref", ref, "coder", "x"}, &out, &errw)
	if code == 0 || !strings.Contains(errw.String(), "cannot be read") || !strings.Contains(errw.String(), "not known to be applied") {
		t.Fatalf("unreadable: %d %q", code, errw.String())
	}
}

func TestRelayedCommandSet(t *testing.T) {
	for _, c := range []struct {
		cmd  string
		rest []string
		want bool
	}{
		{"verdict", nil, true}, {"report", nil, true}, {"reply", nil, true},
		{"gate", []string{"close", "a", "r"}, true}, {"gate", []string{"close", "--subject", "s", "--dry-run"}, false},
		{"gate", []string{"foureyes"}, false}, {"status", nil, false}, {"verdicts", nil, false},
	} {
		if got := relayedCommand(c.cmd, c.rest); got != c.want {
			t.Errorf("%s %v: %v", c.cmd, c.rest, got)
		}
	}
}
