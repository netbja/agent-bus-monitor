package rolecfg

import (
	"path"
	"slices"
	"strings"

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

// interpreters run whatever program they are given: an allow of one is
// clean only with a literal script and no option (python3 scripts/gen.py);
// a pipe into one runs what comes through it.
var interpreters = map[string]bool{
	"sh": true, "bash": true, "zsh": true, "dash": true, "fish": true, "ksh": true,
	"python": true, "python3": true, "node": true, "perl": true, "ruby": true, "php": true, "deno": true, "bun": true,
}

// wrappers run another program, named in their arguments: an allow of one
// is never provably narrow (master on claude-bp-7 r2). agentbus run is
// judged apart: its exact form is known.
var wrappers = map[string]bool{
	"env": true, "sudo": true, "doas": true, "su": true, "runuser": true, "timeout": true, "nohup": true,
	"nice": true, "ionice": true, "chrt": true, "taskset": true, "prlimit": true, "xargs": true, "parallel": true,
	"time": true, "command": true, "builtin": true, "exec": true, "eval": true, "source": true, ".": true,
	"stdbuf": true, "setsid": true, "unbuffer": true, "script": true, "flock": true, "watch": true, "find": true,
	"chroot": true, "nsenter": true, "unshare": true, "firejail": true, "systemd-run": true, "busybox": true,
	"strace": true, "ltrace": true, "gdb": true,
	// The shell's own words run the command that follows them (if git push;
	// then ...; fi, ! git push).
	"!": true, "if": true, "then": true, "else": true, "elif": true, "while": true, "until": true,
	"do": true, "for": true, "case": true, "select": true, "function": true, "coproc": true,
}

// unparsed is the shell syntax, outside quotes, a rule is never judged
// through: a substitution or an expansion ($ and `), a redirection, an
// escape, a subshell or a group, a newline, and the shell's own globs (? [ ]
// { }, expanded against file names: rm -r? may run rm -rf). A # that starts
// a word (a comment) is not parsed either.
const unparsed = "`$<>\\(){}?[]\n"

// ClaudeAllowDanger is why a Claude Code permission rule, read as an allow,
// is dangerous ("" when it is not). The invariant (master on claude-bp-7
// r2): a Bash allow is clean only if it is provably narrow, each of its
// commands a literal program that runs no other program and covers none of
// DangerousCommands. Everything else is flagged: syntax it does not parse, a
// wildcard in the program position, an interpreter with an option or a
// wildcard, a wrapper, an agentbus option it does not know. Doctor is
// advisory: a rule flagged too much costs a line, one missed the guarantee.
// A rule of another tool is never dangerous here: a guardrail path is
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
	cmds, bad := lexBash(inner)
	if bad != "" {
		return "not parsed (" + bad + ")"
	}
	if len(cmds) == 0 {
		return "allows any command"
	}
	for _, c := range cmds {
		if c.piped && len(c.words) > 0 && interpreters[path.Base(c.words[0])] {
			return "pipes into an interpreter (" + path.Base(c.words[0]) + ")"
		}
	}
	// Each command of a pipeline or a compound line runs, so each must be
	// clean (reviewer-codex r2).
	for _, c := range cmds {
		if why := bashJudge(c.words, except); why != "" {
			return why
		}
	}
	return ""
}

// A command of a Bash rule: its words, quotes removed, and whether a pipe
// feeds it.
type bashCmd struct {
	words []string
	piped bool
}

// lexBash splits a Bash rule into its commands (at ;, &, &&, ||, |) and
// their words, as the shell reads a line it can read exactly: '...' is
// literal, "..." is literal when it holds no $, ` or \, and quotes join a
// word (gi"t" is git). Anything else (unparsed, an unclosed quote, a #
// that starts a word) is returned as bad (fail closed). A * stays a *:
// Claude reads it as any text, inside quotes too.
func lexBash(s string) ([]bashCmd, string) {
	var (
		cmds         []bashCmd
		cur          []string
		word         strings.Builder
		inWord, pipe bool
	)
	endWord := func() {
		if inWord {
			cur = append(cur, word.String())
			word.Reset()
			inWord = false
		}
	}
	endCmd := func(nextPiped bool) {
		endWord()
		if len(cur) > 0 { // ls; ends with an empty command
			cmds = append(cmds, bashCmd{words: cur, piped: pipe})
		}
		cur, pipe = nil, nextPiped
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch {
		case c == ' ' || c == '\t':
			endWord()
		case c == ';':
			endCmd(false)
		case c == '&' || c == '|':
			double := i+1 < len(s) && s[i+1] == c
			if double {
				i++
			}
			endCmd(c == '|' && !double)
		case c == '\'':
			j := strings.IndexByte(s[i+1:], '\'')
			if j < 0 {
				return nil, "an unclosed quote"
			}
			word.WriteString(s[i+1 : i+1+j])
			inWord, i = true, i+1+j
		case c == '"':
			j := strings.IndexByte(s[i+1:], '"')
			if j < 0 {
				return nil, "an unclosed quote"
			}
			body := s[i+1 : i+1+j]
			if k := strings.IndexAny(body, "$`\\"); k >= 0 {
				return nil, "shell syntax " + body[k:k+1] + " inside double quotes"
			}
			word.WriteString(body)
			inWord, i = true, i+1+j
		case c == '#' && !inWord:
			return nil, "a comment"
		case strings.IndexByte(unparsed, c) >= 0:
			if c == '\n' {
				return nil, "shell syntax newline"
			}
			return nil, "shell syntax " + string(c)
		default:
			word.WriteByte(c)
			inWord = true
		}
	}
	endCmd(false)
	return cmds, ""
}

// bashJudge is why one command of a Bash rule is not provably narrow ("").
func bashJudge(words []string, except []string) string {
	// Claude's * stands for any text, spaces included: a * in or before the
	// first word may name any program (b* is bash -c ...).
	if len(words) == 0 || strings.Contains(words[0], "*") {
		return "allows any command (wildcard in the program position)"
	}
	if strings.Contains(words[0], "=") {
		return "not parsed (an assignment before the program)"
	}
	// A program named by its path is that program, on every path below
	// (foureyes r3: /usr/bin/git push, ./agentbus deliver).
	words = append([]string{path.Base(words[0])}, words[1:]...)
	name := words[0]
	if wrappers[name] {
		return "runs other programs (" + name + ")"
	}
	inner := strings.Join(words, " ")
	if interpreters[name] {
		if len(words) < 2 || strings.HasPrefix(words[1], "-") || strings.Contains(inner, "*") {
			return "runs other programs (" + name + ")"
		}
		return "" // a literal script, no option: that file runs
	}
	if name == "agentbus" {
		var bad string
		if words, bad = agentbusVerb(words); bad != "" {
			return "not parsed (agentbus option " + bad + " before the verb)"
		}
		inner = strings.Join(words, " ")
		if len(words) > 1 && words[1] == "run" {
			rest, ok := agentbusRunCommand(words[2:])
			if !ok {
				return "runs other programs (agentbus run)"
			}
			return bashJudge(rest, except) // rest is shorter: this ends
		}
	}
	for _, cmd := range DangerousCommands {
		if except != nil && slices.Equal(cmd, except) {
			continue
		}
		if bashCovers(inner, words, cmd) {
			return "covers " + strings.Join(cmd, " ")
		}
	}
	if name == "agentbus" && bashCovers(inner, words, []string{"agentbus", "run"}) { // agentbus -p * status
		return "runs other programs (agentbus run)"
	}
	if name != "agentbus" && optionBeforeSubcommand(words) { // agentbus's global flags are parsed above
		return "not parsed (an option before " + name + "'s subcommand)"
	}
	if name == "rm" {
		for _, w := range words[1:] {
			if w == "--" {
				break
			}
			if strings.HasPrefix(w, "-") && !rmSafeOptions[w] {
				return "covers rm -rf (rm option " + w + ")"
			}
		}
	}
	return ""
}

// rmSafeOptions are rm's options that neither recurse nor force: any other
// may be part of rm -rf (-r -f, -fr, --recursive --force).
var rmSafeOptions = map[string]bool{"-i": true, "-I": true, "-v": true, "-iv": true, "-vi": true, "--interactive": true, "--verbose": true}

// optionBeforeSubcommand says whether an option stands before the
// subcommand of a program that heads a dangerous command of more than one
// word (git push, gh pr merge, docker compose exec): its value is not
// parsed, and the subcommand may follow it (reviewer-codex r4: docker
// compose -f compose.yml exec). The scan stops at the first word that leaves
// every such command, or at a wildcard (bashCovers judges it).
func optionBeforeSubcommand(words []string) bool {
	var cands [][]string
	for _, cmd := range DangerousCommands {
		if len(cmd) > 1 && cmd[0] == words[0] && !strings.HasPrefix(cmd[1], "-") {
			cands = append(cands, cmd)
		}
	}
	for depth := 1; depth < len(words) && len(cands) > 0; depth++ {
		w := words[depth]
		if strings.HasPrefix(w, "-") {
			return true
		}
		if strings.Contains(w, "*") {
			return false
		}
		var next [][]string
		for _, cmd := range cands {
			if len(cmd) > depth+1 && cmd[depth] == w { // the whole command named: bashCovers flagged it
				next = append(next, cmd)
			}
		}
		cands = next
	}
	return false
}

// agentbusRunCommand is the command agentbus run runs, read from its exact
// form only (runcap.go): its own options (--cap, --test-broker, and --mem,
// --time, --cpu with a literal value), then --, then a command. Anything
// else is not known (false).
func agentbusRunCommand(args []string) ([]string, bool) {
	for i := 0; i < len(args); i++ {
		a := args[i]
		switch {
		case a == "--":
			return args[i+1:], i+1 < len(args)
		case a == "--cap" || a == "--test-broker":
		case (a == "--mem" || a == "--time" || a == "--cpu") && i+1 < len(args) && !strings.Contains(args[i+1], "*"):
			i++
		default:
			return nil, false
		}
	}
	return nil, false
}

// agentbusVerb drops agentbus's global flags before the verb, in every
// spelling (-p x, --project x, --project=x, -H, --host, --host=): a literal
// value goes, a value with a * stays as * (Claude's * spans words, so it
// may hold the verb: agentbus -p * status allows agentbus -p x deliver y
// status). Another option before the verb is returned as bad: it is not
// parsed (fail closed).
func agentbusVerb(words []string) ([]string, string) {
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
		if strings.HasPrefix(w, "-") {
			return nil, w
		}
		break
	}
	return append(out, words[min(i, len(words)):]...), ""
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

// A glob's token: a literal character, a * (any text; in a Bash rule, spaces
// included) or one character (a path segment's ? or [class]).
type globTok struct {
	c         rune
	star, one bool
	class     string // a [class] (one is set): the characters it allows
}

// globTokens splits a Bash rule as Claude Code reads it: every * is any text.
func globTokens(g string) []globTok {
	var out []globTok
	for _, r := range g {
		if r == '*' {
			out = append(out, globTok{star: true})
		} else {
			out = append(out, globTok{c: r})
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
			return oneMeet(x, y) && meet(i+1, j+1)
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

// ClaudeAllowGuardrail is the globs (the guardrail paths) that a Claude Code
// file-writing allow rule reaches, joined by ", " ("" when none): a glob is
// reached when some path matches both, the rule as Claude Code reads an
// allow (gitignore syntax: a pattern holding a / is anchored at the
// agent's directory, the worktree root, a bare name matches at any depth;
// a pattern that matches a directory matches the files under it) and
// the glob as the guardrail reads it (filepick.MatchGlob: a name with no /
// at any depth, a directory covers its files). The intersection is exact,
// never judged on sample files (foureyes r1, F2), with one widening that
// fails closed: two [class]es are taken to share a character. files, the
// repository's at the base (nil when unread), only narrow one case: a path
// tracked as a file is not a directory, so nothing is under it (an Edit or
// Write cannot delete it to make one). A bare tool, or a tool with no path,
// writes every file. A path from the filesystem root (//) or the home (~) is
// in the project only through a ** (the checkout's place is unknown), judged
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
	tracked := map[string]bool{}
	for _, f := range files {
		tracked[f] = true
	}
	r := pathPattern(arg, true, tracked)
	var hits []string
	for _, g := range globs {
		g = strings.TrimSpace(g)
		if g == "" || strings.HasPrefix(g, "#") || strings.HasPrefix(g, "!") { // a negation alone guards nothing
			continue
		}
		if segsMeet(r, pathPattern(g, false, tracked)) {
			hits = append(hits, g)
		}
	}
	return strings.Join(hits, ", ")
}

// A path pattern's segment: ** (any number of segments), or a glob of one
// segment, its tokens a literal character, a * (any text) or one character.
type pathSeg struct {
	any  bool
	toks []globTok
}

// pathPattern reads a pattern as segments, rooted when it holds a / (a
// leading / or ./ included), else a name at any depth: a guard as
// filepick.MatchGlob reads it, and a rule as Claude Code reads an allow
// (gitignore: only the shape <dir>/** differs between allow and deny, and it
// holds a /; foureyes r4). Classes: a rule's [!...] negates (gitignore), a
// guard's are path.Match's (only ^ negates). Its directory's contents
// follow (a trailing **), unless the pattern is a literal path tracked as a
// file.
func pathPattern(p string, rule bool, tracked map[string]bool) []pathSeg {
	p = strings.TrimSuffix(p, "/") // a directory only: its files are reached all the same
	anchored := strings.Contains(p, "/")
	p = strings.TrimPrefix(strings.TrimPrefix(p, "./"), "/")
	var out []pathSeg
	if !anchored {
		out = append(out, pathSeg{any: true})
	}
	for _, seg := range strings.Split(p, "/") {
		switch {
		case seg == "":
		case seg == "**":
			out = append(out, pathSeg{any: true})
		default:
			out = append(out, pathSeg{toks: segTokens(seg, rule)})
		}
	}
	if len(out) == 0 || !(anchored && tracked[p] && !strings.ContainsAny(p, `*?[\`)) {
		out = append(out, pathSeg{any: true})
	}
	return out
}

// segTokens reads one segment as path.Match does: * any text, ? one
// character, a [class] one of its characters, \x the byte x. In a rule
// (gitignore), [!...] negates: it is read as path.Match's [^...]
// (reviewer-codex r3).
func segTokens(seg string, rule bool) []globTok {
	rs := []rune(seg) // path.Match reads runes: ? is one é, not one byte (reviewer-codex r4)
	var out []globTok
	for i := 0; i < len(rs); i++ {
		switch c := rs[i]; {
		case c == '*':
			out = append(out, globTok{star: true})
		case c == '?':
			out = append(out, globTok{one: true})
		case c == '[':
			j := slices.Index(rs[i+1:], ']')
			if j < 0 { // not a class: path.Match fails on it, so any one character (fail closed)
				out = append(out, globTok{one: true})
				continue
			}
			class := string(rs[i : i+j+2])
			if rule && strings.HasPrefix(class, "[!") {
				class = "[^" + class[2:]
			}
			out = append(out, globTok{one: true, class: class})
			i += j + 1
		case c == '\\' && i+1 < len(rs):
			i++
			out = append(out, globTok{c: rs[i]})
		default:
			out = append(out, globTok{c: c})
		}
	}
	return out
}

// oneMeet says whether some character matches both tokens: a class
// against a character is asked of path.Match; two classes, or a ?, are taken to
// meet (fail closed).
func oneMeet(x, y globTok) bool {
	switch {
	case !x.one && !y.one:
		return x.c == y.c
	case x.class != "" && !y.one:
		ok, err := path.Match(x.class, string(y.c))
		return ok || err != nil
	case y.class != "" && !x.one:
		ok, err := path.Match(y.class, string(x.c))
		return ok || err != nil
	}
	return true
}

// segsMeet says whether some path matches both segment patterns.
func segsMeet(a, b []pathSeg) bool {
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
		if i < len(a) && a[i].any && (meet(i+1, j) || (j < len(b) && meet(i, j+1))) {
			return true
		}
		if j < len(b) && b[j].any && (meet(i, j+1) || (i < len(a) && meet(i+1, j))) {
			return true
		}
		if i == len(a) || j == len(b) || a[i].any || b[j].any {
			return false
		}
		return globsMeet(a[i].toks, b[j].toks) && meet(i+1, j+1)
	}
	return meet(0, 0)
}
