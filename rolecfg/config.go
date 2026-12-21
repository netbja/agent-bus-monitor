// Package rolecfg loads and validates provider-neutral agent role manifests.
package rolecfg

import (
	"fmt"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"

	"github.com/BurntSushi/toml"
	"github.com/netbja/agent-bus-monitor/bus"
	"github.com/netbja/agent-bus-monitor/models"
)

var (
	namePattern = regexp.MustCompile(`^[a-z][a-z0-9_-]{0,31}$`)
	envPattern  = regexp.MustCompile(`^[A-Z][A-Z0-9_]*$`)
	// sessionIDPattern is a session id the launcher passes to --resume: never
	// dash-led (a flag), never a path, bounded.
	sessionIDPattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,127}$`)
)

// forbiddenEnvRefs are the targets env_refs may never set: the launcher's identity
// and process controls, and every variable that changes how the client or the
// tools it runs load code (dynamic linker, shell, interpreter and git hooks).
var forbiddenEnvRefs = map[string]bool{
	"PATH": true, "HOME": true, "ROLES_TOML": true, "CLAUDE_CODE_SESSION_ID": true,
	"BASH_ENV": true, "ENV": true, "SHELLOPTS": true, "PROMPT_COMMAND": true, "IFS": true,
	"NODE_OPTIONS": true, "NODE_PATH": true, "GIT_SSH": true, "GIT_SSH_COMMAND": true, "GIT_EXEC_PATH": true,
	"GIT_CONFIG_GLOBAL": true, "GIT_CONFIG_SYSTEM": true, "PERL5OPT": true, "PERL5LIB": true,
	"RUBYOPT": true, "RUBYLIB": true, "GIT_DIR": true, "GIT_TEMPLATE_DIR": true, "GIT_ASKPASS": true,
	"SSH_ASKPASS": true, "GIT_PROXY_COMMAND": true, "GIT_EXTERNAL_DIFF": true, "GIT_EDITOR": true,
	"GIT_PAGER": true, "EDITOR": true, "VISUAL": true, "PAGER": true,
}

// GIT_CONFIG covers GIT_CONFIG_COUNT/KEY_n/VALUE_n and GIT_CONFIG_PARAMETERS, which set any git
// option (core.sshCommand, core.hooksPath) and so bypass the names above.
var forbiddenEnvRefPrefixes = []string{"AGENT_BUS_", "AGENT_LAUNCH_", "LD_", "DYLD_", "AGENTBUS_", "PYTHON", "GIT_CONFIG"}

func envRefForbidden(key string) bool {
	if forbiddenEnvRefs[key] {
		return true
	}
	for _, p := range forbiddenEnvRefPrefixes {
		if strings.HasPrefix(key, p) {
			return true
		}
	}
	return false
}

// Manifest is a validated role configuration. Its maps contain decoded TOML
// values; roleOrder preserves the declaration order used by Python's dicts.
type Manifest struct {
	SchemaVersion   int
	Defaults        map[string]interface{}
	Profiles        map[string]interface{}
	Roles           map[string]interface{}
	Adapters        map[string]interface{}
	SharedToolRules ToolRules
	manifestPath    string
	roleOrder       []string
	profileOrder    []string
	observers       []string // kind = "observer" roles, out of roleOrder and Roles (observer.go)
}

// Profile is the resolved, client-ready configuration for one role.
type Profile struct {
	Client          string                 `json:"client"`
	Provider        string                 `json:"provider"`
	Model           string                 `json:"model"`
	Tier            string                 `json:"tier,omitempty"`   // v0.15.2: resolved to Model at launch
	Follow          string                 `json:"follow,omitempty"` // model-follow §3: "generation", Model the floor
	Family          string                 `json:"family,omitempty"` // model-follow §3: a tier's family filter
	Reasoning       string                 `json:"reasoning,omitempty"`
	ReasoningLevels []string               `json:"reasoning_levels,omitempty"`
	Options         map[string]string      `json:"-"`
	OptionsRaw      map[string]interface{} `json:"options"`
	EnvRefs         map[string]string      `json:"env_refs,omitempty"`
	Profile         string                 `json:"profile"`
	Role            string                 `json:"role"`
	Legacy          bool                   `json:"legacy"`
	Skills          []string               `json:"skills"`
	Manifest        string                 `json:"manifest"`
	Adapter         string                 `json:"adapter,omitempty"`
	Pops            bool                   `json:"pops,omitempty"`       // v0.17: pops other roles; spawn rules derived
	Approval        string                 `json:"approval,omitempty"`   // v0.17: "person" = a popping role's session asks before agentbus pop
	ToolRules       ToolRules              `json:"tool_rules,omitzero"`  // v0.17: declared Claude Code rules
	CheckGate       bool                   `json:"check_gate,omitempty"` // claude-bp §1.1: its Stop runs the base's check.sh first
}

// Load reads, validates, and resolves every role in a manifest. Callers should
// pass an absolute path, as the launcher does after resolving ROLES_TOML.
func Load(path string) (*Manifest, error) {
	abs, err := filepath.Abs(path)
	if err != nil {
		return nil, err
	}
	if resolved, err := filepath.EvalSymlinks(abs); err == nil {
		abs = resolved
	}
	var raw map[string]interface{}
	meta, err := toml.DecodeFile(abs, &raw)
	if err != nil {
		return nil, err
	}
	version := 1
	if v, exists := raw["schema_version"]; exists {
		n, ok := v.(int64)
		if !ok || (n != 1 && n != 2) {
			return nil, fmt.Errorf("unsupported schema_version (expected 1 or 2)")
		}
		version = int(n)
	}
	roles, ok := asTable(raw["roles"])
	if !ok {
		return nil, fmt.Errorf("roles must be a table")
	}
	m := &Manifest{
		SchemaVersion: version,
		Roles:         roles,
		manifestPath:  abs,
	}
	if sharedRaw, exists := raw["tool_rules"]; exists {
		m.SharedToolRules, err = parseToolRules("manifest tool_rules", sharedRaw)
		if err != nil {
			return nil, err
		}
	}
	for _, key := range meta.Keys() {
		parts := []string(key)
		if len(parts) >= 2 {
			switch parts[0] {
			case "roles":
				m.roleOrder = appendUnique(m.roleOrder, parts[1])
			case "profiles":
				m.profileOrder = appendUnique(m.profileOrder, parts[1])
			}
		}
	}
	// Inline tables do not always produce group keys in the same form. Add
	// any decoded names not already represented, preserving TOML order where
	// the decoder supplies it and sorting only the otherwise unordered tail.
	appendMissingSorted(&m.roleOrder, roles)
	if err := m.splitObservers(); err != nil {
		return nil, err
	}

	for _, role := range m.roleOrder {
		if !namePattern.MatchString(role) {
			return nil, fmt.Errorf("invalid role name")
		}
		if bus.ReservedSender(role) {
			return nil, fmt.Errorf("role name %q is reserved: agentbus's own asks are sent under it", role)
		}
		info, ok := asTable(roles[role])
		if !ok {
			return nil, fmt.Errorf("role %s must be a table", role)
		}
		if tier, ok := info["tier"].(string); !ok || (tier != "boot" && tier != "pop") {
			return nil, fmt.Errorf("role %s: tier must be boot or pop", role)
		}
		if g, exists := info["check_gate"]; exists { // claude-bp §1.1
			if _, isBool := g.(bool); !isBool {
				return nil, fmt.Errorf("role %s: check_gate must be true or false", role)
			}
		}
		if req, exists := info["required"]; exists { // self-repair 4.2: a closed tab is recreated
			b, isBool := req.(bool)
			if !isBool {
				return nil, fmt.Errorf("role %s: required must be true or false", role)
			}
			if b && info["tier"] == "pop" {
				return nil, fmt.Errorf("role %s: required on a pop role: a pop comes back through master only", role)
			}
		}
		if err := checkAutoPop(role, info); err != nil {
			return nil, err
		}
		if v, exists := info["reviews"]; exists && !ReviewKind(v) {
			return nil, fmt.Errorf(`role %s: reviews must be "code", "security" or "design"`, role)
		}
		if skills, exists := info["skills"]; exists && !validNames(skills) {
			return nil, fmt.Errorf("role %s: invalid skills", role)
		}
		if _, exists := info["fallback_profiles"]; exists && version != 2 {
			return nil, fmt.Errorf("role %s: fallback_profiles needs schema_version 2", role)
		}
		if _, exists := info["alt_profiles"]; exists && version != 2 {
			return nil, fmt.Errorf("role %s: alt_profiles needs schema_version 2", role)
		}
		if _, _, localRules, err := roleRules(role, info); err != nil {
			return nil, err
		} else if err := checkDelivers(role, info, localRules); err != nil {
			return nil, err
		} else if version == 1 {
			rules, err := mergeToolRules(role, m.SharedToolRules, localRules)
			if err != nil {
				return nil, err
			}
			perm, _ := info["permission"].(string)
			if perm == "" || perm == "default" {
				return nil, claudePermissionMissing("role " + role)
			}
			if err := checkAskPermission(role, rules, "claude-code", perm); err != nil {
				return nil, err
			}
		}
	}

	if version == 2 {
		if err := checkKeys(raw, set("schema_version", "defaults", "profiles", "roles", "adapters", "tool_rules"), "manifest"); err != nil {
			return nil, err
		}
		defaultsValue, exists := raw["defaults"]
		if !exists {
			m.Defaults = map[string]interface{}{}
		} else {
			m.Defaults, ok = asTable(defaultsValue)
			if !ok {
				return nil, fmt.Errorf("defaults must be a table")
			}
		}
		if err := checkKeys(m.Defaults, set("profile"), "defaults"); err != nil {
			return nil, err
		}
		profiles, ok := asTable(raw["profiles"])
		if !ok || len(profiles) == 0 {
			return nil, fmt.Errorf("profiles must be a non-empty table")
		}
		m.Profiles = profiles
		appendMissingSorted(&m.profileOrder, profiles)
		for _, name := range m.profileOrder {
			if !namePattern.MatchString(name) {
				return nil, fmt.Errorf("invalid profile name")
			}
			_, ok := asTable(profiles[name])
			if !ok {
				return nil, fmt.Errorf("profile %s must be a table", name)
			}
		}
		if adapters, exists := raw["adapters"]; exists {
			m.Adapters, _ = asTable(adapters)
			for client, a := range m.Adapters { // a models listing is checked used or not (model-detection §3.9)
				t, _ := asTable(a)
				if raw, has := t["models"]; has {
					if argv, ok := stringArray(raw); !ok || len(argv) == 0 || !validArgv(argv) {
						return nil, fmt.Errorf("adapter %s: models must be a non-empty array of strings (the argv that lists its models)", client)
					}
				}
			}
		}
		for _, role := range m.roleOrder {
			if _, err := m.Resolve(role); err != nil {
				return nil, err
			}
			if err := m.checkFallbacks(role); err != nil {
				return nil, err
			}
			if err := m.checkAlternates(role); err != nil {
				return nil, err
			}
		}
		// `gate <role>` in the role's Codex rules file must never allow a
		// gate sub-verb (onboarding-hardening §8.2 item 2).
		for _, role := range m.RulesRoles() {
			if slices.Contains(gateSubVerbs, role) {
				return nil, fmt.Errorf("role %q runs with reviewer_rules = \"on\" but is named like a gate sub-verb: rename it", role)
			}
		}
	}
	return m, nil
}

// Resolve expands one role using the selected/default profile.
func (m *Manifest) Resolve(role string) (Profile, error) { return m.resolve(role, "") }

// ResolveWith expands one role on another profile (schema 2): the role's
// tier and skills, that profile's client, provider, model and options. It is
// what `agentbus swap` launches (v0.15 §6).
func (m *Manifest) ResolveWith(role, profile string) (Profile, error) {
	if profile == "" {
		return m.Resolve(role)
	}
	if m.SchemaVersion != 2 {
		return Profile{}, fmt.Errorf("--profile needs a schema_version 2 manifest")
	}
	return m.resolve(role, profile)
}

// RoleNames is the manifest's roles in declaration order.
func (m *Manifest) RoleNames() []string { return append([]string(nil), m.roleOrder...) }

// ProfileNames is the manifest's profiles in declaration order (none in a
// schema 1 manifest, whose roles carry their model).
func (m *Manifest) ProfileNames() []string {
	if m.SchemaVersion == 1 {
		return nil
	}
	return append([]string(nil), m.profileOrder...)
}

// followKeys checks a profile's follow and family (model-follow §3): follow
// is "generation" and needs an exact, versioned model, the floor (a client
// alias already follows); family filters a tier and needs one.
func followKeys(profile map[string]interface{}, name, model, tier string) (follow, family string, err error) {
	if v, ok := profile["follow"]; ok {
		if follow, _ = v.(string); follow != "generation" {
			return "", "", fmt.Errorf("profile %s: follow must be \"generation\"", name)
		}
		if model == "" { // a tier with a model is refused before: set model or tier
			return "", "", fmt.Errorf("profile %s: follow needs model (the floor), not tier", name)
		}
		if _, versioned := models.SplitID(model); !versioned {
			return "", "", fmt.Errorf("profile %s: follow needs an exact model id with a version: %s is a client alias, which already follows", name, model)
		}
		if !models.WellFormed(model, model) {
			return "", "", fmt.Errorf("profile %s: follow needs an exact model id with a version: %s is not one", name, model)
		}
	}
	if v, ok := profile["family"]; ok {
		family, _ = v.(string)
		if !knownFamily(family) {
			return "", "", fmt.Errorf("profile %s: family must be one of %s", name, strings.Join(familyNames(), ", "))
		}
		if tier == "" {
			return "", "", fmt.Errorf("profile %s: family filters a tier: set tier with it, not model", name)
		}
	}
	return follow, family, nil
}

func knownFamily(f string) bool {
	for _, n := range models.ProviderFamily {
		if n == f {
			return true
		}
	}
	return false
}

func familyNames() []string {
	var out []string
	for _, n := range models.ProviderFamily {
		out = append(out, n)
	}
	sort.Strings(out)
	return out
}

// ProfileFamily is a tier profile's family filter, as declared; "" none.
func (m *Manifest) ProfileFamily(name string) string {
	p, _ := asTable(m.Profiles[name])
	f, _ := p["family"].(string)
	return f
}

// ProfileModel is a profile's provider and its model or tier, as declared
// (models check judges every profile, used or not: model-detection §3.4).
func (m *Manifest) ProfileModel(name string) (provider, model, tier string, ok bool) {
	if m.SchemaVersion == 1 {
		return "", "", "", false
	}
	p, isTable := asTable(m.Profiles[name])
	if !isTable {
		return "", "", "", false
	}
	provider, _ = p["provider"].(string)
	model, _ = p["model"].(string)
	tier, _ = p["tier"].(string)
	return provider, model, tier, true
}

// MaxFallbacks bounds fallback_profiles: an ask question (six options at
// most) must hold them plus "Wait for the reset".
const MaxFallbacks = 3

// Fallbacks is the role's fallback_profiles, in order (schema 2; none in v1).
func (m *Manifest) Fallbacks(role string) []string {
	info, _ := asTable(m.Roles[role])
	names, _ := stringNames(info["fallback_profiles"])
	return names
}

// MaxAlternates bounds alt_profiles, as MaxFallbacks bounds fallbacks.
const MaxAlternates = 3

// Alternates is the role's alt_profiles, in order (schema 2): other profiles
// the role may run on when someone asks for one (pop --profile, a template's
// --profile), the same provider allowed. Never a quota fallback: swap and
// the quota ask read Fallbacks alone (fable-profile-architect).
func (m *Manifest) Alternates(role string) []string {
	info, _ := asTable(m.Roles[role])
	names, _ := stringNames(info["alt_profiles"])
	return names
}

// MayRunOn: profile is "" (the role's own), the role's own, one of its
// fallback_profiles or one of its alt_profiles: the profiles a launch may
// name for role.
func (m *Manifest) MayRunOn(role, profile string) bool {
	if profile == "" {
		return true
	}
	if own, err := m.Resolve(role); err == nil && profile == own.Profile {
		return true
	}
	return slices.Contains(m.Fallbacks(role), profile) || slices.Contains(m.Alternates(role), profile)
}

// checkAlternates: each alternate is a defined profile that resolves for the
// role, not the role's own, not also a fallback, at most MaxAlternates, no
// repeats. The same provider is allowed: an alternate is chosen, it never
// escapes a quota hold.
func (m *Manifest) checkAlternates(role string) error {
	info, _ := asTable(m.Roles[role])
	raw, exists := info["alt_profiles"]
	if !exists {
		return nil
	}
	names, ok := stringNames(raw)
	if !ok {
		return fmt.Errorf("role %s: alt_profiles must be an array of profile names", role)
	}
	if len(names) > MaxAlternates {
		return fmt.Errorf("role %s: at most %d alt_profiles", role, MaxAlternates)
	}
	own, err := m.Resolve(role)
	if err != nil {
		return err
	}
	fallbacks := m.Fallbacks(role)
	seen := map[string]bool{}
	for _, name := range names {
		if seen[name] {
			return fmt.Errorf("role %s: alt profile %s listed twice", role, name)
		}
		seen[name] = true
		if name == own.Profile {
			return fmt.Errorf("role %s: alt profile %s is the role's own profile", role, name)
		}
		if _, ok := m.Profiles[name]; !ok {
			return fmt.Errorf("role %s: unknown alt profile %s", role, name)
		}
		if slices.Contains(fallbacks, name) {
			return fmt.Errorf("role %s: profile %s is both an alt and a fallback profile", role, name)
		}
		if _, err := m.resolve(role, name); err != nil {
			return fmt.Errorf("role %s: alt profile %s: %w", role, name, err)
		}
	}
	return nil
}

// ResumeProfile is the profile a resume recorded on profile runs on
// (resume-record-profile): "" (the role's own) for "" or its own, the
// profile itself for one of its fallback_profiles or alt_profiles (a pop on
// Fable resumes on Fable, fable-profile-architect), and "" with onOwn for
// another profile this manifest defines for the role on the role's own
// client, which a swap --force may have put it on: the session resumes, on
// its own profile, never on the recorded one (a record is a broker key). Any
// other profile is an error: another client's session is not this client's.
func (m *Manifest) ResumeProfile(role, profile string) (run string, onOwn bool, err error) {
	own, err := m.Resolve(role)
	if err != nil {
		return "", false, err
	}
	if profile == "" || profile == own.Profile {
		return "", false, nil
	}
	outside := fmt.Errorf("profile %s is neither %s's own nor one of its fallback_profiles", profile, role)
	if !namePattern.MatchString(profile) {
		return "", false, outside
	}
	if slices.Contains(m.Fallbacks(role), profile) || slices.Contains(m.Alternates(role), profile) {
		if _, err := m.ResolveWith(role, profile); err != nil {
			return "", false, err
		}
		return profile, false, nil
	}
	if ran, err := m.ResolveWith(role, profile); err != nil || ran.Client != own.Client {
		return "", false, outside
	}
	return "", true, nil
}

// checkFallbacks (v0.15 §4): each fallback is a defined profile that resolves
// for the role, not the role's own profile, not on the same provider (it
// would be held too), at most MaxFallbacks, no repeats.
func (m *Manifest) checkFallbacks(role string) error {
	info, _ := asTable(m.Roles[role])
	raw, exists := info["fallback_profiles"]
	if !exists {
		return nil
	}
	names, ok := stringNames(raw)
	if !ok {
		return fmt.Errorf("role %s: fallback_profiles must be an array of profile names", role)
	}
	if len(names) > MaxFallbacks {
		return fmt.Errorf("role %s: at most %d fallback_profiles", role, MaxFallbacks)
	}
	own, err := m.Resolve(role)
	if err != nil {
		return err
	}
	seen := map[string]bool{}
	for _, name := range names {
		if seen[name] {
			return fmt.Errorf("role %s: fallback profile %s listed twice", role, name)
		}
		seen[name] = true
		if name == own.Profile {
			return fmt.Errorf("role %s: fallback profile %s is the role's own profile", role, name)
		}
		if _, ok := m.Profiles[name]; !ok {
			return fmt.Errorf("role %s: unknown fallback profile %s", role, name)
		}
		fb, err := m.resolve(role, name)
		if err != nil {
			return fmt.Errorf("role %s: fallback profile %s: %w", role, name, err)
		}
		if fb.Provider == own.Provider {
			return fmt.Errorf("role %s: fallback profile %s is on the same provider (%s): it would be held too", role, name, own.Provider)
		}
	}
	return nil
}

func (m *Manifest) resolve(role, override string) (Profile, error) {
	infoRaw, exists := m.Roles[role]
	if !exists && m.IsObserver(role) {
		return Profile{}, fmt.Errorf("role %s is an observer: agentbus never launches it", role)
	}
	if !exists {
		return Profile{}, fmt.Errorf("unknown role: %s", role)
	}
	info, ok := asTable(infoRaw)
	if !ok {
		return Profile{}, fmt.Errorf("role %s must be a table", role)
	}
	legacy := m.SchemaVersion == 1
	profileName := "legacy"
	profile := map[string]interface{}{}
	if legacy {
		profile["client"] = "claude-code"
		profile["provider"] = "anthropic"
		profile["model"] = info["model"]
		options := map[string]interface{}{}
		// The legacy Python resolver always includes this key, even when the
		// manifest omits it; the built-in Claude option validation rejects nil.
		options["permission"] = info["permission"]
		if v, ok := info["fallback"]; ok && truthy(v) {
			options["fallback"] = v
		}
		profile["options"] = options
	} else {
		if err := checkKeys(info, set("profile", "tier", "skills", "fallback_profiles", "alt_profiles", "pops", "approval", "delivers", "tool_rules", "required", "auto_pop", "auto_pop_on_approve", "reviews", "check_gate"), "role "+role+" (move execution fields into a profile)"); err != nil {
			return Profile{}, err
		}
		profileNameValue, ok := info["profile"]
		if !ok {
			profileNameValue = m.Defaults["profile"]
		}
		if override != "" {
			profileNameValue = override
		}
		var valid bool
		profileName, valid = profileNameValue.(string)
		rawProfile, profileExists := m.Profiles[profileName]
		if !valid || !profileExists {
			return Profile{}, fmt.Errorf("role %s: unknown or missing profile", role)
		}
		var profileIsTable bool
		profile, profileIsTable = asTable(rawProfile)
		if !profileIsTable {
			return Profile{}, fmt.Errorf("profile %s must be a table", profileName)
		}
		if err := checkKeys(profile, set("client", "provider", "model", "tier", "follow", "family", "reasoning", "reasoning_levels", "options", "env_refs"), "profile "+profileName); err != nil {
			return Profile{}, err
		}
	}
	client, ok := checkedString(profile["client"], "client")
	if !ok {
		return Profile{}, fmt.Errorf("client must be a non-empty string without control characters")
	}
	provider, ok := checkedString(profile["provider"], "provider")
	if !ok {
		return Profile{}, fmt.Errorf("provider must be a non-empty string without control characters")
	}
	// v0.15.2 §10.3: a profile names a tier instead of a model; the launch
	// resolves it from the model table. Never both.
	tier := ""
	if v, exists := profile["tier"]; exists {
		t, ok := v.(string)
		if !ok || !models.ValidTier(t) {
			return Profile{}, fmt.Errorf("tier must be one of frontier, workhorse, fast, legacy")
		}
		if _, both := profile["model"]; both {
			return Profile{}, fmt.Errorf("profile %s: set model or tier, not both", profileName)
		}
		tier = t
	}
	declared, _ := profile["model"].(string)
	follow, family, ferr := followKeys(profile, profileName, declared, tier)
	if ferr != nil {
		return Profile{}, ferr
	}
	model, ok := checkedString(profile["model"], "model")
	if tier != "" {
		model, ok = "", true // resolved at launch
	}
	if !ok {
		return Profile{}, fmt.Errorf("model must be a non-empty string without control characters")
	}
	if strings.HasPrefix(model, "-") {
		return Profile{}, fmt.Errorf("model must not start with '-'")
	}
	if !namePattern.MatchString(client) || !namePattern.MatchString(provider) {
		return Profile{}, fmt.Errorf("invalid client/provider identifier")
	}
	options, exists := profile["options"]
	optionMap := map[string]interface{}{}
	if exists {
		var ok bool
		optionMap, ok = asTable(options)
		if !ok {
			return Profile{}, fmt.Errorf("options must be a table")
		}
	}
	if isBuiltin(client) {
		for key, value := range optionMap {
			// A boolean for agy (agy-client §4.2) and Claude Code (claude-bp §7), made text below.
			if (client == "agy" || client == "claude-code") && key == "sandbox" {
				if _, ok := value.(bool); !ok {
					return Profile{}, fmt.Errorf("%s option sandbox must be true or false", client)
				}
				continue
			}
			if _, ok := checkedString(value, client+" option "+key); !ok {
				return Profile{}, fmt.Errorf("%s option %s must be a non-empty string without control characters", client, key)
			}
		}
	}
	refs := map[string]string{}
	if value, exists := profile["env_refs"]; exists {
		refMap, ok := asTable(value)
		if !ok {
			return Profile{}, fmt.Errorf("env_refs must map environment variable names to source variable names")
		}
		for target, sourceValue := range refMap {
			source, ok := sourceValue.(string)
			if !envPattern.MatchString(target) || !ok || !envPattern.MatchString(source) {
				return Profile{}, fmt.Errorf("env_refs must map environment variable names to source variable names")
			}
			refs[target] = source
		}
	}
	for key := range refs {
		if envRefForbidden(key) {
			return Profile{}, fmt.Errorf("env_refs cannot override launcher identity or process controls")
		}
	}
	reasoningLevelsValue, exists := profile["reasoning_levels"]
	levels := []string{}
	if exists {
		var valid bool
		levels, valid = stringNames(reasoningLevelsValue)
		if !valid {
			return Profile{}, fmt.Errorf("reasoning_levels must be an array of level names")
		}
	}
	reasoning := ""
	if value, exists := profile["reasoning"]; exists {
		var valid bool
		reasoning, valid = checkedString(value, "reasoning")
		if !valid {
			return Profile{}, fmt.Errorf("reasoning must be a non-empty string without control characters")
		}
		if !contains(levels, reasoning) {
			return Profile{}, fmt.Errorf("reasoning requires reasoning_levels declaring support for this model/provider")
		}
	}
	resolved := Profile{
		Client: client, Provider: provider, Model: model, Tier: tier, Follow: follow, Family: family, Reasoning: reasoning,
		ReasoningLevels: levels, Options: map[string]string{}, OptionsRaw: cloneTable(optionMap), EnvRefs: refs,
		Profile: profileName, Role: role, Legacy: legacy, Manifest: m.manifestPath,
	}
	for key, value := range optionMap {
		if text, ok := value.(string); ok {
			resolved.Options[key] = text
		} else if b, ok := value.(bool); ok && (client == "agy" || client == "claude-code") && key == "sandbox" {
			resolved.Options[key] = strconv.FormatBool(b)
		} else if isBuiltin(client) {
			// Builtin option types have already been rejected above.
			return Profile{}, fmt.Errorf("%s option %s must be a non-empty string without control characters", client, key)
		}
	}
	if rawSkills, exists := info["skills"]; exists {
		resolved.Skills, _ = stringNames(rawSkills)
	}
	var err error
	var localRules ToolRules
	if resolved.Pops, resolved.Approval, localRules, err = roleRules(role, info); err != nil {
		return Profile{}, err
	}
	resolved.CheckGate = m.CheckGate(role)
	if resolved.ToolRules, err = mergeToolRules(role, m.SharedToolRules, localRules); err != nil {
		return Profile{}, err
	}
	if err := checkAskPermission(role, resolved.ToolRules, client, resolved.Options["permission"]); err != nil {
		return Profile{}, err
	}
	if client == "claude-code" {
		if err := checkKeys(optionMap, set("permission", "fallback", "autocompact", "sandbox"), "Claude options"); err != nil {
			return Profile{}, err
		}
		if v, _ := optionMap["permission"].(string); v == "" || v == "default" {
			who := "profile " + profileName
			if legacy {
				who = "role " + role
			}
			return Profile{}, claudePermissionMissing(who)
		}
		if v, exists := optionMap["permission"]; exists && v != "default" && v != "acceptEdits" && v != "auto" && v != "bypassPermissions" && v != "manual" && v != "dontAsk" && v != "plan" {
			return Profile{}, fmt.Errorf("unsupported Claude permission")
		}
		if v, exists := optionMap["fallback"]; exists {
			if _, ok := checkedString(v, "fallback"); !ok {
				return Profile{}, fmt.Errorf("fallback must be a non-empty string without control characters")
			}
		}
		if v, exists := optionMap["autocompact"]; exists {
			text, ok := v.(string)
			if !ok {
				return Profile{}, fmt.Errorf("Claude autocompact must be a string (\"auto\", \"400k\", \"1m\")")
			}
			if _, _, err := parseAutoCompact(text); err != nil {
				return Profile{}, err
			}
			// One source for the window: the option, or env_refs, never both.
			if _, set := refs[autoCompactEnv]; set {
				return Profile{}, fmt.Errorf("profile %s sets the auto-compact window twice: options.autocompact and env_refs %s", profileName, autoCompactEnv)
			}
		}
		if reasoning != "" && !contains([]string{"low", "medium", "high", "xhigh", "max"}, reasoning) {
			return Profile{}, fmt.Errorf("unsupported Claude reasoning level")
		}
	} else if client == "codex" {
		if err := checkKeys(optionMap, set("sandbox", "approval", "reviewer", "reviewer_rules"), "Codex options"); err != nil {
			return Profile{}, err
		}
		// reviewer_rules: the launch writes the role's own Codex rules file,
		// and the CLI binds the name to the caller (codex-auto-approve §4 A).
		if v, exists := optionMap["reviewer_rules"]; exists && v != "on" && v != "off" {
			return Profile{}, fmt.Errorf("unsupported Codex reviewer_rules (on or off)")
		}
		if v, exists := optionMap["sandbox"]; exists && v != "read-only" && v != "workspace-write" && v != "danger-full-access" {
			return Profile{}, fmt.Errorf("unsupported Codex sandbox")
		}
		if v, exists := optionMap["approval"]; exists && v != "on-request" && v != "never" {
			return Profile{}, fmt.Errorf("unsupported Codex approval")
		}
		// reviewer: who answers an approval request, Codex's approvals_reviewer
		// (codex 0.169: "user", the default, or "auto_review", what
		// --approve-for-me sets; roles-auto-mode).
		if v, exists := optionMap["reviewer"]; exists && v != "user" && v != "auto_review" {
			return Profile{}, fmt.Errorf("unsupported Codex reviewer")
		}
		if reasoning != "" && !contains([]string{"minimal", "low", "medium", "high", "xhigh", "max", "ultra", "none"}, reasoning) {
			return Profile{}, fmt.Errorf("unsupported Codex reasoning level")
		}
	} else if client == "kimi-cli" {
		if err := checkKeys(optionMap, set("permission"), "Kimi options"); err != nil {
			return Profile{}, err
		}
		if v, exists := optionMap["permission"]; exists && v != "default" && v != "yolo" && v != "auto" && v != "plan" {
			return Profile{}, fmt.Errorf("unsupported Kimi permission")
		}
		if reasoning != "" {
			return Profile{}, fmt.Errorf("kimi-cli adapter has no verified reasoning override; omit reasoning and configure the native model alias")
		}
	} else if client == "grok" { // Grok Build: the values its --help lists (grok 1.0.67)
		if err := checkKeys(optionMap, set("permission"), "Grok options"); err != nil {
			return Profile{}, err
		}
		if v, exists := optionMap["permission"]; exists && v != "default" && v != "acceptEdits" && v != "auto" && v != "dontAsk" && v != "bypassPermissions" && v != "plan" {
			return Profile{}, fmt.Errorf("unsupported Grok permission")
		}
		if reasoning != "" {
			return Profile{}, fmt.Errorf("grok adapter has no verified reasoning levels (--help lists none); omit reasoning")
		}
	} else if client == "agy" { // Antigravity CLI: the values agy 1.5.3's --help lists (agy-client §4.2)
		if err := checkKeys(optionMap, set("permission", "sandbox"), "agy options"); err != nil {
			return Profile{}, err
		}
		if v, exists := optionMap["permission"]; exists && !contains(agyPermissions, v.(string)) {
			return Profile{}, fmt.Errorf("unsupported agy permission")
		}
		if reasoning != "" && !contains(agyEfforts, reasoning) {
			return Profile{}, fmt.Errorf("unsupported agy reasoning level")
		}
	} else {
		adapters, exists := m.rawAdapters()
		if !exists || adapters[client] == nil {
			return Profile{}, fmt.Errorf("unknown client %s: register an adapter", client)
		}
		adapter, ok := asTable(adapters[client])
		if !ok {
			return Profile{}, fmt.Errorf("adapter %s must be a table", client)
		}
		if err := checkKeys(adapter, set("executable", "models"), "adapter "+client); err != nil {
			return Profile{}, err
		}
		if raw, exists := adapter["models"]; exists { // model-detection §3.9: its listing's fixed argv
			if argv, ok := stringArray(raw); !ok || len(argv) == 0 || !validArgv(argv) {
				return Profile{}, fmt.Errorf("adapter %s: models must be a non-empty array of strings (the argv that lists its models)", client)
			}
		}
		executable, ok := checkedString(adapter["executable"], "executable")
		if !ok {
			return Profile{}, fmt.Errorf("executable must be a non-empty string without control characters")
		}
		adapterPath := executable
		if !filepath.IsAbs(adapterPath) {
			adapterPath = filepath.Join(filepath.Dir(m.manifestPath), adapterPath)
		}
		adapterPath = filepath.Clean(adapterPath)
		if canonical, err := filepath.EvalSymlinks(adapterPath); err == nil {
			adapterPath = canonical
		}
		resolved.Adapter = adapterPath
	}
	return resolved, nil
}

// stringArray is a TOML array of strings, any text (an argv), unlike
// stringNames.
func stringArray(value interface{}) ([]string, bool) {
	raw, ok := value.([]interface{})
	if !ok {
		return nil, false
	}
	out := make([]string, len(raw))
	for i, v := range raw {
		if out[i], ok = v.(string); !ok {
			return nil, false
		}
	}
	return out, true
}

// validArgv: every element a non-empty string without control characters.
func validArgv(argv []string) bool {
	for _, a := range argv {
		if _, ok := checkedString(a, "models"); !ok {
			return false
		}
	}
	return true
}

// AdapterModels is an adapter client's model listing (model-detection §3.9):
// the provider its profiles name and the argv, its executable resolved
// against the manifest as executable is.
type AdapterModels struct {
	Client, Provider string
	Argv             []string
}

// AdapterModels are the adapters with a models argv that some profile uses,
// sorted by client; an adapter whose profiles name two providers is an
// error (whose models would it list?).
func (m *Manifest) AdapterModels() ([]AdapterModels, []error) {
	providers := map[string]map[string]bool{}
	for _, name := range m.ProfileNames() {
		p, ok := asTable(m.Profiles[name])
		if !ok {
			continue
		}
		client, _ := p["client"].(string)
		provider, _ := p["provider"].(string)
		if providers[client] == nil {
			providers[client] = map[string]bool{}
		}
		providers[client][provider] = true
	}
	clients := make([]string, 0, len(m.Adapters))
	for c := range m.Adapters {
		clients = append(clients, c)
	}
	sort.Strings(clients)
	var out []AdapterModels
	var errs []error
	for _, client := range clients {
		a, _ := asTable(m.Adapters[client])
		argv, ok := stringArray(a["models"])
		if !ok || len(argv) == 0 || !validArgv(argv) || len(providers[client]) == 0 {
			continue
		}
		if len(providers[client]) > 1 {
			names := make([]string, 0, len(providers[client]))
			for p := range providers[client] {
				names = append(names, p)
			}
			sort.Strings(names)
			errs = append(errs, fmt.Errorf("adapter %s: its profiles name %s: one provider per models listing", client, strings.Join(names, " and ")))
			continue
		}
		var provider string
		for p := range providers[client] {
			provider = p
		}
		exe := argv[0]
		if !filepath.IsAbs(exe) {
			exe = filepath.Clean(filepath.Join(filepath.Dir(m.manifestPath), exe))
		}
		out = append(out, AdapterModels{Client: client, Provider: provider, Argv: append([]string{exe}, argv[1:]...)})
	}
	return out, errs
}

// RoleTier is the role's tier in the manifest ("boot" or "pop"; Load
// validated it), "" for an unknown role.
func (m *Manifest) RoleTier(role string) string {
	info, _ := asTable(m.Roles[role])
	tier, _ := info["tier"].(string)
	return tier
}

// checkGateDefault are the roles gated when roles.toml says nothing: the
// roles that write code (claude-bp §1.1).
var checkGateDefault = map[string]bool{"coder": true, "coder2": true}

// DefaultGated are the roles gated when roles.toml says nothing, sorted: a
// reader that cannot load roles.toml falls back to them (claude-bp §5).
func DefaultGated() []string {
	out := make([]string, 0, len(checkGateDefault))
	for r := range checkGateDefault {
		out = append(out, r)
	}
	sort.Strings(out)
	return out
}

// CheckGate is the role's check_gate (claude-bp §1.1): its Stop runs the
// base's scripts/check.sh before the turn ends, and its request done needs a
// pass at the commit. Absent, on for coder and coder2 only; a name that is no
// role is never gated.
func (m *Manifest) CheckGate(role string) bool {
	info, ok := asTable(m.Roles[role])
	if !ok {
		return false
	}
	if g, exists := info["check_gate"].(bool); exists {
		return g
	}
	return checkGateDefault[role]
}

// RoleRequired is the role's required (self-repair 4.2): its closed tab is
// recreated, where an optional role's is only reported. Absent, false.
func (m *Manifest) RoleRequired(role string) bool {
	info, _ := asTable(m.Roles[role])
	req, _ := info["required"].(bool)
	return req
}

// AutoPopDefaults is each pop role's auto_pop when roles.toml names none
// (auto-pop §5.1 as amended, master 2026-12-08): compiled in, so the rule
// works once this binary is installed, whatever roles.toml the installed
// release reads; roles.toml's auto_pop only overrides it. any for the
// reviewers, docs, architect, coder2 and the ui advisors; off for the roles that act on
// systems (deploy, infra) and the person's own channel (concierge). A role
// not named here, and every boot role, is off.
var AutoPopDefaults = map[string]string{
	"security": "any", "reviewer-codex": "any", "docs": "any", "architect": "any", "coder2": "any",
	"ui-grok": "any", "ui-kimi": "any", "ui-agy": "any",
	"deploy": "off", "infra": "off", "concierge": "off",
}

// RoleAutoPop is the role's auto_pop (auto-pop §5.1): "any" when an
// obligation may start it, else "off". roles.toml's value first (Load
// refused any but any and off), then AutoPopDefaults; a boot role, an
// unknown role or one without a default is off.
func (m *Manifest) RoleAutoPop(role string) string {
	info, ok := asTable(m.Roles[role])
	if !ok || info["tier"] != "pop" {
		return "off"
	}
	v, _ := info["auto_pop"].(string)
	if v == "" {
		v = AutoPopDefaults[role]
	}
	if v == "any" {
		return v
	}
	return "off"
}

// AutoPopOnApproveDefaults is each pop role's auto_pop_on_approve when
// roles.toml names none (auto-pop §3, §5.1 as amended): docs, whose
// approve means "deliver". Every other role, and every boot role, is false.
var AutoPopOnApproveDefaults = map[string]bool{"docs": true}

// RoleAutoPopOnApprove is the role's auto_pop_on_approve (auto-pop §3):
// roles.toml's bool, else AutoPopOnApproveDefaults; false for a boot or
// unknown role.
func (m *Manifest) RoleAutoPopOnApprove(role string) bool {
	info, ok := asTable(m.Roles[role])
	if !ok || info["tier"] != "pop" {
		return false
	}
	if v, ok := info["auto_pop_on_approve"].(bool); ok {
		return v
	}
	return AutoPopOnApproveDefaults[role]
}

// checkAutoPop refuses an auto_pop that is not "any" or "off" (never read
// as off: a silent off would hide the intent, security r2) and an
// auto_pop_on_approve that is not a bool; both are a pop role's alone.
func checkAutoPop(role string, info map[string]any) error {
	v, exists := info["auto_pop"]
	if exists {
		if s, ok := v.(string); !ok || (s != "any" && s != "off") {
			return fmt.Errorf(`role %s: auto_pop must be "any" or "off"`, role)
		}
		if info["tier"] == "boot" {
			return fmt.Errorf("role %s: auto_pop on a boot role: a boot role is never popped", role)
		}
	}
	if v, exists := info["auto_pop_on_approve"]; exists {
		if _, ok := v.(bool); !ok {
			return fmt.Errorf("role %s: auto_pop_on_approve must be true or false", role)
		}
		if info["tier"] == "boot" {
			return fmt.Errorf("role %s: auto_pop_on_approve on a boot role: a boot role is never popped", role)
		}
	}
	return nil
}

// ReviewsDefaults is each role's reviews when roles.toml names none
// (review-diversity §2): compiled in, as AutoPopDefaults, because the
// installed loader refuses a key it does not know, so roles.toml takes the
// key only once a release that reads it is installed. foureyes and
// reviewer-codex review code; security, security; the ui advisors design
// (read-only, never picked for a code PR).
var ReviewsDefaults = map[string]string{
	"foureyes": "code", "reviewer-codex": "code", "security": "security",
	"ui-grok": "design", "ui-kimi": "design", "ui-agy": "design",
}

// ReviewKind: v is a reviews value, "code", "security" or "design".
func ReviewKind(v any) bool {
	s, ok := v.(string)
	return ok && (s == "code" || s == "security" || s == "design")
}

// RoleReviews is what role reviews: roles.toml's reviews (Load refused any
// other value), else ReviewsDefaults; "" for a role that reviews nothing
// and for one the manifest does not hold.
func (m *Manifest) RoleReviews(role string) string {
	info, ok := asTable(m.Roles[role])
	if !ok {
		return ""
	}
	if v, ok := info["reviews"].(string); ok {
		return v
	}
	return ReviewsDefaults[role]
}

// RolesReviewing are the roles that review kind, in the manifest's order:
// review pick's candidates, the first of another family first.
func (m *Manifest) RolesReviewing(kind string) []string {
	var out []string
	for _, role := range m.roleOrder {
		if m.RoleReviews(role) == kind {
			out = append(out, role)
		}
	}
	return out
}

// RolesByTier returns roles in their original manifest order.
func (m *Manifest) RolesByTier(tier string) []string {
	roles := make([]string, 0)
	for _, name := range m.roleOrder {
		info, _ := asTable(m.Roles[name])
		if info["tier"] == tier {
			roles = append(roles, name)
		}
	}
	return roles
}

// Field follows the launcher field action: role fields take precedence over
// resolved profile fields, which take precedence over options.
func (m *Manifest) Field(role, name string) (values []string, ok bool, err error) {
	infoRaw, exists := m.Roles[role]
	if !exists {
		return nil, false, nil
	}
	info, ok := asTable(infoRaw)
	if !ok {
		return nil, false, fmt.Errorf("role %s must be a table", role)
	}
	profile, err := m.Resolve(role)
	if err != nil {
		return nil, false, err
	}
	var value interface{}
	if v, exists := info[name]; exists {
		value, ok = v, true
	} else if v, exists := profileField(profile, name); exists {
		value, ok = v, true
	} else if v, exists := profile.OptionsRaw[name]; exists {
		value, ok = v, true
	}
	if !ok || value == nil {
		return nil, false, nil
	}
	if list, isList := fieldStrings(value); isList {
		return list, true, nil
	}
	return []string{pythonString(value)}, true, nil
}

func profileField(p Profile, name string) (interface{}, bool) {
	switch name {
	case "client":
		return p.Client, true
	case "provider":
		return p.Provider, true
	case "model":
		return p.Model, true
	case "reasoning":
		if p.Reasoning != "" {
			return p.Reasoning, true
		}
	case "reasoning_levels":
		return p.ReasoningLevels, true
	case "profile":
		return p.Profile, true
	case "role":
		return p.Role, true
	case "legacy":
		return p.Legacy, true
	case "skills":
		return p.Skills, true
	case "manifest":
		return p.Manifest, true
	case "adapter":
		if p.Adapter != "" {
			return p.Adapter, true
		}
	case "options":
		return p.OptionsRaw, true
	case "env_refs":
		return p.EnvRefs, true
	}
	return nil, false
}

func (m *Manifest) rawAdapters() (map[string]interface{}, bool) { return m.Adapters, m.Adapters != nil }

func asTable(value interface{}) (map[string]interface{}, bool) {
	if table, ok := value.(map[string]interface{}); ok {
		return table, true
	}
	return nil, false
}

func checkedString(value interface{}, _ string) (string, bool) {
	s, ok := value.(string)
	if !ok || strings.TrimSpace(s) == "" {
		return "", false
	}
	for _, r := range s {
		if r < 32 {
			return "", false
		}
	}
	return s, true
}

func validNames(value interface{}) bool {
	_, ok := stringNames(value)
	return ok
}

func stringNames(value interface{}) ([]string, bool) {
	var raw []interface{}
	switch values := value.(type) {
	case []interface{}:
		raw = values
	case []string:
		return append([]string(nil), values...), allNames(values)
	default:
		return nil, false
	}
	out := make([]string, len(raw))
	for i, v := range raw {
		s, ok := v.(string)
		if !ok || !namePattern.MatchString(s) {
			return nil, false
		}
		out[i] = s
	}
	return out, true
}

func allNames(values []string) bool {
	for _, value := range values {
		if !namePattern.MatchString(value) {
			return false
		}
	}
	return true
}

func fieldStrings(value interface{}) ([]string, bool) {
	switch v := value.(type) {
	case []interface{}:
		out := make([]string, len(v))
		for i, item := range v {
			out[i] = pythonString(item)
		}
		return out, true
	case []string:
		return append([]string(nil), v...), true
	default:
		return nil, false
	}
}

func cloneTable(in map[string]interface{}) map[string]interface{} {
	out := make(map[string]interface{}, len(in))
	for key, value := range in {
		out[key] = value
	}
	return out
}

func checkKeys(table map[string]interface{}, allowed map[string]bool, label string) error {
	if table == nil {
		return fmt.Errorf("%s must be a table", label)
	}
	unknown := make([]string, 0)
	for key := range table {
		if !allowed[key] {
			unknown = append(unknown, key)
		}
	}
	if len(unknown) > 0 {
		sort.Strings(unknown)
		return fmt.Errorf("unknown fields in %s: %s", label, strings.Join(unknown, ", "))
	}
	return nil
}

func set(keys ...string) map[string]bool {
	out := make(map[string]bool, len(keys))
	for _, key := range keys {
		out[key] = true
	}
	return out
}

func appendUnique(list []string, item string) []string {
	for _, existing := range list {
		if existing == item {
			return list
		}
	}
	return append(list, item)
}

func appendMissingSorted(order *[]string, table map[string]interface{}) {
	missing := make([]string, 0)
	for name := range table {
		found := false
		for _, existing := range *order {
			if existing == name {
				found = true
				break
			}
		}
		if !found {
			missing = append(missing, name)
		}
	}
	sort.Strings(missing)
	*order = append(*order, missing...)
}

// claudePermissionMissing refuses a Claude Code launch that would leave its
// mode to defaultMode in ~/.claude/settings.json (claude has no "default"
// mode to pass): the manifest names the mode it wants.
func claudePermissionMissing(who string) error {
	return fmt.Errorf("%s: Claude Code needs an explicit permission, one of acceptEdits, auto, bypassPermissions, manual, dontAsk, plan (none or \"default\" would let defaultMode in ~/.claude/settings.json decide)", who)
}

func isBuiltin(client string) bool {
	return client == "claude-code" || client == "codex" || client == "kimi-cli" || client == "grok" || client == "agy"
}

func contains(values []string, sought string) bool {
	for _, value := range values {
		if value == sought {
			return true
		}
	}
	return false
}

func truthy(value interface{}) bool {
	switch v := value.(type) {
	case nil:
		return false
	case string:
		return v != ""
	case bool:
		return v
	case int64:
		return v != 0
	case float64:
		return v != 0
	case []interface{}:
		return len(v) != 0
	case map[string]interface{}:
		return len(v) != 0
	default:
		return true
	}
}

func pythonString(value interface{}) string {
	switch v := value.(type) {
	case bool:
		if v {
			return "True"
		}
		return "False"
	case []interface{}:
		parts := make([]string, len(v))
		for i, item := range v {
			parts[i] = pythonString(item)
		}
		return "[" + strings.Join(parts, ", ") + "]"
	case map[string]interface{}:
		return fmt.Sprint(v)
	default:
		return fmt.Sprint(value)
	}
}

// RolesUsing is every role whose skills include one of skills, in manifest
// order: the agents to tell when those skills change (a running agent keeps
// the copy it loaded at boot until it invokes the skill again).
func (m *Manifest) RolesUsing(skills []string) []string {
	var out []string
	for _, role := range m.roleOrder {
		p, err := m.Resolve(role)
		if err != nil {
			continue
		}
		for _, s := range p.Skills {
			if contains(skills, s) {
				out = append(out, role)
				break
			}
		}
	}
	return out
}
