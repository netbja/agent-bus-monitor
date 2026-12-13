package main

import (
	"bytes"
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/netbja/agent-bus-monitor/bus"
	"github.com/netbja/agent-bus-monitor/internal/bustest"
)

const viHead = "0123456789abcdef0123456789abcdef01234567"

// verdict-inconclusive §4: verdict … inconclusive records the entry, closes
// no gate, sends nothing on the challenge's ref, and tells master in a
// report of its own (a new thread).
func TestVerdictInconclusive(t *testing.T) {
	b, _ := bustest.Open(t)
	ctx := context.Background()
	const ref = "dn9vi0000001"
	if err := b.OpenChallenge(ctx, "reviewer-codex", ref, bus.FormatGateMeta("coder2", "vi-task", "review vi-task")); err != nil {
		t.Fatal(err)
	}
	if _, err := b.Cmd(ctx, "coder2", "reviewer-codex", bus.CmdChallenge, ref, "review vi-task"); err != nil {
		t.Fatal(err)
	}
	var out, errw bytes.Buffer
	msg := "bus-refused: the sandbox denied the disposable socket"
	if code := runVerdictInconclusive(ctx, b, "reviewer-codex", "coder2", "vi-task", ref, viHead, msg, &out, &errw); code != 0 {
		t.Fatalf("exit %d: %s", code, errw.String())
	}
	if !strings.Contains(out.String(), "inconclusive recorded on vi-task; the gate on reviewer-codex stays open (the review is still owed)") {
		t.Fatalf("out %q", out.String())
	}
	vs, err := b.Verdicts(ctx, "vi-task")
	if err != nil || len(vs) != 1 {
		t.Fatalf("ledger %+v %v", vs, err)
	}
	if v := vs[0]; v.Decision != bus.Inconclusive || v.Reviewer != "reviewer-codex" || v.Author != "coder2" || v.Ref != ref || v.Head != viHead || v.Message != msg {
		t.Fatalf("entry %+v", v)
	}
	// No gate closes.
	if m, err := b.OpenChallenges(ctx, "reviewer-codex"); err != nil || m[ref] == "" {
		t.Fatalf("the gate closed: %v %v", m, err)
	}
	// Nothing but the challenge carries its ref; master has a report of its own.
	evs, _, err := b.Recent(ctx, []string{"cmd", "report"}, 100)
	if err != nil {
		t.Fatal(err)
	}
	var report, notice *bus.Event
	for i, e := range evs {
		switch {
		case e.Kind == "cmd" && e.Ref == ref && e.Type != bus.CmdChallenge:
			t.Fatalf("a cmd on the challenge's thread: %+v", e)
		case e.Kind == "report" && e.Agent == "reviewer-codex":
			report = &evs[i]
		case e.Kind == "cmd" && e.Target == "master" && e.From == "reviewer-codex":
			notice = &evs[i]
		}
	}
	if report == nil || notice == nil {
		t.Fatalf("report %v, notice %v: %+v", report, notice, evs)
	}
	text := report.Message // the one-line preview; Full is the text as written
	if report.Full != "" {
		text = report.Full
	}
	first, _, _ := strings.Cut(text, "\n")
	if want := "vi-task: INCONCLUSIVE (challenge " + ref + ", head 01234567): " + msg; first != want {
		t.Fatalf("first line %q, want %q", first, want)
	}
	if !strings.Contains(text, "coder2's change") || report.To != "master" {
		t.Fatalf("report %+v", report)
	}
	if notice.Ref != report.ID || !strings.Contains(notice.Message, "INCONCLUSIVE") {
		t.Fatalf("notice %+v (report %s)", notice, report.ID)
	}
}

// --head is optional, as for a reject; the entry then names none and the
// report says so (codex on r1: the challenge's id stays in the line).
func TestVerdictInconclusiveNoHead(t *testing.T) {
	if h, err := verdictHeadFor("vi-task", bus.Inconclusive, "", func(string) (string, error) { t.Fatal("resolved"); return "", nil }); err != nil || h != "" {
		t.Fatalf("no --head: %q %v", h, err)
	}
	b, _ := bustest.Open(t)
	ctx := context.Background()
	var out, errw bytes.Buffer
	if code := runVerdictInconclusive(ctx, b, "foureyes", "coder", "vi-task", "dn9r1", "", "the approval of the test run is pending", &out, &errw); code != 0 {
		t.Fatalf("exit %d: %s", code, errw.String())
	}
	if vs, _ := b.Verdicts(ctx, "vi-task"); len(vs) != 1 || vs[0].Head != "" || vs[0].Ref != "dn9r1" || vs[0].Decision != bus.Inconclusive {
		t.Fatalf("ledger %+v", vs)
	}
	evs, _, _ := b.Recent(ctx, []string{"report"}, 10)
	if len(evs) != 1 || !strings.HasPrefix(evs[0].Message, "vi-task: INCONCLUSIVE (challenge dn9r1, no head): the approval of the test run is pending") {
		t.Fatalf("reports %+v", evs)
	}
}

// The report names what stands (codex on r1): the reviewer's latest
// conclusive verdict on the subject, or none, or that it could not be read;
// never an earlier verdict that does not exist.
func TestVerdictInconclusiveSaysWhatStands(t *testing.T) {
	h := strings.Repeat("ab", 20)
	cases := []struct {
		name  string
		prior []bus.Verdict
		read  error
		want  string
		not   string
	}{
		{"none", nil, nil, "foureyes has no earlier verdict on vi-task", "stands"},
		{"an inconclusive only", []bus.Verdict{{Decision: bus.Inconclusive, Message: "earlier refusal", Head: h}}, nil, "foureyes has no earlier verdict on vi-task", "stands"},
		{"an approve", []bus.Verdict{{Decision: "approve", Head: h, Message: "ok"}}, nil, "foureyes's approve at abababababab on vi-task stands", "no earlier"},
		{"a reject, then an inconclusive", []bus.Verdict{{Decision: "reject", Message: "a finding", Findings: []string{"logic"}}, {Decision: bus.Inconclusive, Message: "refused"}}, nil, "foureyes's reject on vi-task stands", "approve"},
		{"another reviewer's approve", []bus.Verdict{{Reviewer: "reviewer-codex", Decision: "approve", Head: h, Message: "ok"}}, nil, "foureyes has no earlier verdict on vi-task", "stands"},
		{"the ledger unread", nil, errors.New("broker down"), "whether an earlier verdict of foureyes's on vi-task stands could not be read (broker down)", "no earlier"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			b, _ := bustest.Open(t)
			ctx := context.Background()
			for _, v := range c.prior {
				v.Subject, v.Author = "vi-task", "coder"
				if v.Reviewer == "" {
					v.Reviewer = "foureyes"
				}
				if _, err := b.AppendVerdict(ctx, v); err != nil {
					t.Fatal(err)
				}
			}
			if c.read != nil {
				old := inconclusiveLedger
				inconclusiveLedger = func(context.Context, *bus.Bus, string) ([]bus.Verdict, error) { return nil, c.read }
				t.Cleanup(func() { inconclusiveLedger = old })
			}
			var out, errw bytes.Buffer
			if code := runVerdictInconclusive(ctx, b, "foureyes", "coder", "vi-task", "dn9r2", h, "bus-refused", &out, &errw); code != 0 {
				t.Fatalf("exit %d: %s", code, errw.String())
			}
			evs, _, _ := b.Recent(ctx, []string{"report"}, 10)
			if len(evs) != 1 {
				t.Fatalf("reports %+v", evs)
			}
			text := evs[0].Message
			if evs[0].Full != "" {
				text = evs[0].Full
			}
			if !strings.Contains(text, c.want) || strings.Contains(text, c.not) {
				t.Fatalf("report %q: want %q, not %q", text, c.want, c.not)
			}
		})
	}
}

// --ref is required (§4's command): without it master could not tell which
// review is owed. Nothing is recorded or sent.
func TestVerdictInconclusiveNeedsItsRef(t *testing.T) {
	b, _ := bustest.Open(t)
	ctx := context.Background()
	for _, ref := range []string{"", "  "} {
		var out, errw bytes.Buffer
		if code := runVerdictInconclusive(ctx, b, "foureyes", "coder", "vi-task", ref, viHead, "bus-refused", &out, &errw); code != 2 || !strings.Contains(errw.String(), "--ref <challenge id>") {
			t.Fatalf("%q: exit %d %q", ref, code, errw.String())
		}
	}
	if vs, _ := b.Verdicts(ctx, "vi-task"); len(vs) != 0 {
		t.Fatalf("ledger %+v", vs)
	}
	if evs, _, _ := b.Recent(ctx, []string{"report", "cmd"}, 10); len(evs) != 0 {
		t.Fatalf("sent %+v", evs)
	}
}

// The cause is required: an empty message records nothing and sends nothing.
func TestVerdictInconclusiveNeedsItsCause(t *testing.T) {
	b, _ := bustest.Open(t)
	ctx := context.Background()
	for _, msg := range []string{"", "   \n"} {
		var out, errw bytes.Buffer
		if code := runVerdictInconclusive(ctx, b, "foureyes", "coder", "vi-task", "r", viHead, msg, &out, &errw); code != 2 || !strings.Contains(errw.String(), "what could not run") {
			t.Fatalf("%q: exit %d %q", msg, code, errw.String())
		}
	}
	if vs, _ := b.Verdicts(ctx, "vi-task"); len(vs) != 0 {
		t.Fatalf("ledger %+v", vs)
	}
	if evs, _, _ := b.Recent(ctx, []string{"report", "cmd"}, 10); len(evs) != 0 {
		t.Fatalf("sent %+v", evs)
	}
}

// The production wiring: the built binary's verdict … inconclusive takes the
// value, runs this path (no gate closed, the INCONCLUSIVE report) and
// refuses an empty cause with exit 2.
func TestVerdictInconclusiveInMain(t *testing.T) {
	b, _ := dialMain(t)
	ctx := context.Background()
	manifest, err := filepath.Abs("../../roles.toml")
	if err != nil {
		t.Fatal(err)
	}
	bin := filepath.Join(t.TempDir(), "agentbus")
	if out, err := exec.Command("go", "build", "-o", bin, ".").CombinedOutput(); err != nil {
		t.Fatalf("build: %v %s", err, out)
	}
	const ref = "dn9vi0000003"
	if err := b.OpenChallenge(ctx, "foureyes", ref, bus.FormatGateMeta("coder", "vi-main", "review vi-main")); err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	run := func(args ...string) (int, string, string) {
		cmd := exec.Command(bin, append([]string{"-p", b.Project()}, args...)...)
		cmd.Env = []string{"PATH=/usr/bin:/bin", "HOME=" + dir, "XDG_CONFIG_HOME=" + dir, "AGENT_BUS_AGENT=foureyes",
			"ROLES_TOML=" + manifest, "REDIS_URL=" + os.Getenv("AGENTBUS_TEST_REDIS_URL")}
		var out, errw strings.Builder
		cmd.Stdout, cmd.Stderr = &out, &errw
		err := cmd.Run()
		code := 0
		if ee, ok := err.(*exec.ExitError); ok {
			code = ee.ExitCode()
		} else if err != nil {
			t.Fatal(err)
		}
		return code, out.String(), errw.String()
	}
	if code, _, errw := run("verdict", "--subject", "vi-main", "--ref", ref, "coder", "inconclusive"); code != 2 || !strings.Contains(errw, "what could not run") {
		t.Fatalf("no cause: %d %q", code, errw)
	}
	if code, _, errw := run("verdict", "--subject", "vi-main", "coder", "inconclusive", "bus-refused"); code != 2 || !strings.Contains(errw, "--ref <challenge id>") {
		t.Fatalf("no --ref: %d %q", code, errw)
	}
	code, out, errw := run("verdict", "--subject", "vi-main", "--ref", ref, "coder", "inconclusive", "bus-refused:", "the", "socket")
	if code != 0 || !strings.Contains(out, "the gate on foureyes stays open") {
		t.Fatalf("exit %d: %q %q", code, out, errw)
	}
	if vs, _ := b.Verdicts(ctx, "vi-main"); len(vs) != 1 || vs[0].Decision != bus.Inconclusive || vs[0].Message != "bus-refused: the socket" {
		t.Fatalf("ledger %+v", vs)
	}
	if m, _ := b.OpenChallenges(ctx, "foureyes"); m[ref] == "" {
		t.Fatal("the gate closed")
	}
}
