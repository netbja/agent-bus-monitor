package rolecfg

import (
	"strings"

	"github.com/netbja/agent-bus-monitor/config"
)

// The push denies (guardrail-push-deny, claude-bp-guardrails-plan §2.4): a
// role that does not deliver (every one but master and docs, which deliver
// and promote) gets, at each launch, denies of a direct git push to the
// project's delivery base and to main, in its client's own rule form. Built
// at launch, never committed, like the guardrail denies.
//
// For a plain push they are the barrier: the forge's branch protection here
// refuses only a force-push or a deletion of the base and main, not a direct
// push (the person's correction, 2026-12-20), unless the person sets it to
// require a pull request (agentbus doctor setup prints the steps). A rule
// matches the command's text, not its effect: git -C <dir> push, an env
// prefix, a full path to git, sh -c, an alias, a bare git push on a branch
// tracking the base match none. agentbus enforces them only in the client's
// session; rtk's forms are added at launch (rtkdeny.go).
// Codex and kimi-cli take no deny for one session: the launch says so.

// pushBases are the branches a non-delivering role never pushes to: the
// project's delivery base and main, once each.
func pushBases(base string) []string {
	if base == "" || base == "main" {
		return []string{"main"}
	}
	return []string{base, "main"}
}

// pushDenies are the rules in Claude Code's Bash(...) form, which grok takes
// as is (probed: Claude Code 2.1.353, grok 1.0.92; a * there is any run of
// characters, spaces included, and the rule matches the whole command): the
// branch as the last word or followed by more, as a refspec's destination,
// bare, forced (+) or under refs/heads/; and --all or --mirror, which push every branch.
// A branch whose name only contains the base's (dev-x, coder/dev) matches
// none.
func pushDenies(bases []string) []string {
	var out []string
	for _, b := range bases {
		for _, dst := range []string{" " + b, ":" + b, ":refs/heads/" + b, " refs/heads/" + b, " +" + b, " +refs/heads/" + b} {
			out = append(out, "Bash(git push *"+dst+")", "Bash(git push *"+dst+" *)")
		}
	}
	for _, all := range []string{"--all", "--mirror"} {
		out = append(out, "Bash(git push "+all+"*)", "Bash(git push * "+all+"*)")
	}
	return out
}

// pushFlags are the leading flags agy's prefixes name: none, upstream, force.
var pushFlags = []string{"", "-u ", "--set-upstream ", "-f ", "--force ", "--force-with-lease "}

// pushPrefixDenies are the rules agy can take (agyDeny: an exact prefix,
// matched word by word, probed agy 1.6.0): for each remote of the launch
// folder, each usual leading flag, the branch, HEAD:<branch>, +<branch>, +HEAD:<branch> and <branch>:<branch>;
// and --all, --mirror. A flag after the remote or a refs/heads/ target is
// the stated limit: agy has no wildcard inside a rule.
func pushPrefixDenies(bases, remotes []string) []string {
	var out []string
	for _, r := range remotes {
		for _, f := range pushFlags {
			for _, b := range bases {
				for _, dst := range []string{b, "HEAD:" + b, "+" + b, "+HEAD:" + b, b + ":" + b} {
					out = append(out, "Bash(git push "+f+r+" "+dst+")")
				}
			}
		}
	}
	return append(out, "Bash(git push --all)", "Bash(git push --mirror)")
}

// pushRemotes are the launch folder's git remotes, origin when it has none
// or is no repository.
func pushRemotes() []string {
	dir, err := launchDir()
	if err != nil {
		return []string{"origin"}
	}
	out, err := gitIn(dir, "remote")
	var names []string
	for _, n := range strings.Fields(out) {
		if agyWord(n) {
			names = append(names, n)
		}
	}
	if err != nil || len(names) == 0 {
		return []string{"origin"}
	}
	return names
}

// agyWord: a remote name agyDeny keeps as one word (no *, no parenthesis).
func agyWord(s string) bool { return s != "" && !strings.ContainsAny(s, "*() \t") }

// launchBase is the project's delivery base, else the machine's
// delivery.base (main by default): the base the guardrail denies read too.
func launchBase(getenv func(string) string, project string) string {
	base, ok, err := DeliveryBase(getenv, project)
	if err != nil || !ok {
		base, _ = config.Machine(getenv).Get("delivery.base").Value.(string)
	}
	return base
}
