package main

import (
	"bytes"
	"context"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/netbja/agent-bus-monitor/bus"
	"github.com/netbja/agent-bus-monitor/internal/bustest"
	"github.com/netbja/agent-bus-monitor/review"
)

// writesVerdict: src names a write of the ledger, called or handed on as a
// value: bus.AppendVerdict, an outbox entry (SendOutbox, whatever its verb), or
// the entry the relay reads as a verdict.
func writesVerdict(src []byte) bool {
	return regexp.MustCompile(`\.(AppendVerdict|SendOutbox)\b|return "verdict", `).Match(src)
}

func TestWritesVerdictSeesEveryWay(t *testing.T) {
	for src, want := range map[string]bool{
		"_, err := b.AppendVerdict(ctx, v)":                true,
		"write := b.AppendVerdict":                         true,
		"return save(ctx, b.AppendVerdict, v)":             true,
		`id, err := b.SendOutbox(ctx, role, "verdict", a)`: true,
		"send := b.SendOutbox":                             true,
		`return "verdict", args, true, nil`:                true,
		`vs, err := b.Verdicts(ctx, subject)`:              false,
		`case "verdict":`:                                  false,
	} {
		if got := writesVerdict([]byte(src)); got != want {
			t.Errorf("writesVerdict(%q) = %v, want %v", src, got, want)
		}
	}
}

// What decides whose approval the ledger holds, and of what, is declared in a
// class risky file: moved to a normal one, one approval could change it.
func TestWhatAnApprovalSaysIsRisky(t *testing.T) {
	files, err := filepath.Glob("*.go")
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{
		"runVerdict", "runVerdictInconclusive", "relayedEntry", // the ways to the ledger
		"resolveSubject", "verdictHeadFor", "resolveVerdictHead", // what it approves
		"verdictAuthorCheck", "verdictProviders", // whose work
		"senderIdentity", "bindRulesCaller", "holderSelf", "termHoldsSelf", "identTerms", // who says it
	} {
		decl, in := regexp.MustCompile(`(?m)^(func|var) `+name+`\b`), ""
		for _, f := range files {
			if src, err := os.ReadFile(f); err != nil {
				t.Fatal(err)
			} else if decl.Match(src) {
				in = f
			}
		}
		if in == "" {
			t.Errorf("%s is declared nowhere: name what replaced it here", name)
		} else if c := review.Classify([]string{"cmd/agentbus/" + in}, true, review.NeverSmall); c != review.Risky {
			t.Errorf("%s is in %s, class %s: move it to a file of review.NeverSmall", name, in, c)
		}
	}
}

// goFiles is the module's Go source, its tests left out, by path from its root.
func goFiles(t *testing.T) map[string][]byte {
	t.Helper()
	root, out := filepath.Join("..", ".."), map[string][]byte{}
	err := filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			if n := d.Name(); p != root && (strings.HasPrefix(n, ".") || n == "testdata" || n == "node_modules") {
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(p, ".go") || strings.HasSuffix(p, "_test.go") {
			return nil
		}
		rel, err := filepath.Rel(root, p)
		if err != nil {
			return err
		}
		out[filepath.ToSlash(rel)], err = os.ReadFile(p)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return out
}

// A file of the module that puts a verdict in the ledger, itself or through
// the relay's outbox, is class risky: one approval never changes how
// approvals are recorded.
func TestLedgerWritersAreRisky(t *testing.T) {
	found := map[string]bool{}
	for f, src := range goFiles(t) {
		if !writesVerdict(src) {
			continue
		}
		found[f] = true
		if c := review.Classify([]string{f}, true, review.NeverSmall); c != review.Risky {
			t.Errorf("%s writes a verdict and is class %s: add it to review.NeverSmall", f, c)
		}
	}
	for _, f := range []string{"cmd/agentbus/verdictcmd.go", "cmd/agentbus/verdictinconclusive.go", "cmd/agentbus/relayed.go", "mission/conductor.go"} {
		if !found[f] {
			t.Errorf("%s is not seen to write a verdict: this test no longer finds the writers", f)
		}
	}
}

// bus.EndSwap ends an intent whoever holds it: a command ends its own
// (EndOwnSwap).
func TestNoCommandEndsAnothersIntent(t *testing.T) {
	for f, src := range goFiles(t) {
		if regexp.MustCompile(`\.EndSwap\b`).Match(src) {
			t.Errorf("%s ends a swap intent it may not hold: use EndOwnSwap, with a nonce", f)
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

// A verdict is recorded under the subject typed: "pr-x" (docs' own review of
// x's pull request) is neither x nor pull request x. Both ways to the ledger.
func TestVerdictSubjectIsTheOneTyped(t *testing.T) {
	b, _ := bustest.Open(t)
	ctx := context.Background()
	dir, head := gitRepo(t)
	t.Chdir(dir)
	for _, subject := range []string{"pr-vc-x", "pr-7", "vc-x"} {
		args := []string{"--subject", subject, "--head", head, "coder", "approve", "read it"}
		if code, _, errw := verdictBy(t, b, map[string]string{"AGENT_BUS_AGENT": "foureyes"}, args...); code != 0 {
			t.Fatalf("%s: exit %d %q", subject, code, errw)
		}
		if _, entry, _, err := relayedEntry("foureyes", "verdict", args); err != nil || entry["subject"] != subject {
			t.Errorf("relayed %s: subject %q, %v", subject, entry["subject"], err)
		}
	}
	for subject, want := range map[string]int{"pr-vc-x": 1, "pr-7": 1, "vc-x": 1, "7": 0, "pr:7": 0, "pr:vc-x": 0} {
		if vs, err := b.Verdicts(ctx, subject); err != nil || len(vs) != want {
			t.Errorf("%s holds %d entries (%v), want %d", subject, len(vs), err, want)
		}
	}
}

// An inconclusive keeps the head it names, and its ref.
func TestRunVerdictInconclusiveKeepsItsHead(t *testing.T) {
	b, _ := bustest.Open(t)
	const ref = "dnvc00000003"
	dir, head := gitRepo(t)
	t.Chdir(dir)
	code, _, errw := verdictBy(t, b, map[string]string{"AGENT_BUS_AGENT": "foureyes"},
		"--subject", "vc-inc", "--ref", ref, "--head", head, "coder", "inconclusive", "bus-refused")
	if code != 0 {
		t.Fatalf("exit %d %q", code, errw)
	}
	if vs, err := b.Verdicts(context.Background(), "vc-inc"); err != nil || len(vs) != 1 || vs[0].Head != head || vs[0].Ref != ref || vs[0].Decision != bus.Inconclusive {
		t.Errorf("ledger %+v %v", vs, err)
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
