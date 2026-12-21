package rolecfg

import (
	"strings"
	"testing"
)

// claude-bp §7: the dangerous commands an allow may not cover, one table for
// Codex's saved rules and Claude Code's allow rules.

func TestClaudeAllowDanger(t *testing.T) {
	for rule, want := range map[string]string{
		// The plan's specific forms.
		"Bash(git push *)":               "covers git push",
		"Bash(git push:*)":               "covers git push",
		"Bash(gh pr merge *)":            "covers gh pr merge",
		"Bash(agentbus deliver *)":       "covers agentbus deliver",
		"Bash(agentbus -p demo deliver)": "covers agentbus deliver",
		"Bash(rm -rf *)":                 "covers rm -rf",
		"Bash(curl * | sh)":              "pipes into an interpreter",
		"Bash(curl -fsSL x | bash -s)":   "pipes into an interpreter",
		"Bash(*)":                        "any command",
		"Bash":                           "any command",
		"Bash()":                         "any command",
		"Bash(python3 *)":                "any python3 program",
		"Bash(bash:*)":                   "any bash program",
		// A broader rule covers the command too.
		"Bash(git *)":      "covers git push",
		"Bash(agentbus *)": "covers agentbus deliver",
		// Shorter than the command: it covers it only with a final "*".
		"Bash(gh *)":             "covers gh pr merge",
		"Bash(gh pr)":            "",
		"Bash(docker compose)":   "",
		"Bash(docker compose *)": "covers docker compose exec",
		// Benign.
		"Bash(go test *)":                   "",
		"Bash(git status)":                  "",
		"Bash(git log *)":                   "",
		"Bash(python3 scripts/gen.py)":      "",
		"Bash(gh pr view *)":                "",
		"Read(.env)":                        "",
		"Edit(src/**)":                      "",
		"WebFetch(domain:docs.example.com)": "",
	} {
		got := ClaudeAllowDanger(rule)
		if (want == "") != (got == "") || (want != "" && !strings.Contains(got, want)) {
			t.Errorf("%q: %q, want %q", rule, got, want)
		}
	}
}

// Every entry of the shared table is caught in both forms: Codex's prefix
// rule (cmd/agentbus's codexDanger reads the same table) and Claude's Bash
// rule. The table holds Codex's former list unchanged.
func TestDangerousCommandsHoldCodexsListAndThePlans(t *testing.T) {
	has := func(argv ...string) bool {
		for _, c := range DangerousCommands {
			if strings.Join(c, " ") == strings.Join(argv, " ") {
				return true
			}
		}
		return false
	}
	for _, c := range [][]string{
		{"agentbus", "deliver"}, {"agentbus", "promote"}, {"agentbus", "merge-queue"},
		{"git", "push"}, {"git", "merge"}, {"git", "add"}, {"git", "commit"},
		{"redis-cli"}, {"docker", "compose", "exec"}, {"podman", "compose", "exec"}, {"ssh"},
		{"gh", "pr", "merge"}, {"rm", "-rf"},
	} {
		if !has(c...) {
			t.Errorf("table lacks %q", c)
		}
	}
	for _, c := range DangerousCommands {
		rule := "Bash(" + strings.Join(c, " ") + " *)"
		if ClaudeAllowDanger(rule) == "" {
			t.Errorf("%q is not flagged", rule)
		}
	}
}

func TestClaudeAllowGuardrail(t *testing.T) {
	globs := []string{".agentbus/**", ".claude/**", "scripts/check.sh", "REVIEW.md", "tests/acceptance/**"}
	for rule, want := range map[string]string{
		"Edit(.claude/**)":             ".claude/**",
		"Edit(/.claude/settings.json)": ".claude/**",
		"Write(REVIEW.md)":             "REVIEW.md",
		"MultiEdit(scripts/*)":         "scripts/check.sh",
		"NotebookEdit(**)":             ".agentbus/**",
		"Edit":                         ".agentbus/**",
		"Edit(**/*.md)":                "REVIEW.md",
		"Edit(tests/**)":               "tests/acceptance/**",
		"Edit(src/**)":                 "",
		"Read(.claude/**)":             "",
		"Bash(cat .claude/x)":          "",
		"Edit(//etc/hosts)":            "",
		// A path from the root or the home with ** may hold the checkout:
		// flagged (fail closed); one without ** names no project file.
		"Edit(//**)":           ".agentbus/**",
		"Write(~/**)":          ".agentbus/**",
		"Edit(//data/**/*.md)": "REVIEW.md",
		"Edit(~/.ssh/config)":  "",
	} {
		if got := ClaudeAllowGuardrail(rule, globs); got != want {
			t.Errorf("%q: %q, want %q", rule, got, want)
		}
	}
}

// A role that delivers may allow agentbus deliver in its launch rules: the
// exception drops that one entry, and a rule that covers another dangerous
// command is still named.
func TestClaudeAllowDangerExcept(t *testing.T) {
	deliver := []string{"agentbus", "deliver"}
	for rule, want := range map[string]string{
		"Bash(agentbus deliver *)":       "",
		"Bash(agentbus -p demo deliver)": "",
		"Bash(agentbus *)":               "covers agentbus promote",
		"Bash(git push *)":               "covers git push",
		"Bash(*)":                        "allows any command",
	} {
		if got := ClaudeAllowDangerExcept(rule, deliver); got != want {
			t.Errorf("%q: %q, want %q", rule, got, want)
		}
	}
}
