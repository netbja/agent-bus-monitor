package main

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/netbja/agent-bus-monitor/bus"
	"github.com/netbja/agent-bus-monitor/internal/bustest"
)

// retro-signals-fix (2): a verdict that names an open challenge with --ref
// must name that challenge's challenger as its author. reviewer-codex's
// acl-sync-1 rejects named coder while coder2 had opened the challenge, so
// the ledger said coder's and the notice went to coder.
func TestVerdictAuthorIsTheChallenger(t *testing.T) {
	b, _ := bustest.Open(t)
	ctx := context.Background()
	const ref, cond, mref = "dnva00000001", "dnva00000002", "dnva00000003"
	if err := b.OpenChallenge(ctx, "reviewer-codex", ref, bus.FormatGateMeta("coder2", "acl-sync-1", "review")); err != nil {
		t.Fatal(err)
	}
	if err := b.OpenChallenge(ctx, "reviewer-codex", cond, bus.FormatGateMeta(bus.ConductorAgent, "mission-x", "review")); err != nil {
		t.Fatal(err)
	}
	if err := b.OpenChallenge(ctx, "reviewer-codex", mref, bus.FormatGateMeta("master", "spec-x", "review architect's spec")); err != nil {
		t.Fatal(err)
	}
	err := verdictAuthorCheck(ctx, b, "reviewer-codex", "coder", ref)
	if err == nil || !strings.Contains(err.Error(), "challenge "+ref+" was opened by coder2, not coder") || !strings.Contains(err.Error(), "nothing recorded") {
		t.Errorf("wrong author: %v", err)
	}
	for _, c := range []struct{ author, ref string }{
		{"coder2", ref},     // the challenger
		{"coder", ""},       // no ref: a cmd-requested review
		{"coder", "1-1"},    // not open (closed, or another's): the gate notice says so
		{"coder", cond},     // the conductor's: its author is the change's owner
		{"architect", mref}, // master's, on another agent's behalf
	} {
		if err := verdictAuthorCheck(ctx, b, "reviewer-codex", c.author, c.ref); err != nil {
			t.Errorf("%+v: %v", c, err)
		}
	}
	// A failed read refuses: an author is never assumed right.
	cctx, cancel := context.WithCancel(ctx)
	cancel()
	// The reviewer's own name as the author (a self-verdict on coder2's
	// challenge) is refused too.
	if err := verdictAuthorCheck(ctx, b, "reviewer-codex", "reviewer-codex", ref); err == nil {
		t.Error("a self-verdict on another's challenge passed")
	}
	if err := verdictAuthorCheck(cctx, b, "reviewer-codex", "coder2", ref); err == nil || !strings.Contains(err.Error(), "cannot be checked") {
		t.Errorf("failed read: %v", err)
	}
	// No ref reads nothing: a cmd-requested review is recorded even then.
	if err := verdictAuthorCheck(cctx, b, "reviewer-codex", "coder", ""); err != nil {
		t.Errorf("no ref read the broker: %v", err)
	}
}

// The built binary's verdict runs the check before it writes: a wrong
// author leaves no ledger entry and no notice; the challenger's is recorded.
func TestVerdictCommandRefusesAnotherChallengersRef(t *testing.T) {
	b, _ := bustest.Open(t)
	ctx := context.Background()
	const ref = "dnva00000009"
	if err := b.OpenChallenge(ctx, "reviewer-codex", ref, bus.FormatGateMeta("coder2", "va-task", "review va-task")); err != nil {
		t.Fatal(err)
	}
	bin := filepath.Join(t.TempDir(), "agentbus")
	if out, err := runOut("go", "build", "-o", bin, "."); err != nil {
		t.Fatalf("build: %v %s", err, out)
	}
	head, err := runOut("git", "rev-parse", "HEAD")
	if err != nil {
		t.Fatalf("head: %v %s", err, head)
	}
	dir := t.TempDir()
	verdict := func(author string) (string, error) {
		cmd := exec.Command(bin, "-p", b.Project(), "verdict", "--subject", "va-task", "--ref", ref, "--head", strings.TrimSpace(string(head)), author, "approve", "read it")
		cmd.Env = []string{"PATH=/usr/bin:/bin", "HOME=" + dir, "XDG_CONFIG_HOME=" + dir, "AGENT_BUS_AGENT=reviewer-codex", "REDIS_URL=" + os.Getenv("REDIS_URL")}
		out, err := cmd.CombinedOutput()
		return string(out), err
	}
	out, err := verdict("coder")
	if err == nil || !strings.Contains(out, "opened by coder2, not coder") {
		t.Fatalf("wrong author accepted: %v %s", err, out)
	}
	if vs, err := b.Verdicts(ctx, "va-task"); err != nil || len(vs) != 0 {
		t.Fatalf("ledger after the refusal: %+v %v", vs, err)
	}
	if out, err := verdict("coder2"); err != nil {
		t.Fatalf("the challenger's verdict: %v %s", err, out)
	}
	if vs, err := b.Verdicts(ctx, "va-task"); err != nil || len(vs) != 1 || vs[0].Author != "coder2" {
		t.Fatalf("ledger: %+v %v", vs, err)
	}
}
