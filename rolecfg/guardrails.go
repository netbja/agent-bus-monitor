package rolecfg

import (
	"path/filepath"
	"slices"
	"strings"

	"github.com/netbja/agent-bus-monitor/config"
	"github.com/netbja/agent-bus-monitor/guardrail"
	"github.com/netbja/agent-bus-monitor/internal/secretpath"
)

// The guardrail denies (claude-bp-guardrails-plan §2.4, Q1 = A): built at
// each launch of a gated Claude Code role (CheckGate), never committed in the
// managed repository, where a .claude/settings.json would bind the person's
// own sessions too. They spare a coder a wasted round; they are not the
// barrier (a shell still writes any denied path): the merge queue's
// guardrail flag and the person's typed word are (§2.3).

// guardrailDenies are the rules: an Edit deny on each guardrail glob, in
// Claude Code's absolute //path form, under dir (the launch folder) and its
// .worktrees/<task> checkouts; a Read deny on each ignored path that
// secretpath.Is calls a secret; an Edit deny on the role manifest. An Edit
// rule covers the Write tool too: Claude Code never matches a Write(path)
// rule and warns about one at every launch (roles.toml's [tool_rules]). A
// negation, a comment or an empty glob gives none.
func guardrailDenies(dir string, globs, ignored []string, manifest string) []string {
	var out []string
	add := func(r string) {
		if !slices.Contains(out, r) {
			out = append(out, r)
		}
	}
	root := "/" + strings.TrimSuffix(filepath.ToSlash(filepath.Clean(dir)), "/")
	for _, g := range globs {
		g = strings.TrimSpace(g)
		if g == "" || strings.HasPrefix(g, "!") || strings.HasPrefix(g, "#") {
			continue
		}
		// gitignore: a slash at the start or in the middle anchors the line
		// to the root; a name alone matches at any depth.
		anchored := strings.Contains(strings.TrimSuffix(g, "/"), "/")
		g = strings.TrimPrefix(g, "/")
		if g == "" {
			continue
		}
		// A line that names a directory covers what is under it (filepick's
		// MatchGlob, foureyes F1): "ci/" only a directory, so only below it;
		// a line without a trailing ** may be a file or a directory, so both.
		dirOnly := strings.HasSuffix(g, "/")
		g = strings.TrimSuffix(g, "/")
		forms := []string{g + "/**"}
		if strings.HasSuffix(g, "/**") {
			forms = []string{g}
		} else if !dirOnly {
			forms = []string{g, g + "/**"}
		}
		for _, f := range forms {
			if !anchored { // a name matches at any depth, the worktrees' included
				add("Edit(" + root + "/**/" + f + ")")
				continue
			}
			add("Edit(" + root + "/" + f + ")")
			add("Edit(" + root + "/.worktrees/*/" + f + ")")
		}
	}
	for _, rel := range ignored {
		rel = strings.TrimSuffix(strings.TrimSpace(rel), "/")
		if rel == "" || strings.HasPrefix(rel, "/") || strings.Contains(rel, "..") {
			continue
		}
		if _, secret := secretpath.Is(rel); secret {
			add("Read(" + root + "/" + filepath.ToSlash(rel) + ")")
		}
	}
	if manifest != "" {
		if abs, err := filepath.Abs(manifest); err == nil {
			add("Edit(/" + filepath.ToSlash(abs) + ")")
		}
	}
	return out
}

// launchGuardrails are guardrailDenies for project, launched in launchDir
// with the manifest at manifest, under the root of the work tree that holds
// the folder: the guardrail list from the base (origin's, else the local
// branch, the local forge's), the ignored files git lists there. A launch
// folder in no git work tree has nothing to merge: none.
// note says what could not be read: an unreadable list gives the floor's
// denies, never none.
func launchGuardrails(getenv func(string) string, project, manifest string) (denies []string, note string) {
	dir, err := launchDir()
	if err != nil {
		return nil, "guardrail denies: the launch folder cannot be read: none added"
	}
	top, err := gitIn(dir, "rev-parse", "--show-toplevel")
	if err != nil || top == "" {
		return nil, ""
	}
	dir = top // the work tree's root: the globs are relative to it
	base, ok, err := DeliveryBase(getenv, project)
	if err != nil || !ok {
		base, _ = config.Machine(getenv).Get("delivery.base").Value.(string)
	}
	run := func(args ...string) (string, error) { return gitIn(dir, args...) }
	var globs []string
	for _, ref := range []string{"refs/remotes/origin/" + base, "refs/heads/" + base} {
		if _, err := gitIn(dir, "rev-parse", "--verify", "--quiet", ref+"^{commit}"); err != nil {
			continue
		}
		if globs, err = guardrail.Read(run, ref); err == nil {
			break
		}
		globs = nil
	}
	if globs == nil {
		globs, note = guardrail.List(nil), "guardrail denies: "+guardrail.Path+" unreadable at "+base+": the floor's paths only"
	}
	var ignored []string
	if out, err := gitIn(dir, "ls-files", "--others", "--ignored", "--exclude-standard", "--directory", "-z"); err == nil {
		ignored = strings.Split(out, "\x00")
	}
	return guardrailDenies(dir, globs, ignored, manifest), note
}
