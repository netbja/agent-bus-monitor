package main

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/netbja/agent-bus-monitor/bus"
	"github.com/netbja/agent-bus-monitor/internal/bustest"
)

// code-intel-suggest §4.1 (reject-finding): --finding on a reject, both CLI
// paths.

func TestVerdictFindingsFlag(t *testing.T) {
	for _, c := range []struct {
		name     string
		argv     []string
		decision string
		want     []string
		rest     []string
		why      string
	}{
		{"reject, two kinds and a duplicate", []string{"coder", "reject", "--finding", "logic,missed-reference,logic", "no"}, "reject", []string{"missed-reference", "logic"}, []string{"coder", "reject", "no"}, ""},
		{"reject, none", []string{"coder", "reject", "no"}, "reject", nil, nil, bus.FindingsUsage()},
		{"reject, empty", []string{"coder", "reject", "--finding", "", "no"}, "reject", nil, nil, bus.FindingsUsage()},
		{"reject, the flag last with no value", []string{"coder", "reject", "--finding"}, "reject", nil, nil, bus.FindingsUsage()},
		{"reject, unknown", []string{"coder", "reject", "--finding", "typo"}, "reject", nil, nil, bus.FindingsUsage()},
		{"reject, a flag as the value", []string{"coder", "reject", "--finding", "--ref", "x"}, "reject", nil, nil, bus.FindingsUsage()},
		{"approve with it", []string{"coder", "approve", "--finding", "logic"}, "approve", nil, nil, "--finding is for a reject only"},
		{"approve with it empty", []string{"coder", "approve", "--finding", ""}, "approve", nil, nil, "--finding is for a reject only"},
		{"inconclusive with it", []string{"coder", "inconclusive", "--finding", "logic", "cause"}, bus.Inconclusive, nil, nil, "--finding is for a reject only"},
		{"approve without it", []string{"coder", "approve", "ok"}, "approve", nil, []string{"coder", "approve", "ok"}, ""},
	} {
		rest, raw, present := extractFinding(c.argv)
		got, err := findingsFor(c.decision, raw, present)
		if c.why != "" {
			if err == nil || !strings.Contains(err.Error(), c.why) {
				t.Errorf("%s: %q, %v; want %q", c.name, got, err, c.why)
			}
			continue
		}
		if err != nil || !reflect.DeepEqual(got, c.want) || !reflect.DeepEqual(rest, c.rest) {
			t.Errorf("%s: %q %q, %v; want %q %q", c.name, got, rest, err, c.want, c.rest)
		}
	}
}

// The direct path: a refused reject writes nothing (no ledger entry, no cmd,
// no gate closed); a reject with findings stores them.
func TestVerdictCommandFindings(t *testing.T) {
	b, _ := bustest.Open(t)
	ctx := context.Background()
	bin := filepath.Join(t.TempDir(), "agentbus")
	if out, err := runOut("go", "build", "-o", bin, "."); err != nil {
		t.Fatalf("build: %v %s", err, out)
	}
	home := t.TempDir()
	run := func(args ...string) (string, error) {
		cmd := exec.Command(bin, append([]string{"-p", b.Project()}, args...)...)
		cmd.Dir = home
		cmd.Env = []string{"PATH=/usr/bin:/bin", "HOME=" + home, "XDG_CONFIG_HOME=" + home, "REDIS_URL=" + os.Getenv("REDIS_URL"), "AGENT_BUS_AGENT=foureyes"}
		out, err := cmd.CombinedOutput()
		return string(out), err
	}
	ref, err := b.Cmd(ctx, "coder", "foureyes", bus.CmdChallenge, "", "review s1")
	if err != nil {
		t.Fatal(err)
	}
	if err := b.OpenChallenge(ctx, "foureyes", ref, bus.FormatGateMeta("coder", "s1", "review s1")); err != nil {
		t.Fatal(err)
	}
	cmds := func() int {
		es, err := b.Thread(ctx, ref)
		if err != nil {
			t.Fatal(err)
		}
		return len(es)
	}
	before := cmds()
	for _, argv := range [][]string{
		{"verdict", "--subject", "s1", "--ref", ref, "coder", "reject", "no"},
		{"verdict", "--subject", "s1", "--ref", ref, "--finding", "typo", "coder", "reject", "no"},
		{"verdict", "--subject", "s1", "--ref", ref, "--finding", "", "coder", "reject", "no"},
		{"verdict", "--subject", "s1", "--ref", ref, "--finding", "logic", "--head", strings.Repeat("a", 40), "coder", "approve", "ok"},
	} {
		out, err := run(argv...)
		if err == nil || (!strings.Contains(out, bus.FindingsUsage()) && !strings.Contains(out, "--finding is for a reject only")) {
			t.Errorf("%q: %v %s", argv, err, out)
		}
	}
	if vs, _ := b.Verdicts(ctx, "s1"); len(vs) != 0 {
		t.Fatalf("a refused verdict was recorded: %+v", vs)
	}
	if n := cmds(); n != before {
		t.Errorf("a refused verdict sent a cmd: %d, was %d", n, before)
	}
	if open, _ := b.OpenChallenges(ctx, "foureyes"); len(open) != 1 {
		t.Errorf("a refused verdict closed the gate: %v", open)
	}
	if out, err := run("verdict", "--subject", "s1", "--ref", ref, "--finding", "style,missed-reference", "coder", "reject", "a caller missed"); err != nil {
		t.Fatalf("a reject with findings: %v %s", err, out)
	}
	vs, _ := b.Verdicts(ctx, "s1")
	if len(vs) != 1 || vs[0].Decision != "reject" || vs[0].Message != "a caller missed" || !reflect.DeepEqual(vs[0].Findings, []string{"missed-reference", "style"}) {
		t.Fatalf("the reject: %+v", vs)
	}
}

// The relayed path: the outbox entry carries findings as a JSON array; a
// refusal is the CLI's, before anything is sent.
func TestRelayedVerdictFindings(t *testing.T) {
	verb, args, _, err := relayedEntry("reviewer-codex", "verdict", []string{"--subject", "s1", "--ref", "r1", "--finding", "logic,compile/type", "coder", "reject", "no"})
	if err != nil || verb != "verdict" || args["findings"] != `["compile/type","logic"]` || args["message"] != "no" {
		t.Fatalf("entry %q %v %v", verb, args, err)
	}
	headOut, err := runOut("git", "rev-parse", "HEAD")
	if err != nil {
		t.Fatalf("head: %v %s", err, headOut)
	}
	if _, args, _, err := relayedEntry("reviewer-codex", "verdict", []string{"--subject", "s1", "--ref", "r1", "--head", strings.TrimSpace(string(headOut)), "coder", "approve"}); err != nil {
		t.Fatal(err)
	} else if _, ok := args["findings"]; ok {
		t.Errorf("an approve's entry carries findings: %v", args)
	}
	old := relayWait
	relayWait = 5 * time.Second
	t.Cleanup(func() { relayWait = old })
	b, ref := relayedWorld(t, true)
	ctx := context.Background()
	for _, argv := range [][]string{
		{"--subject", "s1", "--ref", ref, "coder", "reject", "no"},
		{"--subject", "s1", "--ref", ref, "--finding", "nope", "coder", "reject", "no"},
		{"--subject", "s1", "--ref", ref, "--finding", "logic", "coder", "inconclusive", "the socket"},
	} {
		code, out, errw := runRelayedT(t, b, "reviewer-codex", "verdict", argv...)
		if code != 2 || out != "" || (!strings.Contains(errw, bus.FindingsUsage()) && !strings.Contains(errw, "--finding is for a reject only")) {
			t.Errorf("%q: %d %q %q", argv, code, out, errw)
		}
	}
	if es, _, _ := b.OutboxAfter(ctx, "reviewer-codex", "0-0", 10); len(es) != 0 {
		t.Fatalf("a refused verdict reached the outbox: %+v", es)
	}
	code, out, errw := runRelayedT(t, b, "reviewer-codex", "verdict", "--subject", "s1", "--ref", ref, "--finding", "test-failure", "coder", "reject", "red")
	if code != 0 || !strings.Contains(out, "verdict recorded: reject s1 on coder") {
		t.Fatalf("applied: %d %q %q", code, out, errw)
	}
	if vs, _ := b.Verdicts(ctx, "s1"); len(vs) != 1 || !reflect.DeepEqual(vs[0].Findings, []string{"test-failure"}) {
		t.Fatalf("ledger %+v", vs)
	}
}
