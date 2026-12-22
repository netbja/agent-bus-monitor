package main

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/netbja/agent-bus-monitor/bus"
	"github.com/netbja/agent-bus-monitor/internal/bustest"
	"github.com/netbja/agent-bus-monitor/review"
)

// A file of this package that puts a verdict in the ledger, itself or through
// the relay's outbox, is class risky: one approval never changes how
// approvals are recorded.
func TestLedgerWritersAreRisky(t *testing.T) {
	files, err := filepath.Glob("*.go")
	if err != nil {
		t.Fatal(err)
	}
	writes := regexp.MustCompile(`\.AppendVerdict\(|return "verdict", `)
	found := map[string]bool{}
	for _, f := range files {
		if strings.HasSuffix(f, "_test.go") {
			continue
		}
		src, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		if !writes.Match(src) {
			continue
		}
		found[f] = true
		if c := review.Classify([]string{"cmd/agentbus/" + f}, true, review.NeverSmall); c != review.Risky {
			t.Errorf("%s writes a verdict and is class %s: add it to review.NeverSmall", f, c)
		}
	}
	for _, f := range []string{"verdictcmd.go", "verdictinconclusive.go", "relayed.go"} {
		if !found[f] {
			t.Errorf("%s is not seen to write a verdict: this test no longer finds the writers", f)
		}
	}
}

// verdictBy runs the command as env's caller.
func verdictBy(t *testing.T, b *bus.Bus, env map[string]string, args ...string) (code int, out, errw string) {
	t.Helper()
	home := t.TempDir()
	getenv := func(k string) string {
		if k == "HOME" || k == "XDG_CONFIG_HOME" {
			return home
		}
		return env[k]
	}
	var o, e bytes.Buffer
	code = runVerdict(context.Background(), b, getenv, args, &o, &e)
	return code, o.String(), e.String()
}

// What a verdict records and does: the entry, with both providers from the
// agents' snapshots, the notice to the author on the challenge's thread, and
// the gate it answers closed.
func TestRunVerdictRecords(t *testing.T) {
	b, _ := bustest.Open(t)
	ctx := context.Background()
	for agent, provider := range map[string]string{"coder": "anthropic", "foureyes": "openai"} {
		if _, err := b.Status(ctx, agent, "idle", "x", bus.AgentIdent{Client: "codex", Provider: provider}); err != nil {
			t.Fatal(err)
		}
	}
	const ref = "dnvc00000001"
	if err := b.OpenChallenge(ctx, "foureyes", ref, bus.FormatGateMeta("coder", "vc-task", "review vc-task")); err != nil {
		t.Fatal(err)
	}
	env := map[string]string{"AGENT_BUS_AGENT": "foureyes"}
	code, out, errw := verdictBy(t, b, env, "--subject", "vc-task", "--ref", ref, "--finding", "logic", "coder", "reject", "a", "caller", "missed")
	if code != 0 || out != "verdict recorded: reject vc-task on coder\n" || !strings.Contains(errw, "closed gate(s) on foureyes: "+ref) {
		t.Fatalf("exit %d, out %q, errw %q", code, out, errw)
	}
	vs, err := b.Verdicts(ctx, "vc-task")
	if err != nil || len(vs) != 1 {
		t.Fatalf("ledger %+v %v", vs, err)
	}
	if v := vs[0]; v.Reviewer != "foureyes" || v.Author != "coder" || v.Decision != "reject" || v.Message != "a caller missed" || v.Ref != ref ||
		v.AuthorProvider != "anthropic" || v.ReviewerProvider != "openai" || len(v.Findings) != 1 {
		t.Errorf("entry %+v", v)
	}
	es, err := b.Thread(ctx, ref)
	if err != nil || len(es) != 1 || es[0].From != "foureyes" || es[0].Target != "coder" || es[0].Type != bus.CmdVerdict || es[0].Message != "reject: a caller missed" {
		t.Errorf("notice %+v %v", es, err)
	}
	if open, _ := b.OpenChallenges(ctx, "foureyes"); len(open) != 0 {
		t.Errorf("gate still open: %v", open)
	}

	// With no agent the person's identity is the reviewer.
	if code, _, errw := verdictBy(t, b, map[string]string{"AGENT_BUS_HUMAN": "charlie"}, "--pr", "7", "--finding", "logic", "coder", "reject"); code != 0 {
		t.Fatalf("a person's: %d %q", code, errw)
	}
	if vs, _ := b.Verdicts(ctx, "pr:7"); len(vs) != 1 || vs[0].Reviewer != "charlie" {
		t.Errorf("a person's entry %+v", vs)
	}
}

// A command line it refuses exits 1, says why, and leaves no entry, no notice
// and the gate open.
func TestRunVerdictRefusals(t *testing.T) {
	b, _ := bustest.Open(t)
	ctx := context.Background()
	const ref = "dnvc00000002"
	if err := b.OpenChallenge(ctx, "foureyes", ref, bus.FormatGateMeta("coder2", "vc-no", "review vc-no")); err != nil {
		t.Fatal(err)
	}
	for name, c := range map[string]struct {
		args []string
		says string
	}{
		"no subject":     {[]string{"--ref", ref, "coder2", "approve"}, "a subject is required"},
		"two subjects":   {[]string{"--pr", "1", "--subject", "vc-no", "coder2", "approve"}, "only one of --pr or --subject"},
		"no decision":    {[]string{"--subject", "vc-no", "coder2"}, "usage: verdict"},
		"a word for one": {[]string{"--subject", "vc-no", "coder2", "maybe"}, "approve, reject or inconclusive"},
		"no finding":     {[]string{"--subject", "vc-no", "--ref", ref, "coder2", "reject", "no"}, bus.FindingsUsage()},
		"no head":        {[]string{"--subject", "vc-no", "--ref", ref, "coder2", "approve", "ok"}, "an approval names the head it read"},
		"another author": {[]string{"--subject", "vc-no", "--ref", ref, "--finding", "logic", "coder", "reject", "no"}, "opened by coder2, not coder"},
		"its own work":   {[]string{"--subject", "vc-no", "--ref", ref, "--finding", "logic", "foureyes", "reject", "no"}, "opened by coder2, not foureyes"},
		"too long": {[]string{"--subject", "vc-no", "--ref", ref, "--finding", "logic", "coder2", "reject",
			strings.Repeat("x", bus.CmdMaxRunes)}, "(not published)"},
	} {
		code, out, errw := verdictBy(t, b, map[string]string{"AGENT_BUS_AGENT": "foureyes"}, c.args...)
		if code != 1 || out != "" || !strings.HasPrefix(errw, "error: ") || !strings.Contains(errw, c.says) {
			t.Errorf("%s: exit %d, out %q, errw %q", name, code, out, errw)
		}
	}
	if vs, err := b.Verdicts(ctx, "vc-no"); err != nil || len(vs) != 0 {
		t.Errorf("recorded: %+v %v", vs, err)
	}
	if es, err := b.Thread(ctx, ref); err != nil || len(es) != 0 {
		t.Errorf("sent: %+v %v", es, err)
	}
	if open, _ := b.OpenChallenges(ctx, "foureyes"); open[ref] == "" {
		t.Error("the gate closed")
	}
}
