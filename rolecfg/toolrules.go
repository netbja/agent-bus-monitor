package rolecfg

import (
	"fmt"
	"regexp"
	"slices"
	"strings"
)

// ToolRules are Claude Code permission rules a role's session gets at launch
// (v0.17, spec specs/2026-10-17-role-tool-rules-design.md):
// passed through unchanged in one --settings JSON.
type ToolRules struct {
	Allow []string `json:"allow,omitempty"`
	Ask   []string `json:"ask,omitempty"`
	Deny  []string `json:"deny,omitempty"`
}

// Empty reports whether no rule is set.
func (r ToolRules) Empty() bool { return len(r.Allow)+len(r.Ask)+len(r.Deny) == 0 }

// DeliverDeny is the deny every role but master and docs carries in its own
// rules (forge-delivery answer 3: only they push and open requests), never in
// the shared ones, which would deny them too. The spellings after the
// project's global flag are rendered at launch with its name
// (ProjectLaunchRules): a wildcard there would swallow "report coder ..." and
// deny the word deliver in any message (foureyes). Defence in depth, not a
// boundary: the client matches command text.
var DeliverDeny = []string{"Bash(agentbus deliver *)"}

// DeliverProjectDenies are agentbus deliver after project's own global flag,
// each spelling expandArgs reads before a command, alone or followed by the
// host's or the URL's (a message after --host is caught too: rare, and a
// residual). Another
// project's name is not covered: agentbus deliver refuses it itself
// (MayDeliver), the rule these patterns only echo.
func DeliverProjectDenies(project string) []string {
	var out []string
	for _, p := range []string{"--project " + project, "--project=" + project, "-p " + project} {
		out = append(out, "Bash(agentbus "+p+" deliver *)")
		for _, h := range []string{"--host *", "--host=*", "-H *", "--url *", "--url=*", "-u *"} {
			out = append(out, "Bash(agentbus "+p+" "+h+" deliver *)")
		}
	}
	return out
}

// checkDelivers: delivers is a boolean, and a role that delivers does not
// deny agentbus deliver in its own rules.
func checkDelivers(role string, info map[string]interface{}, own ToolRules) error {
	v, exists := info["delivers"]
	if !exists {
		return nil
	}
	d, ok := v.(bool)
	if !ok {
		return fmt.Errorf("role %s: delivers must be a boolean", role)
	}
	if d && HoldsDeliverDeny(own) {
		return fmt.Errorf("role %s: delivers = true but its tool_rules deny agentbus deliver", role)
	}
	return nil
}

// NotifyWriteDenies are the shared denies of the notifications subcommands
// that write notify.toml or show a topic (notify-guided-setup §2): every
// role's, in the shared [tool_rules], and a drafted role's own. Plain forms
// only: "agentbus * notifications" would deny a message that mentions them;
// the commands refuse an agent caller themselves. status and test are not
// here (test has its own deny, status reveals no secret).
var NotifyWriteDenies = []string{"Bash(agentbus notifications add*)", "Bash(agentbus notifications remove*)",
	"Bash(agentbus notifications rename*)", "Bash(agentbus notifications setup*)", "Bash(agentbus notifications show-topic*)"}

// NotifyProjectDenies are those subcommands after project's own global flag,
// added at launch to a role that holds NotifyWriteDenies (as deliver's). The
// --host and --url spellings are not added: the commands refuse both themselves,
// and 90 more rules per launch would buy only that residual.
func NotifyProjectDenies(project string) []string {
	var out []string
	for _, d := range NotifyWriteDenies {
		rest := strings.TrimPrefix(d, "Bash(agentbus ")
		for _, p := range []string{"--project " + project, "--project=" + project, "-p " + project} {
			out = append(out, "Bash(agentbus "+p+" "+rest)
		}
	}
	return out
}

// pastDeny is the shared deny of agentbus past, the person's command on a
// project's life (project-admin §6.5).
const pastDeny = "Bash(agentbus past*)"

// CreateDenies are the denies of agentbus create, the person's act on a
// project's life too (§7.3), added at launch to a role that holds pastDeny:
// the plain form, and after project's own global flag, alone or followed by any
// other option before the command. They are not in roles.toml: its shared list
// is at maxRules, and an older agentbus that reads the file refuses a longer
// one whole. "agentbus * create*" would deny every message that says create.
// These deny one only when an option stands between the project and it: rare,
// and a residual, as is another project's name, which the command refuses
// itself.
func CreateDenies(project string) []string {
	out := []string{"Bash(agentbus create*)"}
	for _, p := range []string{"--project " + project, "--project=" + project, "-p " + project} {
		out = append(out, "Bash(agentbus "+p+" create*)", "Bash(agentbus "+p+" -* create*)")
	}
	return out
}

func holdsAll(r ToolRules, rules []string) bool {
	for _, d := range rules {
		if !slices.Contains(r.Deny, d) {
			return false
		}
	}
	return true
}

// HoldsDeliverDeny: r denies agentbus deliver.
func HoldsDeliverDeny(r ToolRules) bool {
	for _, d := range DeliverDeny {
		if !slices.Contains(r.Deny, d) {
			return false
		}
	}
	return true
}

const (
	maxRuleBytes = 200
	maxRules     = 64 // v0.17.3 shared rules need Read and Edit forms of each deny; forge-delivery adds two to infra's 40.
)

var (
	rulePattern = regexp.MustCompile(`^([A-Za-z][A-Za-z0-9_]*|mcp__[A-Za-z0-9_-]+)(\(.*\))?$`)
	starsOnly   = regexp.MustCompile(`^[*\s]*$`)
)

// roleRules reads and validates a role's pops, approval and tool_rules keys.
func roleRules(role string, info map[string]interface{}) (pops bool, approval string, rules ToolRules, err error) {
	if v, exists := info["pops"]; exists {
		b, ok := v.(bool)
		if !ok {
			return false, "", rules, fmt.Errorf("role %s: pops must be a boolean", role)
		}
		pops = b
	}
	if v, exists := info["approval"]; exists {
		if s, ok := v.(string); !ok || s != "person" {
			return false, "", rules, fmt.Errorf(`role %s: approval must be "person"`, role)
		}
		approval = "person"
	}
	raw, exists := info["tool_rules"]
	if !exists {
		return pops, approval, rules, nil
	}
	rules, err = parseToolRules("role "+role+" tool_rules", raw)
	return pops, approval, rules, err
}

func parseToolRules(label string, raw interface{}) (ToolRules, error) {
	var rules ToolRules
	table, ok := asTable(raw)
	if !ok {
		return rules, fmt.Errorf("%s must be a table", label)
	}
	if err := checkKeys(table, set("allow", "ask", "deny"), label); err != nil {
		return rules, err
	}
	seen := map[string]string{}
	for _, list := range []struct {
		name string
		dst  *[]string
	}{{"allow", &rules.Allow}, {"ask", &rules.Ask}, {"deny", &rules.Deny}} {
		v, exists := table[list.name]
		if !exists {
			continue
		}
		items, ok := v.([]interface{})
		if !ok || len(items) > maxRules {
			return rules, fmt.Errorf("%s.%s: invalid rule list", label, list.name)
		}
		for _, item := range items {
			rule, ok := item.(string)
			if !ok || !validRule(rule) {
				return rules, fmt.Errorf("%s.%s: invalid rule %q", label, list.name, fmt.Sprint(item))
			}
			if list.name == "allow" {
				if rule == "Bash" || (strings.HasPrefix(rule, "Bash(") && starsOnly.MatchString(rule[5:len(rule)-1])) {
					return rules, fmt.Errorf("%s.allow: %s would allow every shell command", label, rule)
				}
			}
			if strings.Contains(rule, "agent-spawn") || strings.Contains(rule, "agentbus pop") {
				return rules, fmt.Errorf("%s.%s: pop rules are derived from the manifest", label, list.name)
			}
			if other, dup := seen[rule]; dup {
				return rules, fmt.Errorf("%s: %s in two lists (%s, %s)", label, rule, other, list.name)
			}
			seen[rule] = list.name
			*list.dst = append(*list.dst, rule)
		}
	}
	return rules, nil
}

// mergeToolRules keeps shared rules first, then role rules. Same-list repeats
// across the two tables are harmless and removed; cross-list conflicts remain
// invalid in the effective result.
func mergeToolRules(role string, shared, local ToolRules) (ToolRules, error) {
	out := ToolRules{}
	seen := map[string]string{}
	for _, group := range []ToolRules{shared, local} {
		for _, list := range []struct {
			name string
			src  []string
			dst  *[]string
		}{{"allow", group.Allow, &out.Allow}, {"ask", group.Ask, &out.Ask}, {"deny", group.Deny, &out.Deny}} {
			for _, rule := range list.src {
				if other, exists := seen[rule]; exists {
					if other != list.name {
						return ToolRules{}, fmt.Errorf("role %s: tool_rules: %s in two lists (%s, %s)", role, rule, other, list.name)
					}
					continue
				}
				seen[rule] = list.name
				*list.dst = append(*list.dst, rule)
			}
		}
	}
	return out, nil
}

func validRule(rule string) bool {
	if rule == "" || len(rule) > maxRuleBytes {
		return false
	}
	for _, r := range rule {
		if r < 0x20 || r == 0x7f {
			return false
		}
	}
	return rulePattern.MatchString(rule)
}

// checkAskPermission rejects an ask rule where nothing prompts.
func checkAskPermission(role string, rules ToolRules, client, permission string) error {
	if client == "claude-code" && permission == "bypassPermissions" && len(rules.Ask) > 0 {
		return fmt.Errorf("role %s: tool_rules.ask has no effect with bypassPermissions", role)
	}
	return nil
}

// Approval is "person" when a popping role's session must ask the person
// before it pops role (an ask rule), "" otherwise (and for an unknown role).
func (m *Manifest) Approval(role string) string {
	info, ok := asTable(m.Roles[role])
	if !ok {
		return ""
	}
	_, approval, _, err := roleRules(role, info)
	if err != nil {
		return ""
	}
	return approval
}

// RetireRule is the one form of a pop's end a popping role may run without
// a prompt: the dispatcher's directive, word for word but its values.
func RetireRule(role string) string {
	return "Bash(agentbus retire " + role + " --forget --episode * --reason *)"
}

// LaunchRules are the rules role's session starts with: for a role that pops
// others, one spawn rule per other role in manifest order (allow, or ask when
// that role needs approval), then one retire rule per pop role (allow,
// whatever its approval: pop-auto-retire §6, the person's yes to pop covers
// the end; the exact --forget form only, never --now), then the role's
// declared rules.
func (m *Manifest) LaunchRules(role string) (ToolRules, error) {
	p, err := m.Resolve(role)
	if err != nil {
		return ToolRules{}, err
	}
	var derived ToolRules
	if p.Pops {
		for _, other := range m.roleOrder {
			if other == role {
				continue
			}
			if m.Approval(other) == "person" {
				derived.Ask = append(derived.Ask, PopRules(other)...)
			} else {
				derived.Allow = append(derived.Allow, PopRules(other)...)
			}
		}
		for _, other := range m.roleOrder {
			if other != role && m.RoleTier(other) == "pop" {
				derived.Allow = append(derived.Allow, RetireRule(other))
			}
		}
	}
	out, err := mergeToolRules(role, m.SharedToolRules, derived)
	if err != nil {
		return ToolRules{}, err
	}
	info, _ := asTable(m.Roles[role])
	_, _, local, err := roleRules(role, info)
	if err != nil {
		return ToolRules{}, err
	}
	merged, err := mergeToolRules(role, out, local)
	if err != nil {
		return ToolRules{}, err
	}
	out = merged
	return out, nil
}

// PopRules are the rules for popping role (herdr exit: agentbus pop, the
// successor of agent-spawn): the bare command and the one with flags; never
// a prefix, which would also match a role whose name begins with it (coder,
// coder2) and whose approval may differ.
func PopRules(role string) []string {
	return []string{"Bash(agentbus pop " + role + ")", "Bash(agentbus pop " + role + " *)"}
}

// SpawnRules are role's pop rules (LaunchRules') as the roles they
// name: allow, and ask (the person approves each pop). Both nil for a role
// that does not pop, empty (never nil) for one that pops with no other role
// to pop (reviewer-codex); a role missing from the manifest has no rule at
// all, so its spawn prompts (roles doctor shows it, roles-doctor-pop-rules).
func (m *Manifest) SpawnRules(role string) (allow, ask []string, err error) {
	p, err := m.Resolve(role)
	if err != nil {
		return nil, nil, err
	}
	if !p.Pops {
		return nil, nil, nil
	}
	r, err := m.LaunchRules(role)
	if err != nil {
		return nil, nil, err
	}
	names := func(rules []string) []string {
		out := []string{}
		for _, rule := range rules {
			if s, ok := strings.CutPrefix(rule, "Bash(agentbus pop "); ok {
				if name, ok := strings.CutSuffix(s, ")"); ok && !strings.Contains(name, " ") {
					out = append(out, name)
				}
			}
		}
		return out
	}
	return names(r.Allow), names(r.Ask), nil
}

// MayDeliver is the rule agentbus deliver reads itself, whatever the
// command's spelling (reviewer-codex, master: no pattern covers every project
// name or flag order): a role delivers only with delivers = true (master and
// docs, forge-delivery answer 3), so a role added without it never does; a
// name that is no role (a person) may.
func (m *Manifest) MayDeliver(role string) bool {
	info, ok := asTable(m.Roles[role])
	if !ok {
		return true
	}
	d, _ := info["delivers"].(bool)
	return d
}

// Delivers is whether role is a role of the manifest with delivers = true;
// unlike MayDeliver, a name that is no role does not (reviewer-acl-user §4:
// such a role is never a reviewer).
func (m *Manifest) Delivers(role string) bool {
	info, ok := asTable(m.Roles[role])
	if !ok {
		return false
	}
	d, _ := info["delivers"].(bool)
	return d
}

// ProjectLaunchRules are LaunchRules for a launch in project: a role that
// denies agentbus deliver also denies it after the project's global flag,
// with the project's name (DeliverProjectDenies).
func (m *Manifest) ProjectLaunchRules(role, project string) (ToolRules, error) {
	r, err := m.LaunchRules(role)
	if err != nil {
		return r, err
	}
	var add []string
	if HoldsDeliverDeny(r) {
		add = append(add, DeliverProjectDenies(project)...)
	}
	if holdsAll(r, NotifyWriteDenies) {
		add = append(add, NotifyProjectDenies(project)...)
	}
	if slices.Contains(r.Deny, pastDeny) {
		add = append(add, CreateDenies(project)...)
	}
	for _, d := range add {
		if !slices.Contains(r.Deny, d) {
			r.Deny = append(r.Deny, d)
		}
	}
	if namePattern.MatchString(project) { // the boot reads' --project spelling (security-boot-allow)
		for _, read := range BootReads(role) {
			bare, spelled := "Bash(agentbus "+read+")", "Bash(agentbus --project "+project+" "+read+")"
			if slices.Contains(r.Allow, bare) && !slices.Contains(r.Allow, spelled) {
				r.Allow = append(slices.Clone(r.Allow), spelled)
			}
		}
	}
	if namePattern.MatchString(project) { // its own status and verdicts, after --project
		for _, own := range [][2]string{
			{StatusAllow(role), StatusProjectAllow(role, project)},
			{VerdictAllow(role), VerdictProjectAllow(role, project)},
		} {
			if slices.Contains(r.Allow, own[0]) && !slices.Contains(r.Allow, own[1]) {
				r.Allow = append(slices.Clone(r.Allow), own[1])
			}
		}
	}
	return r, nil
}

// BootReads are the reads a role's boot and wake type, after "agentbus ":
// what waits, the board, the drain of its own commands and its own open
// challenges (security-boot-allow). A role whose rules allow one exactly also
// gets, at launch, its "--project <p>" spelling (ProjectLaunchRules), the one
// the dispatcher's wake line gives. The drain is there in both forms: the
// wake line's --brief one (context-economy §8.1), and the JSON one, kept
// allowed for one release.
func BootReads(role string) []string {
	return []string{"request", "board", "subscribe --drain " + role, "subscribe --drain --brief " + role, "gate " + role}
}

// StatusAllow is a role's allow for its own state (status-allow-wildcard,
// master): only status, only its own name, the state and text free.
func StatusAllow(role string) string { return "Bash(agentbus status " + role + " *)" }

// StatusProjectAllow is StatusAllow after the project's global flag, the
// spelling agents also type: the launch adds it with the launch's project
// to a role whose rules hold StatusAllow, so it names no other project.
func StatusProjectAllow(role, project string) string {
	return "Bash(agentbus --project " + project + " status " + role + " *)"
}

// VerdictAllow is a reviewer's allow for its own verdicts
// (foureyes-verdict-allow, the person): only verdict, with --as its own name
// first, the rest free. The CLI refuses an --as that is not AGENT_BUS_AGENT
// or is given twice (verdictAs), and reads --host and --project after the
// verb as text, so the free part names no other writer, broker or project.
func VerdictAllow(role string) string { return "Bash(agentbus verdict --as " + role + " *)" }

// VerdictProjectAllow is VerdictAllow after the project's global flag, added
// at launch as StatusProjectAllow is.
func VerdictProjectAllow(role, project string) string {
	return "Bash(agentbus --project " + project + " verdict --as " + role + " *)"
}
