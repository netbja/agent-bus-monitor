package main

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/netbja/agent-bus-monitor/internal/agentcaller"
	"github.com/netbja/agent-bus-monitor/internal/brokerrt"
)

// agentbus roles codex-allows [--prune] (codex-auto-approve, the person's
// Q2): the broad allows Codex saved in the person's own rules file
// ($CODEX_HOME/rules/default.rules, ~/.codex by default), which every Codex
// session loads and which run their commands outside the sandbox. Without
// --prune it lists them. --prune is the person's act: refused for an agent,
// outside a terminal and on any answer but a typed yes; it prints the exact
// diff first, writes a timestamped backup, then the file without them.
// agentbus never edits that file otherwise.

const codexAllowsUsage = "usage: agentbus roles codex-allows [--prune]"

type codexAllowsDeps struct {
	Getenv   func(string) string
	Ancestor func(context.Context) (string, error) // the registered agent among the ancestors; nil = not checked
	IsTTY    func() bool                           // stdin is a terminal
	Now      func() time.Time
}

// codexRule is one prefix_rule(...) of a rules file: its lines (0-based,
// inclusive), its pattern (each position's alternatives) and decision;
// wholeLines when nothing else shares its lines (only then removable).
type codexRule struct {
	first, last int
	pattern     [][]string
	decision    string
	wholeLines  bool
}

func (r codexRule) flat() []string {
	out := make([]string, len(r.pattern))
	for i, alts := range r.pattern {
		out[i] = strings.Join(alts, "|")
	}
	return out
}

// codexDangerous are the commands no saved allow may cover (codex-auto-approve
// §2): agentbus's delivering and queue writes, git's writes and pushes, any
// redis-cli (the production broker), a shell in a container (either runtime),
// ssh to any host.
// A rule covers one when its pattern and the command agree on every position
// both have: ["agentbus"] covers agentbus deliver, ["redis-cli", "-p", "6380"]
// is a redis-cli. agentbus's --project <p> / -p <p> is skipped first.
var codexDangerous = [][]string{
	{"agentbus", "deliver"}, {"agentbus", "promote"}, {"agentbus", "merge-queue"},
	{"git", "push"}, {"git", "merge"}, {"git", "add"}, {"git", "commit"},
	{"redis-cli"}, {string(brokerrt.Docker), "compose", "exec"}, {string(brokerrt.Podman), "compose", "exec"}, {"ssh"},
}

// codexDanger is why r is a broad allow ("" when it is not): an allow that
// covers one of codexDangerous.
func codexDanger(r codexRule) string {
	if r.decision != "allow" || len(r.pattern) == 0 {
		return ""
	}
	p := r.pattern
	if len(p) >= 1 && len(p[0]) == 1 && p[0][0] == "agentbus" {
		rest := p[1:]
		for len(rest) >= 2 && len(rest[0]) == 1 && (rest[0][0] == "--project" || rest[0][0] == "-p") {
			rest = rest[2:]
		}
		p = append([][]string{p[0]}, rest...)
	}
	for _, cmd := range codexDangerous {
		agree := true
		for i := 0; i < len(p) && i < len(cmd); i++ {
			if !containsStr(p[i], cmd[i]) {
				agree = false
				break
			}
		}
		if agree {
			return "covers " + strings.Join(cmd, " ")
		}
	}
	return ""
}

func containsStr(xs []string, s string) bool {
	for _, x := range xs {
		if x == s {
			return true
		}
	}
	return false
}

// parseCodexRules reads every prefix_rule(...) of a rules file. Only the
// pattern and decision keywords are read; no decision is Codex's default,
// allow. A rule that does not parse is an error (nothing is judged from half
// a file).
func parseCodexRules(text string) ([]codexRule, error) {
	var rules []codexRule
	for i := 0; ; {
		at := strings.Index(text[i:], "prefix_rule(")
		if at < 0 {
			return rules, nil
		}
		start := i + at
		end, err := closingParen(text, start+len("prefix_rule"))
		if err != nil {
			return nil, err
		}
		body := text[start+len("prefix_rule(") : end]
		r := codexRule{first: strings.Count(text[:start], "\n"), last: strings.Count(text[:end], "\n")}
		lineStart := strings.LastIndex(text[:start], "\n") + 1
		lineEnd := len(text)
		if n := strings.Index(text[end:], "\n"); n >= 0 {
			lineEnd = end + n
		}
		r.wholeLines = strings.TrimSpace(text[lineStart:start]) == "" && strings.TrimSpace(text[end+1:lineEnd]) == ""
		if r.pattern, err = keywordList(body, "pattern"); err != nil {
			return nil, fmt.Errorf("line %d: %w", r.first+1, err)
		}
		r.decision = "allow" // Codex's default: a rule with no decision allows (foureyes, probed)
		if _, has := keywordValue(body, "decision"); has {
			if r.decision, err = keywordString(body, "decision"); err != nil {
				return nil, fmt.Errorf("line %d: %w", r.first+1, err)
			}
		}
		rules = append(rules, r)
		i = end + 1
	}
}

// closingParen is the index of the ")" closing the "(" at open, strings
// skipped.
func closingParen(s string, open int) (int, error) {
	depth := 0
	for i := open; i < len(s); i++ {
		switch c := s[i]; c {
		case '"', '\'':
			j, err := stringEnd(s, i)
			if err != nil {
				return 0, err
			}
			i = j
		case '(', '[':
			depth++
		case ')', ']':
			depth--
			if depth == 0 {
				if c != ')' {
					return 0, errors.New("unbalanced brackets")
				}
				return i, nil
			}
		}
	}
	return 0, fmt.Errorf("prefix_rule at line %d is not closed", strings.Count(s[:open], "\n")+1)
}

// stringEnd is the index of the quote closing the string opened at i.
func stringEnd(s string, i int) (int, error) {
	q := s[i]
	for j := i + 1; j < len(s); j++ {
		switch s[j] {
		case '\\':
			j++
		case q:
			return j, nil
		case '\n':
			return 0, errors.New("a string runs past its line")
		}
	}
	return 0, errors.New("a string is not closed")
}

// keywordValue is the text after "<name> =" at the top level of body.
func keywordValue(body, name string) (string, bool) {
	depth := 0
	for i := 0; i < len(body); i++ {
		switch c := body[i]; {
		case c == '"' || c == '\'':
			j, err := stringEnd(body, i)
			if err != nil {
				return "", false
			}
			i = j
		case c == '(' || c == '[':
			depth++
		case c == ')' || c == ']':
			depth--
		case depth == 0 && strings.HasPrefix(body[i:], name) && (i == 0 || !isIdent(body[i-1])):
			rest := strings.TrimLeft(body[i+len(name):], " \t\r\n")
			if strings.HasPrefix(rest, "=") {
				return strings.TrimLeft(rest[1:], " \t\r\n"), true
			}
		}
	}
	return "", false
}

func isIdent(c byte) bool {
	return c == '_' || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9'
}

func keywordString(body, name string) (string, error) {
	v, ok := keywordValue(body, name)
	if !ok || v == "" || (v[0] != '"' && v[0] != '\'') {
		return "", fmt.Errorf("no %s", name)
	}
	j, err := stringEnd(v, 0)
	if err != nil {
		return "", err
	}
	return unquote(v[1:j]), nil
}

// keywordList reads name = [ "a", ["b", "c"], … ]: each position a string or
// a list of alternatives.
func keywordList(body, name string) ([][]string, error) {
	v, ok := keywordValue(body, name)
	if !ok || !strings.HasPrefix(v, "[") {
		return nil, fmt.Errorf("no %s list", name)
	}
	var out [][]string
	var cur []string
	depth := 0
	for i := 0; i < len(v); i++ {
		switch c := v[i]; c {
		case '"', '\'':
			j, err := stringEnd(v, i)
			if err != nil {
				return nil, err
			}
			s := unquote(v[i+1 : j])
			if depth == 1 {
				out = append(out, []string{s})
			} else {
				cur = append(cur, s)
			}
			i = j
		case '[':
			depth++
			if depth == 2 {
				cur = nil
			}
			if depth > 2 {
				return nil, errors.New("a list nested too deep")
			}
		case ']':
			if depth == 2 {
				out = append(out, cur)
			}
			depth--
			if depth == 0 {
				if len(out) == 0 {
					return nil, fmt.Errorf("an empty %s", name)
				}
				return out, nil
			}
		}
	}
	return nil, fmt.Errorf("%s is not closed", name)
}

func unquote(s string) string {
	r := strings.NewReplacer(`\"`, `"`, `\'`, `'`, `\\`, `\`)
	return r.Replace(s)
}

// codexRulesPath is $CODEX_HOME/rules/default.rules, ~/.codex by default.
func codexRulesPath(getenv func(string) string) (string, error) {
	home := getenv("CODEX_HOME")
	if home == "" {
		h := getenv("HOME")
		if !filepath.IsAbs(h) {
			return "", errors.New("neither CODEX_HOME nor HOME is set")
		}
		home = filepath.Join(h, ".codex")
	}
	return filepath.Join(home, "rules", "default.rules"), nil
}

// codexRulesDiff is the unified diff of removing the lines in drop.
func codexRulesDiff(path string, lines []string, drop map[int]bool) string {
	var b strings.Builder
	fmt.Fprintf(&b, "--- %s\n+++ %s (pruned)\n", path, path)
	removed := 0
	for i := 0; i < len(lines); {
		if !drop[i] {
			i++
			continue
		}
		j := i
		for j < len(lines) && drop[j] {
			j++
		}
		fmt.Fprintf(&b, "@@ -%d,%d +%d,0 @@\n", i+1, j-i, i-removed)
		for k := i; k < j; k++ {
			b.WriteString("-" + lines[k] + "\n")
		}
		removed += j - i
		i = j
	}
	return b.String()
}

func runCodexAllows(ctx context.Context, d codexAllowsDeps, args []string, stdin io.Reader, stdout, stderr io.Writer) int {
	args, prune := extractBool(args, "--prune")
	if len(args) != 0 {
		fmt.Fprintln(stderr, codexAllowsUsage)
		return 2
	}
	path, err := codexRulesPath(d.Getenv)
	if err != nil {
		fmt.Fprintln(stderr, "codex-allows: "+err.Error())
		return 1
	}
	orig, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		fmt.Fprintf(stdout, "no %s: no saved Codex allow, nothing to do\n", path)
		return 0
	}
	if err != nil {
		fmt.Fprintln(stderr, "codex-allows: "+err.Error())
		return 1
	}
	rules, err := parseCodexRules(string(orig))
	if err != nil {
		fmt.Fprintf(stderr, "codex-allows: %s does not parse (%v): nothing judged, nothing changed\n", path, err)
		return 1
	}
	lines := strings.Split(strings.TrimSuffix(string(orig), "\n"), "\n")
	drop := map[int]bool{}
	var broad, stuck int
	for _, r := range rules {
		why := codexDanger(r)
		if why == "" {
			continue
		}
		if !r.wholeLines {
			stuck++
			fmt.Fprintf(stdout, "line %d: %s (%s), shares its line with other text: edit it by hand\n", r.first+1, strings.Join(r.flat(), " "), why)
			continue
		}
		broad++
		fmt.Fprintf(stdout, "line %d: %s (%s)\n", r.first+1, strings.Join(r.flat(), " "), why)
		for l := r.first; l <= r.last; l++ {
			drop[l] = true
		}
	}
	if broad == 0 {
		fmt.Fprintf(stdout, "no broad allow to remove in %s\n", path)
		return 0
	}
	fmt.Fprintf(stdout, "%d broad allow(s) in %s: Codex runs what they match outside its sandbox, with no prompt.\n", broad, path)
	if !prune {
		fmt.Fprintln(stdout, "To remove them: agentbus roles codex-allows --prune (yours to run: it shows the diff, backs the file up, and asks)")
		return 0
	}
	if why := agentcaller.Refuse(ctx, d.Getenv, d.Ancestor, "removing saved Codex allows", "agentbus roles codex-allows --prune"); why != "" {
		fmt.Fprintln(stderr, "codex-allows: "+why)
		return 1
	}
	if d.IsTTY == nil || !d.IsTTY() {
		fmt.Fprintln(stderr, "codex-allows: --prune asks for a typed yes: run it in your terminal")
		return 1
	}
	fmt.Fprint(stdout, codexRulesDiff(path, lines, drop))
	bak := path + ".bak-" + d.Now().UTC().Format("20060102-150405")
	fmt.Fprintf(stdout, "Type yes to back %s up to %s and remove these %d rule(s): ", path, bak, broad)
	answer, _ := bufio.NewReader(stdin).ReadString('\n')
	if strings.TrimSpace(answer) != "yes" {
		fmt.Fprintln(stdout, "\nnothing changed")
		return 1
	}
	now, err := os.ReadFile(path)
	if err != nil || !bytes.Equal(now, orig) {
		fmt.Fprintf(stderr, "codex-allows: %s changed since the diff: nothing written, run it again\n", path)
		return 1
	}
	fi, err := os.Stat(path)
	if err != nil {
		fmt.Fprintln(stderr, "codex-allows: "+err.Error())
		return 1
	}
	if err := writeExclusive(bak, orig, 0o600); err != nil {
		fmt.Fprintf(stderr, "codex-allows: the backup %s: %v: nothing changed\n", bak, err)
		return 1
	}
	var kept []string
	for i, l := range lines {
		if !drop[i] {
			kept = append(kept, l)
		}
	}
	out := strings.Join(kept, "\n")
	if strings.HasSuffix(string(orig), "\n") && out != "" {
		out += "\n"
	}
	if err := replaceFile(path, []byte(out), fi.Mode().Perm()); err != nil {
		fmt.Fprintf(stderr, "codex-allows: writing %s: %v (the backup %s holds the original)\n", path, err, bak)
		return 1
	}
	fmt.Fprintf(stdout, "removed %d rule(s); the original is in %s\n", broad, bak)
	return 0
}

// writeExclusive creates path (never over an existing file) with data.
func writeExclusive(path string, data []byte, mode os.FileMode) error {
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, mode)
	if err != nil {
		return err
	}
	if _, err := f.Write(data); err != nil {
		f.Close()
		os.Remove(path)
		return err
	}
	return f.Close()
}

// replaceFile writes data to path through a temporary file in its folder,
// renamed over it, with mode.
func replaceFile(path string, data []byte, mode os.FileMode) error {
	tmp, err := os.CreateTemp(filepath.Dir(path), "."+filepath.Base(path)+".tmp-*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Chmod(mode); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), path)
}
