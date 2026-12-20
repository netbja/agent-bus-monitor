package main

import (
	"strings"
	"testing"

	"github.com/netbja/agent-bus-monitor/bus"
)

// claude-bp-guardrails-plan §3.2, §3.3: under review.depth = paths deliver
// needs the approvals of the change's class (review.Needed), the class
// computed from the merge-base diff it delivers and the base's guardrail
// list: docs-only and normal one, risky two with foureyes; any read that
// fails is risky. delivery.single_approval's small rule is ignored.

var depthPaths = smallPolicy{Mode: "off", MaxLines: 150, MaxFiles: 5, SameProvider: "off", Depth: "paths"}

func depthWorld(t *testing.T, p smallPolicy, diff string, vs ...bus.Verdict) *deliverWorld {
	t.Helper()
	w := singleWorld(t, p, vs...)
	setDiff(w, diff)
	return w
}

func TestDeliverDepthByPaths(t *testing.T) {
	codex := verdict("reviewer-codex", "approve", dlvH, 1)
	four := verdict("foureyes", "approve", dlvH, 2)
	sec := verdict("security", "approve", dlvH, 3)
	for _, c := range []struct {
		name string
		diff string
		vs   []bus.Verdict
		want string // "" delivered, else the refusal's words
	}{
		{"normal, one approval", codeChange, []bus.Verdict{codex}, ""},
		{"docs-only, one approval", docsChange, []bus.Verdict{codex}, ""},
		{"risky, foureyes and another", "1\t0\tbus/stream.go\x00", []bus.Verdict{codex, four}, ""},
		{"risky, one approval", "1\t0\tbus/stream.go\x00", []bus.Verdict{four}, "risky needs 2 approvals, one of them foureyes, it has 1 (foureyes)"},
		{"risky, two without foureyes", "1\t0\tbus/stream.go\x00", []bus.Verdict{codex, sec}, "risky needs 2 approvals, one of them foureyes, it has 2"},
		{"risky, the rule's own file", "1\t0\treview/needed.go\x00", []bus.Verdict{codex}, "risky needs 2 approvals"},
		{"risky, REVIEW.md alone", "1\t0\tREVIEW.md\x00", []bus.Verdict{codex}, "risky needs 2 approvals"},
		{"risky, docs and a guardrail path", "1\t0\tdocs/a.md\x001\t0\t.claude/settings.json\x00", []bus.Verdict{codex}, "risky needs 2 approvals"},
		{"risky, a row not read", "x\x00", []bus.Verdict{codex}, "risky needs 2 approvals, one of them foureyes, it has 1 (reviewer-codex) (a row of the diff cannot be read)"},
	} {
		t.Run(c.name, func(t *testing.T) {
			w := depthWorld(t, depthPaths, c.diff, c.vs...)
			code, _, errw := w.run("master", "coder/x")
			switch {
			case c.want == "" && (code != 0 || !w.r.did("git push")):
				t.Fatalf("exit %d, pushed %v: %s", code, w.r.did("git push"), errw)
			case c.want == "" && (strings.Contains(w.r.body, "single approval") || strings.Contains(w.r.body, "delivered with one approval") || len(w.traces) != 0):
				t.Fatalf("a delivery with the needed approvals traced as an exception: body %q traces %q", w.r.body, w.traces)
			case c.want != "" && (code != 3 || w.r.did("git push") || !strings.Contains(errw, c.want)):
				t.Fatalf("exit %d, pushed %v, stderr %q; want %q", code, w.r.did("git push"), errw, c.want)
			}
		})
	}
}

// One approval is not enough while another reviewer's latest verdict is a
// reject (single-approval §4.3, claude-bp-4 F1): a reject on H or on an
// earlier head, then another's approve on H, is refused; the rejecter's own
// approve on H lifts it.
func TestDeliverDepthRefusedWhileARejectStands(t *testing.T) {
	for _, c := range []struct {
		name string
		vs   []bus.Verdict
		want string
	}{
		{"reject then approve on H", []bus.Verdict{verdict("reviewer-codex", "reject", dlvH, 1), verdict("foureyes", "approve", dlvH, 2)},
			"normal needs 1 approval while no reject stands: reviewer-codex's latest verdict is a reject"},
		{"reject on an earlier head", []bus.Verdict{verdict("reviewer-codex", "reject", dlvH0, 1), verdict("foureyes", "approve", dlvH, 2)},
			"reviewer-codex's latest verdict is a reject"},
		{"the rejecter approves H", []bus.Verdict{verdict("reviewer-codex", "reject", dlvH0, 1), verdict("reviewer-codex", "approve", dlvH, 2)}, ""},
	} {
		t.Run(c.name, func(t *testing.T) {
			w := depthWorld(t, depthPaths, codeChange, c.vs...)
			code, _, errw := w.run("master", "coder/x")
			switch {
			case c.want == "" && (code != 0 || !w.r.did("git push")):
				t.Fatalf("exit %d, pushed %v: %s", code, w.r.did("git push"), errw)
			case c.want != "" && (code != 3 || w.r.did("git push") || !strings.Contains(errw, c.want)):
				t.Fatalf("exit %d, pushed %v, stderr %q; want %q", code, w.r.did("git push"), errw, c.want)
			}
		})
	}
}

// Every read the class needs that fails gives risky (§3.2, fail-closed):
// the merge-base, the diff, the base's guardrail list.
func TestDeliverDepthReadFailuresAreRisky(t *testing.T) {
	codex := verdict("reviewer-codex", "approve", dlvH, 1)
	four := verdict("foureyes", "approve", dlvH, 2)
	lsTree := "git ls-tree refs/remotes/origin/main -- .agentbus/guardrails"
	for _, c := range []struct {
		name string
		set  func(w *deliverWorld)
		why  string
	}{
		{"the merge-base", func(w *deliverWorld) {
			w.r.cmds["git merge-base refs/remotes/origin/main "+dlvH] = dlvOut{err: errExit1}
		}, "no merge-base"},
		{"the diff", func(w *deliverWorld) {
			w.r.cmds["git diff --no-renames --numstat -z "+dlvMB+" "+dlvH] = dlvOut{err: errExit1}
		}, "the diff against the merge-base could not be read"},
		{"the guardrail list", func(w *deliverWorld) { w.r.cmds[lsTree] = dlvOut{err: errExit1} }, "the guardrail list could not be read"},
	} {
		t.Run(c.name, func(t *testing.T) {
			w := depthWorld(t, depthPaths, codeChange, codex)
			c.set(w)
			code, _, errw := w.run("master", "coder/x")
			if code != 3 || w.r.did("git push") || !strings.Contains(errw, "risky needs 2 approvals") || !strings.Contains(errw, c.why) {
				t.Fatalf("exit %d, pushed %v, stderr %q; want risky (%s)", code, w.r.did("git push"), errw, c.why)
			}
			// foureyes and another are enough for risky: it delivers
			w = depthWorld(t, depthPaths, codeChange, codex, four)
			c.set(w)
			if code, _, errw := w.run("master", "coder/x"); code != 0 {
				t.Fatalf("risky with foureyes and another: exit %d: %s", code, errw)
			}
		})
	}
}

// Settings that cannot be read apply the strictest class: foureyes and
// another deliver, one approval is refused (exit 1, as before).
func TestDeliverDepthSettingsUnreadable(t *testing.T) {
	w := depthWorld(t, depthPaths, codeChange, verdict("reviewer-codex", "approve", dlvH, 1), verdict("foureyes", "approve", dlvH, 2))
	w.deps.Policy = func() (smallPolicy, error) { return smallPolicy{}, errExit1 }
	if code, _, errw := w.run("master", "coder/x"); code != 0 {
		t.Fatalf("two approvals with foureyes, settings unreadable: exit %d: %s", code, errw)
	}
	w = depthWorld(t, depthPaths, codeChange, verdict("reviewer-codex", "approve", dlvH, 1))
	w.deps.Policy = func() (smallPolicy, error) { return smallPolicy{}, errExit1 }
	if code, _, errw := w.run("master", "coder/x"); code != 1 || w.r.did("git push") || !strings.Contains(errw, "risky needs 2 approvals") {
		t.Fatalf("one approval, settings unreadable: exit %d: %q", code, errw)
	}
}

// Under paths the single-approval small rule is ignored: a small normal
// change delivers on its class, never traced as a single approval, and a
// small risky change with one approval is refused.
func TestDeliverDepthIgnoresSingleApproval(t *testing.T) {
	p := depthPaths
	p.Mode = "small"
	w := depthWorld(t, p, "1\t0\tdocs/x.go\x00", verdict("reviewer-codex", "approve", dlvH, 1))
	if code, _, errw := w.run("master", "coder/x"); code != 0 || strings.Contains(w.r.body, "single approval") || len(w.traces) != 0 {
		t.Fatalf("a small normal change under paths: exit %d: %s; body %q traces %q", code, errw, w.r.body, w.traces)
	}
	w = depthWorld(t, p, "1\t0\tsetup/x.go\x00", verdict("reviewer-codex", "approve", dlvH, 1))
	if code, _, errw := w.run("master", "coder/x"); code != 3 || !strings.Contains(errw, "risky needs 2 approvals") {
		t.Fatalf("a small risky change under paths: exit %d: %s", code, errw)
	}
}

// The emergency still delivers short of the class's approvals, traced; and
// --dry-run names the class and what it needs.
func TestDeliverDepthEmergencyAndDryRun(t *testing.T) {
	w := depthWorld(t, depthPaths, "1\t0\tbus/stream.go\x00", verdict("reviewer-codex", "approve", dlvH, 1))
	code, _, errw := w.run("master", "coder/x", "--single-approval", "the person's yes, ask 12")
	if code != 0 || !strings.Contains(w.r.body, "delivered with one approval: the person's yes, ask 12") || len(w.traces) != 1 {
		t.Fatalf("emergency: exit %d: %s; traces %q", code, errw, w.traces)
	}
	w = depthWorld(t, depthPaths, codeChange, verdict("reviewer-codex", "approve", dlvH, 1))
	if code, out, errw := w.run("master", "coder/x", "--dry-run"); code != 0 || !strings.Contains(out, "approval: normal, 1 approval (reviewer-codex)\n") {
		t.Fatalf("dry run: exit %d: %q %s", code, out, errw)
	}
}
