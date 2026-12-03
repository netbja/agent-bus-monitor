// Package agentstate judges an agent's state from what its terminal shows,
// for every host and every client (spec 2026-11-10-herdr-exit-design.md,
// 4.3 and 4.9). Detection is per client and kept as data: one profile per
// client in clients/<client>.toml, embedded, with its screen fixtures in
// testdata/screens. Herdr exit step 2a moves today's judgement here from
// dispatch, unchanged; step 2b adds the blocked judgement (blocked.go, 4.3a)
// and background work (background.go, 4.3b) as pure functions nothing calls
// yet.
package agentstate

import (
	"embed"
	"fmt"
	"path"
	"regexp"
	"sort"
	"strings"

	"github.com/BurntSushi/toml"

	"github.com/netbja/agent-bus-monitor/config"
)

//go:embed clients/*.toml
var clientFiles embed.FS

// Profile is one client's data.
type Profile struct {
	Client     string
	Signature  Signature
	Background Background
	// Keys is the attach prefix's status per key, as step 3's probe settled
	// it (spec 4.6): "free" or "bound"; a key not listed is unknown.
	Keys map[string]string
	// LoginSource is where the client's fixed login expiry is read
	// (login-updates §3.4), "" when it has none (it refreshes itself): only
	// LoginClaudeCredentials so far.
	LoginSource string
}

// LoginClaudeCredentials: Claude Code's credentials, their
// refreshTokenExpiresAt (loginexpiry).
const LoginClaudeCredentials = "claude-credentials"

// loginSources are the [login] sources a profile may declare.
var loginSources = map[string]bool{LoginClaudeCredentials: true}

// KeyStatus is key's status for this client: free, bound or unknown (not
// probed, or no profile).
func (p Profile) KeyStatus(key string) string {
	if s, ok := p.Keys[config.CanonicalKey(key)]; ok { // in any case (settings-key-capture (1))
		return s
	}
	return "unknown"
}

type profileFile struct {
	Client    string `toml:"client"`
	Signature struct {
		ANSI      bool     `toml:"ansi"`
		Prompt    string   `toml:"prompt"`
		RuleAbove bool     `toml:"rule_above"`
		BoxEnd    string   `toml:"box_end"`
		Ready     []string `toml:"ready"`
		Busy      []string `toml:"busy"`
		Modal     []string `toml:"modal"`
		Dialog    []string `toml:"dialog"`
		Blocked   []string `toml:"blocked"`
	} `toml:"signature"`
	Background struct {
		Authoritative  []string `toml:"authoritative"`
		Helpers        []string `toml:"helpers"`
		Screen         []string `toml:"screen"`
		DirectHelpers  bool     `toml:"direct_helpers"`
		HelperBranches []string `toml:"helper_branches"`
		HelperArgs     []string `toml:"helper_branch_args"`
		CodeIntelRelay bool     `toml:"code_intel_relay"`
	} `toml:"background"`
	Keys  map[string]string `toml:"keys"`
	Login struct {
		Source string `toml:"source"`
	} `toml:"login"`
}

// parseProfile reads one profile: every key known, the client named as its
// file, every pattern compiling, a Prompt marker present.
func parseProfile(name string, data []byte) (Profile, error) {
	var f profileFile
	md, err := toml.Decode(string(data), &f)
	if err != nil {
		return Profile{}, fmt.Errorf("%s: %w", name, err)
	}
	if u := md.Undecoded(); len(u) > 0 {
		return Profile{}, fmt.Errorf("%s: unknown key %s", name, u[0])
	}
	if f.Client+".toml" != name {
		return Profile{}, fmt.Errorf("%s: client %q is not the file's name", name, f.Client)
	}
	if f.Signature.Prompt == "" {
		return Profile{}, fmt.Errorf("%s: no prompt marker", name)
	}
	compile := func(ps []string) ([]*regexp.Regexp, error) {
		var out []*regexp.Regexp
		for _, p := range ps {
			r, err := regexp.Compile(p)
			if err != nil {
				return nil, fmt.Errorf("%s: %w", name, err)
			}
			out = append(out, r)
		}
		return out, nil
	}
	s := Signature{ANSI: f.Signature.ANSI, RuleAbove: f.Signature.RuleAbove}
	if s.Prompt, err = regexp.Compile(f.Signature.Prompt); err != nil {
		return Profile{}, fmt.Errorf("%s: %w", name, err)
	}
	if f.Signature.BoxEnd == "" {
		return Profile{}, fmt.Errorf("%s: no box_end: the input box cannot be bounded", name)
	}
	if s.BoxEnd, err = regexp.Compile(f.Signature.BoxEnd); err != nil {
		return Profile{}, fmt.Errorf("%s: %w", name, err)
	}
	for _, x := range []struct {
		dst *[]*regexp.Regexp
		src []string
	}{{&s.Ready, f.Signature.Ready}, {&s.Busy, f.Signature.Busy}, {&s.Modal, f.Signature.Modal}, {&s.Dialog, f.Signature.Dialog},
		{&s.Blocked, f.Signature.Blocked}} {
		if *x.dst, err = compile(x.src); err != nil {
			return Profile{}, err
		}
	}
	bg := Background{Authoritative: f.Background.Authoritative, DirectHelpers: f.Background.DirectHelpers, CodeIntelRelay: f.Background.CodeIntelRelay}
	if bg.Helpers, err = compile(f.Background.Helpers); err != nil {
		return Profile{}, err
	}
	if bg.Screen, err = compile(f.Background.Screen); err != nil {
		return Profile{}, err
	}
	if bg.HelperBranches, err = compile(f.Background.HelperBranches); err != nil {
		return Profile{}, err
	}
	if bg.HelperBranchArgs, err = compile(f.Background.HelperArgs); err != nil {
		return Profile{}, err
	}
	seen := map[string]bool{}
	for _, a := range bg.Authoritative {
		switch {
		case !sources[a]:
			return Profile{}, fmt.Errorf("%s: unknown background source %q", name, a)
		case seen[a]:
			return Profile{}, fmt.Errorf("%s: background source %q twice", name, a)
		case a == SourceScreen && len(bg.Screen) == 0:
			return Profile{}, fmt.Errorf("%s: the screen is authoritative with no screen pattern", name)
		}
		seen[a] = true
	}
	keys := make(map[string]string, len(f.Keys)) // stored in the lowercase form KeyStatus looks up
	for k, v := range f.Keys {
		if !config.AttachKeyName(k) {
			return Profile{}, fmt.Errorf("%s: [keys] %q is not a key name (f1-f12, ctrl+<letter>, ctrl+\\, ctrl+])", name, k)
		}
		if v != "free" && v != "bound" {
			return Profile{}, fmt.Errorf("%s: [keys] %s = %q: want free or bound", name, k, v)
		}
		c := config.CanonicalKey(k)
		if _, dup := keys[c]; dup {
			return Profile{}, fmt.Errorf("%s: [keys] %s twice (key names are case-insensitive)", name, c)
		}
		keys[c] = v
	}
	if src := f.Login.Source; src != "" && !loginSources[src] {
		return Profile{}, fmt.Errorf("%s: [login] source %q is not a known source", name, src)
	}
	if len(f.Keys) == 0 {
		keys = f.Keys // none: as read (nil stays nil)
	}
	return Profile{Client: f.Client, Signature: s, Background: bg, Keys: keys, LoginSource: f.Login.Source}, nil
}

// loadProfiles reads every embedded profile.
func loadProfiles() (map[string]Profile, error) {
	entries, err := clientFiles.ReadDir("clients")
	if err != nil {
		return nil, err
	}
	out := map[string]Profile{}
	for _, e := range entries {
		if !strings.HasSuffix(e.Name(), ".toml") {
			continue
		}
		data, err := clientFiles.ReadFile(path.Join("clients", e.Name()))
		if err != nil {
			return nil, err
		}
		p, err := parseProfile(e.Name(), data)
		if err != nil {
			return nil, err
		}
		out[p.Client] = p
	}
	return out, nil
}

// profiles are the embedded profiles; a broken one is a build error caught by
// the package's tests, so it panics at start.
var profiles = func() map[string]Profile {
	p, err := loadProfiles()
	if err != nil {
		panic("agentstate: " + err.Error())
	}
	return p
}()

// Profiles is every client with a profile, by client name.
func Profiles() map[string]Profile {
	out := make(map[string]Profile, len(profiles))
	for k, v := range profiles {
		out[k] = v
	}
	return out
}

// Signatures is each profiled client's screen signature. Only clients probed
// live have a profile; a client without one is unsupported and never
// prompted. Fixtures: testdata/screens.
func Signatures() map[string]Signature {
	out := make(map[string]Signature, len(profiles))
	for k, v := range profiles {
		out[k] = v.Signature
	}
	return out
}

// Clients is the profiled clients' names, sorted.
func Clients() []string {
	out := make([]string, 0, len(profiles))
	for k := range profiles {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}
