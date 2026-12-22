package review

import (
	"fmt"
	"slices"
	"strings"

	"github.com/netbja/agent-bus-monitor/filepick"
)

// Review depth by risk (claude-bp-guardrails-plan §3.2): a change's class,
// decided from its paths by whoever reads them (the dispatcher's merge queue,
// agentbus deliver), never declared by its author, and the approvals that
// class needs. Both gates call Needed, so they cannot disagree.

// Class is a change's review class.
type Class string

const (
	// None is no class: review.depth off, or a row judged before classes
	// existed. It keeps the rule of before, two approvals.
	None Class = ""
	// Risky: a path on the guardrail list or NeverSmall, or paths that could
	// not be read (fail-closed).
	Risky Class = "risky"
	// DocsOnly: every path is documentation (DocGlobs).
	DocsOnly Class = "docs-only"
	// Normal: everything else.
	Normal Class = "normal"
)

// Foureyes is the reviewer a risky change's approvals must include.
const Foureyes = "foureyes"

// NeverSmall are the paths that make a change risky whatever the guardrail
// list says (and never small for delivery.single_approval, deliversmall.go):
// a setting may add globs, never remove one. The files that decide the class
// are on it, this package, the guardrail list and deliver included, so a
// change cannot loosen the classifier and then pass on one approval.
var NeverSmall = []string{
	// protocol
	"bus/**",
	// broker, ACL
	"docker-compose.yml", "internal/brokerrt/**", "**/*.acl", "setup/redis.go", "setup/rotate.go",
	// setup, update, rollback
	"setup.sh", "setup/**", "scripts/bootstrap", "update/**", "cmd/agentbus/updatecmd.go", "backup/**",
	// secrets
	"health/health.go", "internal/secretpath/**", "trust/**",
	// CI
	".github/workflows/**", ".gitlab-ci.yml", "bitbucket-pipelines.yml",
	// skills (a path cannot tell a safety rule from other skill text)
	"skills/**",
	// what each role may do: the manifest (tool rules, profiles, who
	// delivers), the prompts, which are .md and would pass as docs, and the
	// code that reads them; a reviewer's own rules are among them, and its
	// approval alone never delivers them (security, review-class-own-rules)
	"roles.toml", "roles/**", "rolecfg/**",
	// the gate itself: deliver, its classifier, the review rule, the
	// guardrail list's reader and the glob matcher they share
	"cmd/agentbus/deliver*.go", "review/**", "guardrail/**", "filepick/ignore.go", "filepick/glob.go",
	"mergequeue/**",
	// the approvals it counts: the command that records a verdict, the
	// other ways to the ledger (an inconclusive, the relay, the conductor's
	// entry of a skipped review), the head it names,
	// whose work it judges and both their providers, the name it is recorded
	// under, and the proof of a caller (its process's ancestors, read per
	// system, and the holder's terminals they are looked for in)
	"cmd/agentbus/verdictcmd.go", "cmd/agentbus/verdictinconclusive.go", "cmd/agentbus/relayed.go",
	"mission/conductor.go",
	"cmd/agentbus/verdicthead.go", "cmd/agentbus/verdictauthor.go",
	"cmd/agentbus/identityguard.go", "cmd/agentbus/rulesbind.go", "dispatch/ident.go", "dispatch/ident_*.go",
	"holder/host.go",
	// the settings, whole: the keys and their defaults (§6 Q5), their reads
	// (same_provider_ok's project-only read, ProjectValue) and writes (the
	// refusal of an agent's write to a PersonOnly key), the validators and
	// whatever helper the policy calls next (reviewer-codex, foureyes)
	"config/**",
}

// DocGlobs is documentation: a change whose every path matches one is
// docs-only.
var DocGlobs = []string{"docs/**", "*.md"}

// Classify is the class of a change of paths. classified false says the
// paths, or the risky list, could not be read: risky. risky are the globs
// that make a change risky (the base's guardrail list, NeverSmall). Risky is
// checked first, so REVIEW.md alone, which is documentation and guarded, is
// risky. No path at all is normal.
func Classify(paths []string, classified bool, risky []string) Class {
	if !classified {
		return Risky
	}
	for _, p := range paths {
		if matchAny(risky, p) {
			return Risky
		}
	}
	if len(paths) == 0 {
		return Normal
	}
	for _, p := range paths {
		if !matchAny(DocGlobs, p) {
			return Normal
		}
	}
	return DocsOnly
}

func matchAny(globs []string, p string) bool {
	return slices.ContainsFunc(globs, func(g string) bool { return filepick.MatchGlob(g, p) })
}

// Requirement is what a class needs: Approvals current independent
// approvers, foureyes among them when Foureyes.
type Requirement struct {
	Approvals int
	Foureyes  bool
}

// String is "1 approval", "2 approvals, one of them foureyes".
func (r Requirement) String() string {
	s := fmt.Sprintf("%d approval", r.Approvals)
	if r.Approvals != 1 {
		s += "s"
	}
	if r.Foureyes {
		s += ", one of them " + Foureyes
	}
	return s
}

// Need is class's requirement (§3.2's table): docs-only and normal one
// approval, risky two with foureyes, None two as before.
func Need(class Class) Requirement {
	switch class {
	case DocsOnly, Normal:
		return Requirement{Approvals: 1}
	case Risky:
		return Requirement{Approvals: 2, Foureyes: true}
	}
	return Requirement{Approvals: 2}
}

// Needed says whether approvers (a head's current independent approvers,
// bus.CurrentApprovers, the author never among them) are enough for class,
// and when not, why: what the class needs and what it has. rejecters are the
// reviewers whose latest conclusive verdict on the subject is a reject
// (bus.StandingRejecters): a class needing fewer than two approvals is
// refused while one stands, one approval being no answer to another
// reviewer's reject (single-approval §4.3, claude-bp-4 F1); a class needing
// two keeps the rule of before.
func Needed(class Class, approvers, rejecters []string) (bool, string) {
	r := Need(class)
	what := string(class)
	if class == None {
		what = "every change"
	}
	has := fmt.Sprintf("%d (%s)", len(approvers), strings.Join(approvers, ", "))
	if len(approvers) == 0 {
		has = "none"
	}
	switch {
	case len(approvers) < r.Approvals:
		return false, fmt.Sprintf("%s needs %s, it has %s", what, r, has)
	case r.Foureyes && !slices.Contains(approvers, Foureyes):
		return false, fmt.Sprintf("%s needs %s, it has %s", what, r, has)
	case r.Approvals < 2 && len(rejecters) > 0:
		return false, fmt.Sprintf("%s needs %s while no reject stands: %s's latest verdict is a reject", what, r, strings.Join(rejecters, "'s, "))
	}
	return true, ""
}
