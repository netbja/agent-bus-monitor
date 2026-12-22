package review

import (
	"strings"
	"testing"
)

// claude-bp-guardrails-plan §3.2, §3.3: a change's class from its paths,
// risky first (a guardrail path, a never-small path, or paths not read),
// then docs-only, then normal.
func TestClassify(t *testing.T) {
	guards := []string{".agentbus/**", ".claude/**", "scripts/check.sh", "REVIEW.md", "BUILD.md"}
	for _, c := range []struct {
		name       string
		paths      []string
		classified bool
		want       Class
	}{
		{"docs-only", []string{"docs/a.md", "README.md"}, true, DocsOnly},
		{"docs-only, a nested .md", []string{"docs/x/y.md", "cmd/busmon/NOTES.md"}, true, DocsOnly},
		{"normal", []string{"cmd/busmon/x.go"}, true, Normal},
		{"normal, docs beside code", []string{"docs/a.md", "cmd/busmon/x.go"}, true, Normal},
		{"risky, a guardrail path", []string{"scripts/check.sh"}, true, Risky},
		{"risky, a never-small path", []string{"bus/x.go"}, true, Risky},
		{"risky, docs and a risky file", []string{"docs/a.md", "bus/x.go"}, true, Risky},
		{"risky wins over docs: REVIEW.md alone", []string{"REVIEW.md"}, true, Risky},
		{"risky wins over docs: BUILD.md alone", []string{"BUILD.md"}, true, Risky},
		{"risky, the rule's own file", []string{"review/needed.go"}, true, Risky},
		{"risky, the guardrail package", []string{"guardrail/guardrail.go"}, true, Risky},
		{"risky, deliver", []string{"cmd/agentbus/deliver.go"}, true, Risky},
		{"risky, another deliver file", []string{"cmd/agentbus/deliverbody.go"}, true, Risky},
		{"risky, the roles manifest: tool rules, profiles, who delivers", []string{"roles.toml"}, true, Risky},
		{"risky, a manifest at any depth", []string{"examples/drafts/infra/roles.toml"}, true, Risky},
		{"risky wins over docs: a role's prompt", []string{"roles/foureyes.md"}, true, Risky},
		{"risky, what reads the manifest", []string{"rolecfg/toolrules.go"}, true, Risky},
		{"risky, under it", []string{"rolecfg/testdata/roles.v1.toml"}, true, Risky},
		{"risky, who a verdict's reviewer really is", []string{"cmd/agentbus/rulesbind.go"}, true, Risky},
		{"risky, whose work a verdict judges", []string{"cmd/agentbus/verdictauthor.go"}, true, Risky},
		{"risky, the verdict command", []string{"cmd/agentbus/verdictcmd.go"}, true, Risky},
		{"risky, the head an approval names", []string{"cmd/agentbus/verdicthead.go"}, true, Risky},
		{"risky, its other write to the ledger", []string{"cmd/agentbus/verdictinconclusive.go"}, true, Risky},
		{"risky, a reviewer's verdict sent through the relay", []string{"cmd/agentbus/relayed.go"}, true, Risky},
		{"risky, the name a command writes as", []string{"cmd/agentbus/identityguard.go"}, true, Risky},
		{"risky, the proof of a caller", []string{"dispatch/ident.go"}, true, Risky},
		{"risky, what reads its process on Linux", []string{"dispatch/ident_procfs.go"}, true, Risky},
		{"risky, and on macOS", []string{"dispatch/ident_darwin.go"}, true, Risky},
		{"risky, the terminals it is looked for in", []string{"holder/host.go"}, true, Risky},
		{"risky, a skipped review's entry in the ledger", []string{"mission/conductor.go"}, true, Risky},
		{"normal, a command beside them", []string{"cmd/agentbus/verdicts.go"}, true, Normal},
		{"normal, a verdict's findings", []string{"cmd/agentbus/verdictfindings.go"}, true, Normal},
		{"normal, a file beside the proof", []string{"dispatch/identnotify.go"}, true, Normal},
		{"normal, a package whose name starts the same", []string{"rolecfgx/a.go"}, true, Normal},
		{"docs-only, a roles page of the docs", []string{"docs/roles/a.md"}, true, DocsOnly},
		{"risky, not classified", []string{"docs/a.md"}, false, Risky},
		{"risky, not classified and no path", nil, false, Risky},
		{"normal, no path", nil, true, Normal},
	} {
		t.Run(c.name, func(t *testing.T) {
			if got := Classify(c.paths, c.classified, append(append([]string{}, guards...), NeverSmall...)); got != c.want {
				t.Fatalf("Classify(%v, %v) = %q, want %q", c.paths, c.classified, got, c.want)
			}
		})
	}
}

// Needed: each class times 0, 1 and 2 approvals; risky needs foureyes among
// its two; no class (review.depth off, or a row judged before classes) keeps
// the two approvals of before.
func TestNeeded(t *testing.T) {
	for _, c := range []struct {
		class     Class
		approvers []string
		ok        bool
	}{
		{DocsOnly, nil, false}, {DocsOnly, []string{"reviewer-codex"}, true}, {DocsOnly, []string{"foureyes", "reviewer-codex"}, true},
		{Normal, nil, false}, {Normal, []string{"reviewer-codex"}, true}, {Normal, []string{"foureyes", "reviewer-codex"}, true},
		{Risky, nil, false}, {Risky, []string{"foureyes"}, false}, {Risky, []string{"foureyes", "reviewer-codex"}, true},
		{Risky, []string{"reviewer-codex", "security"}, false},
		{None, nil, false}, {None, []string{"reviewer-codex"}, false}, {None, []string{"reviewer-codex", "security"}, true},
	} {
		ok, why := Needed(c.class, c.approvers, nil)
		if ok != c.ok {
			t.Errorf("Needed(%q, %v) = %v (%s), want %v", c.class, c.approvers, ok, why, c.ok)
		}
		if !ok && (why == "" || !strings.Contains(why, Need(c.class).String())) {
			t.Errorf("Needed(%q, %v): reason %q does not name what is needed (%s)", c.class, c.approvers, why, Need(c.class))
		}
	}
}

// A class needing fewer than two approvals is refused while a reviewer's
// latest conclusive verdict on the subject is a reject (single-approval
// §4.3, claude-bp-4 F1); the classes needing two keep the rule of before.
func TestNeededWhileARejectStands(t *testing.T) {
	for _, c := range []struct {
		class     Class
		approvers []string
		ok        bool
	}{
		{Normal, []string{"foureyes"}, false},
		{DocsOnly, []string{"foureyes"}, false},
		{Risky, []string{"foureyes", "reviewer-codex"}, true},
		{None, []string{"foureyes", "reviewer-codex"}, true},
	} {
		ok, why := Needed(c.class, c.approvers, []string{"security"})
		if ok != c.ok {
			t.Errorf("Needed(%q, %v, [security]) = %v (%s), want %v", c.class, c.approvers, ok, why, c.ok)
		}
		if !ok && !strings.Contains(why, "security's latest verdict is a reject") {
			t.Errorf("Needed(%q): reason %q does not name the standing reject", c.class, why)
		}
	}
}

// Need's counts, the table of §3.2.
func TestNeedCounts(t *testing.T) {
	for _, c := range []struct {
		class    Class
		n        int
		foureyes bool
	}{{DocsOnly, 1, false}, {Normal, 1, false}, {Risky, 2, true}, {None, 2, false}} {
		if r := Need(c.class); r.Approvals != c.n || r.Foureyes != c.foureyes {
			t.Errorf("Need(%q) = %+v, want %d approvals, foureyes %v", c.class, r, c.n, c.foureyes)
		}
	}
}
