package rolecfg

import (
	"path"
	"regexp"
	"slices"
	"strings"

	"github.com/netbja/agent-bus-monitor/filepick"
	"github.com/netbja/agent-bus-monitor/guardrail"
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
	return bashJudgeAll(inner, except, 0)
}

// bashJudgeAll judges each command of a pipeline or a compound line (;, &&,
// ||, |, &, a newline): each runs, so each must be safe (reviewer-codex r2).
// Quotes are not parsed: a separator inside one only adds a command to judge.
func bashJudgeAll(line string, except []string, depth int) string {
	parts := strings.FieldsFunc(strings.NewReplacer("&&", ";", "||", ";", "|", ";", "&", ";", "\n", ";").Replace(line), func(r rune) bool { return r == ';' })
	for _, part := range parts {
		if part = strings.Trim(strings.TrimSpace(part), `'"()`); part == "" { // a quote or a subshell's paren split off
			continue
		}
		if why := bashJudge(part, except, depth); why != "" {
			return why
		}
	}
	return ""
}

// bashJudge is why one command of a Bash rule is dangerous ("").
func bashJudge(inner string, except []string, depth int) string {
	inner = strings.TrimSpace(inner)
	// Claude's * stands for any text, spaces included (Bash(ls*) matches
	// lsof): a rule that starts with one allows any program.
	if inner == "" || strings.HasPrefix(inner, "*") {
		return "allows any command"
	}
	words := strings.Fields(inner)
	// A * inside the first word may name an interpreter or a wrapper (b*
	// matches bash -c ..., e* env git push): any command (foureyes r2).
	if strings.Contains(words[0], "*") && !interpreters[path.Base(strings.TrimRight(words[0], "*"))] { // python3*: its own reason below
		first := globTokens(words[0])
		for _, name := range firstWords() {
			if globsMeet(first, globTokens(name)) {
				return "allows any command (" + words[0] + " matches " + name + ")"
			}
		}
	}
	if w, n := wrapperOf(words); n > 0 && depth < 4 {
		for _, rest := range wrapperArgs(w, words[n:]) {
			if len(rest) == 0 {
				continue
			}
			if why := bashJudge(strings.Join(rest, " "), except, depth+1); why != "" {
				return why + " (through " + w + ")"
			}
		}
		return ""
	}
	if name := path.Base(strings.TrimRight(words[0], "*")); interpreters[name] {
		if len(words) > 2 && words[1] == "-c" && depth < 4 { // its script, unquoted
			script := strings.Trim(strings.Join(words[2:], " "), `'"`)
			if why := bashJudge(script, except, depth+1); why != "" { // the line was split already (bashJudgeAll)
				return why + " (through " + name + " -c)"
			}
		}
		if strings.Contains(inner, "*") {
			return "allows any " + name + " program"
		}
		return ""
	}
	if words[0] == "agentbus" {
		words = agentbusVerb(words)
		inner = strings.Join(words, " ")
	}
	for _, cmd := range DangerousCommands {
		if except != nil && slices.Equal(cmd, except) {
			continue
		}
		if bashCovers(inner, words, cmd) {
			return "covers " + strings.Join(cmd, " ")
		}
	}
	return ""
}

// wrappers run the command that follows their own options; valueOpts are
// the options that take the next word as their value.
var (
	wrappers  = []string{"agentbus run", "env", "sudo", "doas", "timeout", "nohup", "nice", "ionice", "xargs", "time", "command", "exec", "stdbuf", "setsid"}
	valueOpts = map[string][]string{
		"env": {"-u", "-C", "--unset", "--chdir"}, "sudo": {"-u", "-g", "-C", "-h", "-p"}, "timeout": {"-s", "-k", "--signal", "--kill-after"},
		"nice": {"-n", "--adjustment"}, "ionice": {"-c", "-n", "-p"}, "xargs": {"-n", "-I", "-L", "-P", "-d", "-a", "-s", "-E"},
		"agentbus run": {"--mem", "--time"},
	}
)

// firstWords are the program names that run any command: the interpreters
// and the wrappers' first words.
func firstWords() []string {
	var out []string
	for name := range interpreters {
		out = append(out, name)
	}
	slices.Sort(out)
	for _, w := range wrappers {
		if f := strings.Fields(w)[0]; !slices.Contains(out, f) && f != "agentbus" {
			out = append(out, f)
		}
	}
	return out
}

// wrapperOf is the wrapper words starts with and its length in words.
func wrapperOf(words []string) (string, int) {
	for _, w := range wrappers {
		ws := strings.Fields(w)
		if len(words) >= len(ws) && slices.Equal(words[:len(ws)], ws) {
			return w, len(ws)
		}
	}
	return "", 0
}

// wrapperArgs are the readings of the command a wrapper runs: after a --,
// or past its options (and their values), env's NAME=value words and
// timeout's duration. An option it does not know may take the next word as
// its value or not: both readings are returned (fail closed, reviewer-codex
// r2: sudo --user root git push).
func wrapperArgs(w string, args []string) [][]string {
	if i := slices.Index(args, "--"); i >= 0 {
		return [][]string{args[i+1:]}
	}
	duration := w == "timeout"
	for len(args) > 0 {
		a := args[0]
		switch {
		case a == "*":
			return [][]string{args} // a * here may be the command itself
		case strings.HasPrefix(a, "-"):
			if slices.Contains(valueOpts[w], a) && len(args) > 1 {
				args = args[1:]
			} else if !strings.Contains(a, "=") && len(args) > 1 {
				return append(wrapperArgs(w, args[1:]), wrapperArgs(w, args[2:])...)
			}
		case w == "env" && strings.Contains(a, "="):
		case duration:
			duration = false
		default:
			return [][]string{args}
		}
		args = args[1:]
	}
	return [][]string{args}
}

// agentbusVerb drops agentbus's global flags before the verb, in every
// spelling (-p x, --project x, --project=x, -H, --host, --host=): a literal
// value goes, a value with a * stays as * (Claude's * spans words, so it
// may hold the verb: agentbus -p * status allows agentbus -p x deliver y
// status).
func agentbusVerb(words []string) []string {
	out := []string{"agentbus"}
	i := 1
	for i < len(words) {
		w := words[i]
		if w == "-p" || w == "--project" || w == "-H" || w == "--host" {
			if i+1 < len(words) && strings.Contains(words[i+1], "*") {
				out = append(out, "*")
			}
			i += 2
			continue
		}
		if k, v, ok := strings.Cut(w, "="); ok && (k == "--project" || k == "--host" || k == "-p" || k == "-H") {
			if strings.Contains(v, "*") {
				out = append(out, "*")
			}
			i++
			continue
		}
		break
	}
	return append(out, words[i:]...)
}

// optionWildcard: the rule's word after the program is an option and a *
// follows, so the subcommand may be hidden in it (git -C * status allows git
// -C x push y status; rm -i * allows rm -i -rf /).
func optionWildcard(words []string) bool {
	if len(words) < 2 || !strings.HasPrefix(words[1], "-") {
		return false
	}
	for _, w := range words[1:] {
		if strings.Contains(w, "*") {
			return true
		}
	}
	return false
}

// containsRun says whether run appears in words, in a row.
func containsRun(words, run []string) bool {
	for i := 0; i+len(run) <= len(words); i++ {
		if slices.Equal(words[i:i+len(run)], run) {
			return true
		}
	}
	return false
}

// bashCovers says whether rule, read as Claude reads it, allows a command
// line of argv cmd: some line matches both the rule and cmd (alone or with
// arguments). When the rule names cmd's subcommand as a word, options may
// stand between the program and it (git -C * push, agentbus --project=x
// deliver), so cmd with any text there is tried too; without that word, a
// wildcard after the program is an argument of another subcommand (git log
// *), not a way to push.
func bashCovers(rule string, words, cmd []string) bool {
	line := strings.Join(cmd, " ")
	forms := []string{line, line + " *"}
	if len(cmd) > 1 && (containsRun(words, cmd[1:]) || optionWildcard(words)) {
		gap := cmd[0] + " * " + strings.Join(cmd[1:], " ")
		forms = append(forms, gap, gap+" *")
	}
	r := globTokens(rule)
	for _, f := range forms {
		if globsMeet(r, globTokens(f)) {
			return true
		}
	}
	return false
}

// A Bash rule's token: a literal byte, or a * (any text, spaces included).
type globTok struct {
	c    byte
	star bool
}

// globTokens splits a Bash rule as Claude Code reads it: every * is any text.
func globTokens(g string) []globTok {
	var out []globTok
	for i := 0; i < len(g); i++ {
		if g[i] == '*' {
			out = append(out, globTok{star: true})
		} else {
			out = append(out, globTok{c: g[i]})
		}
	}
	return out
}

// globsMeet says whether some text matches both globs.
func globsMeet(a, b []globTok) bool {
	seen := map[[2]int]bool{}
	var meet func(i, j int) bool
	meet = func(i, j int) bool {
		if i == len(a) && j == len(b) {
			return true
		}
		if seen[[2]int{i, j}] {
			return false
		}
		seen[[2]int{i, j}] = true
		if i < len(a) && a[i].star && meet(i+1, j) {
			return true
		}
		if j < len(b) && b[j].star && meet(i, j+1) {
			return true
		}
		if i == len(a) || j == len(b) {
			return false
		}
		x, y := a[i], b[j]
		switch {
		case !x.star && !y.star:
			return x.c == y.c && meet(i+1, j+1)
		case x.star && !y.star:
			return meet(i, j+1) // the * takes y's byte
		case !x.star && y.star:
			return meet(i+1, j)
		}
		return false // two wildcards: skipping either above covers it
	}
	return meet(0, 0)
}

// claudeEditTools are Claude Code's tools that write files.
var claudeEditTools = map[string]bool{"Edit": true, "Write": true, "MultiEdit": true, "NotebookEdit": true}

// GuardedCandidates are files an agent may create that a guardrail glob
// holds though the repository may not track them: the settings files its
// own allows live in, and the guardrail list.
var GuardedCandidates = []string{".claude/settings.json", ".claude/settings.local.json", guardrail.Path}

// ClaudeAllowGuardrail is the globs (the guardrail paths) that a Claude Code
// file-writing allow rule reaches, joined by ", " ("" when none), judged on
// concrete files (foureyes on claude-bp-7 r1: a ** glob is never judged by
// one stand-in): files (the repository's), GuardedCandidates and a stand-in
// per glob, each guarded file matched by the rule as the guardrail matches
// it (filepick.MatchGlob, gitignore: a bare name at any depth, a directory
// covers its files). A bare tool, or a tool with no path, writes every file.
// A path from the filesystem root (//) or the home (~) is in the project
// only through a ** (fail closed: the checkout's place is unknown), judged
// from the first ** on.
func ClaudeAllowGuardrail(rule string, globs, files []string) string {
	rule = strings.TrimSpace(rule)
	tool, arg, hasArg := strings.Cut(rule, "(")
	if !claudeEditTools[tool] {
		return ""
	}
	if hasArg {
		arg = strings.TrimSpace(strings.TrimSuffix(arg, ")"))
	}
	if strings.HasPrefix(arg, "//") || strings.HasPrefix(arg, "~") {
		i := strings.Index(arg, "**")
		if i < 0 {
			return ""
		}
		arg = arg[i:]
	}
	arg = strings.TrimPrefix(arg, "./")
	all := arg == "" || arg == "*" || arg == "**"
	pool := append(append(slices.Clone(files), GuardedCandidates...), standIns(globs)...)
	var hits []string
	for _, g := range globs {
		for _, f := range pool {
			if filepick.MatchGlob(g, f) && (all || filepick.MatchGlob(arg, f)) {
				hits = append(hits, g)
				break
			}
		}
	}
	return strings.Join(hits, ", ")
}

// standIns are one file per glob, its wildcards made a name, so a glob with
// no file yet is still judged.
func standIns(globs []string) []string {
	var out []string
	for _, g := range globs {
		g = charClass.ReplaceAllStringFunc(g, classWitness)
		out = append(out, strings.TrimPrefix(strings.NewReplacer("**", "x", "*", "x", "?", "x").Replace(g), "/"))
	}
	return out
}

// charClass is a glob's [...] class; classWitness is a character it allows
// (reviewer-codex r2: config/[ab].json has config/a.json).
var charClass = regexp.MustCompile(`\[[^\]]+\]`)

func classWitness(class string) string {
	body := class[1 : len(class)-1]
	if strings.HasPrefix(body, "!") || strings.HasPrefix(body, "^") {
		for _, c := range "xyz0_" {
			if !strings.ContainsRune(body, c) {
				return string(c)
			}
		}
		return "q"
	}
	return body[:1]
}
