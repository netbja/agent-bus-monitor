package rolecfg

import (
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"slices"

	"github.com/BurntSushi/toml"
)

// Auto mode for a project's folder (onboarding-hardening §5): the person's
// answer, saved by agentbus start as the template's [start] auto. true (or
// absent) launches each role as roles.toml says; false launches each in its
// client's ask-before-acting mode: lowered rewrites the options before the
// command line is built. The answer never raises a mode.

// StartAuto is project's [start] auto: true when there is no template, no
// [start] table or no auto key (today's launch). A template that does not
// decode, or an auto that is not a boolean, is an error naming the file:
// launching with a mode nobody chose is worse than stopping.
func StartAuto(env func(string) string, project string) (bool, error) {
	path := TemplatePath(env, project)
	var tpl struct {
		Start struct {
			Auto any `toml:"auto"`
		} `toml:"start"`
	}
	if _, err := toml.DecodeFile(path, &tpl); err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return true, nil
		}
		return false, fmt.Errorf("%s: %w", path, err)
	}
	switch v := tpl.Start.Auto.(type) {
	case nil:
		return true, nil
	case bool:
		return v, nil
	}
	return false, fmt.Errorf("%s: [start] auto must be true or false", path)
}

// lowered is p as auto = false launches it (§5.2): each builtin client's
// option keeps only the values that ask before acting, the rest go to the
// client's default (Codex: sandbox workspace-write, approval on-request,
// reviewer removed so escalations go to the person). An adapter's options
// are its own and stay as they are. The manifest's map is never changed.
func lowered(p Profile) Profile {
	opts := maps.Clone(p.Options)
	if opts == nil {
		opts = map[string]string{}
	}
	keep := func(key string, ok []string, to string) {
		if v, set := opts[key]; set && !slices.Contains(ok, v) {
			if to == "" {
				delete(opts, key)
			} else {
				opts[key] = to
			}
		}
	}
	switch p.Client {
	case "claude-code":
		keep("permission", []string{"default", "manual", "plan"}, "default")
	case "codex":
		keep("sandbox", []string{"read-only", "workspace-write"}, "workspace-write")
		keep("approval", []string{"on-request"}, "on-request")
		keep("reviewer", []string{"user"}, "")
	case "kimi-cli", "agy":
		keep("permission", []string{"default", "plan"}, "")
	case "grok":
		keep("permission", []string{"default", "plan"}, "default")
	default:
		return p
	}
	p.Options = opts
	return p
}
