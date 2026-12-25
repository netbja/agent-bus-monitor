package main

import (
	"context"
	"errors"
	"fmt"
	"os/exec"
	"regexp"
	"slices"
	"strings"

	"github.com/netbja/agent-bus-monitor/bus"
	"github.com/netbja/agent-bus-monitor/config"
	"github.com/netbja/agent-bus-monitor/health"
	"github.com/netbja/agent-bus-monitor/rolecfg"
)

// A retro row's scope (retro-peer-approval §7.1, step 3): project or
// general, the proposer's tag. general is a claim this check reads in the
// proposer's process, with git on the base: a row whose added text names
// something of this project is read as project. project is never
// challenged. The why names the kind of hit, never its value.

var (
	scopeURL   = regexp.MustCompile(`(?i)\b[a-z][a-z0-9+.-]*://\S+`)
	scopeEmail = regexp.MustCompile(`(?i)\b[a-z0-9._%+-]+@[a-z0-9.-]+\.[a-z]{2,}\b`)
	scopeBusID = regexp.MustCompile(`\b[0-9]{10,20}-[0-9]{1,20}\b`)
	// scopeHost is any DNS name: labels and a last label that starts with a
	// letter (no closed list of top-level domains: reviewer-codex on
	// b1fe0a95). It also matches a file name such as SKILL.md, which only
	// narrows the scope, the safe side; it runs after the path and code
	// checks, so those keep their own why.
	scopeHost     = regexp.MustCompile(`(?i)\b[a-z0-9][a-z0-9-]*(?:\.[a-z0-9-]+)*\.[a-z][a-z0-9-]*[a-z0-9]\b`)
	scopeCamel    = regexp.MustCompile(`^[a-z]+[A-Z][A-Za-z0-9]*$`)
	scopePascal   = regexp.MustCompile(`^[A-Z][a-z0-9]+[A-Z][A-Za-z0-9]*$`)
	scopeSnake    = regexp.MustCompile(`^[A-Za-z0-9]+(?:_[A-Za-z0-9]+)+$`)
	scopeDotted   = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*(?:\.[A-Za-z_][A-Za-z0-9_]*)+$`)
	scopeTokenSep = func(r rune) bool { return strings.ContainsRune(" \t\n`'\"()[]{}<>,;:!?*", r) }
)

// retroScopeMaxTokens bounds the git reads one row costs; a row with more
// distinct words is read as project, never checked in part.
const retroScopeMaxTokens = 128

// retroScopeRead is §7.1's check of a row tagged scope over its added text:
// the scope read and why it was narrowed ("" when it holds).
func retroScopeRead(ctx context.Context, p retroPlusDeps, scope, text string) (string, string) {
	if scope != "general" {
		return scope, ""
	}
	word := func(name string) bool {
		return name != "" && regexp.MustCompile(`(?i)(?:^|[^\pL\pN_-])`+regexp.QuoteMeta(name)+`(?:$|[^\pL\pN_-])`).MatchString(text)
	}
	switch {
	case health.Sensitive(text):
		return "project", "matches a sensitive pattern"
	case scopeURL.MatchString(text):
		return "project", "names a URL"
	case scopeEmail.MatchString(text):
		return "project", "names an e-mail"
	case scopeBusID.MatchString(text):
		return "project", "names a bus id"
	case word(p.Project):
		return "project", "names the project's name"
	}
	if p.People != nil {
		people, err := p.People()
		if err != nil {
			return "project", fmt.Sprintf("could not read the person's names (%v): not proven general", err)
		}
		if slices.ContainsFunc(people, word) {
			return "project", "names a person's name"
		}
	}
	if p.ProjectAgents != nil {
		agents, err := p.ProjectAgents(ctx)
		if err != nil {
			return "project", fmt.Sprintf("could not read the project's agents (%v): not proven general", err)
		}
		if slices.ContainsFunc(agents, word) {
			return "project", "names an agent of this project"
		}
	}
	var tokens []string
	for _, t := range strings.FieldsFunc(text, scopeTokenSep) {
		t = strings.TrimRight(t, ".")
		if len(t) >= 3 && !slices.Contains(tokens, t) {
			tokens = append(tokens, t)
		}
	}
	if len(tokens) > retroScopeMaxTokens { // never a word left unread (reviewer-codex on b1fe0a95)
		return "project", fmt.Sprintf("too many words to check (%d, at most %d): not proven general", len(tokens), retroScopeMaxTokens)
	}
	for _, t := range tokens {
		if p.OnBase != nil && p.OnBase(t) {
			return "project", "names a path of the repository"
		}
	}
	for _, t := range tokens {
		code := scopeCamel.MatchString(t) || scopePascal.MatchString(t) || scopeSnake.MatchString(t) || scopeDotted.MatchString(t)
		if code && p.GrepBase != nil && p.GrepBase(t) {
			return "project", "names an identifier of the code"
		}
	}
	if scopeHost.MatchString(text) {
		return "project", "names a host name"
	}
	return "general", ""
}

// retroTemplateRule is §7.2: in the repository that is the template source
// (agent-bus-monitor: its skills/ and roles/ ship to every project), a row
// read as project must not target skills/ or roles/.
func retroTemplateRule(p retroPlusDeps, row bus.RetroRow) error {
	if p.TemplateSource == nil || !p.TemplateSource() || row.ScopeRead != "project" {
		return nil
	}
	if !strings.HasPrefix(row.File, "skills/") && !strings.HasPrefix(row.File, "roles/") {
		return nil
	}
	why := ""
	if row.Scope == "general" {
		why = " (tagged general, read as project: it " + row.ScopeWhy + ")"
	}
	return fmt.Errorf("a project row cannot target skills/ or roles/ here%s: they ship to every project from this repository; aim it at AGENTS.md, CLAUDE.md or a docs/memory/lessons/ note", why)
}

// gitOnBaseHas says whether path exists on origin/<base>.
func gitOnBaseHas(base string) func(string) bool {
	return func(path string) bool {
		return exec.Command("git", "cat-file", "-e", "origin/"+base+":"+path).Run() == nil
	}
}

// gitGrepBase says whether word is a whole word in origin/<base>'s files. A
// grep that fails for another reason than "not found" reads as found: the
// row is then read as project, never wrongly as general.
func gitGrepBase(base string) func(string) bool {
	return func(w string) bool {
		err := exec.Command("git", "grep", "-q", "-w", "-F", "-e", w, "origin/"+base, "--").Run()
		var ee *exec.ExitError
		return err == nil || !(errors.As(err, &ee) && ee.ExitCode() == 1)
	}
}

// templateSourceOnBase: the base holds roles.toml, scripts/bootstrap and
// the agent-bus skill, as agent-bus-monitor does.
func templateSourceOnBase(base string) func() bool {
	return func() bool {
		has := gitOnBaseHas(base)
		return has("roles.toml") && has("scripts/bootstrap") && has("skills/agent-bus/SKILL.md")
	}
}

// agentsReader reads the project's {p}:agents: (*bus.Bus).Agents, on the
// broker the command runs on.
type agentsReader func(context.Context) (map[string]bus.AgentSnapshot, error)

// projectAgentsOf are the agents that read finds registered and that are not
// roles of roles.toml: names of this project alone.
func projectAgentsOf(read agentsReader, getenv func(string) string) func(context.Context) ([]string, error) {
	return func(ctx context.Context) ([]string, error) {
		path, err := rolecfg.ManifestPath(getenv)
		if err != nil {
			return nil, err
		}
		m, err := rolecfg.Load(path)
		if err != nil {
			return nil, err
		}
		snaps, err := read(ctx)
		if err != nil {
			return nil, err
		}
		var out []string
		for name := range snaps {
			if _, role := m.Roles[name]; !role {
				out = append(out, name)
			}
		}
		slices.Sort(out)
		return out, nil
	}
}

// peopleOf are the person's names this machine records: identity.as and
// person.name, machine keys read as every other reader of them does
// (config.Machine: the env, config.toml, busmon.toml), never through
// config.ProjectValue, which panics on a key that is not a Project key
// (retro-propose-panic). A name that could not be read is an error, never
// "no name": a file that cannot be read or does not parse, a value the
// registry refuses in a file or the env, a key the registry lacks. The row
// is then read as project. The error names the file and key, never a value.
func peopleOf(getenv func(string) string) func() ([]string, error) {
	keys := []string{"identity.as", "person.name"}
	return func() ([]string, error) {
		r := config.Machine(getenv)
		for _, w := range r.Warnings() {
			if w.Key == "" || slices.Contains(keys, w.Key) {
				return nil, errors.New(w.String())
			}
		}
		var out []string
		for _, k := range keys {
			if _, ok := config.Lookup(k); !ok {
				return nil, fmt.Errorf("no setting %s", k)
			}
			g := r.Get(k)
			if g.Invalid {
				return nil, fmt.Errorf("%s: %s refused", g.Source, k)
			}
			if v, _ := g.Value.(string); strings.TrimSpace(v) != "" {
				out = append(out, strings.TrimSpace(v))
			}
		}
		return out, nil
	}
}
