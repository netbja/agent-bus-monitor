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
// the command run unasked. rtk's passthrough runners (rtk bypass, its alias
// rtk proxy, rtk run, rtk err, rtk summary, rtk test) run a command given
// after them, and the hook leaves them as they are (security review S1:
// the agents' own instructions say to rerun a command as rtk bypass <cmd>).
// A Claude Code launch therefore emits every Bash(...) deny and ask again
// in each of those forms.
//
// Derived from the lists, never a list of commands: rtk's set of rewritten
// commands changes with its version and its arguments, and a form for a
// command rtk leaves alone matches nothing. It narrows and grants nothing.
// No allow is ever doubled or added for rtk: the runners run an arbitrary
// command, so an allow of rtk ... would allow anything.
//
// A form whose next word is an option (rtk run -c "git push origin dev",
// rtk -v ...) or rtk again (rtk bypass rtk git push ...) can run any command
// whatever its words, so no pattern form matches it (reviewer-codex and
// security, r2): a list holding any Bash rule takes it whole, rtk -*, rtk
// rtk * and rtk <runner> -*, rtk <runner> rtk * for each runner. A deny
// denies those invocations, an ask asks; what agents are told to run, rtk
// bypass <command>, starts with the command and stays outside them.
//
// The guarantee holds while rtk's hook rewrites a denied command by
// prefixing "rtk " and nothing else. It does not cover a runner rtk adds
// later, a command given after a variable assignment (rtk run X=1 git
// push) or a wrapper (rtk bypass timeout 5 git push, nice, nohup, env,
// command: Claude Code strips wrappers only at the input's start), a
// rewrite that renames the command (cat -> rtk read: no deny starts with
// such a word), another rewriting hook, nor the inputs pushdeny.go lists (a
// path to the program, sh -c, an alias). grok, agy, Codex and kimi have no
// rtk hook: their launches are unchanged.

// rtkPrefix is what rtk's hook puts before a command it rewrites.
const rtkPrefix = "rtk "

// rtkRunners are rtk's subcommands that run the command given after them
// unchanged (rtk 1.4.0, probed by security, 1797771677944-0).
var rtkRunners = []string{"bypass", "proxy", "run", "err", "summary", "test"}

// withRTK is rules (a deny or an ask list, never an allow) followed by the
// rtk forms of each Bash(<pattern>) in it, once each: rtk <pattern>, then
// rtk <runner> <pattern> for each runner; then, when it holds a Bash rule,
// the forms that run any command (rtk -*, rtk rtk *, and each runner's). A bare Bash, a rule of another
// tool, a pattern already starting with rtk, and a form already present are
// left alone, so it is idempotent.
func withRTK(rules []string) []string {
	out := slices.Clip(rules)
	forms := []string{rtkPrefix}
	for _, r := range rtkRunners {
		forms = append(forms, rtkPrefix+r+" ")
	}
	add := func(form string) {
		if !slices.Contains(out, form) {
			out = append(out, form)
		}
	}
	bash := false
	for _, d := range rules {
		pattern, ok := strings.CutPrefix(d, "Bash(")
		bash = bash || ok
		if !ok || strings.HasPrefix(pattern, rtkPrefix) {
			continue
		}
		for _, f := range forms {
			add("Bash(" + f + pattern)
		}
	}
	if bash { // a form that runs any command: an option or rtk next (above)
		for _, f := range forms {
			add("Bash(" + f + "-*)")
			add("Bash(" + f + rtkPrefix + "*)")
		}
	}
	return out
}
