package rolecfg

import (
	"strings"
	"testing"
)

// auto-pop step 0 (spec docs/superpowers/specs/2026-12-08-auto-pop-design.md §5.1):
// each pop role says whether an obligation may start it: auto_pop = "any"
// or "off", absent off (a new pop role is never auto-popped until someone
// writes any). An unknown value is refused at load, never read as off; a
// boot role refuses the key. auto_pop_on_approve is a bool beside it, false
// when absent.
func TestRoleAutoPop(t *testing.T) {
	const v2 = `schema_version = 2
[profiles.p]
client = "codex"
provider = "openai"
model = "test"
[roles.master]
profile = "p"
tier = "boot"
[roles.security]
profile = "p"
tier = "pop"
auto_pop = "any"
auto_pop_on_approve = true
[roles.deploy]
profile = "p"
tier = "pop"
auto_pop = "off"
[roles.architect]
profile = "p"
tier = "pop"
`
	m, err := Load(writeConfig(t, v2))
	if err != nil {
		t.Fatal(err)
	}
	for role, want := range map[string]string{"security": "any", "deploy": "off", "architect": "off", "master": "off", "ghost": "off"} {
		if got := m.RoleAutoPop(role); got != want {
			t.Errorf("%s: auto_pop %q, want %q", role, got, want)
		}
	}
	for role, want := range map[string]bool{"security": true, "deploy": false, "architect": false, "ghost": false} {
		if got := m.RoleAutoPopOnApprove(role); got != want {
			t.Errorf("%s: auto_pop_on_approve %v, want %v", role, got, want)
		}
	}
	for name, c := range map[string]struct{ text, want string }{
		"Any":            {strings.Replace(v2, `auto_pop = "any"`, `auto_pop = "Any"`, 1), `role security: auto_pop must be "any" or "off"`},
		"on":             {strings.Replace(v2, `auto_pop = "off"`, `auto_pop = "on"`, 1), `role deploy: auto_pop must be "any" or "off"`},
		"master (later)": {strings.Replace(v2, `auto_pop = "any"`, `auto_pop = "master"`, 1), `role security: auto_pop must be "any" or "off"`},
		"a bool":         {strings.Replace(v2, `auto_pop = "any"`, `auto_pop = true`, 1), `role security: auto_pop must be "any" or "off"`},
		"empty":          {strings.Replace(v2, `auto_pop = "any"`, `auto_pop = ""`, 1), `role security: auto_pop must be "any" or "off"`},
		"on a boot role": {strings.Replace(v2, "tier = \"boot\"\n", "tier = \"boot\"\nauto_pop = \"off\"\n", 1), "role master: auto_pop on a boot role"},
		"approve string": {strings.Replace(v2, "auto_pop_on_approve = true", `auto_pop_on_approve = "yes"`, 1), "role security: auto_pop_on_approve must be true or false"},
		"approve boot":   {strings.Replace(v2, "tier = \"boot\"\n", "tier = \"boot\"\nauto_pop_on_approve = false\n", 1), "role master: auto_pop_on_approve on a boot role"},
	} {
		if _, err := Load(writeConfig(t, c.text)); err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: err %v, want %q", name, err, c.want)
		}
	}
}

// The shipped roles.toml takes auto_pop only once a release that reads it is
// installed: every launch, pop and self-repair parses the main checkout's
// roles.toml with the installed agentbus, whose loader refuses a key it does
// not know (required followed the same order). Step 0b writes the defaults
// and turns this test into the check of each pop role's value.
func TestShippedRolesHoldNoAutoPopYet(t *testing.T) {
	for _, name := range []string{"roles.toml", "examples/roles.mixed.toml"} {
		m, err := Load(repoPath(t, name))
		if err != nil {
			t.Fatal(err)
		}
		for _, role := range m.RoleNames() {
			info, _ := asTable(m.Roles[role])
			for _, k := range []string{"auto_pop", "auto_pop_on_approve"} {
				if _, ok := info[k]; ok {
					t.Errorf("%s: %s has %s before a release that reads it is installed", name, role, k)
				}
			}
		}
	}
}
