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

// StartTable is a project template's [start] table (onboarding-hardening
// §3.1): the person's startup answers, written by agentbus start and kept
// by every rewrite of the template, as its [delivery] base is. Auto nil: no
// answer, today's launch.
type StartTable struct {
	Auto *bool `toml:"auto"`
}

// text is the table as a template holds it: after [delivery], before the
// tabs; "" without an answer.
func (s StartTable) text() string {
	if s.Auto == nil {
		return ""
	}
	return fmt.Sprintf("\n[start]\nauto = %t\n", *s.Auto)
}

// StartFile reads path's [start] table. No file, no table or no key: no
// answer. A file that does not decode, or an auto that is not a boolean, is
// an error naming the file: launching with a mode nobody chose is worse
// than stopping.
func StartFile(path string) (StartTable, error) {
	var tpl struct {
		Start struct {
			Auto any `toml:"auto"`
		} `toml:"start"`
	}
	if _, err := toml.DecodeFile(path, &tpl); err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return StartTable{}, nil
		}
		return StartTable{}, fmt.Errorf("%s: %w", path, err)
	}
	switch v := tpl.Start.Auto.(type) {
	case nil:
		return StartTable{}, nil
	case bool:
		return StartTable{Auto: &v}, nil
	}
	return StartTable{}, fmt.Errorf("%s: [start] auto must be true or false", path)
}

// StartAuto is project's [start] auto: true without an answer (today's
// launch); an unreadable template is StartFile's error.
func StartAuto(env func(string) string, project string) (bool, error) {
	s, err := StartFile(TemplatePath(env, project))
	if err != nil || s.Auto == nil {
		return err == nil, err
	}
	return *s.Auto, nil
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
