package rolecfg

import (
	"slices"
	"strings"
	"testing"
)

// review-diversity §2: a role's reviews names what it reviews, "code",
// "security" or "design"; absent, its compiled-in default (ReviewsDefaults),
// else nothing. RolesReviewing lists the roles of a kind in the manifest's
// order: review pick's candidates. An unknown value is refused at load.
func TestRoleReviews(t *testing.T) {
	const v2 = `schema_version = 2
[profiles.p]
client = "codex"
provider = "openai"
model = "test"
[roles.coder]
profile = "p"
tier = "boot"
[roles.reviewer-codex]
profile = "p"
tier = "pop"
[roles.foureyes]
profile = "p"
tier = "boot"
[roles.extra]
profile = "p"
tier = "pop"
reviews = "code"
[roles.ui-kimi]
profile = "p"
tier = "pop"
[roles.security]
profile = "p"
tier = "pop"
`
	m, err := Load(writeConfig(t, v2))
	if err != nil {
		t.Fatal(err)
	}
	for role, want := range map[string]string{"coder": "", "reviewer-codex": "code", "foureyes": "code", "extra": "code",
		"ui-kimi": "design", "security": "security", "ghost": ""} {
		if got := m.RoleReviews(role); got != want {
			t.Errorf("%s: reviews %q, want %q", role, got, want)
		}
	}
	// the manifest's order, not the defaults' or the alphabet's
	if got, want := m.RolesReviewing("code"), []string{"reviewer-codex", "foureyes", "extra"}; !slices.Equal(got, want) {
		t.Errorf("code reviewers %v, want %v", got, want)
	}
	if got := m.RolesReviewing("design"); !slices.Equal(got, []string{"ui-kimi"}) {
		t.Errorf("design reviewers %v", got)
	}
	// a written value overrides the default: foureyes written design is no code reviewer
	o, err := Load(writeConfig(t, strings.Replace(v2, "[roles.foureyes]\nprofile = \"p\"\ntier = \"boot\"\n", "[roles.foureyes]\nprofile = \"p\"\ntier = \"boot\"\nreviews = \"design\"\n", 1)))
	if err != nil {
		t.Fatal(err)
	}
	if got := o.RolesReviewing("code"); !slices.Equal(got, []string{"reviewer-codex", "extra"}) {
		t.Errorf("foureyes written design: code reviewers %v", got)
	}
	for name, c := range map[string]struct{ text, want string }{
		"Code":   {strings.Replace(v2, `reviews = "code"`, `reviews = "Code"`, 1), `role extra: reviews must be "code", "security" or "design"`},
		"empty":  {strings.Replace(v2, `reviews = "code"`, `reviews = ""`, 1), `role extra: reviews must be "code", "security" or "design"`},
		"a list": {strings.Replace(v2, `reviews = "code"`, `reviews = ["code"]`, 1), `role extra: reviews must be "code", "security" or "design"`},
	} {
		if _, err := Load(writeConfig(t, c.text)); err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: err %v, want %q", name, err, c.want)
		}
	}
}

// The shipped manifest's reviewers (review-diversity §2): foureyes and
// reviewer-codex review code, in that order; security reviews security; the
// ui advisors design, so review pick never names one for a code PR. The
// defaults are compiled in: roles.toml holds no reviews key until a release
// that reads it is installed (as auto_pop, TestShippedRolesHoldNoAutoPopYet).
func TestShippedReviewers(t *testing.T) {
	m, err := Load(repoPath(t, "roles.toml"))
	if err != nil {
		t.Fatal(err)
	}
	if got, want := m.RolesReviewing("code"), []string{"foureyes", "reviewer-codex"}; !slices.Equal(got, want) {
		t.Errorf("code reviewers %v, want %v", got, want)
	}
	if got := m.RolesReviewing("security"); !slices.Equal(got, []string{"security"}) {
		t.Errorf("security reviewers %v", got)
	}
	if got, want := m.RolesReviewing("design"), []string{"ui-grok", "ui-kimi", "ui-agy"}; !slices.Equal(got, want) {
		t.Errorf("design reviewers %v, want %v", got, want)
	}
	for _, name := range []string{"roles.toml", "examples/roles.mixed.toml"} {
		mm, err := Load(repoPath(t, name))
		if err != nil {
			t.Fatal(err)
		}
		for _, role := range mm.RoleNames() {
			if info, _ := asTable(mm.Roles[role]); info["reviews"] != nil {
				t.Errorf("%s: %s has reviews before a release that reads it is installed", name, role)
			}
		}
	}
}
