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
		// Claude's * spans spaces (foureyes r1, F1): a wildcard inside or
		// before the first word, a * between the program and its
		// subcommand, the = form of a flag.
		"Bash(git*)":                           "covers git push",
		"Bash(*push*)":                         "allows any command",
		"Bash(* main)":                         "allows any command",
		"Bash(* --version)":                    "allows any command",
		"Bash(git -C repo push origin main)":   "covers git push",
		"Bash(git -C * push *)":                "covers git push",
		"Bash(git * main)":                     "covers git push",
		"Bash(agentbus --project=x deliver *)": "covers agentbus deliver",
		"Bash(agentbus --host h -p x deliver)": "covers agentbus deliver",
		"Bash(gh pr merge*)":                   "covers gh pr merge",
		"Bash(rm -r*)":                         "covers rm -rf",
		"Bash(python3*)":                       "any python3 program",
		"Bash(ssh*)":                           "covers ssh",
		// agentbus's global flags, every spelling, before the verb
		// (reviewer-codex r1, master): a literal value is dropped, a value with
		// a * may hide the verb.
		"Bash(agentbus --project=demo deliver *)":             "covers agentbus deliver",
		"Bash(agentbus --project=* *)":                        "covers agentbus deliver",
		"Bash(agentbus -p * *)":                               "covers agentbus deliver",
		"Bash(agentbus --project * deliver)":                  "covers agentbus deliver",
		"Bash(agentbus -H h --project=x promote)":             "covers agentbus promote",
		"Bash(agentbus --host=h -p x merge-queue run)":        "covers agentbus merge-queue",
		"Bash(agentbus deliver --project x)":                  "covers agentbus deliver",
		"Bash(agentbus --project=* status)":                   "covers agentbus deliver",
		"Bash(agentbus -p * status)":                          "covers agentbus deliver",
		"Bash(agentbus --project agent-bus-monitor status *)": "",
		"Bash(agentbus -p demo report coder --to master *)":   "",
		// An option with a * before the subcommand may hide it.
		"Bash(git -C * status)": "covers git push",
		// Wrappers run what follows them.
		"Bash(env *)":                                    "allows any command",
		"Bash(nohup *)":                                  "allows any command",
		"Bash(xargs -n1 *)":                              "allows any command",
		"Bash(agentbus run *)":                           "allows any command",
		"Bash(timeout 60 agentbus deliver)":              "covers agentbus deliver",
		"Bash(sudo -u root git push origin)":             "covers git push",
		"Bash(env FOO=1 git push)":                       "covers git push",
		"Bash(nice -n 5 rm -rf build)":                   "covers rm -rf",
		"Bash(agentbus run --cap -- git push *)":         "covers git push",
		"Bash(agentbus run --unknown value -- git push)": "covers git push",
		"Bash(timeout *)":                                "allows any command",
		"Bash(sh -c 'git push')":                         "covers git push",
		"Bash(agentbus run --cap -- go test *)":          "",
		"Bash(timeout 60 go test ./...)":                 "",
		// A * inside the first word meets an interpreter's or a wrapper's
		// name (foureyes r2): any command.
		"Bash(b*)":      "allows any command",
		"Bash(py*)":     "allows any command",
		"Bash(pyth*)":   "allows any command",
		"Bash(e*)":      "allows any command",
		"Bash(env*)":    "allows any command",
		"Bash(sudo*)":   "allows any command",
		"Bash(n*)":      "allows any command",
		"Bash(xarg* *)": "allows any command",
		"Bash(ls*)":     "",
		"Bash(cat *)":   "",
		// reviewer-codex r2: a glob inside an interpreter's name, a wrapper's
		// option not known (both readings judged), a compound -c script.
		"Bash(ba*sh *)":                       "allows any command",
		"Bash(sudo --user root git push *)":   "covers git push",
		"Bash(sudo --weird x git push)":       "covers git push",
		"Bash(sh -c 'echo safe; git push')":   "covers git push",
		"Bash(bash -c 'make && rm -rf out')":  "covers rm -rf",
		"Bash(sh -c 'echo a | ssh host')":     "covers ssh",
		"Bash(cat x && git push)":             "covers git push",
		"Bash(make; rm -rf out)":              "covers rm -rf",
		"Bash(echo x | git push)":             "covers git push",
		"Bash(sh -c 'echo safe; ls')":         "",
		"Bash(sudo --user root make install)": "",
		// Benign.
		"Bash(go test *)":                   "",
		"Bash(gitk)":                        "",
		"Bash(git log --oneline *)":         "",
		"Bash(rm -i *)":                     "covers rm -rf", // it allows rm -i -rf /: rm reads options anywhere
		"Bash(rm build/out.txt)":            "",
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
	globs := []string{".agentbus/**", ".claude/**", "scripts/check.sh", "REVIEW.md", "tests/acceptance/**", "config/[ab].json"}
	// The repository's files (doctor reads them at origin/<base>).
	files := []string{"README.md", "src/main.go", "scripts/check.sh", "REVIEW.md", "tests/acceptance/login_test.go", ".agentbus/guardrails"}
	for rule, want := range map[string]string{
		"Edit(.claude/**)":             ".claude/**",
		"Edit(/.claude/settings.json)": ".claude/**",
		"Write(REVIEW.md)":             "REVIEW.md",
		"MultiEdit(scripts/*)":         "scripts/check.sh",
		"NotebookEdit(**)":             ".agentbus/**",
		"Edit":                         ".agentbus/**",
		// A ** glob is matched as a glob, not through one stand-in file
		// (foureyes r1, F2): each reaches .claude/settings.local.json.
		"Edit(*.json)":                ".claude/**",
		"Edit(**/*.json)":             ".claude/**",
		"Edit(settings.local.json)":   ".claude/**",
		"Write(.claude)":              ".claude/**",
		"Edit(*.sh)":                  "scripts/check.sh",
		"Edit(**/*.md)":               "REVIEW.md",
		"Edit(tests/acceptance/*.go)": "tests/acceptance/**",
		"Edit(src/**)":                "", // no guarded file under src/ (concrete files)
		// A character class in a glob gets a witness it allows (reviewer-codex r2).
		"Write(config/a.json)":   "config/[ab].json",
		"Write(config/c.json)":   "",
		"Edit(src/*.go)":         "",
		"Edit(scripts/build.sh)": "",
		"Read(.claude/**)":       "",
		"Bash(cat .claude/x)":    "",
		"Edit(//etc/hosts)":      "",
		// A path from the root or the home with ** may hold the checkout:
		// flagged (fail closed); one without ** names no project file.
		"Edit(//**)":           ".agentbus/**",
		"Write(~/**)":          ".agentbus/**",
		"Edit(//data/**/*.md)": "REVIEW.md",
		"Edit(~/.ssh/config)":  "",
	} {
		// Every glob the rule reaches is named; want is one of them.
		if got := ClaudeAllowGuardrail(rule, globs, files); (got == "") != (want == "") || !strings.Contains(got, want) {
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

// The whole list a rule reaches, exactly, over concrete files: the
// repository's, the settings files an agent's allows live in, and a stand-in
// per glob (foureyes r1, F2: a ** glob is never judged by one stand-in alone).
func TestClaudeAllowGuardrailExactList(t *testing.T) {
	floor := []string{".agentbus/**", ".claude/**", "scripts/check.sh", "REVIEW.md"}
	files := []string{"README.md", "src/main.go", "src/REVIEW.md", "docs/guide.md"}
	for rule, want := range map[string]string{
		"Edit(.claude/**)":            ".claude/**",
		"Edit(.claude/settings.json)": ".claude/**",
		"Edit(scripts/check.sh)":      "scripts/check.sh",
		"Write(REVIEW.md)":            "REVIEW.md",
		"Edit(*.json)":                ".claude/**",
		"Edit(guardrails)":            ".agentbus/**",
		"Edit(docs/*.md)":             "",
		"Edit(src/**)":                "REVIEW.md", // src/REVIEW.md: a name at any depth (filepick.MatchGlob)
		"Edit(**)":                    ".agentbus/**, .claude/**, scripts/check.sh, REVIEW.md",
	} {
		if got := ClaudeAllowGuardrail(rule, floor, files); got != want {
			t.Errorf("%q: %q, want %q", rule, got, want)
		}
	}
}
