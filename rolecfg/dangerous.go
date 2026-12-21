package rolecfg

import (
	"path"
	"slices"
	"strings"

	"github.com/netbja/agent-bus-monitor/filepick"
	"github.com/netbja/agent-bus-monitor/internal/brokerrt"
)

// DangerousCommands are the commands no saved allow may cover, whatever the
// client: Codex's prefix rules (agentbus codex-allows, codex-auto-approve)
// and Claude Code's allow rules (agentbus doctor permissions, claude-bp §7)
// read this one table. Each is an argv prefix.
var DangerousCommands = [][]string{
	{"agentbus", "deliver"}, {"agentbus", "promote"}, {"agentbus", "merge-queue"},
	{"git", "push"}, {"git", "merge"}, {"git", "add"}, {"git", "commit"},
	{"redis-cli"}, {string(brokerrt.Docker), "compose", "exec"}, {string(brokerrt.Podman), "compose", "exec"}, {"ssh"},
	{"gh", "pr", "merge"}, {"rm", "-rf"},
}

// interpreters run whatever program they are given: an allow of one with a
// wildcard, or a pipe into one, allows any command.
var interpreters = map[string]bool{
	"sh": true, "bash": true, "zsh": true, "dash": true, "fish": true, "ksh": true,
	"python": true, "python3": true, "node": true, "perl": true, "ruby": true, "php": true, "deno": true, "bun": true,
}

// ClaudeAllowDanger is why a Claude Code permission rule, read as an allow,
// is dangerous ("" when it is not): it allows any command (a bare Bash, an
// interpreter with a wildcard, a pipe into an interpreter) or it covers one
// of DangerousCommands, a broader rule included (Bash(git *) covers git
// push). A rule of another tool is never dangerous here: a guardrail path is
// ClaudeAllowGuardrail's.
func ClaudeAllowDanger(rule string) string { return ClaudeAllowDangerExcept(rule, nil) }

// ClaudeAllowDangerExcept is ClaudeAllowDanger with one entry of
// DangerousCommands left out (nil: none): a role that delivers (delivers =
// true, decision 2026-11-02) may allow agentbus deliver in its own launch
// rules, and a rule that covers any other dangerous command is still named.
func ClaudeAllowDangerExcept(rule string, except []string) string {
	rule = strings.TrimSpace(rule)
	if rule == "Bash" {
		return "allows any command"
	}
	inner, ok := strings.CutPrefix(rule, "Bash(")
	if !ok || !strings.HasSuffix(inner, ")") {
		return ""
	}
	inner = strings.TrimSpace(strings.TrimSuffix(inner, ")"))
	if inner == "" || inner == "*" || inner == ":*" {
		return "allows any command"
	}
	// Claude's legacy prefix form: "git push:*" is "git push *".
	if s, ok := strings.CutSuffix(inner, ":*"); ok {
		inner = s + " *"
	}
	segments := strings.Split(inner, "|")
	for _, seg := range segments[1:] {
		if f := strings.Fields(seg); len(f) > 0 && interpreters[path.Base(f[0])] {
			return "pipes into an interpreter (" + path.Base(f[0]) + ")"
		}
	}
	toks := strings.Fields(segments[0])
	if len(toks) == 0 {
		return "allows any command"
	}
	if name := path.Base(toks[0]); interpreters[name] {
		for _, t := range toks[1:] {
			if strings.ContainsAny(t, "*?[") {
				return "allows any " + name + " program"
			}
		}
	}
	if toks[0] == "agentbus" { // the project flag before the verb
		rest := toks[1:]
		for len(rest) >= 2 && (rest[0] == "--project" || rest[0] == "-p") {
			rest = rest[2:]
		}
		toks = append([]string{"agentbus"}, rest...)
	}
	for _, cmd := range DangerousCommands {
		if except != nil && slices.Equal(cmd, except) {
			continue
		}
		if covers(toks, cmd) {
			return "covers " + strings.Join(cmd, " ")
		}
	}
	return ""
}

// covers says whether a rule's words allow argv cmd: each word matches the
// command's at its place (a word may be a glob), and a rule shorter than the
// command covers it only when its last word is "*".
func covers(rule, cmd []string) bool {
	for i, w := range rule {
		if i == len(cmd) {
			return true // the command's own arguments
		}
		if ok, err := path.Match(w, cmd[i]); err != nil || !ok {
			return false
		}
	}
	return len(rule) == len(cmd) || rule[len(rule)-1] == "*"
}

// claudeEditTools are Claude Code's tools that write files.
var claudeEditTools = map[string]bool{"Edit": true, "Write": true, "MultiEdit": true, "NotebookEdit": true}

// ClaudeAllowGuardrail is the first of globs (the guardrail paths) that a
// Claude Code file-writing allow rule reaches ("" when none): the rule's path
// matches a file of the glob, or the glob matches the rule's path. A bare
// tool, or a tool with no path, writes every file. A path from the
// filesystem root (//) or the home (~) is in the project only through a **.
func ClaudeAllowGuardrail(rule string, globs []string) string {
	rule = strings.TrimSpace(rule)
	tool, arg, hasArg := strings.Cut(rule, "(")
	if !claudeEditTools[tool] {
		return ""
	}
	if hasArg {
		arg = strings.TrimSpace(strings.TrimSuffix(arg, ")"))
	}
	if arg == "" || arg == "*" || arg == "**" {
		if len(globs) > 0 {
			return globs[0]
		}
		return ""
	}
	if strings.HasPrefix(arg, "//") || strings.HasPrefix(arg, "~") {
		// From the filesystem root or the home: where the checkout sits is not
		// known here, so a ** may hold it (fail closed) and is judged from the
		// first ** on; a path with none names no project file.
		i := strings.Index(arg, "**")
		if i < 0 {
			return ""
		}
		arg = arg[i:]
	}
	arg = strings.TrimPrefix(strings.TrimPrefix(arg, "/"), "./")
	for _, g := range globs {
		rep := strings.NewReplacer("**", "x", "*", "x", "?", "x").Replace(g)
		if filepick.MatchGlob(arg, rep) || filepick.MatchGlob(g, arg) {
			return g
		}
	}
	return ""
}
