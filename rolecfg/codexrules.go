package rolecfg

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"
)

// allowedBin is an agentbus path a rules file may allow: absolute, clean,
// ending in /agentbus, valid UTF-8 of printable characters with no quote
// and no backslash, so its quoted form needs no escape (a space is fine).
func allowedBin(b string) bool {
	if !filepath.IsAbs(b) || filepath.Clean(b) != b || filepath.Base(b) != "agentbus" || !utf8.ValidString(b) {
		return false
	}
	for _, r := range b {
		if r == '"' || r == '\\' || !strconv.IsPrint(r) {
			return false
		}
	}
	return true
}

// agentbusPaths are the agentbus a rules role's calls run: the launch's own
// (AGENTBUS_BIN, else this binary, hookBin), as given and resolved.
func agentbusPaths(e *envMap) []string {
	b := hookBin(e)
	out := []string{b}
	if filepath.IsAbs(b) {
		if r := absResolved(b); r != b {
			out = append(out, r)
		}
	}
	return out
}

// gateSubVerbs are the words `agentbus gate` reads as a sub-verb: a rules
// role so named would let `gate <role>` allow `gate close …`.
var gateSubVerbs = []string{"close"}

// CodexRulesText is $CODEX_HOME/rules/agentbus-<project>.rules for the
// project's rules roles (codex-auto-approve §4 A; onboarding-hardening §8.2
// items 1 and 2). Every rule starts with agentbus --project <project>, and
// every write or drain names its role; the read verbs, which name no author,
// come once. The match / not_match lines are the test Codex runs when it
// loads the file. bins are the absolute agentbus paths the rules allow
// (security on onboarding-4, S1): a host_executable declaration, without
// which Codex, resolving a host executable, matches an agentbus at any path
// (one a session built, or a stale build that has no flag audit).
func CodexRulesText(project string, bins, roles []string) string {
	var b strings.Builder
	fmt.Fprintf(&b, `# agentbus-%s.rules: written by agentbus at each launch of a Codex role
# with reviewer_rules = "on" (codex-auto-approve; onboarding-hardening §8.2).
# Replaced whole at every launch: change roles.toml, not this file. agentbus
# never edits your default.rules.
#
# One spelling: agentbus --project %s <verb> <the pinned tokens> <the rest>,
# with no environment prefix, no redirection and no $(...). The CLI runs a
# role's write or drain only from that role's own session, and refuses any
# flag that picks a broker host or another project, or trailing words where
# the verb takes none.
#
# Only these agentbus binaries match a rule by their path; a bare agentbus
# still matches by its name.
host_executable(name = "agentbus", paths = %s)
`, project, project, quoteList(bins))
	call := func(words ...string) []string { return append([]string{"agentbus", "--project", project}, words...) }
	for _, r := range roles {
		rule(&b, quoteList(call("verdict", "--as", r)), r+"'s own verdicts (codex-auto-approve)",
			[][]string{call("verdict", "--as", r, "--subject", "s", "coder", "approve", "ok")},
			[][]string{call("verdict", "--subject", "s", "coder", "approve", "ok"), call("verdict", "--as", "coder"), call("deliver")})
		rule(&b, alternative(call(), []string{"report", "status"}, r), r+"'s own reports and status (codex-auto-approve)",
			[][]string{call("report", r, "hi"), call("status", r, "idle")},
			[][]string{call("report", "master", "x"), call("status", "coder", "done", "x")})
		rule(&b, quoteList(call("subscribe", "--drain", r)), r+"'s own wake line, run only from its own session (onboarding-hardening §8.2)",
			[][]string{call("subscribe", "--drain", r)},
			[][]string{call("subscribe", r), call("subscribe", "--drain", "coder")})
		rule(&b, quoteList(call("subscribe", "--drain", "--brief", r)), r+"'s own wake line, brief, run only from its own session (onboarding-hardening §8.2)",
			[][]string{call("subscribe", "--drain", "--brief", r)},
			[][]string{call("subscribe", "--brief", r), call("subscribe", "--drain", "--brief", "coder")})
		rule(&b, quoteList(call("gate", r)), "listing "+r+"'s open gates; gate close never matches (onboarding-hardening §8.2)",
			[][]string{call("gate", r)},
			[][]string{call("gate", "close", r, "1-0"), call("gate", "coder")})
	}
	other := "other"
	if project == other {
		other = "another"
	}
	rule(&b, alternative(call(), []string{"reports", "thread"}, ""), "reading reports and threads, which name no author (onboarding-hardening §8.2)",
		[][]string{call("reports"), call("thread", "1-0")},
		[][]string{{"agentbus", "--project", other, "reports"}, call("report", "master", "x")})
	return b.String()
}

// rule writes one prefix_rule(...) with its examples.
func rule(b *strings.Builder, pattern, why string, match, notMatch [][]string) {
	fmt.Fprintf(b, "\nprefix_rule(\n    pattern = %s,\n    decision = \"allow\",\n    justification = %q,\n", pattern, why)
	examples(b, "match", match)
	examples(b, "not_match", notMatch)
	b.WriteString(")\n")
}

func examples(b *strings.Builder, name string, ex [][]string) {
	if len(ex) == 1 {
		fmt.Fprintf(b, "    %s = [%s],\n", name, quoteList(ex[0]))
		return
	}
	fmt.Fprintf(b, "    %s = [\n", name)
	for _, e := range ex {
		fmt.Fprintf(b, "        %s,\n", quoteList(e))
	}
	b.WriteString("    ],\n")
}

// alternative is the pattern lead + [alts…] (+ last when not empty).
func alternative(lead, alts []string, last string) string {
	s := strings.TrimSuffix(quoteList(lead), "]") + ", " + quoteList(alts)
	if last != "" {
		s += ", " + fmt.Sprintf("%q", last)
	}
	return s + "]"
}

func quoteList(words []string) string {
	q := make([]string, len(words))
	for i, w := range words {
		q[i] = fmt.Sprintf("%q", w)
	}
	return "[" + strings.Join(q, ", ") + "]"
}

// CodexRulesPath is $CODEX_HOME/rules/agentbus-<project>.rules, ~/.codex
// without CODEX_HOME.
func CodexRulesPath(getenv func(string) string, project string) (string, error) {
	home := getenv("CODEX_HOME")
	if home == "" {
		h := getenv("HOME")
		if h == "" {
			return "", errors.New("neither CODEX_HOME nor HOME is set")
		}
		home = filepath.Join(h, ".codex")
	}
	return filepath.Join(home, "rules", "agentbus-"+project+".rules"), nil
}

// WriteCodexRules replaces the project's rules file whole, mode 0600: a
// temporary file in the same folder renamed over it, so a symlink there is
// replaced, never followed, and an edit made since the last launch is gone.
// default.rules is never opened. Every name is checked first: nothing is
// written for an invalid one.
func WriteCodexRules(getenv func(string) string, project string, bins, roles []string) (string, error) {
	if !namePattern.MatchString(project) {
		return "", fmt.Errorf("invalid project name %q", project)
	}
	if len(bins) == 0 {
		return "", errors.New("no agentbus path to allow")
	}
	for _, b := range bins {
		if !allowedBin(b) {
			return "", fmt.Errorf("the agentbus path %q is not an absolute, clean path to agentbus", b)
		}
	}
	if len(roles) == 0 {
		return "", errors.New("no rules role")
	}
	for _, r := range roles {
		if !namePattern.MatchString(r) || slices.Contains(gateSubVerbs, r) {
			return "", fmt.Errorf("invalid rules role %q", r)
		}
	}
	path, err := CodexRulesPath(getenv, project)
	if err != nil {
		return "", err
	}
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", err
	}
	tmp, err := os.CreateTemp(dir, ".agentbus-*")
	if err != nil {
		return "", err
	}
	done := false
	defer func() {
		if !done {
			os.Remove(tmp.Name())
		}
	}()
	if _, err := tmp.WriteString(CodexRulesText(project, bins, roles)); err != nil {
		tmp.Close()
		return "", err
	}
	if err := tmp.Chmod(0o600); err != nil {
		tmp.Close()
		return "", err
	}
	if err := tmp.Close(); err != nil {
		return "", err
	}
	if err := os.Rename(tmp.Name(), path); err != nil {
		return "", err
	}
	done = true
	return path, nil
}

// codexRulesAtLaunch writes the project's rules file for its rules roles
// at a launch of one of them on a profile with reviewer_rules = "on", and
// names it. Another role there runs on it as a fallback: no file, a notice. A file it cannot write is a warning: the role starts, and its bus
// calls ask as they did before (codex-auto-approve §4 A).
func codexRulesAtLaunch(m *Manifest, role, profile, project string, e *envMap, stderr io.Writer) {
	roles := m.RulesRoles()
	if !slices.Contains(roles, role) {
		fmt.Fprintf(stderr, "notice: %s runs on %s as a fallback: no Codex rules file, its bus calls ask\n", role, profile)
		return
	}
	getenv := func(k string) string { v, _ := e.get(k); return v }
	path, err := WriteCodexRules(getenv, project, agentbusPaths(e), roles)
	if err != nil {
		fmt.Fprintf(stderr, "warning: the Codex rules file was not written (%v): %s's bus calls will ask\n", err, role)
		return
	}
	fmt.Fprintf(stderr, "notice: %s's bus calls run with no prompt through %s (agentbus writes it at each launch; your default.rules is untouched)\n", role, path)
}
