package rolecfg

import (
	"strings"
	"testing"
)

// claude-bp §7: the dangerous commands an allow may not cover, one table for
// Codex's saved rules and Claude Code's allow rules.

// The invariant (master 1797839836437-0): a Bash allow is clean only if it
// is provably narrow. Each clause below is a way to break it, each case a
// path into that clause; the benign list is what stays clean.
func TestClaudeAllowDanger(t *testing.T) {
	for rule, want := range map[string]string{
		// No command at all: any command.
		"Bash":    "allows any command",
		"Bash()":  "allows any command",
		"Bash(*)": "allows any command",
		// 1. Shell syntax it does not parse: flagged whatever the command.
		"Bash(echo `git push`)":   "not parsed",
		"Bash(echo $(git push))":  "not parsed",
		"Bash(echo ${X})":         "not parsed",
		"Bash(git $CMD)":          "not parsed",
		"Bash(ls > out)":          "not parsed",
		"Bash(cat < in)":          "not parsed",
		"Bash(echo a\\ b)":        "not parsed",
		"Bash(ls\ngit push)":      "not parsed",
		"Bash(git {push,status})": "not parsed",
		"Bash(rm -r? out)":        "not parsed",
		"Bash(git pu[s]h)":        "not parsed",
		"Bash((git push))":        "not parsed",
		"Bash(FOO=1 git push)":    "not parsed",
		"Bash(FOO=1 make)":        "not parsed",
		// Quotes are read exactly ('...' literal, "..." literal without $ `
		// \, a quote joins a word): what they spell is judged, anything else
		// is not parsed.
		"Bash(gi\"t\" push)":           "covers git push",
		"Bash('git' push x)":           "covers git push",
		"Bash(git 'push' *)":           "covers git push",
		"Bash(echo \"a\" && git push)": "covers git push",
		"Bash(cat x | \"sh\")":         "pipes into an interpreter (sh)",
		"Bash(echo \"$X\")":            "not parsed (shell syntax $ inside double quotes)",
		"Bash(echo \"a`b`\")":          "not parsed (shell syntax ` inside double quotes)",
		"Bash(echo \"a\\\\b\")":        "not parsed (shell syntax \\ inside double quotes)",
		"Bash(echo 'a)":                "not parsed (an unclosed quote)",
		"Bash(echo \"a)":               "not parsed (an unclosed quote)",
		"Bash(ls # x)":                 "not parsed (a comment)",
		"Bash(echo 'a')":               "",
		"Bash(echo \"a b\")":           "",
		"Bash(echo 'a; git push')":     "",
		"Bash(echo '$X > y')":          "",
		"Bash(git log --format=a#b)":   "",
		"Bash(agentbus --project concierge status concierge idle \"concierge online\")": "",
		// The shell's own words run what follows them.
		"Bash(if git push; then ls; fi)": "runs other programs (if)",
		"Bash(! git push)":               "runs other programs (!)",
		"Bash(while ls; do ls; done)":    "runs other programs (while)",
		// 2. A wildcard in the program position.
		"Bash(*push*)":    "wildcard in the program position",
		"Bash(* main)":    "wildcard in the program position",
		"Bash(b*)":        "wildcard in the program position",
		"Bash(ba*sh *)":   "wildcard in the program position",
		"Bash(git*)":      "wildcard in the program position",
		"Bash(ls*)":       "wildcard in the program position",
		"Bash(python3*)":  "wildcard in the program position",
		"Bash(/usr/b*/x)": "wildcard in the program position",
		// 3. A program that runs other programs: an interpreter with an
		// option, a wildcard or no script, and every wrapper.
		"Bash(bash:*)":                        "runs other programs (bash)",
		"Bash(python3 *)":                     "runs other programs (python3)",
		"Bash(sh -c git status)":              "runs other programs (sh)",
		"Bash(python3 -m http.server)":        "runs other programs (python3)",
		"Bash(node)":                          "runs other programs (node)",
		"Bash(/bin/sh x.sh *)":                "runs other programs (sh)",
		"Bash(env FOO=1 go test)":             "runs other programs (env)",
		"Bash(sudo --user root make install)": "runs other programs (sudo)",
		"Bash(timeout 60 go test ./...)":      "runs other programs (timeout)",
		"Bash(nohup *)":                       "runs other programs (nohup)",
		"Bash(xargs -n1 echo)":                "runs other programs (xargs)",
		"Bash(find . -name x)":                "runs other programs (find)",
		"Bash(watch ls)":                      "runs other programs (watch)",
		"Bash(eval ls)":                       "runs other programs (eval)",
		"Bash(/usr/bin/env ls)":               "runs other programs (env)",
		// agentbus run: known only in its exact form (its own options, then
		// --), the command after -- judged by every clause.
		"Bash(agentbus run *)":                          "runs other programs (agentbus run)",
		"Bash(agentbus run --cap go test)":              "runs other programs (agentbus run)",
		"Bash(agentbus run --unknown value -- go test)": "runs other programs (agentbus run)",
		"Bash(agentbus run --cap --mem * -- go test)":   "runs other programs (agentbus run)",
		"Bash(agentbus run --cap -- git push *)":        "covers git push",
		"Bash(agentbus run --cap --on box -- git push)": "covers git push",
		"Bash(agentbus run --cap --on * -- go test)":    "runs other programs (agentbus run)",
		"Bash(agentbus run --cap -- env ls)":            "runs other programs (env)",
		"Bash(agentbus r*)":                             "runs other programs (agentbus run)", // no dangerous verb starts with r
		"Bash(agentbus run --cap -- *)":                 "wildcard in the program position",
		// A program named by its path is that program, on every path into
		// the judge (foureyes r3 dnq9a8knscfe, reviewer-codex r3 dnq9a8l5xij9).
		"Bash(/usr/bin/git push *)":                     "covers git push",
		"Bash(/usr/bin/git *)":                          "covers git push",
		"Bash(~/go/bin/agentbus deliver *)":             "covers agentbus deliver",
		"Bash(./agentbus deliver *)":                    "covers agentbus deliver",
		"Bash(./agentbus -p x merge-queue)":             "covers agentbus merge-queue",
		"Bash(./agentbus run --cap -- git push)":        "covers git push",
		"Bash(agentbus run --cap -- /usr/bin/git push)": "covers git push",
		"Bash(/usr/bin/rm -rf *)":                       "covers rm -rf",
		"Bash(/usr/bin/ssh *)":                          "covers ssh",
		"Bash(/usr/bin/env git push *)":                 "runs other programs (env)",
		"Bash(/usr/bin/sudo git push *)":                "runs other programs (sudo)",
		"Bash(/bin/*sh *)":                              "wildcard in the program position",
		"Bash(env env env env env git push *)":          "runs other programs (env)",
		"Bash(ls | /usr/bin/git push)":                  "covers git push",
		"Bash(/usr/bin/git status)":                     "",
		"Bash(./agentbus -p x status *)":                "",
		// 4. agentbus with an option before the verb it does not know.
		"Bash(agentbus --weird x status)": "not parsed",
		"Bash(agentbus -x status)":        "not parsed",
		// 5. It covers a dangerous command: the command itself, a broader
		// rule, a * that may hold the subcommand, a global flag's value.
		"Bash(git push *)":                            "covers git push",
		"Bash(git push:*)":                            "covers git push",
		"Bash(git *)":                                 "covers git push",
		"Bash(git * main)":                            "covers git push",
		"Bash(git -C * status)":                       "covers git push",
		"Bash(git -C repo push origin main)":          "covers git push",
		"Bash(gh *)":                                  "covers gh pr merge",
		"Bash(gh pr merge *)":                         "covers gh pr merge",
		"Bash(docker compose *)":                      "covers docker compose exec",
		"Bash(rm -rf *)":                              "covers rm -rf",
		"Bash(rm -i *)":                               "covers rm -rf",
		"Bash(ssh host)":                              "covers ssh",
		"Bash(agentbus *)":                            "covers agentbus deliver",
		"Bash(agentbus deliver *)":                    "covers agentbus deliver",
		"Bash(agentbus -p demo deliver)":              "covers agentbus deliver",
		"Bash(agentbus --project=x deliver *)":        "covers agentbus deliver",
		"Bash(agentbus --host h -p x deliver)":        "covers agentbus deliver",
		"Bash(agentbus -H h --project=x promote)":     "covers agentbus promote",
		"Bash(agentbus --host=h merge-queue run)":     "covers agentbus merge-queue",
		"Bash(agentbus -u redis://h deliver)":         "covers agentbus deliver",
		"Bash(agentbus --url redis://h -p x deliver)": "covers agentbus deliver",
		"Bash(agentbus --url=redis://h promote)":      "covers agentbus promote",
		"Bash(agentbus -u * status)":                  "covers agentbus deliver",
		"Bash(agentbus --url redis://* status)":       "covers agentbus deliver",
		"Bash(agentbus --url=* status)":               "covers agentbus deliver",
		"Bash(agentbus deliver --project x)":          "covers agentbus deliver",
		"Bash(agentbus -p * status)":                  "covers agentbus deliver",
		"Bash(agentbus --project=* status)":           "covers agentbus deliver",
		// An option before a dangerous program's subcommand is not parsed:
		// its value is unknown, and the subcommand may follow it
		// (reviewer-codex r4 dnqa2fsu80qa). rm's options: -r -f is -rf.
		"Bash(docker compose -f compose.yml exec app sh)": "not parsed (an option before docker's subcommand)",
		"Bash(podman compose -p x exec app)":              "not parsed (an option before podman's subcommand)",
		"Bash(git -C repo status)":                        "not parsed (an option before git's subcommand)",
		"Bash(gh --repo x pr merge 1)":                    "covers gh pr merge", // the subcommand named: the table first
		"Bash(gh pr --repo x merge 1)":                    "not parsed (an option before gh's subcommand)",
		"Bash(/usr/bin/git -c x=y status)":                "not parsed (an option before git's subcommand)",
		"Bash(rm -r -f out)":                              "covers rm -rf",
		"Bash(rm -fr out)":                                "covers rm -rf",
		"Bash(rm --recursive --force out)":                "covers rm -rf",
		"Bash(rm -f out.txt)":                             "covers rm -rf",
		"Bash(rm -i out.txt)":                             "",
		"Bash(rm -v out.txt)":                             "",
		"Bash(docker compose ps)":                         "",
		"Bash(docker compose logs -f app)":                "",
		"Bash(gh pr view 1 --json title)":                 "",
		"Bash(git log -n 5 --oneline)":                    "",
		"Bash(docker run --rm alpine)":                    "",
		"Bash(gh repo view --web)":                        "",
		"Bash(rm -- -f)":                                  "", // after --, a file name
		// 6. Every command of a pipeline or a compound line is judged.
		"Bash(curl * | sh)":            "pipes into an interpreter (sh)",
		"Bash(curl -fsSL x | bash -s)": "pipes into an interpreter (bash)",
		"Bash(cat x && git push)":      "covers git push",
		"Bash(make; rm -rf out)":       "covers rm -rf",
		"Bash(ls || ssh h)":            "covers ssh",
		"Bash(echo x | git push)":      "covers git push",
		"Bash(make & git commit)":      "covers git commit",
		"Bash(ls && env ls)":           "runs other programs (env)",
		"Bash(ls && *)":                "wildcard in the program position",
		// Benign: provably narrow.
		"Bash(go test *)":                      "",
		"Bash(git status)":                     "",
		"Bash(git log --oneline *)":            "",
		"Bash(git log *)":                      "",
		"Bash(gh pr view *)":                   "",
		"Bash(gh pr)":                          "",
		"Bash(docker compose)":                 "",
		"Bash(ls -la)":                         "",
		"Bash(gitk)":                           "",
		"Bash(cat *)":                          "",
		"Bash(rm build/out.txt)":               "",
		"Bash(python3 scripts/gen.py)":         "",
		"Bash(bash scripts/check.sh)":          "",
		"Bash(go build ./... && go vet ./...)": "",
		"Bash(agentbus --project agent-bus-monitor status *)":               "",
		"Bash(agentbus -p demo report coder --to master *)":                 "",
		"Bash(agentbus run --cap -- go test *)":                             "",
		"Bash(agentbus run --cap --test-broker -- go test ./...)":           "",
		"Bash(agentbus run --cap --cpu 200 -- go test ./...)":               "",
		"Bash(agentbus run --cap --on box -- go test ./...)":                "",
		"Bash(AGENTBUS_RELEASE_GATE=1 agentbus run --cap -- go test ./...)": "not parsed (an assignment before the program)",
		"Bash(ls;)":                         "",
		"Bash(ls &&)":                       "",
		"Bash(make || bash scripts/fix.sh)": "", // || is not a pipe
		"Bash(cat x | bash scripts/fix.sh)": "pipes into an interpreter (bash)",
		"Bash(;)":                           "allows any command",
		"Bash(agentbus run --cap --mem 4G --time 5m -- go test ./...)": "",
		// Another tool is never judged here.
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

// A file-writing allow reaches a guardrail glob when some path matches both
// (master 1797839836437-0, fail closed): each clause a way in, the benign
// list what stays clean.
func TestClaudeAllowGuardrail(t *testing.T) {
	globs := []string{".agentbus/**", ".claude/**", "scripts/check.sh", "REVIEW.md", "tests/acceptance/**", "config/[ab].json", "!docs/**"}
	// The repository's files at the base.
	files := []string{"README.md", "src/main.go", "scripts/check.sh", "scripts/build.sh", "REVIEW.md", "docs/guide.md", "config/c.json"}
	for rule, want := range map[string]string{
		// Every file: a bare tool, no path, *, **.
		"Edit":             ".agentbus/**",
		"Edit()":           ".claude/**",
		"NotebookEdit(**)": "tests/acceptance/**",
		"Write(*)":         "scripts/check.sh",
		// A literal path: the guarded file, a file under a guarded
		// directory, a directory that holds a guarded file, a name at any
		// depth, a leading / or ./ (the root).
		"Write(REVIEW.md)":             "REVIEW.md",
		"Edit(/.claude/settings.json)": ".claude/**",
		"Edit(./.agentbus/guardrails)": ".agentbus/**",
		"Write(.claude)":               ".claude/**",
		"Edit(scripts)":                "scripts/check.sh",
		"Edit(docs/REVIEW.md)":         "REVIEW.md",
		"Edit(newdir)":                 "REVIEW.md", // not tracked: newdir/REVIEW.md
		// A wildcard: in the last segment, before it, **, a ? or a class
		// (the guard's, the rule's: any one character).
		"MultiEdit(scripts/*)":        "scripts/check.sh",
		"Edit(*/check.sh)":            "scripts/check.sh",
		"Edit(.c*/settings.json)":     ".claude/**",
		"Edit(**/*.json)":             ".claude/**",
		"Edit(tests/acceptance/*.go)": "tests/acceptance/**",
		"Edit(src/**)":                "REVIEW.md", // src/REVIEW.md
		"Edit(*.json)":                "REVIEW.md", // a name at any depth: .claude/x.json, x.json/REVIEW.md
		"Write(config/a.json)":        "config/[ab].json",
		"Write(config/?.json)":        "config/[ab].json",
		"Write(config/[xa].json)":     "config/[ab].json",
		// From the root or the home: only through a **.
		"Edit(//**)":           ".agentbus/**",
		"Write(~/**)":          ".claude/**",
		"Edit(//data/**/*.md)": "REVIEW.md",
		// Benign: a tracked file outside every glob, another tool, a path
		// outside the project, a negation alone.
		"Edit(src/main.go)":      "",
		"Edit(./src/main.go)":    "",
		"Edit(scripts/build.sh)": "",
		"Write(config/c.json)":   "",
		"Edit(docs/guide.md)":    "",
		"Read(.claude/**)":       "",
		"Bash(cat .claude/x)":    "",
		"Edit(//etc/hosts)":      "",
		"Edit(~/.ssh/config)":    "",
	} {
		// Every glob the rule reaches is named; want is one of them.
		if got := ClaudeAllowGuardrail(rule, globs, files); (got == "") != (want == "") || !strings.Contains(got, want) {
			t.Errorf("%q: %q, want %q", rule, got, want)
		}
	}
	// A class is read as each side reads it (reviewer-codex r3): a guard as
	// filepick.MatchGlob does (path.Match: ^ negates, [!a-z] is ! or a-z), a
	// rule as gitignore does ([!a-z] negates).
	neg := []string{"config/[^a-z].json", "config/[!a-z].json"}
	tracked := []string{"config/7.json", "config/b.json"}
	for rule, want := range map[string]string{
		"Write(config/7.json)":      "config/[^a-z].json",
		"Write(config/b.json)":      "config/[!a-z].json",
		"Write(config/[!a-z].json)": "config/[^a-z].json, config/[!a-z].json", // 7 or !
	} {
		if got := ClaudeAllowGuardrail(rule, neg, tracked); got != want {
			t.Errorf("%q: %q, want %q", rule, got, want)
		}
	}
	if got := ClaudeAllowGuardrail("Write(config/[!7].json)", []string{"config/7.json"}, nil); got != "" {
		t.Errorf("[!7] negates in a rule: %q", got)
	}
	// A rule with no / (but a trailing one) is a name at any depth, in an
	// allow too: only a pattern holding a / is anchored (foureyes r4
	// dnqa2fsbcp8h, Claude's docs "How deep a pattern matches"). Guards
	// with no bare name, so REVIEW.md cannot stand for them.
	nobare := []string{".agentbus/**", ".claude/**", "scripts/check.sh"}
	for rule, want := range map[string]string{
		"Edit(*.json)":                ".agentbus/**, .claude/**",
		"Edit(settings.local.json)":   ".agentbus/**, .claude/**",
		"Edit(guardrails)":            ".agentbus/**, .claude/**",
		"Edit(check.sh)":              ".agentbus/**, .claude/**, scripts/check.sh",
		"Edit(*.sh)":                  ".agentbus/**, .claude/**, scripts/check.sh",
		"Edit(.claude/)":              ".agentbus/**, .claude/**",
		"Edit(./settings.local.json)": "",
		"Edit(/settings.local.json)":  "",
		"Edit(src/settings.json)":     "",
	} {
		if got := ClaudeAllowGuardrail(rule, nobare, files); got != want {
			t.Errorf("%q: %q, want %q", rule, got, want)
		}
	}
	// Path segments are matched by rune, as path.Match does
	// (reviewer-codex r4): ? and a class take one é, not one byte.
	uni := []string{"config/é.json", "data/[é].txt"}
	for rule, want := range map[string]string{
		"Edit(config/?.json)":    "config/é.json",
		"Edit(config/[é].json)":  "config/é.json",
		"Edit(config/[!é].json)": "",
		"Edit(data/é.txt)":       "data/[é].txt",
		"Edit(data/?.txt)":       "data/[é].txt",
		"Edit(data/e.txt)":       "",
	} {
		if got := ClaudeAllowGuardrail(rule, uni, []string{"config/x.json", "data/e.txt"}); got != want {
			t.Errorf("%q: %q, want %q", rule, got, want)
		}
	}
	// Unread files (nil): a literal path may be a directory, so its files
	// are reached.
	if got := ClaudeAllowGuardrail("Edit(src/main.go)", globs, nil); got != "REVIEW.md" {
		t.Errorf("src/main.go, files unread: %q, want REVIEW.md", got)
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

// The whole list a rule reaches, exactly: every glob a path of the rule
// meets, and no other.
func TestClaudeAllowGuardrailExactList(t *testing.T) {
	floor := []string{".agentbus/**", ".claude/**", "scripts/check.sh", "REVIEW.md", "!docs/**"} // a negation alone guards nothing
	files := []string{"README.md", "src/main.go", "src/REVIEW.md", "docs/guide.md", "scripts/check.sh"}
	for rule, want := range map[string]string{
		"Edit(.claude/**)":            ".claude/**, REVIEW.md", // .claude/REVIEW.md
		"Edit(.claude/settings.json)": ".claude/**, REVIEW.md", // not tracked: it may be a directory
		"Edit(scripts/check.sh)":      "scripts/check.sh",
		"Write(src/REVIEW.md)":        "REVIEW.md",
		"Edit(*.json)":                ".agentbus/**, .claude/**, REVIEW.md", // a name at any depth
		"Edit(.agentbus)":             ".agentbus/**, .claude/**, REVIEW.md",
		"Edit(docs/guide.md)":         "",
		// The rule's [class] against the guard's byte; an escaped byte is that
		// byte (not tracked as written, so it may be a directory).
		"Edit(scripts/check.[s]h)":   "scripts/check.sh, REVIEW.md",
		"Edit(scripts/check.[a-r]h)": "REVIEW.md",
		"Edit(scripts/check\\.sh)":   "scripts/check.sh, REVIEW.md",
		"Edit(**)":                   ".agentbus/**, .claude/**, scripts/check.sh, REVIEW.md",
	} {
		if got := ClaudeAllowGuardrail(rule, floor, files); got != want {
			t.Errorf("%q: %q, want %q", rule, got, want)
		}
	}
}
