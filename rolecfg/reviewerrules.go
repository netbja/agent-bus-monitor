package rolecfg

// RulesRoles are the roles that may run on a Codex profile with
// reviewer_rules = "on": their own profile, a fallback or an alternate. These
// names have a Codex rules file that allows their bus writes with no prompt,
// so the CLI accepts them only from the role's own session
// (codex-auto-approve §4 A, "The name bound to the caller"). A profile that
// does not resolve for the role does not count.
func (m *Manifest) RulesRoles() []string {
	var out []string
	for _, role := range m.roleOrder {
		profiles := append([]string{""}, m.Fallbacks(role)...)
		for _, name := range append(profiles, m.Alternates(role)...) {
			p, err := m.ResolveWith(role, name)
			if err == nil && p.Client == "codex" && p.Options["reviewer_rules"] == "on" {
				out = append(out, role)
				break
			}
		}
	}
	return out
}

// IsRulesRole: role is one of RulesRoles.
func (m *Manifest) IsRulesRole(role string) bool {
	for _, r := range m.RulesRoles() {
		if r == role {
			return true
		}
	}
	return false
}
