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
// the rules roles are the roles that may run on a profile with it on: their
// own, a fallback or an alternate (a swap must not escape the binding).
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

// The previous release's update parses this tree's roles.toml with its own
// strict loader, which refuses reviewer_rules (TestReleaseUpdateFromPrevious).
// So the repository's manifest turns it on only in the release after the one
// that carries the option; the person sets it in their own (ROLES_TOML)
// meanwhile.
func TestRepositoryManifestHasNoReviewerRulesYet(t *testing.T) {
	m, err := Load(repoPath(t, "roles.toml"))
	if err != nil {
		t.Fatal(err)
	}
	if r := m.RulesRoles(); len(r) != 0 {
		t.Fatalf("the repository's roles.toml turns reviewer_rules on for %v: the previous release's update cannot read it", r)
	}
	raw, _ := os.ReadFile(repoPath(t, "roles.toml"))
	if strings.Contains(string(raw), "reviewer_rules") {
		t.Fatal("the repository's roles.toml names reviewer_rules")
	}
}
