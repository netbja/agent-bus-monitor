package rolecfg

import (
	"fmt"
	"strings"
)

// TeamRole is one role of a team and the profile it runs on: "" for its own
// in roles.toml, else another profile it may run on (MayRunOn).
type TeamRole struct {
	Role, Profile string
}

// ParseTeam reads a team, "role[:profile],..." (agentbus start --roles,
// start.team): roles of roles.toml, boot or pop (onboarding-hardening §3.2:
// a pop role named in a team launches as a template tab; its tier is
// unchanged), each once, on a profile it may run on (MayRunOn: its own, a
// fallback or an alternate). A role with approval = "person" is refused: its
// pop is gated on the person's own prompt, and a template tab would skip
// that gate. The team comes back with the boot roles first, then the pop
// roles, each in the manifest's order, a role's own profile read as none.
func (m *Manifest) ParseTeam(spec string) ([]TeamRole, error) {
	chosen := map[string]string{}
	for _, item := range strings.Split(spec, ",") {
		item = strings.TrimSpace(item)
		if item == "" {
			return nil, fmt.Errorf("an empty role in %q", spec)
		}
		role, profile, colon := strings.Cut(item, ":")
		if strings.Contains(profile, ":") || (colon && profile == "") { // "master:" is no choice (reviewer-codex)
			return nil, fmt.Errorf("%s: want role or role:profile", item)
		}
		if tier := m.RoleTier(role); tier != "boot" && tier != "pop" {
			return nil, fmt.Errorf("%s is not a role of roles.toml", role)
		}
		if m.Approval(role) == "person" {
			return nil, fmt.Errorf("%s needs the person's approval to pop (approval = \"person\"): it cannot start with the team", role)
		}
		if _, twice := chosen[role]; twice {
			return nil, fmt.Errorf("%s twice", role)
		}
		own, err := m.Resolve(role)
		if err != nil {
			return nil, err
		}
		if profile == own.Profile {
			profile = ""
		}
		if !m.MayRunOn(role, profile) {
			return nil, fmt.Errorf("%s is not a profile %s may run on (its own, fallback_profiles or alt_profiles)", profile, role)
		}
		chosen[role] = profile
	}
	var team []TeamRole
	for _, role := range append(m.RolesByTier("boot"), m.RolesByTier("pop")...) {
		if profile, ok := chosen[role]; ok {
			team = append(team, TeamRole{role, profile})
		}
	}
	return team, nil
}

// Template returns the project template bootstrap writes.
// busmon comes first in the template. as, when set, is the
// person busmon writes as (busmon --as); base, when set, is the project's
// delivery base, its [delivery] table (delivery-base-ui §3).
func Template(m *Manifest, manifestPath, project, cwd, scriptsDir, repo, as, base string, dispatch, missions bool) string {
	return TemplateTeam(m, manifestPath, project, cwd, scriptsDir, repo, as, base, dispatch, missions, nil)
}

// TemplateTeam is Template for a team (ParseTeam): a tab for each of its
// roles, --profile for one off its own profile. A nil team is every boot
// role on its own profile, byte for byte Template's output.
//
// base "" renders no [delivery] table; another is rendered as the person
// wrote it by hand, after working_dir: every writer of a template passes the
// base it had, so a rewrite never drops it (delivery-base-ui §3).
func TemplateTeam(m *Manifest, manifestPath, project, cwd, scriptsDir, repo, as, base string, dispatch, missions bool, team []TeamRole) string {
	return TemplateStart(m, manifestPath, project, cwd, scriptsDir, repo, as, base, dispatch, missions, team, StartTable{})
}

// TemplateStart is TemplateTeam with the template's [start] table, rendered
// after [delivery] and before the tabs (onboarding-hardening §3.1): every
// writer of a template passes the table it had, as it passes the base.
func TemplateStart(m *Manifest, manifestPath, project, cwd, scriptsDir, repo, as, base string, dispatch, missions bool, team []TeamRole, start StartTable) string {
	if m == nil {
		return ""
	}
	if team == nil {
		for _, role := range m.RolesByTier("boot") {
			team = append(team, TeamRole{Role: role})
		}
	}
	var b strings.Builder
	fmt.Fprintf(&b, "name = %s\ndescription = %s\nworking_dir = %s\n",
		templateJSONString(project), templateJSONString("Agent Bus team for "+project), templateJSONString(cwd))
	if base != "" {
		fmt.Fprintf(&b, "\n[delivery]\nbase = %s\n", templateJSONString(base))
	}
	b.WriteString(start.text())
	busmon := []string{repo + "/busmon", "--project", project}
	if as != "" {
		busmon = append(busmon, "--as", as)
	}
	command := ShellJoin(busmon)
	fmt.Fprintf(&b, "\n[[tabs]]\nname = \"busmon\"\ncommand = %s\n", templateJSONString(command))
	for _, r := range team {
		words := []string{"env", "ROLES_TOML=" + manifestPath, scriptsDir + "/agent-launch", r.Role, project}
		if r.Profile != "" {
			words = append(words, "--profile", r.Profile)
		}
		command := ShellJoin(words)
		fmt.Fprintf(&b, "\n[[tabs]]\nname = %s\ncommand = %s\n", templateJSONString(r.Role), templateJSONString(command))
	}
	if dispatch {
		command = ShellJoin([]string{repo + "/agentbus", "--project", project, "dispatch"})
		fmt.Fprintf(&b, "\n[[tabs]]\nname = \"dispatch\"\ncommand = %s\n", templateJSONString(command))
	}
	if missions {
		command = ShellJoin([]string{repo + "/agentbus", "--project", project, "missions", "--repo", cwd})
		fmt.Fprintf(&b, "\n[[tabs]]\nname = \"missions\"\ncommand = %s\n", templateJSONString(command))
	}
	return b.String()
}

func templateJSONString(value string) string {
	var b strings.Builder
	b.WriteByte('"')
	for _, r := range value {
		switch r {
		case '"':
			b.WriteString(`\"`)
		case '\\':
			b.WriteString(`\\`)
		case '\b':
			b.WriteString(`\b`)
		case '\f':
			b.WriteString(`\f`)
		case '\n':
			b.WriteString(`\n`)
		case '\r':
			b.WriteString(`\r`)
		case '\t':
			b.WriteString(`\t`)
		default:
			if r < 0x20 {
				fmt.Fprintf(&b, `\u%04x`, r)
			} else {
				b.WriteRune(r)
			}
		}
	}
	b.WriteByte('"')
	return b.String()
}
