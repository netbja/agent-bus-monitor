package rolecfg

import (
	"os"
	"slices"
	"strings"
	"testing"
)

const reviewerRulesBase = `schema_version = 2
[defaults]
profile = "p"
[profiles.p]
client = "claude-code"
provider = "anthropic"
model = "opus"
[profiles.p.options]
permission = "auto"
[profiles.cx]
client = "codex"
provider = "openai"
model = "gpt-6-luna"
[profiles.cx.options]
sandbox = "read-only"
approval = "on-request"
reviewer_rules = "on"
[profiles.cx-off]
client = "codex"
provider = "openai"
model = "gpt-6-luna"
[profiles.cx-off.options]
sandbox = "read-only"
reviewer_rules = "off"
[roles.coder]
tier = "boot"
[roles.reviewer-codex]
profile = "cx"
tier = "pop"
[roles.plain-codex]
profile = "cx-off"
tier = "pop"
[roles.swapper]
tier = "pop"
alt_profiles = ["cx"]
`

// codex-auto-approve §4 A, §6: reviewer_rules is a Codex option, on or off;
// the rules roles are the roles that may run on a profile with it on by
// choice: their own or an alternate (a swap must not escape the binding). A
// fallback gets no rules file (TestFallbackGetsNoCodexRules).
func TestReviewerRulesOption(t *testing.T) {
	m, err := loadManifestText(t, reviewerRulesBase)
	if err != nil {
		t.Fatal(err)
	}
	p, err := m.Resolve("reviewer-codex")
	if err != nil || p.Options["reviewer_rules"] != "on" {
		t.Fatalf("reviewer-codex: %v %v", p.Options, err)
	}
	if got := m.RulesRoles(); !slices.Equal(got, []string{"reviewer-codex", "swapper"}) {
		t.Fatalf("rules roles %v", got)
	}
	for _, c := range []struct{ name, role, body string }{
		{"a value other than on/off", "reviewer-codex", strings.Replace(reviewerRulesBase, `reviewer_rules = "on"`, `reviewer_rules = "yes"`, 1)},
		{"on a Claude profile", "coder", strings.Replace(reviewerRulesBase, `permission = "auto"`, "permission = \"auto\"\nreviewer_rules = \"on\"", 1)},
	} {
		m2, err := loadManifestText(t, c.body)
		if err == nil {
			_, err = m2.Resolve(c.role)
		}
		if err == nil {
			t.Errorf("%s: accepted", c.name)
		}
	}
}

// v0.36.0 carries the option, so the previous release's update parses
// reviewer_rules (TestReleaseUpdateFromPrevious) and the repository's
// manifest turns it on for its two Codex profiles (onboarding-hardening §8.2
// item 1): reviewer-codex, on codex-review-frontier, gets the rules file;
// concierge, which reaches codex-review only as a fallback, does not
// (concierge-rules-exclude); no other profile carries it.
func TestRepositoryManifestTurnsReviewerRulesOn(t *testing.T) {
	m, err := Load(repoPath(t, "roles.toml"))
	if err != nil {
		t.Fatal(err)
	}
	if r := m.RulesRoles(); !slices.Equal(r, []string{"reviewer-codex"}) {
		t.Fatalf("rules roles %v", r)
	}
	raw, _ := os.ReadFile(repoPath(t, "roles.toml"))
	if n := strings.Count(string(raw), "reviewer_rules"); n != 2 || strings.Count(string(raw), "reviewer = \"auto_review\"\nreviewer_rules = \"on\"\n") != 2 {
		t.Fatalf("roles.toml names reviewer_rules %d times, not once on each Codex profile", n)
	}
}
