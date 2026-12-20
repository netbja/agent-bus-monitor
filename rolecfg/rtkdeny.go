package rolecfg

import (
	"slices"
	"strings"
)

// The rtk forms (tools-t0, tools-token-study §4.1). rtk's Claude Code hook
// rewrites a Bash command to "rtk <command>", and Claude Code matches its
// permission rules against the rewritten input; rtk is not among the
// wrappers it strips (timeout, nice, nohup...). So Bash(git push *dev) no
// longer matches what runs: security's curl, wget and the push denies stop
// denying, and an ask (infra's ansible-playbook) stops asking, which lets
// the command run unasked. A Claude Code launch therefore emits every
// Bash(...) deny and ask a second time with the rtk prefix.
//
// Derived from the lists, never a list of words: rtk's set of rewritten
// commands changes with its version and its arguments, and a double for a
// command rtk leaves alone matches nothing. It narrows and grants nothing.
// No allow is ever doubled or added for rtk: rtk err, rtk test, rtk summary
// run an arbitrary command, so an allow of rtk ... would allow anything.
//
// The guarantee holds while rtk's hook rewrites a denied command by
// prefixing "rtk " and nothing else. It does not cover a rewrite that
// renames the command (cat -> rtk read: no deny starts with such a word),
// another rewriting hook, nor the inputs pushdeny.go lists (a path to the
// program, sh -c, an alias). grok, agy, Codex and kimi have no rtk hook:
// their launches are unchanged.

// rtkPrefix is what rtk's hook puts before a command it rewrites.
const rtkPrefix = "rtk "

// withRTK is rules (a deny or an ask list, never an allow) followed by the
// rtk form of each Bash(<pattern>) in it, once each: a bare Bash, a rule of
// another tool, a pattern already in the rtk form, and a double already
// present are left alone, so it is idempotent.
func withRTK(rules []string) []string {
	out := slices.Clip(rules)
	for _, d := range rules {
		pattern, ok := strings.CutPrefix(d, "Bash(")
		if !ok || strings.HasPrefix(pattern, rtkPrefix) {
			continue
		}
		if double := "Bash(" + rtkPrefix + pattern; !slices.Contains(out, double) {
			out = append(out, double)
		}
	}
	return out
}
